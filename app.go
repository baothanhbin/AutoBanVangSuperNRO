package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"auto-gom-vp/internal/captcha"
	"auto-gom-vp/internal/manager"
	"auto-gom-vp/internal/model"
	"auto-gom-vp/internal/notify"
	"auto-gom-vp/internal/sheets"
	"auto-gom-vp/internal/store"
)

const AppVersion = "v1.0.2"

// App nối tầng Store, Manager đa tab / TradeHub và tầng Web HTTP/SSE QLTK.
type App struct {
	store       *store.Store
	mgr         *manager.Manager
	telegram    *notify.TelegramClient
	onQuit      func()
	sheet       *sheets.Client
	sheetStatus string
	dataDir     string

	sseMu   sync.Mutex
	sseSubs map[chan struct{}]struct{}
}

// BootstrapPayload toàn bộ dữ liệu giao diện Web QLTK cần lúc tải trang và khi SSE đẩy cập nhật.
type BootstrapPayload struct {
	AppVersion  string                      `json:"app_version"`
	Summary     model.DashboardSummary      `json:"summary"`
	Rows        []model.AccountRow          `json:"rows"`
	Scan        manager.InventoryScanStatus `json:"scan"`
	Settings    model.Settings              `json:"settings"`
	Servers     []model.ServerConfig        `json:"servers"`
	Proxies     []model.ProxyItem           `json:"proxies"`
	Trade       model.TradeStatusSnapshot   `json:"trade"`
	History     []model.TradeHistoryRecord  `json:"history"`
	Logs        []model.LogEntry            `json:"logs"`
	Presets     []model.ItemPreset          `json:"presets"`
	SheetStatus string                      `json:"sheet_status"`
	RadaTraded  int                         `json:"rada_traded"`
}

func NewApp(st *store.Store, dataDir string, onQuit func()) *App {
	a := &App{
		store:    st,
		telegram: notify.NewTelegramClient(),
		onQuit:   onQuit,
		dataDir:  dataDir,
		sseSubs:  make(map[chan struct{}]struct{}),
	}
	a.mgr = manager.New(st, dataDir, a.BroadcastStateChange)
	return a
}

func (a *App) Start() error {
	keyPath := filepath.Join(a.dataDir, "google-service-account.json")
	if _, err := os.Stat(keyPath); err == nil {
		configPath := filepath.Join(a.dataDir, "sheet-config.json")
		if client, e := sheets.Open(keyPath, configPath); e == nil {
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			e = client.SyncHistory(ctx, a.store)
			cancel()
			if e == nil {
				a.sheet = client
				a.mgr.SetSheetsClient(client)
				a.sheetStatus = "Đã kết nối Google Sheet"
			} else {
				a.sheetStatus = "Lỗi đồng bộ Sheet: " + e.Error()
			}
		} else {
			a.sheetStatus = "Lỗi cấu hình Google Sheet: " + e.Error()
		}
	} else {
		a.sheetStatus = "Chưa có file google-service-account.json trong data"
	}
	return a.mgr.Start()
}

func (a *App) Shutdown() {
	a.mgr.Shutdown()
}

func (a *App) Bootstrap() BootstrapPayload {
	return BootstrapPayload{
		AppVersion:  AppVersion,
		Summary:     a.mgr.GetSummary(),
		Rows:        a.mgr.GetRows(),
		Scan:        a.mgr.GetInventoryScanStatus(),
		Settings:    a.store.GetSettings(),
		Servers:     a.store.GetServers(),
		Proxies:     a.store.GetProxies(),
		Trade:       a.mgr.GetTradeSnapshot(),
		History:     a.store.GetHistory(200),
		Logs:        a.mgr.GetLogs(200),
		Presets:     model.CommonItemPresets(),
		SheetStatus: a.sheetStatus,
		RadaTraded:  a.store.CountTradedRada(),
	}
}

func (a *App) SubscribeSSE() chan struct{} {
	ch := make(chan struct{}, 1)
	a.sseMu.Lock()
	a.sseSubs[ch] = struct{}{}
	a.sseMu.Unlock()
	return ch
}

func (a *App) UnsubscribeSSE(ch chan struct{}) {
	a.sseMu.Lock()
	delete(a.sseSubs, ch)
	a.sseMu.Unlock()
}

func (a *App) BroadcastStateChange() {
	a.sseMu.Lock()
	for ch := range a.sseSubs {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
	a.sseMu.Unlock()
}

func (a *App) TestTelegram(token, chatID string) error {
	msg := notify.FormatAlert("TEST", "Kiểm tra kết nối Telegram", fmt.Sprintf("MOD X · Auto Gom Vật Phẩm %s kết nối thành công!", AppVersion))
	return a.telegram.Send(token, chatID, "", 0, msg)
}

func (a *App) CheckCaptchaKey(rawURL, apiKey string) captcha.CheckResult {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	return captcha.CheckKey(ctx, rawURL, apiKey)
}
