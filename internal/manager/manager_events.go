package manager

import (
	"context"
	"fmt"
	"strings"

	"auto-gom-vp/internal/captcha"
	"auto-gom-vp/internal/model"
	"auto-gom-vp/internal/sheets"
	"auto-gom-vp/internal/socket"
)

func (m *Manager) canAcceptHello(accountID, username, role string, pid int, sig string) bool {
	_, ok := m.store.GetAccountByID(accountID)
	return ok
}

func (m *Manager) onHello(accountID, username, role string, pid int, sig string) {
	acc, ok := m.store.GetAccountByID(accountID)
	if !ok {
		return
	}
	cfg := m.store.GetSettings()
	traded := m.store.CountTradedRada()
	reached := cfg.RadaTradeGoal > 0 && traded >= cfg.RadaTradeGoal
	limit := effectiveRadaTradeLimit(cfg, traded)
	m.mu.Lock()
	rt, exists := m.runtimes[accountID]
	if !exists {
		rt = &model.AccountRuntime{AccountID: accountID, StartedAt: model.NowMillis()}
		m.runtimes[accountID] = rt
	}
	rt.Running = true
	rt.Connected = true
	if pid > 0 {
		rt.PID = pid
	}
	rt.LastHeartbeat = model.NowMillis()
	scanning := m.scanAccounts[accountID]
	rt.GoalAutoPaused = reached && !scanning
	rt.AutoPaused = rt.ManualAutoPaused || rt.GoalAutoPaused
	autoEnabled := !rt.AutoPaused
	rt.StatusText = "Đã kết nối IPC — chờ đồng bộ túi/rương..."
	m.mu.Unlock()

	if acc.Role == model.RoleReceiver {
		m.trade.OnReceiverConnected(acc)
	}
	if scanning {
		cfg.TargetItemIDs = []int{model.RadaItemID}
		cfg.PartnerName = ""
		cfg.ScanBox = true
	}
	cfg.AutoPauseRequested = !autoEnabled
	_ = m.hub.Send(accountID, socket.ServerCmd{
		Cmd: "config_sync",
		Data: map[string]interface{}{
			"role":           acc.Role,
			"locked_char_id": acc.LockedCharID,
			"settings":       cfg,
		},
	})
	_ = m.hub.Send(accountID, socket.ServerCmd{Cmd: "auto_control", Data: autoControlData(autoEnabled, limit)})
	m.notifyUI()
}

func (m *Manager) onTelemetry(accountID string, t socket.TelemetryPayload) {
	m.mu.Lock()
	rt, ok := m.runtimes[accountID]
	if !ok {
		rt = &model.AccountRuntime{AccountID: accountID, Running: true}
		m.runtimes[accountID] = rt
	}
	rt.Connected = true
	rt.LastHeartbeat = model.NowMillis()
	if t.CharID > 0 {
		rt.CharID = t.CharID
	}
	if t.CharName != "" {
		rt.CharName = t.CharName
	}
	rt.Gender = t.Gender
	rt.MapID = t.MapID
	rt.MapName = t.MapName
	rt.ZoneID = t.ZoneID
	rt.ZonePlayers = t.ZonePlayers
	rt.ZoneMax = t.ZoneMax
	rt.CX = t.CX
	rt.CY = t.CY
	rt.HP = t.HP
	rt.HPMax = t.HPMax
	rt.MP = t.MP
	rt.MPMax = t.MPMax
	rt.Gold = t.Gold
	rt.BagUsed = t.BagUsed
	rt.BagMax = t.BagMax
	rt.BagFree = t.BagFree
	rt.BoxUsed = t.BoxUsed
	rt.BoxMax = t.BoxMax
	rt.BoxFree = t.BoxFree
	rt.BagMatchedQty = t.BagMatchedQty
	rt.BagMatchedSlots = t.BagMatchedSlots
	rt.BoxMatchedQty = t.BoxMatchedQty
	rt.BoxMatchedSlots = t.BoxMatchedSlots
	rt.MatchedItems = append([]model.ItemCount(nil), t.MatchedItems...)
	rt.FSMState = t.FSMState
	rt.StatusText = t.StatusText
	rt.Paused = t.Paused
	rt.BlackScreen = t.BlackScreen
	if t.ActiveProxy != "" {
		rt.ActiveProxy = t.ActiveProxy
	}
	m.mu.Unlock()
	m.notifyUI()
}

func (m *Manager) onTradeRequest(accountID string, req socket.TradeRequestPayload) {
	acc, ok := m.store.GetAccountByID(accountID)
	if !ok {
		return
	}
	effs := m.trade.EnqueueRequest(acc, req, m.store.GetAccounts(), m.store.GetSettings())
	m.applyEffects(effs)
}

func (m *Manager) onMeetZoneLocked(accountID string, z socket.MeetZoneLockedPayload) {
	effs := m.trade.OnMeetZoneLocked(accountID, z, m.store.GetAccounts(), m.store.GetSettings())
	m.applyEffects(effs)
}

func (m *Manager) onMeetZoneFailed(accountID string, f socket.MeetZoneFailedPayload) {
	effs := m.trade.OnMeetZoneFailed(accountID, f, m.store.GetAccounts(), m.store.GetSettings())
	m.applyEffects(effs)
}

func (m *Manager) onTradeProgress(accountID string, p socket.TradeProgressPayload) {
	cfg := m.store.GetSettings()
	if cfg.PartnerName != "" {
		if p.Stage != "completed" || p.ActualQty <= 0 || p.PartnerCharID <= 0 {
			return
		}
		acc, ok := m.store.GetAccountByID(accountID)
		if !ok {
			return
		}
		m.mu.RLock()
		giverCharID, giverName := 0, acc.Username
		if rt := m.runtimes[accountID]; rt != nil {
			giverCharID = rt.CharID
			if rt.CharName != "" {
				giverName = rt.CharName
			}
		}
		m.mu.RUnlock()
		tradeAt := model.NowMillis()
		if tradeAt <= cfg.RadaCountResetAt {
			tradeAt = cfg.RadaCountResetAt + 1
		}
		rec := model.TradeHistoryRecord{
			ID:        fmt.Sprintf("%s-%d", p.SessionID, tradeAt),
			Timestamp: tradeAt, Server: acc.Server,
			GiverID: accountID, GiverName: giverName, GiverCharID: giverCharID,
			ReceiverName: cfg.PartnerName, ReceiverCharID: p.PartnerCharID,
			Items: p.TransferredItems, TotalQty: p.ActualQty,
			MeetMapID: cfg.MeetMapID, MeetZoneID: cfg.MeetZoneID, Status: "success",
		}
		if err := m.store.AppendHistory(rec); err != nil {
			m.addLog("ERR", accountID, acc.Username, acc.Server, "Không lưu được lịch sử giao dịch: "+err.Error())
			return
		}
		m.RefreshAutoControl()
		if m.sheets != nil {
			go func() {
				if err := m.sheets.AppendTrade(context.Background(), rec); err != nil {
					m.addLog("WARN", accountID, acc.Username, acc.Server, "Không ghi được lịch sử lên Sheet: "+err.Error())
				}
			}()
		}
		m.notifyUI()
		return
	}
	effs := m.trade.OnTradeProgress(accountID, p, m.store.GetAccounts(), m.store.GetSettings())
	m.applyEffects(effs)
}

func (m *Manager) onInventorySynced(accountID string, inv socket.InventorySyncedPayload) {
	cfg := m.store.GetSettings()
	m.mu.RLock()
	scanning := m.scanAccounts[accountID]
	m.mu.RUnlock()
	if scanning {
		cfg.TargetItemIDs = []int{model.RadaItemID}
	}
	if scanning && !inv.BoxReady {
		return
	}
	if cfg.PartnerName != "" || scanning {
		acc, ok, _ := m.store.PatchAccount(accountID, func(a *model.Account) {
			a.CharID = inv.CharID
			a.CharName = inv.CharName
			a.BagMatchedQty = inv.BagMatchedQty
			a.BagMatchedSlots = inv.BagMatchedSlots
			a.BoxMatchedQty = inv.BoxMatchedQty
			a.BoxMatchedSlots = inv.BoxMatchedSlots
			a.BagFree = inv.BagFree
			a.BoxFree = inv.BoxFree
			a.MatchedItems = append([]model.ItemCount(nil), inv.MatchedItems...)
			a.LastInventorySync = model.NowMillis()
			a.LastInventoryTargetIDs = append([]int(nil), cfg.TargetItemIDs...)
		})
		if ok && m.sheets != nil && containsItemID(cfg.TargetItemIDs, model.RadaItemID) {
			go func() {
				if err := m.sheets.UpdateRada(context.Background(), acc.Username, sheets.CountRada(inv.MatchedItems)); err != nil {
					m.addLog("WARN", accountID, acc.Username, acc.Server, "Không cập nhật Rada trên Sheet: "+err.Error())
				}
			}()
		}
		m.notifyUI()
		return
	}
	acc, ok := m.store.GetAccountByID(accountID)
	if !ok {
		return
	}
	effs := m.trade.OnInventorySynced(acc, inv, m.store.GetAccounts(), m.store.GetSettings())
	m.applyEffects(effs)
}

func (m *Manager) onEvent(accountID string, e socket.EventPayload) {
	acc, _ := m.store.GetAccountByID(accountID)
	kind := strings.ToLower(strings.TrimSpace(e.Kind))
	level := "INFO"
	switch kind {
	case "fatal_error":
		level = "ERR"
		m.mu.Lock()
		if rt, ok := m.runtimes[accountID]; ok {
			rt.LastError = e.Message
			rt.StatusText = e.Message
		}
		m.mu.Unlock()
	case "stuck", "bag_blocked_full", "maint_notice", "server_maintenance":
		level = "WARN"
	case "login_heartbeat":
		m.mu.Lock()
		if rt, ok := m.runtimes[accountID]; ok {
			rt.StatusText = e.Message
			rt.LastHeartbeat = model.NowMillis()
		}
		m.mu.Unlock()
		m.notifyUI()
		return
	}
	m.addLog(level, accountID, acc.Username, acc.Server, e.Message)
}

func (m *Manager) onCaptcha(accountID string, req socket.CaptchaPayload) {
	cfg := m.store.GetSettings()
	if !cfg.CaptchaAutoSolve || strings.TrimSpace(cfg.CaptchaAPIKey) == "" {
		return
	}
	go func() {
		ans, _, err := captcha.SolveBase64(m.ctx, cfg.CaptchaURL, cfg.CaptchaAPIKey, req.ImageB64)
		if err != nil {
			acc, _ := m.store.GetAccountByID(accountID)
			m.addLog("WARN", accountID, acc.Username, acc.Server, "Giải Captcha lỗi: "+err.Error())
			return
		}
		_ = m.hub.Send(accountID, socket.ServerCmd{
			Cmd: "captcha_answer",
			Data: map[string]string{
				"request_id": req.RequestID,
				"answer":     ans,
			},
		})
	}()
}

func (m *Manager) onDisconnect(accountID string) {
	m.mu.Lock()
	if rt, ok := m.runtimes[accountID]; ok {
		rt.Connected = false
		rt.ActiveSessionID = ""
		if rt.Running && rt.Headless {
			rt.StatusText = "Mất kết nối IPC..."
		}
	}
	m.mu.Unlock()
	effs := m.trade.OnDisconnect(accountID, m.store.GetAccounts(), m.store.GetSettings())
	m.applyEffects(effs)
	m.notifyUI()
}

func (m *Manager) onSwarmSessionExit(accountID, reason string) {
	m.mu.Lock()
	if rt, ok := m.runtimes[accountID]; ok && rt.Headless {
		rt.Running = false
		rt.Connected = false
		rt.PID = 0
		rt.ActiveSessionID = ""
		rt.FSMState = "STOPPED"
		if reason != "" {
			rt.StatusText = fmt.Sprintf("Đã dừng (%s)", reason)
		}
	}
	m.mu.Unlock()
	effs := m.trade.OnDisconnect(accountID, m.store.GetAccounts(), m.store.GetSettings())
	m.applyEffects(effs)
	m.notifyUI()
}
