package manager

import (
	"fmt"

	"auto-gom-vp/internal/model"
	"auto-gom-vp/internal/socket"
)

func effectiveRadaTradeLimit(cfg model.Settings, traded int) int {
	limit := cfg.RadaPerTrade
	if limit < 1 {
		limit = 1
	}
	if cfg.RadaTradeGoal > 0 {
		remaining := cfg.RadaTradeGoal - traded
		if remaining < 0 {
			remaining = 0
		}
		if remaining < limit {
			limit = remaining
		}
	}
	return limit
}

func autoControlData(enabled bool, limit int) map[string]interface{} {
	return map[string]interface{}{"enabled": enabled, "max_per_trade": limit}
}

func (m *Manager) goalReached() bool {
	cfg := m.store.GetSettings()
	return cfg.RadaTradeGoal > 0 && m.store.CountTradedRada() >= cfg.RadaTradeGoal
}

// SetAutoPaused dừng hoặc tiếp tục tự mời GD trên một tab, không đóng game.
func (m *Manager) SetAutoPaused(accountID string, paused bool) error {
	cfg := m.store.GetSettings()
	traded := m.store.CountTradedRada()
	reached := cfg.RadaTradeGoal > 0 && traded >= cfg.RadaTradeGoal
	limit := effectiveRadaTradeLimit(cfg, traded)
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
		_ = m.hub.Send(accountID, socket.ServerCmd{Cmd: "auto_control", Data: autoControlData(enabled, limit)})
	}
	m.notifyUI()
	return nil
}

// RefreshAutoControl áp mục tiêu tổng cho mọi tab đang chạy, giữ nguyên lệnh dừng tay từng tab.
func (m *Manager) RefreshAutoControl() {
	cfg := m.store.GetSettings()
	traded := m.store.CountTradedRada()
	reached := cfg.RadaTradeGoal > 0 && traded >= cfg.RadaTradeGoal
	limit := effectiveRadaTradeLimit(cfg, traded)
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
		_ = m.hub.Send(cmd.id, socket.ServerCmd{Cmd: "auto_control", Data: autoControlData(cmd.enabled, limit)})
	}
	m.notifyUI()
}
