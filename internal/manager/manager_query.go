package manager

import (
	"auto-gom-vp/internal/desktop"
	"auto-gom-vp/internal/model"
	"auto-gom-vp/internal/socket"
)

// GetRows trả danh sách Account + Runtime live cho bảng Web UI.
func (m *Manager) GetRows() []model.AccountRow {
	accs := m.store.GetAccounts()
	m.mu.RLock()
	defer m.mu.RUnlock()

	rows := make([]model.AccountRow, 0, len(accs))
	for _, a := range accs {
		cp := a
		cp.Password = ""
		cp.PasswordEnc = ""
		var rt model.AccountRuntime
		if cur, ok := m.runtimes[a.ID]; ok {
			rt = *cur
			rt.MatchedItems = append([]model.ItemCount(nil), cur.MatchedItems...)
		} else {
			rt = model.AccountRuntime{
				AccountID:       a.ID,
				CharID:          a.CharID,
				CharName:        a.CharName,
				BagMatchedQty:   a.BagMatchedQty,
				BagMatchedSlots: a.BagMatchedSlots,
				BoxMatchedQty:   a.BoxMatchedQty,
				BoxMatchedSlots: a.BoxMatchedSlots,
				BagFree:         a.BagFree,
				BoxFree:         a.BoxFree,
				MatchedItems:    append([]model.ItemCount(nil), a.MatchedItems...),
				FSMState:        "IDLE",
				StatusText:      a.LastStatusNote,
			}
		}
		rows = append(rows, model.AccountRow{Account: cp, Runtime: rt})
	}
	return rows
}

// GetSummary tổng hợp chỉ số thanh Dashboard.
func (m *Manager) GetSummary() model.DashboardSummary {
	accs := m.store.GetAccounts()
	hist := m.store.GetHistory(0)
	snap := m.trade.Snapshot()

	m.mu.RLock()
	defer m.mu.RUnlock()

	var s model.DashboardSummary
	s.TotalAccounts = len(accs)
	s.ActiveTradeSessions = len(snap.Sessions)
	s.QueuedTrades = len(snap.Queue)
	s.BatchRunning = m.batchRunning
	if m.batchHeadless {
		s.BatchMode = "hidden"
	} else {
		s.BatchMode = "visible"
	}
	s.InMaintenance = m.inMaintenance
	s.MaintMessage = m.maintMessage

	swarmPID := m.swarm.PID()
	swarmCounted := false
	for _, a := range accs {
		if a.Role == model.RoleReceiver {
			s.ReceiversTotal++
			if a.LockedCharID > 0 && !a.CharIDMismatch {
				s.ReceiversLocked++
			}
			if a.StorageFull {
				s.ReceiversFull++
			}
		} else {
			s.SendersTotal++
			if a.TransferDone {
				s.SendersDone++
			} else if a.Enabled && !a.BagBlockedFull {
				s.SendersPending++
			}
		}
		if rt, ok := m.runtimes[a.ID]; ok {
			if rt.Running {
				s.RunningCount++
				if rt.Headless {
					if !swarmCounted && swarmPID > 0 {
						swarmCounted = true
						s.TotalRamMB += m.swarmRamMB
					}
				} else {
					s.TotalRamMB += rt.RamMB
				}
			}
			if rt.Connected {
				s.ConnectedCount++
			}
		}
	}
	for _, h := range hist {
		if h.Status == "success" {
			s.TotalTradesOK++
			s.TotalItemsCollected += h.TotalQty
		}
	}
	return s
}

// GetLogs trả nhật ký mới nhất.
func (m *Manager) GetLogs(limit int) []model.LogEntry {
	m.mu.RLock()
	defer m.mu.RUnlock()
	n := len(m.logs)
	if limit > 0 && limit < n {
		n = limit
	}
	out := make([]model.LogEntry, n)
	copy(out, m.logs[:n])
	return out
}

// ClearLogs dọn sạch log trên RAM.
func (m *Manager) ClearLogs() {
	m.mu.Lock()
	m.logs = nil
	m.mu.Unlock()
	m.notifyUI()
}

// GetTradeSnapshot trả trạng thái Trade Hub cho Web UI.
func (m *Manager) GetTradeSnapshot() model.TradeStatusSnapshot {
	return m.trade.Snapshot()
}

// TriggerTradeSchedule kích hoạt xếp cặp ngay lập tức.
func (m *Manager) TriggerTradeSchedule() {
	effs := m.trade.Schedule(m.store.GetAccounts(), m.store.GetSettings())
	m.applyEffects(effs)
}

// SyncAccountsFlags đồng bộ lại cờ khóa CharID / đầy kho vào TradeHub RAM và yêu cầu tab đang kết nối quét lại kho.
func (m *Manager) SyncAccountsFlags(ids []string, all bool, requestResync bool) {
	target := make(map[string]bool, len(ids))
	for _, id := range ids {
		target[id] = true
	}
	accs := m.store.GetAccounts()
	for _, a := range accs {
		if !all && !target[a.ID] {
			continue
		}
		m.trade.SyncAccountFlags(a)
		if requestResync && m.hub.IsConnected(a.ID) {
			_ = m.hub.Send(a.ID, socket.ServerCmd{Cmd: "sync_inventory"})
		}
	}
	m.TriggerTradeSchedule()
}

// CancelTrade hủy 1 phiên hoặc toàn bộ phiên GD đang chạy.
func (m *Manager) CancelTrade(sessionID, accountID string, cancelAll bool, reason string) {
	effs := m.trade.Cancel(sessionID, accountID, cancelAll, reason, m.store.GetAccounts(), m.store.GetSettings())
	m.applyEffects(effs)
}

// BroadcastConfig đẩy Settings mới xuống toàn bộ tab đang kết nối.
func (m *Manager) BroadcastConfig() {
	cfg := m.store.GetSettings()
	accs := m.store.GetAccounts()
	for _, a := range accs {
		if m.hub.IsConnected(a.ID) {
			accountCfg := cfg
			m.mu.RLock()
			scanning := m.scanAccounts[a.ID]
			if rt := m.runtimes[a.ID]; rt != nil {
				accountCfg.AutoPauseRequested = rt.AutoPaused
			}
			m.mu.RUnlock()
			if scanning {
				accountCfg.TargetItemIDs = []int{model.RadaItemID}
				accountCfg.PartnerName = ""
				accountCfg.ScanBox = true
			}
			_ = m.hub.Send(a.ID, socket.ServerCmd{
				Cmd: "config_sync",
				Data: map[string]interface{}{
					"role":           a.Role,
					"locked_char_id": a.LockedCharID,
					"settings":       accountCfg,
				},
			})
		}
	}
}

// ArrangeWindows xếp lưới gọn các cửa sổ .NET 10 đang mở.
func (m *Manager) ArrangeWindows() int {
	cfg := m.store.GetSettings()
	m.mu.RLock()
	var hwnds []uintptr
	for _, rt := range m.runtimes {
		if rt.Running && !rt.Headless && rt.PID > 0 {
			h := rt.HWND
			if h == 0 {
				h = desktop.FindMainWindowByPID(rt.PID)
			}
			if h != 0 {
				hwnds = append(hwnds, h)
			}
		}
	}
	m.mu.RUnlock()
	if len(hwnds) == 0 {
		return 0
	}
	desktop.ArrangeGrid(hwnds, cfg.WindowWidth, cfg.WindowHeight)
	return len(hwnds)
}
