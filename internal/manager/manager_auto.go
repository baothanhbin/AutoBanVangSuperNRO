package manager

import (
	"fmt"

	"auto-gom-vp/internal/socket"
)

func (m *Manager) goalReached() bool {
	cfg := m.store.GetSettings()
	return cfg.RadaTradeGoal > 0 && m.store.CountTradedRada() >= cfg.RadaTradeGoal
}

// SetAutoPaused dừng hoặc tiếp tục tự mời GD trên một tab, không đóng game.
func (m *Manager) SetAutoPaused(accountID string, paused bool) error {
	reached := m.goalReached()
	m.mu.Lock()
	rt := m.runtimes[accountID]
	if rt == nil || !rt.Running || m.scanAccounts[accountID] {
		m.mu.Unlock()
		return fmt.Errorf("tài khoản chưa chạy giao dịch")
	}
	if !paused && reached {
		m.mu.Unlock()
		return fmt.Errorf("đã đạt mục tiêu rada; hãy reset bộ đếm hoặc tăng mục tiêu")
	}
	rt.ManualAutoPaused = paused
	rt.GoalAutoPaused = reached
	rt.AutoPaused = paused || reached
	connected := rt.Connected
	enabled := !rt.AutoPaused
	m.mu.Unlock()
	if connected {
		_ = m.hub.Send(accountID, socket.ServerCmd{Cmd: "auto_control", Data: map[string]bool{"enabled": enabled}})
	}
	m.notifyUI()
	return nil
}

// RefreshAutoControl áp mục tiêu tổng cho mọi tab đang chạy, giữ nguyên lệnh dừng tay từng tab.
func (m *Manager) RefreshAutoControl() {
	reached := m.goalReached()
	type command struct {
		id      string
		enabled bool
	}
	var commands []command
	m.mu.Lock()
	for id, rt := range m.runtimes {
		if !rt.Running || m.scanAccounts[id] {
			continue
		}
		rt.GoalAutoPaused = reached
		rt.AutoPaused = rt.ManualAutoPaused || reached
		if rt.Connected {
			commands = append(commands, command{id: id, enabled: !rt.AutoPaused})
		}
	}
	m.mu.Unlock()
	for _, cmd := range commands {
		_ = m.hub.Send(cmd.id, socket.ServerCmd{Cmd: "auto_control", Data: map[string]bool{"enabled": cmd.enabled}})
	}
	m.notifyUI()
}
