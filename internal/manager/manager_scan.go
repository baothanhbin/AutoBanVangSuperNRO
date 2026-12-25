package manager

import (
	"fmt"
	"time"

	"auto-gom-vp/internal/model"
)

type InventoryScanStatus struct {
	Running bool `json:"running"`
	Done    int  `json:"done"`
	Total   int  `json:"total"`
}

func (m *Manager) GetInventoryScanStatus() InventoryScanStatus {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return InventoryScanStatus{Running: m.scanRunning, Done: m.scanDone, Total: m.scanTotal}
}

// StartInventoryScan quét từng tài khoản gửi chưa chạy, không mở phiên giao dịch.
func (m *Manager) StartInventoryScan() (int, error) {
	m.mu.Lock()
	if m.scanRunning {
		m.mu.Unlock()
		return 0, fmt.Errorf("đang quét tồn kho")
	}
	var ids []string
	for _, a := range m.store.GetAccounts() {
		if a.Role != model.RoleSender {
			continue
		}
		if rt := m.runtimes[a.ID]; rt != nil && rt.Running {
			continue
		}
		ids = append(ids, a.ID)
	}
	if len(ids) == 0 {
		m.mu.Unlock()
		return 0, fmt.Errorf("không có tài khoản gửi đang dừng để quét")
	}
	m.scanRunning, m.scanDone, m.scanTotal = true, 0, len(ids)
	m.mu.Unlock()
	m.notifyUI()
	go m.runInventoryScan(ids)
	return len(ids), nil
}

func (m *Manager) runInventoryScan(ids []string) {
	defer func() { m.mu.Lock(); m.scanRunning = false; m.mu.Unlock(); m.notifyUI() }()
	for _, id := range ids {
		select {
		case <-m.ctx.Done():
			return
		default:
		}
		started := model.NowMillis()
		if err := m.startAccount(id, nil, true); err != nil {
			m.addLog("WARN", id, "", "", "Không quét được tồn kho: "+err.Error())
		} else {
			deadline := time.NewTimer(90 * time.Second)
			tick := time.NewTicker(500 * time.Millisecond)
			found := false
		wait:
			for {
				select {
				case <-m.ctx.Done():
					break wait
				case <-deadline.C:
					break wait
				case <-tick.C:
					if a, ok := m.store.GetAccountByID(id); ok && a.LastInventorySync > started && containsItemID(a.LastInventoryTargetIDs, model.RadaItemID) {
						found = true
						break wait
					}
					m.mu.RLock()
					rt := m.runtimes[id]
					alive := rt != nil && rt.Running
					m.mu.RUnlock()
					if !alive {
						break wait
					}
				}
			}
			tick.Stop()
			deadline.Stop()
			if found {
				select {
				case <-time.After(1500 * time.Millisecond):
				case <-m.ctx.Done():
				}
			}
			reason := "Đã quét tồn kho — đóng game"
			if !found {
				reason = "Quét tồn kho chưa xong — đã đóng game"
			}
			m.StopAccount(id, reason)
			m.mu.Lock()
			delete(m.scanAccounts, id)
			m.mu.Unlock()
		}
		m.mu.Lock()
		m.scanDone++
		m.mu.Unlock()
		m.notifyUI()
	}
}

func containsItemID(ids []int, target int) bool {
	for _, id := range ids {
		if id == target {
			return true
		}
	}
	return false
}
