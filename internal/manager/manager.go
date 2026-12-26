package manager

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"auto-gom-vp/internal/desktop"
	"auto-gom-vp/internal/model"
	"auto-gom-vp/internal/notify"
	"auto-gom-vp/internal/sheets"
	"auto-gom-vp/internal/socket"
	"auto-gom-vp/internal/store"
	"auto-gom-vp/internal/tradehub"
)

const (
	maxLogEntries      = 600
	runtimeSubDirName  = "runtime"
	defaultTitlePrefix = "MODX-GOM"
)

// Manager điều phối đa tab (.NET 10 Hiện tab / Rust IOCP Ẩn tab), TradeHub gom đồ và Batch xoay vòng Acc Chuyển.
type Manager struct {
	store      *store.Store
	runtimeDir string
	hub        *socket.Hub
	trade      *tradehub.Hub
	swarm      *desktop.SwarmDaemon
	telegram   *notify.TelegramClient
	sheets     *sheets.Client
	ctx        context.Context
	cancel     context.CancelFunc

	mu                 sync.RWMutex
	runtimes           map[string]*model.AccountRuntime
	logs               []model.LogEntry
	logSeq             int64
	batchRunning       bool
	batchHeadless      bool
	batchStepping      bool
	hasLastLaunchMode  bool
	lastLaunchHeadless bool
	swarmRamMB         int
	inMaintenance      bool
	maintMessage       string
	onStateChanged     func()
	lastStartAt        time.Time
	scanRunning        bool
	scanDone           int
	scanTotal          int
	scanAccounts       map[string]bool
}

// New khởi tạo Manager gắn Store, Socket Hub và Swarm Daemon.
func New(st *store.Store, dataDir string, onStateChanged func()) *Manager {
	ctx, cancel := context.WithCancel(context.Background())
	m := &Manager{
		store:          st,
		runtimeDir:     filepath.Join(dataDir, runtimeSubDirName),
		trade:          tradehub.NewHub(nil),
		telegram:       notify.NewTelegramClient(),
		ctx:            ctx,
		cancel:         cancel,
		runtimes:       make(map[string]*model.AccountRuntime),
		scanAccounts:   make(map[string]bool),
		onStateChanged: onStateChanged,
	}
	m.swarm = desktop.NewSwarmDaemon(func(accountID, reason string) {
		m.onSwarmSessionExit(accountID, reason)
	})
	cfg := st.GetSettings()
	m.hub = socket.NewHub(cfg.SocketPort, socket.Handlers{
		CanAcceptHello:    m.canAcceptHello,
		OnHello:           m.onHello,
		OnTelemetry:       m.onTelemetry,
		OnTradeRequest:    m.onTradeRequest,
		OnMeetZoneLocked:  m.onMeetZoneLocked,
		OnMeetZoneFailed:  m.onMeetZoneFailed,
		OnTradeProgress:   m.onTradeProgress,
		OnInventorySynced: m.onInventorySynced,
		OnEvent:           m.onEvent,
		OnCaptcha:         m.onCaptcha,
		OnDisconnect:      m.onDisconnect,
	})
	return m
}

// Start bật Socket Hub IPC và vòng giám sát supervisor nền.
func (m *Manager) Start() error {
	if err := m.hub.Start(m.ctx); err != nil {
		return err
	}
	go m.supervisorLoop()
	m.addLog("INFO", "", "", "", fmt.Sprintf("Khởi động Auto Gom Vật Phẩm · Socket IPC 127.0.0.1:%d", m.hub.Port()))
	return nil
}

func (m *Manager) SetSheetsClient(client *sheets.Client) { m.sheets = client }

// Shutdown dừng sạch mọi tab game, tắt nro-swarm.exe và đóng socket.
func (m *Manager) Shutdown() {
	m.StopBatch()
	m.StopAll()
	m.swarm.Shutdown()
	m.cancel()
	m.hub.Close()
}

func (m *Manager) notifyUI() {
	if m.onStateChanged != nil {
		go m.onStateChanged()
	}
}

func (m *Manager) addLog(level, accID, username, server, msg string) {
	now := time.Now()
	m.mu.Lock()
	m.logSeq++
	entry := model.LogEntry{
		ID:        m.logSeq,
		Timestamp: now.UnixMilli(),
		TimeStr:   now.Format("15:04:05"),
		Level:     level,
		AccountID: accID,
		Username:  username,
		Server:    server,
		Message:   msg,
	}
	m.logs = append([]model.LogEntry{entry}, m.logs...)
	if len(m.logs) > maxLogEntries {
		m.logs = m.logs[:maxLogEntries]
	}
	m.mu.Unlock()
	m.notifyUI()
}

// StartAccount mở 1 tài khoản (headless=true chạy Rust IOCP ẩn tab; headless=false mở cửa sổ .NET 10).
func (m *Manager) StartAccount(accountID string, headlessOverride *bool) error {
	return m.startAccount(accountID, headlessOverride, false)
}

func (m *Manager) startAccount(accountID string, headlessOverride *bool, inventoryOnly bool) error {
	acc, ok := m.store.GetAccountByID(accountID)
	if !ok {
		return fmt.Errorf("không tìm thấy tài khoản %s", accountID)
	}
	cfg := m.store.GetSettings()
	goalReached := cfg.RadaTradeGoal > 0 && m.store.CountTradedRada() >= cfg.RadaTradeGoal
	if len(cfg.TargetItemIDs) == 0 {
		return fmt.Errorf("chưa cấu hình ID vật phẩm cần gom — hãy nhập ít nhất 1 ID trước khi chạy")
	}
	if !inventoryOnly && strings.TrimSpace(cfg.PartnerName) == "" {
		return fmt.Errorf("hãy nhập tên nhân vật người nhận trước khi chạy")
	}
	if acc.Role != model.RoleSender {
		return fmt.Errorf("chế độ rada chỉ chạy tài khoản gửi")
	}
	if inventoryOnly {
		cfg.TargetItemIDs = []int{model.RadaItemID}
		cfg.PartnerName = ""
		cfg.ScanBox = true
	}
	cfg.AutoPauseRequested = goalReached && !inventoryOnly

	m.mu.Lock()
	if cur, exists := m.runtimes[accountID]; exists && cur.Running {
		m.mu.Unlock()
		if inventoryOnly {
			return fmt.Errorf("tài khoản đang chạy")
		}
		return nil
	}
	headless := false // luồng giao dịch rada một tài khoản hiện được xử lý trong client .NET
	if headlessOverride != nil {
		if *headlessOverride {
			m.mu.Unlock()
			return fmt.Errorf("chế độ rada chỉ hỗ trợ client hiện tab")
		}
		m.hasLastLaunchMode = true
		m.lastLaunchHeadless = headless
	}
	// Bảo đảm giãn nhịp khởi chạy nhẹ chống nghẽn login
	wait := time.Duration(cfg.StaggerMs) * time.Millisecond
	if wait > 0 && !m.lastStartAt.IsZero() {
		elapsed := time.Since(m.lastStartAt)
		if elapsed < wait {
			m.mu.Unlock()
			time.Sleep(wait - elapsed)
			m.mu.Lock()
			if cur, exists := m.runtimes[accountID]; exists && cur.Running {
				m.mu.Unlock()
				if inventoryOnly {
					return fmt.Errorf("tài khoản đang chạy")
				}
				return nil
			}
		}
	}
	m.lastStartAt = time.Now()

	rt := &model.AccountRuntime{
		AccountID:      accountID,
		Running:        true,
		GoalAutoPaused: goalReached && !inventoryOnly,
		AutoPaused:     goalReached && !inventoryOnly,
		Headless:       headless,
		FSMState:       "LAUNCHING",
		StatusText:     "Đang khởi chạy...",
		StartedAt:      model.NowMillis(),
	}
	m.runtimes[accountID] = rt
	if inventoryOnly {
		m.scanAccounts[accountID] = true
	}
	m.mu.Unlock()

	sv := m.store.ResolveServer(acc.Server)
	pxRaw, pxType := m.store.ResolveProxy(acc)
	pxURI := desktop.FormatProxyURI(pxRaw, pxType)

	if headless {
		req := desktop.SwarmStartReq{
			AccountID:    acc.ID,
			Username:     acc.Username,
			Password:     acc.Password,
			Host:         sv.Host,
			Port:         sv.Port,
			Proxy:        pxURI,
			HubPort:      m.hub.Port(),
			Role:         acc.Role,
			LockedCharID: acc.LockedCharID,
			Settings:     cfg,
		}
		pid, err := m.swarm.StartSession(cfg.GameExePath, req)
		if err != nil {
			m.markStartFailed(accountID, acc, err)
			return err
		}
		m.mu.Lock()
		if cur, ok := m.runtimes[accountID]; ok {
			cur.PID = pid
			cur.ActiveProxy = pxRaw
			cur.StatusText = "Đang kết nối (Rust IOCP Ẩn tab)..."
		}
		m.mu.Unlock()
		m.addLog("INFO", acc.ID, acc.Username, acc.Server, fmt.Sprintf("Bật Ẩn tab (Rust IOCP) [%s] %s", strings.ToUpper(acc.Role), acc.Username))
		m.notifyUI()
		return nil
	}

	res, err := desktop.StartGame(desktop.LaunchSpec{
		GameExePath:  cfg.GameExePath,
		RuntimeDir:   m.runtimeDir,
		Account:      acc,
		Server:       sv,
		Settings:     cfg,
		ProxyStr:     pxRaw,
		ProxyType:    pxType,
		SocketPort:   m.hub.Port(),
		WindowWidth:  cfg.WindowWidth,
		WindowHeight: cfg.WindowHeight,
		Headless:     false,
		PrivacyMode:  cfg.PrivacyMode,
		TitlePrefix:  defaultTitlePrefix,
		OnProcessStarted: func(pid int) {
			m.mu.Lock()
			if cur, ok := m.runtimes[accountID]; ok {
				cur.PID = pid
			}
			m.mu.Unlock()
		},
	})
	if err != nil {
		if inventoryOnly {
			m.mu.Lock()
			delete(m.scanAccounts, accountID)
			m.mu.Unlock()
		}
		m.markStartFailed(accountID, acc, err)
		return err
	}
	m.mu.Lock()
	if cur, ok := m.runtimes[accountID]; ok {
		cur.PID = res.PID
		cur.HWND = res.HWND
		cur.WindowTitle = res.Title
		cur.ActiveProxy = pxRaw
		cur.StatusText = "Đang đăng nhập (.NET 10 Hiện tab)..."
	}
	m.mu.Unlock()
	m.addLog("INFO", acc.ID, acc.Username, acc.Server, fmt.Sprintf("Bật Hiện tab (.NET 10) [%s] %s", strings.ToUpper(acc.Role), acc.Username))
	m.notifyUI()
	return nil
}

func (m *Manager) markStartFailed(accountID string, acc model.Account, err error) {
	m.mu.Lock()
	if cur, ok := m.runtimes[accountID]; ok {
		cur.Running = false
		cur.Connected = false
		cur.FSMState = "ERROR"
		cur.LastError = err.Error()
		cur.StatusText = "Lỗi mở tab: " + err.Error()
	}
	m.mu.Unlock()
	m.addLog("ERR", acc.ID, acc.Username, acc.Server, "Không thể mở tab: "+err.Error())
	m.notifyUI()
}

// StopAccount đóng sạch 1 tài khoản (gửi lệnh exit mềm rồi dừng tiến trình / session Swarm).
func (m *Manager) StopAccount(accountID, reason string) {
	m.mu.Lock()
	rt, ok := m.runtimes[accountID]
	var pid int
	var headless bool
	if ok {
		pid = rt.PID
		headless = rt.Headless
		rt.Running = false
		rt.Connected = false
		rt.AutoPaused = false
		rt.ManualAutoPaused = false
		rt.GoalAutoPaused = false
		rt.PID = 0
		rt.HWND = 0
		rt.ActiveSessionID = ""
		rt.FSMState = "STOPPED"
		if reason != "" {
			rt.StatusText = reason
		} else {
			rt.StatusText = "Đã dừng"
		}
	}
	m.mu.Unlock()

	_ = m.hub.Send(accountID, socket.ServerCmd{Cmd: "exit", Data: map[string]string{"reason": reason}})
	if headless {
		m.swarm.StopSession(accountID)
	} else if pid > 0 {
		go func(p int) {
			time.Sleep(600 * time.Millisecond)
			if desktop.IsProcessAlive(p) {
				_ = desktop.KillProcess(p)
			}
		}(pid)
	}

	effs := m.trade.OnDisconnect(accountID, m.store.GetAccounts(), m.store.GetSettings())
	m.applyEffects(effs)
	m.notifyUI()
}

// StopAll tắt toàn bộ tab đang chạy và hủy toàn bộ hàng đợi GD.
func (m *Manager) StopAll() {
	m.StopBatch()
	m.mu.RLock()
	ids := make([]string, 0, len(m.runtimes))
	for id, rt := range m.runtimes {
		if rt.Running || rt.Connected {
			ids = append(ids, id)
		}
	}
	m.mu.RUnlock()

	effs := m.trade.Cancel("", "", true, "Dừng toàn bộ tab", m.store.GetAccounts(), m.store.GetSettings())
	m.applyEffects(effs)
	for _, id := range ids {
		m.StopAccount(id, "Đã dừng theo lệnh")
	}
}

// StartBatch bật chế độ gom tự động cuốn chiếu: mở Acc Nhận trước, sau đó xoay vòng Acc Chuyển theo MaxTabs.
func (m *Manager) StartBatch(headless bool) error {
	cfg := m.store.GetSettings()
	if len(cfg.TargetItemIDs) == 0 {
		return fmt.Errorf("chưa cấu hình danh sách ID vật phẩm cần gom")
	}
	accs := m.store.GetAccounts()
	hasRecv, hasSend := false, false
	for _, a := range accs {
		if !a.Enabled {
			continue
		}
		if a.Role == model.RoleReceiver && !a.StorageFull && !a.CharIDMismatch {
			hasRecv = true
		}
		if a.Role == model.RoleSender && !a.TransferDone && !a.BagBlockedFull {
			hasSend = true
		}
	}
	if !hasRecv {
		return fmt.Errorf("chưa có Acc Nhận (Kho) hợp lệ đang bật — hãy thêm ít nhất 1 Acc Nhận")
	}
	if !hasSend {
		return fmt.Errorf("không còn Acc Chuyển nào chưa hoàn tất (bấm 'Reset Trạng Thái' nếu muốn gom vòng mới)")
	}

	m.mu.Lock()
	m.batchRunning = true
	m.batchHeadless = headless
	m.mu.Unlock()

	modeName := "Hiện tab (.NET 10)"
	if headless {
		modeName = "Ẩn tab (Rust IOCP)"
	}
	m.addLog("TRADE", "", "", "", fmt.Sprintf("BẬT GOM ĐỒ CUỐN CHIẾU [%s] · %d ID vật phẩm · Max %d luồng chuyển", modeName, len(cfg.TargetItemIDs), cfg.MaxTabs))
	go m.stepBatchLaunch()
	m.notifyUI()
	return nil
}

// StopBatch tắt vòng tự động mở thêm Acc Chuyển (các phiên đang mở vẫn có thể dừng riêng hoặc gọi StopAll).
func (m *Manager) StopBatch() {
	m.mu.Lock()
	was := m.batchRunning
	m.batchRunning = false
	m.mu.Unlock()
	if was {
		m.addLog("INFO", "", "", "", "Đã tắt chế độ gom cuốn chiếu tự động")
		m.notifyUI()
	}
}

func (m *Manager) applyEffects(effects []tradehub.Effect) {
	if len(effects) == 0 {
		return
	}
	cfg := m.store.GetSettings()
	for _, e := range effects {
		switch e.Kind {
		case tradehub.EffectLog:
			uname := ""
			if a, ok := m.store.GetAccountByID(e.AccountID); ok {
				uname = a.Username
			}
			m.addLog(e.LogLevel, e.AccountID, uname, e.Server, e.Reason)

		case tradehub.EffectUpdateAccountState:
			if e.AccountPatch != nil {
				p := e.AccountPatch
				_, _, _ = m.store.PatchAccount(p.AccountID, func(a *model.Account) {
					if p.CharID > 0 {
						a.CharID = p.CharID
					}
					if p.CharName != "" {
						a.CharName = p.CharName
					}
					a.BagMatchedQty = p.BagMatchedQty
					a.BagMatchedSlots = p.BagMatchedSlots
					a.BoxMatchedQty = p.BoxMatchedQty
					a.BoxMatchedSlots = p.BoxMatchedSlots
					a.BagFree = p.BagFree
					a.BoxFree = p.BoxFree
					a.MatchedItems = append([]model.ItemCount(nil), p.MatchedItems...)
					a.LastInventorySync = model.NowMillis()
				})
			}

		case tradehub.EffectAutoLockCharID:
			_, _, _ = m.store.PatchAccount(e.AccountID, func(a *model.Account) {
				a.LockedCharID = e.LockedCharID
				a.CharIDMismatch = false
				a.LastStatusNote = e.Reason
			})

		case tradehub.EffectMarkCharIDMismatch:
			_, _, _ = m.store.PatchAccount(e.AccountID, func(a *model.Account) {
				a.CharIDMismatch = e.Flag
				a.LastStatusNote = e.Reason
			})

		case tradehub.EffectMarkStorageFull:
			_, _, _ = m.store.PatchAccount(e.AccountID, func(a *model.Account) {
				a.StorageFull = e.Flag
				a.LastStatusNote = e.Reason
			})

		case tradehub.EffectMarkTransferDone:
			_, _, _ = m.store.PatchAccount(e.AccountID, func(a *model.Account) {
				a.TransferDone = e.Flag
				a.LastStatusNote = e.Reason
			})

		case tradehub.EffectMarkBagBlockedFull:
			_, _, _ = m.store.PatchAccount(e.AccountID, func(a *model.Account) {
				a.BagBlockedFull = e.Flag
				a.LastStatusNote = e.Reason
			})

		case tradehub.EffectRecordHistory:
			if e.History != nil {
				_ = m.store.AppendHistory(*e.History)
			}

		case tradehub.EffectWakeReceiver:
			m.mu.RLock()
			hl := m.batchHeadless
			if !m.batchRunning {
				if m.hasLastLaunchMode {
					hl = m.lastLaunchHeadless
				} else {
					hl = cfg.Headless
				}
			}
			m.mu.RUnlock()
			go func(accID string, useHL bool) {
				_ = m.StartAccount(accID, &useHL)
			}(e.AccountID, hl)

		case tradehub.EffectSleepReceiver:
			go m.StopAccount(e.AccountID, e.Reason)

		case tradehub.EffectSendTradeAssign:
			if e.Assign != nil {
				m.mu.Lock()
				if rt, ok := m.runtimes[e.AccountID]; ok {
					rt.ActiveSessionID = e.SessionID
				}
				m.mu.Unlock()
				_ = m.hub.Send(e.AccountID, socket.ServerCmd{Cmd: "trade_assign", Data: e.Assign})
			}

		case tradehub.EffectSendZoneUpdate:
			if e.ZoneUpdate != nil {
				_ = m.hub.Send(e.AccountID, socket.ServerCmd{Cmd: "trade_zone_update", Data: e.ZoneUpdate})
			}

		case tradehub.EffectSendTradeCancel:
			m.mu.Lock()
			if rt, ok := m.runtimes[e.AccountID]; ok {
				rt.ActiveSessionID = ""
			}
			m.mu.Unlock()
			_ = m.hub.Send(e.AccountID, socket.ServerCmd{Cmd: "trade_cancel", Data: map[string]string{
				"session_id": e.SessionID,
				"reason":     e.Reason,
			}})

		case tradehub.EffectSendPostTradeAction:
			if e.PostTradeAction != nil {
				m.mu.Lock()
				var startedAt int64
				if rt, ok := m.runtimes[e.AccountID]; ok {
					if e.SessionID == "" || rt.ActiveSessionID == e.SessionID {
						rt.ActiveSessionID = ""
					}
					startedAt = rt.StartedAt
				}
				m.mu.Unlock()
				_ = m.hub.Send(e.AccountID, socket.ServerCmd{Cmd: "post_trade_action", Data: e.PostTradeAction})
				if e.PostTradeAction.Action == "done_stop" || e.PostTradeAction.Action == "sleep" {
					go func(id, r string, expStart int64) {
						time.Sleep(900 * time.Millisecond)
						m.mu.RLock()
						cur, ok := m.runtimes[id]
						stillSame := ok && cur.Running && cur.ActiveSessionID == "" && (expStart == 0 || cur.StartedAt == expStart)
						m.mu.RUnlock()
						if stillSame {
							m.StopAccount(id, r)
						}
					}(e.AccountID, e.PostTradeAction.Reason, startedAt)
				}
			}

		case tradehub.EffectSendSyncInventory:
			_ = m.hub.Send(e.AccountID, socket.ServerCmd{Cmd: "sync_inventory"})

		case tradehub.EffectAlertTelegram:
			if cfg.TelegramEnabled && cfg.TelegramToken != "" && cfg.TelegramChatID != "" {
				msg := notify.FormatAlert(e.Server, e.AlertTitle, e.Reason)
				go func(tok, cid, key, body string) {
					_ = m.telegram.Send(tok, cid, key, 2*time.Minute, body)
				}(cfg.TelegramToken, cfg.TelegramChatID, e.Server+":"+e.AlertTitle, msg)
			}
		}
	}
	m.notifyUI()
}
