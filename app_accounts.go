package main

import (
	"context"
	"fmt"
	"strings"
	"time"

	"auto-gom-vp/internal/model"
	"auto-gom-vp/internal/proxy"
	"auto-gom-vp/internal/store"
)

// ImportAccountsRequest yêu cầu nhập hàng loạt tài khoản dạng "tk|mk|sv" hoặc "tk|mk".
type ImportAccountsRequest struct {
	Raw          string `json:"raw"`
	Role         string `json:"role"`           // "receiver" | "sender"
	DefaultSv    string `json:"default_server"` // mặc định "sv1"
	ProxyID      string `json:"proxy_id"`
	LockedCharID int    `json:"locked_char_id"`
}

type ImportSharedAccountsRequest struct {
	Raw      string `json:"raw"`
	Password string `json:"password"`
	Server   string `json:"server"`
}

// ImportSharedAccounts nhập một tài khoản mỗi dòng với mật khẩu và máy chủ dùng chung.
func (a *App) ImportSharedAccounts(req ImportSharedAccountsRequest) (int, error) {
	if strings.TrimSpace(req.Password) == "" {
		return 0, fmt.Errorf("chưa nhập mật khẩu dùng chung")
	}
	server := store.NormalizeServerID(req.Server)
	validServer := false
	for _, sv := range a.store.GetServers() {
		if sv.ID == server {
			validServer = true
			break
		}
	}
	if !validServer {
		return 0, fmt.Errorf("máy chủ không hợp lệ")
	}
	users, err := parseSharedAccountList(req.Raw)
	if err != nil {
		return 0, err
	}
	for i, user := range users {
		if _, err := a.store.UpsertAccount(model.Account{Username: user, Password: req.Password, Role: model.RoleSender, Server: server, ProxyID: "home", Enabled: true}); err != nil {
			return i, err
		}
	}
	a.BroadcastStateChange()
	return len(users), nil
}

func parseSharedAccountList(raw string) ([]string, error) {
	seen := make(map[string]bool)
	users := make([]string, 0)
	for row, rawLine := range strings.Split(strings.ReplaceAll(strings.ReplaceAll(raw, "\r\n", "\n"), "\r", "\n"), "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" {
			continue
		}
		line = strings.Trim(line, "| ")
		if strings.Contains(line, "|") {
			return nil, fmt.Errorf("dòng %d: chỉ nhập một tài khoản", row+1)
		}
		if line == "" || strings.Trim(line, "-: ") == "" {
			continue
		}
		if strings.ContainsAny(line, " \t") {
			return nil, fmt.Errorf("dòng %d: tài khoản không hợp lệ", row+1)
		}
		key := strings.ToLower(line)
		if seen[key] {
			continue
		}
		seen[key] = true
		users = append(users, line)
		if len(users) > 500 {
			return nil, fmt.Errorf("tối đa 500 tài khoản mỗi lần")
		}
	}
	if len(users) == 0 {
		return nil, fmt.Errorf("chưa có tài khoản hợp lệ")
	}
	return users, nil
}

// ImportAccounts phân tích từng dòng tài khoản và lưu vào Store.
func (a *App) ImportAccounts(req ImportAccountsRequest) (int, error) {
	role := store.NormalizeRole(req.Role)
	defSv := store.NormalizeServerID(req.DefaultSv)
	proxyID := strings.TrimSpace(req.ProxyID)
	if proxyID == "" {
		proxyID = "home"
	}

	lines := strings.Split(strings.ReplaceAll(req.Raw, "\r\n", "\n"), "\n")
	added := 0
	for _, rawLine := range lines {
		line := strings.TrimSpace(rawLine)
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, "//") {
			continue
		}
		sep := "|"
		if !strings.Contains(line, "|") {
			if strings.Contains(line, "\t") {
				sep = "\t"
			} else if strings.Contains(line, ":") {
				sep = ":"
			}
		}
		parts := strings.Split(line, sep)
		user := strings.TrimSpace(parts[0])
		if user == "" {
			continue
		}
		pass := ""
		if len(parts) >= 2 {
			pass = strings.TrimSpace(parts[1])
		}
		sv := defSv
		if len(parts) >= 3 && strings.TrimSpace(parts[2]) != "" {
			sv = store.NormalizeServerID(parts[2])
		}
		lockedID := 0
		if role == model.RoleReceiver && req.LockedCharID > 0 {
			lockedID = req.LockedCharID
		}
		_, err := a.store.UpsertAccount(model.Account{
			Username:     user,
			Password:     pass,
			Role:         role,
			Server:       sv,
			ProxyID:      proxyID,
			Enabled:      true,
			LockedCharID: lockedID,
		})
		if err == nil {
			added++
		}
	}
	if added == 0 {
		return 0, fmt.Errorf("không tìm thấy dòng tài khoản hợp lệ nào")
	}
	a.BroadcastStateChange()
	a.mgr.TriggerTradeSchedule()
	return added, nil
}

// ImportProxies phân tích danh sách proxy (host:port hoặc host:port:user:pass) và lưu vào Store.
func (a *App) ImportProxies(raw, defaultType string) (int, error) {
	pxType := strings.ToLower(strings.TrimSpace(defaultType))
	if pxType != "socks5" {
		pxType = "http"
	}
	existing := a.store.GetProxies()
	seen := make(map[string]bool, len(existing))
	for _, p := range existing {
		seen[strings.ToLower(strings.TrimSpace(p.Raw))] = true
	}

	lines := strings.Split(strings.ReplaceAll(raw, "\r\n", "\n"), "\n")
	added := 0
	for _, rawLine := range lines {
		line := strings.TrimSpace(rawLine)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if seen[strings.ToLower(line)] {
			continue
		}
		item, err := proxy.ParseLine(line, pxType)
		if err != nil {
			continue
		}
		existing = append(existing, item)
		seen[strings.ToLower(line)] = true
		added++
	}
	if added == 0 {
		return 0, fmt.Errorf("không có proxy mới hợp lệ")
	}
	if err := a.store.SaveProxies(existing); err != nil {
		return 0, err
	}
	a.BroadcastStateChange()
	return added, nil
}

// CheckAllProxies kiểm tra đồng loạt toàn bộ proxy trong danh sách.
func (a *App) CheckAllProxies() ([]model.ProxyItem, error) {
	list := a.store.GetProxies()
	if len(list) == 0 {
		return list, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	checked := proxy.CheckBatch(ctx, list, "dragon1.teamobi.com", 14445, 12)
	if err := a.store.SaveProxies(checked); err != nil {
		return checked, err
	}
	a.BroadcastStateChange()
	return checked, nil
}
