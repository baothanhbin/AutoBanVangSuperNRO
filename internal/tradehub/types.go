package tradehub

import (
	"time"

	"auto-gom-vp/internal/model"
)

const (
	EffectWakeReceiver        = "wake_receiver"
	EffectSleepReceiver       = "sleep_receiver"
	EffectSendTradeAssign     = "send_trade_assign"
	EffectSendZoneUpdate      = "send_zone_update"
	EffectSendTradeCancel     = "send_trade_cancel"
	EffectSendPostTradeAction = "send_post_trade_action"
	EffectSendSyncInventory   = "send_sync_inventory"
	EffectRecordHistory       = "record_history"
	EffectUpdateAccountState  = "update_account_state"
	EffectAutoLockCharID      = "auto_lock_char_id"
	EffectMarkCharIDMismatch  = "mark_char_id_mismatch"
	EffectMarkStorageFull     = "mark_storage_full"
	EffectMarkTransferDone    = "mark_transfer_done"
	EffectMarkBagBlockedFull  = "mark_bag_blocked_full"
	EffectAlertTelegram       = "alert_telegram"
	EffectLog                 = "log"
)

// TradeAssignData payload lệnh "trade_assign" bắn xuống Client (C# / Rust).
type TradeAssignData struct {
	SessionID       string `json:"session_id"`
	Role            string `json:"role"` // "giver" | "receiver"
	PartnerCharID   int    `json:"partner_char_id"`
	PartnerCharName string `json:"partner_char_name"`
	TargetItemIDs   []int  `json:"target_item_ids"`
	MaxSlots        int    `json:"max_slots"`
	MeetMapID       int    `json:"meet_map_id"`
	MeetZoneID      int    `json:"meet_zone_id"`
	IsZonePicker    bool   `json:"is_zone_picker"`
	PreAction       string `json:"pre_action"` // "none" | "withdraw_items" | "store_items"
	TimeoutSec      int    `json:"timeout_sec"`
	StrictCharLock  bool   `json:"strict_char_lock"`
}

// TradeZoneUpdateData payload đồng bộ khu hẹn vắng giữa 2 bên.
type TradeZoneUpdateData struct {
	SessionID  string `json:"session_id"`
	MeetMapID  int    `json:"meet_map_id"`
	MeetZoneID int    `json:"meet_zone_id"`
}

// PostTradeActionData lệnh điều hướng sau khi xong 1 lượt GD hoặc quét rỗng.
type PostTradeActionData struct {
	SessionID string `json:"session_id,omitempty"`
	Action    string `json:"action"` // "done_stop" | "stay_for_next" | "sleep" | "standby"
	Reason    string `json:"reason,omitempty"`
}

// AccountStatePatch đồng bộ số lượng túi/rương vào Store.
type AccountStatePatch struct {
	AccountID       string
	CharID          int
	CharName        string
	BagMatchedQty   int
	BagMatchedSlots int
	BoxMatchedQty   int
	BoxMatchedSlots int
	BagFree         int
	BoxFree         int
	MatchedItems    []model.ItemCount
}

// Effect đầu ra thuần dữ liệu của TradeHub để Manager thực thi I/O.
type Effect struct {
	Kind            string
	AccountID       string
	Server          string
	SessionID       string
	LogLevel        string
	AlertTitle      string
	Reason          string
	Flag            bool
	LockedCharID    int
	Assign          *TradeAssignData
	ZoneUpdate      *TradeZoneUpdateData
	PostTradeAction *PostTradeActionData
	History         *model.TradeHistoryRecord
	AccountPatch    *AccountStatePatch
}

type queueEntry struct {
	Item       model.TradeQueueItem
	BagFree    int
	BoxFree    int
	MatchedArr []model.ItemCount
}

type receiverState struct {
	AccountID       string
	Server          string
	Connected       bool
	Synced          bool
	AwaitSyncUntil  time.Time
	CharID          int
	CharName        string
	LockedCharID    int
	CharIDMismatch  bool
	BagMatchedQty   int
	BagMatchedSlots int
	BoxMatchedQty   int
	BoxMatchedSlots int
	BagFree         int
	BoxFree         int
	StorageFull     bool
}

type sleepWait struct {
	AccountID string
	Server    string
	Deadline  time.Time
}

type activeSession struct {
	Session          model.TradeSession
	SenderID         string
	ReceiverID       string
	SenderUsername   string
	ReceiverUsername string
	SenderPreAction  string
	RecvPreAction    string
	SenderBagQty     int
	SenderBagSlots   int
	SenderBoxQty     int
	SenderBoxSlots   int
	SenderBagFree    int
	RecvBagFree      int
	RecvBoxFree      int
	MaxSlots         int
	ZonePickerID     string
	AssignedSent     bool
	DeadlineTime     time.Time
	FailedZones      map[int]bool
}

func (s *activeSession) partnerOf(accountID string) string {
	if s.SenderID == accountID {
		return s.ReceiverID
	}
	return s.SenderID
}

func bestName(primary, fallback string) string {
	if primary != "" {
		return primary
	}
	return fallback
}

func positiveOr(v, def int) int {
	if v > 0 {
		return v
	}
	return def
}
