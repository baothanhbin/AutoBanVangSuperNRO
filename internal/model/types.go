package model

import "time"

const (
	RoleReceiver = "receiver"
	RoleSender   = "sender"

	DefaultSocketPort = 20328
	DefaultWebPort    = 20329

	MapDaoKame    = 5
	MapSieuThi    = 84
	MapRadaTrade  = 0
	RadaItemID    = 281
	RadaTradeZone = 9

	MaxTradeSlotsPerRound = 20
)

// ItemCount mô tả số lượng và số ô của 1 mã vật phẩm khớp danh sách gom.
type ItemCount struct {
	ItemID int    `json:"item_id"`
	Name   string `json:"name,omitempty"`
	Qty    int    `json:"qty"`
	Slots  int    `json:"slots,omitempty"`
}

// ItemPreset định nghĩa preset ID vật phẩm phổ biến NRO hiển thị trên Web QLTK.
type ItemPreset struct {
	Key   string `json:"key"`
	Label string `json:"label"`
	IDs   []int  `json:"ids"`
}

// CommonItemPresets trả danh sách nhóm ID vật phẩm NRO hay gom nhất.
func CommonItemPresets() []ItemPreset {
	return []ItemPreset{
		{Key: "gold_bar", Label: "Thỏi Vàng (457)", IDs: []int{457}},
		{Key: "dragon_balls", Label: "Ngọc Rồng 1–7★ (14–20)", IDs: []int{14, 15, 16, 17, 18, 19, 20}},
		{Key: "cskb", Label: "CSKB (380)", IDs: []int{380}},
		{Key: "may_do", Label: "Máy Dò (379)", IDs: []int{379}},
		{Key: "upgrade_stones", Label: "Đá Nâng Cấp (220–224)", IDs: []int{220, 221, 222, 223, 224}},
		{Key: "star_crystal", Label: "Sao Pha Lê (441–447)", IDs: []int{441, 442, 443, 444, 445, 446, 447}},
		{Key: "earring", Label: "Mảnh & Hồn Bông Tai (933–934)", IDs: []int{933, 934}},
		{Key: "tdlt", Label: "TĐLT (521)", IDs: []int{521}},
	}
}

// ServerConfig lưu thông tin cụm máy chủ NRO chính hoặc server tùy chỉnh (IP:Port).
type ServerConfig struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Host string `json:"host"`
	Port int    `json:"port"`
}

// Account lưu cấu hình + trạng thái tồn kho của 1 tài khoản (2 vai: receiver | sender).
// Mật khẩu chỉ tồn tại trên RAM/UI ở Password; trên đĩa chỉ lưu PasswordEnc (AES-256-GCM).
type Account struct {
	ID          string `json:"id"`
	Tag         string `json:"tag,omitempty"`
	Username    string `json:"username"`
	Password    string `json:"password,omitempty"`
	PasswordEnc string `json:"password_enc,omitempty"`
	Role        string `json:"role"`   // "receiver" | "sender"
	Server      string `json:"server"` // "sv1".."sv15" | "super1" | custom
	ProxyID     string `json:"proxy_id,omitempty"`
	CustomProxy string `json:"custom_proxy,omitempty"`
	Enabled     bool   `json:"enabled"`
	Note        string `json:"note,omitempty"`
	CreatedAt   int64  `json:"created_at"`

	// Khóa cứng CharID Acc Nhận (0 = tự chốt theo CharID thật lần đầu login; >0 = lệch là chặn GD tuyệt đối)
	LockedCharID int `json:"locked_char_id"`

	// Dữ liệu đồng bộ live lưu bền xuống disk
	CharID                 int         `json:"char_id"`
	CharName               string      `json:"char_name"`
	BagMatchedQty          int         `json:"bag_matched_qty"`
	BagMatchedSlots        int         `json:"bag_matched_slots"`
	BoxMatchedQty          int         `json:"box_matched_qty"`
	BoxMatchedSlots        int         `json:"box_matched_slots"`
	BagFree                int         `json:"bag_free"`
	BoxFree                int         `json:"box_free"`
	MatchedItems           []ItemCount `json:"matched_items,omitempty"`
	StorageFull            bool        `json:"storage_full"`
	TransferDone           bool        `json:"transfer_done"`
	BagBlockedFull         bool        `json:"bag_blocked_full"`
	CharIDMismatch         bool        `json:"char_id_mismatch"`
	LastStatusNote         string      `json:"last_status_note,omitempty"`
	LastInventorySync      int64       `json:"last_inventory_sync"`
	LastInventoryTargetIDs []int       `json:"last_inventory_target_ids,omitempty"`
}

// Settings chứa toàn bộ cấu hình của Auto Gom Vật Phẩm Theo ID.
type Settings struct {
	SocketPort         int    `json:"socket_port"`
	WebPort            int    `json:"web_port"`
	GameExePath        string `json:"game_exe_path,omitempty"`
	WindowWidth        int    `json:"window_width,omitempty"`
	WindowHeight       int    `json:"window_height,omitempty"`
	AutoArrangeWindows bool   `json:"auto_arrange_windows"`
	MaxTabs            int    `json:"max_tabs,omitempty"`

	// Cài đặt lõi Gom Vật Phẩm
	TargetItemIDs      []int  `json:"target_item_ids"`     // danh sách ID vật phẩm cần gom
	ScanBox            bool   `json:"scan_box"`            // tự quét & rút vật phẩm khớp ID từ Rương nhà (Acc Chuyển)
	AutoStoreBox       bool   `json:"auto_store_box"`      // Acc Nhận tự về nhà cất đồ vào Rương khi đầy hành trang
	StrictCharIDLock   bool   `json:"strict_char_id_lock"` // cấm tuyệt đối fallback so tên nhân vật, chỉ GD khi đúng CharID > 0
	AutoStopWhenDone   bool   `json:"auto_stop_when_done"` // Acc Chuyển sạch túi & rương tự tắt tab xoay acc kế
	KeepReceiverOpen   bool   `json:"keep_receiver_open"`  // giữ Acc Nhận luôn online khi còn Acc Chuyển chưa xong
	MeetMapID          int    `json:"meet_map_id"`         // 5 (Đảo Kame) | 84 (Siêu Thị)
	MeetZoneID         int    `json:"meet_zone_id"`        // -1 = tự chọn khu vắng (>=2)
	TradeTimeoutSec    int    `json:"trade_timeout_sec"`
	PartnerCharID      int    `json:"partner_char_id"` // CharID người nhận bên ngoài
	PartnerName        string `json:"partner_name"`    // tên nhân vật người nhận bên ngoài
	RadaPerTrade       int    `json:"rada_per_trade"`  // số rada tối đa mỗi lượt
	RadaTradeGoal      int    `json:"rada_trade_goal"` // 0 = không giới hạn
	RadaCountResetAt   int64  `json:"rada_count_reset_at"`
	AutoPauseRequested bool   `json:"auto_pause_requested,omitempty"` // chỉ truyền khi mở hoặc đồng bộ client

	// Tốc độ & Tối ưu VPS
	GameSpeed   float64 `json:"game_speed"`
	CharSpeed   int     `json:"char_speed"`
	EcoMode     string  `json:"eco_mode"` // "maponly" | "lite" | "full" | "blackout"
	FpsLimit    int     `json:"fps_limit"`
	BlackScreen bool    `json:"black_screen"`
	Headless    bool    `json:"headless"`
	StaggerMs   int     `json:"stagger_ms"`
	CheckLagSec int     `json:"check_lag_sec"`
	PrivacyMode bool    `json:"privacy_mode,omitempty"`

	// Tự giải Captcha NRO (mặc định https://antibug.online/api/solve-text nếu để trống URL)
	CaptchaAutoSolve bool   `json:"captcha_auto_solve"`
	CaptchaAPIKey    string `json:"captcha_api_key"`
	CaptchaURL       string `json:"captcha_url"`

	// Thông báo Telegram
	TelegramToken   string `json:"telegram_token"`
	TelegramChatID  string `json:"telegram_chat_id"`
	TelegramEnabled bool   `json:"telegram_enabled"`
}

// DefaultSettings trả bộ cấu hình an toàn mặc định.
func DefaultSettings() Settings {
	return Settings{
		SocketPort:         DefaultSocketPort,
		WebPort:            DefaultWebPort,
		GameExePath:        "game\\NroClient250.exe",
		WindowWidth:        380,
		WindowHeight:       240,
		AutoArrangeWindows: true,
		MaxTabs:            15,
		TargetItemIDs:      []int{RadaItemID},
		ScanBox:            true,
		AutoStoreBox:       true,
		StrictCharIDLock:   true,
		AutoStopWhenDone:   true,
		KeepReceiverOpen:   true,
		MeetMapID:          MapRadaTrade,
		MeetZoneID:         RadaTradeZone,
		RadaPerTrade:       1,
		TradeTimeoutSec:    100,
		GameSpeed:          1.5,
		CharSpeed:          9,
		EcoMode:            "maponly",
		FpsLimit:           20,
		BlackScreen:        false,
		Headless:           true,
		StaggerMs:          1200,
		CheckLagSec:        45,
		CaptchaAutoSolve:   true,
		TelegramEnabled:    false,
	}
}

// TradeHistoryRecord lưu lịch sử từng lượt giao dịch gom đồ để đối soát.
type TradeHistoryRecord struct {
	ID             string      `json:"id"`
	Timestamp      int64       `json:"timestamp"`
	Server         string      `json:"server"`
	GiverID        string      `json:"giver_id"`
	GiverName      string      `json:"giver_name"`
	GiverCharID    int         `json:"giver_char_id"`
	ReceiverID     string      `json:"receiver_id"`
	ReceiverName   string      `json:"receiver_name"`
	ReceiverCharID int         `json:"receiver_char_id"`
	Items          []ItemCount `json:"items,omitempty"`
	TotalQty       int         `json:"total_qty"`
	MeetMapID      int         `json:"meet_map_id"`
	MeetZoneID     int         `json:"meet_zone_id"`
	Status         string      `json:"status"` // "success" | "cancelled" | "timeout" | "failed"
	Note           string      `json:"note,omitempty"`
}

// ProxyItem lưu thông tin 1 proxy HTTP hoặc SOCKS5.
type ProxyItem struct {
	ID          string `json:"id"`
	Raw         string `json:"raw"`
	Type        string `json:"type"` // "http" | "socks5"
	Host        string `json:"host"`
	Port        int    `json:"port"`
	Username    string `json:"username"`
	Password    string `json:"password"`
	Status      string `json:"status"` // "unknown" | "live" | "die"
	PingMs      int64  `json:"ping_ms"`
	LastCheckAt int64  `json:"last_check_at"`
}

// AccountRuntime trạng thái live trong RAM của từng tab game.
type AccountRuntime struct {
	AccountID        string      `json:"account_id"`
	Running          bool        `json:"running"`
	Headless         bool        `json:"headless"`
	Connected        bool        `json:"connected"`
	Paused           bool        `json:"paused"`
	AutoPaused       bool        `json:"auto_paused"`
	ManualAutoPaused bool        `json:"manual_auto_paused"`
	GoalAutoPaused   bool        `json:"goal_auto_paused"`
	PID              int         `json:"pid"`
	HWND             uintptr     `json:"-"`
	WindowTitle      string      `json:"window_title,omitempty"`
	CharID           int         `json:"char_id"`
	CharName         string      `json:"char_name"`
	Gender           int         `json:"gender"`
	MapID            int         `json:"map_id"`
	MapName          string      `json:"map_name"`
	ZoneID           int         `json:"zone_id"`
	ZonePlayers      int         `json:"zone_players"`
	ZoneMax          int         `json:"zone_max"`
	CX               int         `json:"cx"`
	CY               int         `json:"cy"`
	HP               int64       `json:"hp"`
	HPMax            int64       `json:"hp_max"`
	MP               int64       `json:"mp"`
	MPMax            int64       `json:"mp_max"`
	Gold             int64       `json:"gold"`
	BagUsed          int         `json:"bag_used"`
	BagMax           int         `json:"bag_max"`
	BagFree          int         `json:"bag_free"`
	BoxUsed          int         `json:"box_used"`
	BoxMax           int         `json:"box_max"`
	BoxFree          int         `json:"box_free"`
	BagMatchedQty    int         `json:"bag_matched_qty"`
	BagMatchedSlots  int         `json:"bag_matched_slots"`
	BoxMatchedQty    int         `json:"box_matched_qty"`
	BoxMatchedSlots  int         `json:"box_matched_slots"`
	MatchedItems     []ItemCount `json:"matched_items,omitempty"`
	FSMState         string      `json:"fsm_state"`
	StatusText       string      `json:"status_text"`
	ActiveProxy      string      `json:"active_proxy"`
	RamMB            int         `json:"ram_mb"`
	LastHeartbeat    int64       `json:"last_heartbeat"`
	StartedAt        int64       `json:"started_at"`
	BlackScreen      bool        `json:"black_screen"`
	LastError        string      `json:"last_error,omitempty"`
	ActiveSessionID  string      `json:"active_session_id,omitempty"`
}

// AccountRow kết hợp Account cấu hình + AccountRuntime cho bảng Web UI.
type AccountRow struct {
	Account Account        `json:"account"`
	Runtime AccountRuntime `json:"runtime"`
}

// TradeQueueItem đại diện 1 Acc Chuyển đang xếp hàng chờ tới lượt xả đồ.
type TradeQueueItem struct {
	ID              string `json:"id"`
	Server          string `json:"server"`
	AccountID       string `json:"account_id"`
	Username        string `json:"username"`
	CharID          int    `json:"char_id"`
	CharName        string `json:"char_name"`
	BagMatchedQty   int    `json:"bag_matched_qty"`
	BagMatchedSlots int    `json:"bag_matched_slots"`
	BoxMatchedQty   int    `json:"box_matched_qty"`
	BoxMatchedSlots int    `json:"box_matched_slots"`
	EnqueuedAt      int64  `json:"enqueued_at"`
}

// TradeSession mô tả 1 phiên giao dịch gom đồ 1-1 đang chạy trên Trade Hub.
type TradeSession struct {
	SessionID      string `json:"session_id"`
	Server         string `json:"server"`
	GiverID        string `json:"giver_id"`
	GiverName      string `json:"giver_name"`
	GiverCharID    int    `json:"giver_char_id"`
	ReceiverID     string `json:"receiver_id"`
	ReceiverName   string `json:"receiver_name"`
	ReceiverCharID int    `json:"receiver_char_id"`
	TargetItemIDs  []int  `json:"target_item_ids"`
	PlannedSlots   int    `json:"planned_slots"`
	MeetMapID      int    `json:"meet_map_id"`
	MeetZoneID     int    `json:"meet_zone_id"`
	Stage          string `json:"stage"`
	StartedAt      int64  `json:"started_at"`
	DeadlineAt     int64  `json:"deadline_at"`
	RetryCount     int    `json:"retry_count"`
}

// TradeStatusSnapshot ảnh chụp trạng thái Trade Hub gửi ra UI.
type TradeStatusSnapshot struct {
	Sessions []TradeSession   `json:"sessions"`
	Queue    []TradeQueueItem `json:"queue"`
}

// DashboardSummary tổng hợp số liệu hiển thị thanh trạng thái trên cùng.
type DashboardSummary struct {
	TotalAccounts       int    `json:"total_accounts"`
	RunningCount        int    `json:"running_count"`
	ConnectedCount      int    `json:"connected_count"`
	ReceiversTotal      int    `json:"receivers_total"`
	ReceiversLocked     int    `json:"receivers_locked"`
	ReceiversFull       int    `json:"receivers_full"`
	SendersTotal        int    `json:"senders_total"`
	SendersDone         int    `json:"senders_done"`
	SendersPending      int    `json:"senders_pending"`
	TotalItemsCollected int    `json:"total_items_collected"`
	TotalTradesOK       int    `json:"total_trades_ok"`
	ActiveTradeSessions int    `json:"active_trade_sessions"`
	QueuedTrades        int    `json:"queued_trades"`
	TotalRamMB          int    `json:"total_ram_mb"`
	BatchRunning        bool   `json:"batch_running"`
	BatchMode           string `json:"batch_mode"`
	InMaintenance       bool   `json:"in_maintenance"`
	MaintMessage        string `json:"maint_message,omitempty"`
}

// LogEntry 1 dòng log sự kiện tập trung.
type LogEntry struct {
	ID        int64  `json:"id"`
	Timestamp int64  `json:"timestamp"`
	TimeStr   string `json:"time_str"`
	Level     string `json:"level"` // "INFO" | "TRADE" | "WARN" | "ERR"
	AccountID string `json:"account_id,omitempty"`
	Username  string `json:"username,omitempty"`
	Server    string `json:"server,omitempty"`
	Message   string `json:"message"`
}

// NowMillis tiện ích thống nhất timestamp ms.
func NowMillis() int64 {
	return time.Now().UnixMilli()
}

// NowUnixMs bí danh tương thích cho gói proxy checker.
func NowUnixMs() int64 {
	return time.Now().UnixMilli()
}
