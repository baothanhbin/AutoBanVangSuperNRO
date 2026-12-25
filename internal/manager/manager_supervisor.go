package manager

import (
	"strings"
	"time"

	"auto-gom-vp/internal/desktop"
	"auto-gom-vp/internal/model"
)

func (m *Manager) supervisorLoop() {
	tick := time.NewTicker(2 * time.Second)
	defer tick.Stop()
	ramStep := 0

	for {
		select {
		case <-m.ctx.Done():
			return
		case <-tick.C:
			m.checkProcesses()
			ramStep++
			if ramStep%3 == 0 {
				m.pollMemory()
			}
			effs := m.trade.Tick(m.store.GetAccounts(), m.store.GetSettings())
			m.applyEffects(effs)
			go m.stepBatchLaunch()
		}
	}
}

func (m *Manager) checkProcesses() {
	m.mu.Lock()
	var deadIDs []string
	for id, rt := range m.runtimes {
		if !rt.Running {
			continue
		}
		if rt.Headless {
			if !m.swarm.IsAlive() && time.Since(time.UnixMilli(rt.StartedAt)) > 5*time.Second {
				rt.Running = false
				rt.Connected = false
				rt.PID = 0
				rt.FSMState = "STOPPED"
				rt.StatusText = "Tiến trình nro-swarm đã thoát"
				deadIDs = append(deadIDs, id)
			}
			continue
		}
		if rt.PID > 0 && !desktop.IsProcessAlive(rt.PID) {
			rt.Running = false
			rt.Connected = false
			rt.PID = 0
			rt.HWND = 0
			rt.FSMState = "STOPPED"
			rt.StatusText = "Cửa sổ game đã đóng"
			deadIDs = append(deadIDs, id)
		}
	}
	m.mu.Unlock()

	for _, id := range deadIDs {
		effs := m.trade.OnDisconnect(id, m.store.GetAccounts(), m.store.GetSettings())
		m.applyEffects(effs)
	}
	if len(deadIDs) > 0 {
		m.notifyUI()
	}
}

func (m *Manager) pollMemory() {
	m.mu.Lock()
	swarmPID := m.swarm.PID()
	swarmRAM := 0
	if swarmPID > 0 {
		swarmRAM = desktop.GetProcessMemoryMB(swarmPID)
	}
	m.swarmRamMB = swarmRAM
	headlessCount := 0
	for _, rt := range m.runtimes {
		if rt.Running && rt.Headless {
			headlessCount++
		}
	}
	for _, rt := range m.runtimes {
		if !rt.Running {
			rt.RamMB = 0
			continue
		}
		if rt.Headless {
			if headlessCount > 0 {
				rt.RamMB = swarmRAM / headlessCount
			}
		} else if rt.PID > 0 {
			rt.RamMB = desktop.GetProcessMemoryMB(rt.PID)
		}
	}
	m.mu.Unlock()
}

// stepBatchLaunch bảo đảm mỗi server có Acc Nhận online trước, sau đó xoay vòng tối đa MaxTabs Acc Chuyển.
func (m *Manager) stepBatchLaunch() {
	m.mu.Lock()
	running := m.batchRunning
	headless := m.batchHeadless
	if !running || m.batchStepping {
		m.mu.Unlock()
		return
	}
	m.batchStepping = true
	m.mu.Unlock()
	defer func() {
		m.mu.Lock()
		m.batchStepping = false
		m.mu.Unlock()
	}()

	cfg := m.store.GetSettings()
	accs := m.store.GetAccounts()

	// Xác định các server đang còn Acc Chuyển chưa xong
	activeServers := make(map[string]bool)
	var pendingSenders []model.Account
	runningSenders := 0

	m.mu.RLock()
	for _, a := range accs {
		if !a.Enabled {
			continue
		}
		rt := m.runtimes[a.ID]
		isRun := rt != nil && rt.Running
		if a.Role == model.RoleSender {
			if isRun {
				runningSenders++
			}
			if !a.TransferDone && !a.BagBlockedFull {
				activeServers[strings.ToLower(a.Server)] = true
				if !isRun {
					pendingSenders = append(pendingSenders, a)
				}
			}
		}
	}
	// Tìm các server chưa có Acc Nhận hợp lệ đang chạy
	var receiversToWake []model.Account
	for sv := range activeServers {
		hasRunningRecv := false
		var firstAvail *model.Account
		for i := range accs {
			a := accs[i]
			if !a.Enabled || a.Role != model.RoleReceiver || !strings.EqualFold(a.Server, sv) {
				continue
			}
			if a.StorageFull || a.CharIDMismatch {
				continue
			}
			rt := m.runtimes[a.ID]
			if rt != nil && rt.Running {
				hasRunningRecv = true
				break
			}
			if firstAvail == nil {
				cp := a
				firstAvail = &cp
			}
		}
		if !hasRunningRecv && firstAvail != nil {
			receiversToWake = append(receiversToWake, *firstAvail)
		}
	}
	m.mu.RUnlock()

	for _, r := range receiversToWake {
		useHL := headless
		_ = m.StartAccount(r.ID, &useHL)
	}

	if len(pendingSenders) == 0 && runningSenders == 0 {
		// Toàn bộ Acc Chuyển đã gom xong!
		m.mu.Lock()
		m.batchRunning = false
		m.mu.Unlock()
		m.addLog("TRADE", "", "", "", "ĐÃ GOM XONG TOÀN BỘ DANH SÁCH ACC CHUYỂN!")
		m.notifyUI()
		return
	}

	maxTabs := cfg.MaxTabs
	if maxTabs < 1 {
		maxTabs = 10
	}
	slots := maxTabs - runningSenders
	if slots <= 0 {
		return
	}
	// Mở tối đa 3 tab mỗi nhịp 2s để tránh nghẽn kết nối cùng lúc
	if slots > 3 {
		slots = 3
	}
	for i := 0; i < len(pendingSenders) && i < slots; i++ {
		useHL := headless
		_ = m.StartAccount(pendingSenders[i].ID, &useHL)
	}
}
