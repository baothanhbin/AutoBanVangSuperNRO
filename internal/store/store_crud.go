package store

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"strings"

	"auto-gom-vp/internal/model"
)

func newID(prefix string) string {
	var b [6]byte
	_, _ = rand.Read(b[:])
	return prefix + "_" + hex.EncodeToString(b[:])
}

// GetAccounts trả bản sao danh sách tài khoản (giữ nguyên mật khẩu trong RAM cho Manager/Launcher).
func (s *Store) GetAccounts() []model.Account {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]model.Account, len(s.Accounts))
	for i, a := range s.Accounts {
		cp := a
		if len(a.MatchedItems) > 0 {
			cp.MatchedItems = append([]model.ItemCount(nil), a.MatchedItems...)
		}
		out[i] = cp
	}
	return out
}

// GetAccountByID tìm 1 tài khoản theo ID.
func (s *Store) GetAccountByID(id string) (model.Account, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, a := range s.Accounts {
		if a.ID == id {
			return a, true
		}
	}
	return model.Account{}, false
}

// UpsertAccount thêm mới hoặc cập nhật tài khoản (trùng username+server sẽ cập nhật).
func (s *Store) UpsertAccount(acc model.Account) (model.Account, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	acc = NormalizeAccount(acc)
	if acc.Username == "" {
		return model.Account{}, fmt.Errorf("tài khoản không được để trống")
	}

	if acc.ID != "" {
		for i := range s.Accounts {
			if s.Accounts[i].ID == acc.ID {
				if acc.Password == "" {
					acc.Password = s.Accounts[i].Password
				}
				if acc.CreatedAt == 0 {
					acc.CreatedAt = s.Accounts[i].CreatedAt
				}
				// Nếu đổi LockedCharID mới khác 0, xóa cờ CharIDMismatch cũ
				if acc.LockedCharID != s.Accounts[i].LockedCharID {
					acc.CharIDMismatch = false
				}
				s.Accounts[i] = acc
				return acc, s.saveAccountsLocked()
			}
		}
	}

	for i := range s.Accounts {
		if strings.EqualFold(s.Accounts[i].Username, acc.Username) && strings.EqualFold(s.Accounts[i].Server, acc.Server) {
			prev := s.Accounts[i]
			acc.ID = prev.ID
			acc.CreatedAt = prev.CreatedAt
			if acc.Password == "" {
				acc.Password = prev.Password
			}
			if acc.CharID == 0 {
				acc.CharID = prev.CharID
			}
			if acc.CharName == "" {
				acc.CharName = prev.CharName
			}
			if acc.LockedCharID == 0 && acc.Role == prev.Role {
				acc.LockedCharID = prev.LockedCharID
				acc.CharIDMismatch = prev.CharIDMismatch
			}
			if acc.LastInventorySync == 0 {
				acc.BagMatchedQty = prev.BagMatchedQty
				acc.BagMatchedSlots = prev.BagMatchedSlots
				acc.BoxMatchedQty = prev.BoxMatchedQty
				acc.BoxMatchedSlots = prev.BoxMatchedSlots
				acc.BagFree = prev.BagFree
				acc.BoxFree = prev.BoxFree
				acc.MatchedItems = prev.MatchedItems
				acc.LastInventorySync = prev.LastInventorySync
				acc.LastInventoryTargetIDs = prev.LastInventoryTargetIDs
			}
			s.Accounts[i] = acc
			return acc, s.saveAccountsLocked()
		}
	}

	acc.ID = newID("acc")
	acc.CreatedAt = model.NowMillis()
	if !acc.Enabled {
		acc.Enabled = true
	}
	s.Accounts = append(s.Accounts, acc)
	return acc, s.saveAccountsLocked()
}

// DeleteAccounts xóa nhiều tài khoản theo ID.
func (s *Store) DeleteAccounts(ids []string) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	drop := make(map[string]bool, len(ids))
	for _, id := range ids {
		drop[id] = true
	}
	kept := make([]model.Account, 0, len(s.Accounts))
	removed := 0
	for _, a := range s.Accounts {
		if drop[a.ID] {
			removed++
			continue
		}
		kept = append(kept, a)
	}
	s.Accounts = kept
	return removed, s.saveAccountsLocked()
}

// PatchAccount cập nhật nguyên tử 1 tài khoản qua callback.
func (s *Store) PatchAccount(id string, fn func(*model.Account)) (model.Account, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.Accounts {
		if s.Accounts[i].ID == id {
			fn(&s.Accounts[i])
			s.Accounts[i] = NormalizeAccount(s.Accounts[i])
			err := s.saveAccountsLocked()
			return s.Accounts[i], true, err
		}
	}
	return model.Account{}, false, nil
}

// ResetAccountFlags xóa cờ hoàn tất / đầy kho / tắc túi / lệch CharID để chạy lại vòng gom mới.
func (s *Store) ResetAccountFlags(ids []string, resetAll bool) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	target := make(map[string]bool, len(ids))
	for _, id := range ids {
		target[id] = true
	}
	count := 0
	for i := range s.Accounts {
		if !resetAll && !target[s.Accounts[i].ID] {
			continue
		}
		s.Accounts[i].StorageFull = false
		s.Accounts[i].TransferDone = false
		s.Accounts[i].BagBlockedFull = false
		s.Accounts[i].CharIDMismatch = false
		s.Accounts[i].LastStatusNote = ""
		count++
	}
	return count, s.saveAccountsLocked()
}

// LockReceiverCharID ghim cứng (hoặc mở khóa nếu lockedCharID=0) CharID cho 1 Acc Nhận.
func (s *Store) LockReceiverCharID(id string, lockedCharID int) (model.Account, error) {
	if lockedCharID < 0 {
		lockedCharID = 0
	}
	acc, ok, err := s.PatchAccount(id, func(a *model.Account) {
		a.LockedCharID = lockedCharID
		if lockedCharID > 0 && a.CharID > 0 && a.CharID != lockedCharID {
			a.CharIDMismatch = true
		} else {
			a.CharIDMismatch = false
		}
	})
	if err != nil {
		return model.Account{}, err
	}
	if !ok {
		return model.Account{}, fmt.Errorf("không tìm thấy tài khoản %s", id)
	}
	return acc, nil
}

// GetServers trả danh sách server chính + tùy chỉnh.
func (s *Store) GetServers() []model.ServerConfig {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]model.ServerConfig, len(s.Servers))
	copy(out, s.Servers)
	return out
}

// ResolveServer tìm ServerConfig theo mã ID (fallback sv1 nếu không thấy).
func (s *Store) ResolveServer(id string) model.ServerConfig {
	s.mu.RLock()
	defer s.mu.RUnlock()
	nid := NormalizeServerID(id)
	for _, sv := range s.Servers {
		if strings.EqualFold(sv.ID, nid) || strings.EqualFold(sv.ID, id) {
			return sv
		}
	}
	if len(s.Servers) > 0 {
		return s.Servers[0]
	}
	return model.ServerConfig{ID: "sv1", Name: "Vũ trụ 1", Host: "dragon1.teamobi.com", Port: 14445}
}

// UpsertServer thêm/sửa 1 server tùy chỉnh.
func (s *Store) UpsertServer(sv model.ServerConfig) (model.ServerConfig, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	sv.ID = strings.TrimSpace(sv.ID)
	sv.Name = strings.TrimSpace(sv.Name)
	sv.Host = strings.TrimSpace(sv.Host)
	if sv.Host == "" || sv.Port <= 0 || sv.Port > 65535 {
		return model.ServerConfig{}, fmt.Errorf("host/port server không hợp lệ")
	}
	if sv.ID == "" {
		sv.ID = newID("sv")
	}
	if sv.Name == "" {
		sv.Name = sv.ID
	}
	for i := range s.Servers {
		if strings.EqualFold(s.Servers[i].ID, sv.ID) {
			s.Servers[i] = sv
			return sv, s.saveJSONLocked("servers.json", s.Servers)
		}
	}
	s.Servers = append(s.Servers, sv)
	return sv, s.saveJSONLocked("servers.json", s.Servers)
}

// DeleteServer xóa server tùy chỉnh theo ID.
func (s *Store) DeleteServer(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	kept := make([]model.ServerConfig, 0, len(s.Servers))
	for _, sv := range s.Servers {
		if strings.EqualFold(sv.ID, id) {
			continue
		}
		kept = append(kept, sv)
	}
	s.Servers = kept
	return s.saveJSONLocked("servers.json", s.Servers)
}

// GetProxies trả bản sao danh sách proxy.
func (s *Store) GetProxies() []model.ProxyItem {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]model.ProxyItem, len(s.Proxies))
	copy(out, s.Proxies)
	return out
}

// SaveProxies ghi đè danh sách proxy xuống proxies.json.
func (s *Store) SaveProxies(list []model.ProxyItem) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range list {
		if list[i].ID == "" {
			list[i].ID = newID("px")
		}
	}
	s.Proxies = list
	return s.saveJSONLocked("proxies.json", s.Proxies)
}

// ResolveProxy trả chuỗi proxy raw + type cho 1 tài khoản.
func (s *Store) ResolveProxy(acc model.Account) (string, string) {
	if cp := strings.TrimSpace(acc.CustomProxy); cp != "" && !strings.EqualFold(cp, "home") {
		return cp, "http"
	}
	pid := strings.TrimSpace(acc.ProxyID)
	if pid == "" || strings.EqualFold(pid, "home") || strings.EqualFold(pid, "direct") {
		return "", ""
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, p := range s.Proxies {
		if p.ID == pid {
			return p.Raw, p.Type
		}
	}
	return "", ""
}
