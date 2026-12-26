package main

import (
	"embed"
	"encoding/json"
	"io/fs"
	"net/http"
	"strings"
	"time"

	"auto-gom-vp/internal/model"
	"auto-gom-vp/internal/store"
)

//go:embed all:frontend
var frontendFS embed.FS

func writeJSON(w http.ResponseWriter, status int, v interface{}) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]interface{}{"ok": false, "error": msg})
}

func (a *App) BuildHandler() http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("/api/bootstrap", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, a.Bootstrap())
	})

	mux.HandleFunc("/api/events", a.handleSSE)

	mux.HandleFunc("/api/accounts/upsert", func(w http.ResponseWriter, r *http.Request) {
		var acc model.Account
		if err := json.NewDecoder(r.Body).Decode(&acc); err != nil {
			writeErr(w, 400, "JSON không hợp lệ")
			return
		}
		saved, err := a.store.UpsertAccount(acc)
		if err != nil {
			writeErr(w, 400, err.Error())
			return
		}
		a.mgr.SyncAccountsFlags([]string{saved.ID}, false, false)
		a.BroadcastStateChange()
		writeJSON(w, 200, map[string]interface{}{"ok": true, "account": saved})
	})

	mux.HandleFunc("/api/accounts/import", func(w http.ResponseWriter, r *http.Request) {
		var req ImportAccountsRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeErr(w, 400, "JSON không hợp lệ")
			return
		}
		n, err := a.ImportAccounts(req)
		if err != nil {
			writeErr(w, 400, err.Error())
			return
		}
		writeJSON(w, 200, map[string]interface{}{"ok": true, "added": n})
	})
	mux.HandleFunc("/api/accounts/import_shared", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeErr(w, 405, "Chỉ hỗ trợ POST")
			return
		}
		var req ImportSharedAccountsRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeErr(w, 400, "JSON không hợp lệ")
			return
		}
		n, err := a.ImportSharedAccounts(req)
		if err != nil {
			writeErr(w, 400, err.Error())
			return
		}
		writeJSON(w, 200, map[string]interface{}{"ok": true, "count": n})
	})

	mux.HandleFunc("/api/accounts/delete", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			IDs []string `json:"ids"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeErr(w, 400, "JSON không hợp lệ")
			return
		}
		for _, id := range req.IDs {
			a.mgr.StopAccount(id, "Đã xóa tài khoản")
		}
		n, err := a.store.DeleteAccounts(req.IDs)
		if err != nil {
			writeErr(w, 500, err.Error())
			return
		}
		a.BroadcastStateChange()
		writeJSON(w, 200, map[string]interface{}{"ok": true, "deleted": n})
	})

	mux.HandleFunc("/api/accounts/lock_char", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			ID           string `json:"id"`
			LockedCharID int    `json:"locked_char_id"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeErr(w, 400, "JSON không hợp lệ")
			return
		}
		acc, err := a.store.LockReceiverCharID(req.ID, req.LockedCharID)
		if err != nil {
			writeErr(w, 400, err.Error())
			return
		}
		a.mgr.BroadcastConfig()
		a.mgr.SyncAccountsFlags([]string{acc.ID}, false, true)
		a.BroadcastStateChange()
		writeJSON(w, 200, map[string]interface{}{"ok": true, "account": acc})
	})

	mux.HandleFunc("/api/accounts/reset_flags", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			IDs []string `json:"ids"`
			All bool     `json:"all"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		n, err := a.store.ResetAccountFlags(req.IDs, req.All)
		if err != nil {
			writeErr(w, 500, err.Error())
			return
		}
		a.mgr.SyncAccountsFlags(req.IDs, req.All, true)
		a.BroadcastStateChange()
		writeJSON(w, 200, map[string]interface{}{"ok": true, "reset": n})
	})

	mux.HandleFunc("/api/accounts/start", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			IDs      []string `json:"ids"`
			Headless *bool    `json:"headless"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeErr(w, 400, "JSON không hợp lệ")
			return
		}
		started := 0
		var lastErr string
		for _, id := range req.IDs {
			if err := a.mgr.StartAccount(id, req.Headless); err != nil {
				lastErr = err.Error()
			} else {
				started++
			}
		}
		if started == 0 && lastErr != "" {
			writeErr(w, 400, lastErr)
			return
		}
		writeJSON(w, 200, map[string]interface{}{"ok": true, "started": started, "warning": lastErr})
	})
	mux.HandleFunc("/api/accounts/scan", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeErr(w, 405, "Chỉ hỗ trợ POST")
			return
		}
		n, err := a.mgr.StartInventoryScan()
		if err != nil {
			writeErr(w, 400, err.Error())
			return
		}
		writeJSON(w, 200, map[string]interface{}{"ok": true, "total": n})
	})

	mux.HandleFunc("/api/accounts/stop", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			IDs []string `json:"ids"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeErr(w, 400, "JSON không hợp lệ")
			return
		}
		for _, id := range req.IDs {
			a.mgr.StopAccount(id, "Dừng thủ công")
		}
		writeJSON(w, 200, map[string]interface{}{"ok": true})
	})
	mux.HandleFunc("/api/accounts/auto", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeErr(w, 405, "Chỉ hỗ trợ POST")
			return
		}
		var req struct {
			ID     string `json:"id"`
			Paused bool   `json:"paused"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || strings.TrimSpace(req.ID) == "" {
			writeErr(w, 400, "Thiếu tài khoản")
			return
		}
		if err := a.mgr.SetAutoPaused(req.ID, req.Paused); err != nil {
			writeErr(w, 400, err.Error())
			return
		}
		writeJSON(w, 200, map[string]interface{}{"ok": true})
	})

	mux.HandleFunc("/api/batch/start", func(w http.ResponseWriter, r *http.Request) {
		writeErr(w, 400, "chế độ rada chỉ chạy từng tài khoản gửi")
	})

	mux.HandleFunc("/api/batch/stop", func(w http.ResponseWriter, r *http.Request) {
		a.mgr.StopBatch()
		writeJSON(w, 200, map[string]interface{}{"ok": true})
	})

	mux.HandleFunc("/api/stop_all", func(w http.ResponseWriter, r *http.Request) {
		a.mgr.StopAll()
		writeJSON(w, 200, map[string]interface{}{"ok": true})
	})

	mux.HandleFunc("/api/windows/arrange", func(w http.ResponseWriter, r *http.Request) {
		n := a.mgr.ArrangeWindows()
		writeJSON(w, 200, map[string]interface{}{"ok": true, "arranged": n})
	})

	mux.HandleFunc("/api/settings/save", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			model.Settings
			TargetItemIDsText *string `json:"target_item_ids_text"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeErr(w, 400, "JSON cài đặt không hợp lệ")
			return
		}
		cfg := body.Settings
		if body.TargetItemIDsText != nil {
			cfg.TargetItemIDs = store.ParseTargetItemIDs(*body.TargetItemIDsText)
		}
		saved, err := a.store.SaveSettings(cfg)
		if err != nil {
			writeErr(w, 500, err.Error())
			return
		}
		a.mgr.BroadcastConfig()
		a.mgr.RefreshAutoControl()
		a.BroadcastStateChange()
		writeJSON(w, 200, map[string]interface{}{"ok": true, "settings": saved})
	})
	mux.HandleFunc("/api/rada/reset", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeErr(w, 405, "Chỉ hỗ trợ POST")
			return
		}
		if err := a.store.ResetRadaCounter(); err != nil {
			writeErr(w, 500, err.Error())
			return
		}
		a.mgr.RefreshAutoControl()
		a.BroadcastStateChange()
		writeJSON(w, 200, map[string]interface{}{"ok": true})
	})

	mux.HandleFunc("/api/trade/cancel", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			SessionID string `json:"session_id"`
			AccountID string `json:"account_id"`
			All       bool   `json:"all"`
			Reason    string `json:"reason"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		a.mgr.CancelTrade(req.SessionID, req.AccountID, req.All, req.Reason)
		writeJSON(w, 200, map[string]interface{}{"ok": true})
	})

	mux.HandleFunc("/api/history/clear", func(w http.ResponseWriter, r *http.Request) {
		if a.sheet != nil {
			if err := a.sheet.ClearTrades(r.Context()); err != nil {
				writeErr(w, 502, err.Error())
				return
			}
		}
		if err := a.store.ClearHistory(); err != nil {
			writeErr(w, 500, err.Error())
			return
		}
		a.mgr.RefreshAutoControl()
		a.BroadcastStateChange()
		writeJSON(w, 200, map[string]interface{}{"ok": true})
	})
	mux.HandleFunc("/api/history/delete", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			ID string `json:"id"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || strings.TrimSpace(req.ID) == "" {
			writeErr(w, 400, "Thiếu ID lịch sử")
			return
		}
		if a.sheet != nil {
			if err := a.sheet.DeleteTrade(r.Context(), req.ID); err != nil {
				writeErr(w, 502, err.Error())
				return
			}
		}
		deleted, err := a.store.DeleteHistory(req.ID)
		if err != nil {
			writeErr(w, 500, err.Error())
			return
		}
		if !deleted {
			writeErr(w, 404, "Không tìm thấy lịch sử")
			return
		}
		a.mgr.RefreshAutoControl()
		a.BroadcastStateChange()
		writeJSON(w, 200, map[string]interface{}{"ok": true})
	})

	mux.HandleFunc("/api/history/export.csv", func(w http.ResponseWriter, r *http.Request) {
		data, err := a.store.ExportHistoryCSV()
		if err != nil {
			writeErr(w, 500, err.Error())
			return
		}
		w.Header().Set("Content-Type", "text/csv; charset=utf-8")
		w.Header().Set("Content-Disposition", `attachment; filename="lich_su_gom_vat_pham.csv"`)
		w.WriteHeader(200)
		_, _ = w.Write(data)
	})

	mux.HandleFunc("/api/logs/clear", func(w http.ResponseWriter, r *http.Request) {
		a.mgr.ClearLogs()
		writeJSON(w, 200, map[string]interface{}{"ok": true})
	})

	mux.HandleFunc("/api/proxies/import", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Raw  string `json:"raw"`
			Type string `json:"type"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeErr(w, 400, "JSON không hợp lệ")
			return
		}
		n, err := a.ImportProxies(req.Raw, req.Type)
		if err != nil {
			writeErr(w, 400, err.Error())
			return
		}
		writeJSON(w, 200, map[string]interface{}{"ok": true, "added": n})
	})

	mux.HandleFunc("/api/proxies/check", func(w http.ResponseWriter, r *http.Request) {
		list, err := a.CheckAllProxies()
		if err != nil {
			writeErr(w, 500, err.Error())
			return
		}
		writeJSON(w, 200, map[string]interface{}{"ok": true, "proxies": list})
	})

	mux.HandleFunc("/api/proxies/delete", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			IDs []string `json:"ids"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		drop := make(map[string]bool, len(req.IDs))
		for _, id := range req.IDs {
			drop[id] = true
		}
		cur := a.store.GetProxies()
		kept := make([]model.ProxyItem, 0, len(cur))
		for _, p := range cur {
			if !drop[p.ID] {
				kept = append(kept, p)
			}
		}
		_ = a.store.SaveProxies(kept)
		a.BroadcastStateChange()
		writeJSON(w, 200, map[string]interface{}{"ok": true})
	})

	mux.HandleFunc("/api/servers/upsert", func(w http.ResponseWriter, r *http.Request) {
		var sv model.ServerConfig
		if err := json.NewDecoder(r.Body).Decode(&sv); err != nil {
			writeErr(w, 400, "JSON không hợp lệ")
			return
		}
		saved, err := a.store.UpsertServer(sv)
		if err != nil {
			writeErr(w, 400, err.Error())
			return
		}
		a.BroadcastStateChange()
		writeJSON(w, 200, map[string]interface{}{"ok": true, "server": saved})
	})

	mux.HandleFunc("/api/servers/delete", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			ID string `json:"id"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		_ = a.store.DeleteServer(req.ID)
		a.BroadcastStateChange()
		writeJSON(w, 200, map[string]interface{}{"ok": true})
	})

	mux.HandleFunc("/api/captcha/check", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			URL    string `json:"url"`
			APIKey string `json:"api_key"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		res := a.CheckCaptchaKey(req.URL, req.APIKey)
		writeJSON(w, 200, res)
	})

	mux.HandleFunc("/api/telegram/test", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Token  string `json:"token"`
			ChatID string `json:"chat_id"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		if err := a.TestTelegram(req.Token, req.ChatID); err != nil {
			writeErr(w, 400, err.Error())
			return
		}
		writeJSON(w, 200, map[string]interface{}{"ok": true})
	})

	mux.HandleFunc("/api/app/quit", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, map[string]interface{}{"ok": true})
		if a.onQuit != nil {
			go func() {
				time.Sleep(150 * time.Millisecond)
				a.onQuit()
			}()
		}
	})

	sub, err := fs.Sub(frontendFS, "frontend")
	if err == nil {
		fileSrv := http.FileServer(http.FS(sub))
		mux.Handle("/", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if strings.HasPrefix(r.URL.Path, "/api/") {
				http.NotFound(w, r)
				return
			}
			w.Header().Set("Cache-Control", "no-cache")
			fileSrv.ServeHTTP(w, r)
		}))
	}

	return mux
}

func (a *App) handleSSE(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")

	ch := a.SubscribeSSE()
	defer a.UnsubscribeSSE(ch)

	sendSnap := func() {
		b, err := json.Marshal(a.Bootstrap())
		if err != nil {
			return
		}
		_, _ = w.Write([]byte("event: state\ndata: "))
		_, _ = w.Write(b)
		_, _ = w.Write([]byte("\n\n"))
		flusher.Flush()
	}

	sendSnap()
	ping := time.NewTicker(15 * time.Second)
	defer ping.Stop()

	for {
		select {
		case <-r.Context().Done():
			return
		case <-ch:
			sendSnap()
		case <-ping.C:
			_, _ = w.Write([]byte(": ping\n\n"))
			flusher.Flush()
		}
	}
}
