package tradehub

import (
	"fmt"
	"strings"
	"sync"
	"time"

	"auto-gom-vp/internal/model"
	"auto-gom-vp/internal/socket"
)

// Hub điều phối giao dịch gom vật phẩm 2 vai (Acc Chuyển -> Acc Nhận) thuần Go, thread-safe,
// khóa cứng ReceiverCharID (cấm fallback so tên nhân vật) và tự quét túi + rương.
type Hub struct {
	mu             sync.Mutex
	nowFn          func() time.Time
	seq            uint64
	queues         map[string][]queueEntry
	sessions       map[string]*activeSession
	receiverBusy   map[string]string
	senderBusy     map[string]string
	awakeReceivers map[string]*receiverState
	pendingSleep   map[string]*sleepWait
	lastNoReceiver map[string]time.Time
}

func NewHub(nowFn func() time.Time) *Hub {
	if nowFn == nil {
		nowFn = time.Now
	}
	return &Hub{
		nowFn:          nowFn,
		queues:         make(map[string][]queueEntry),
		sessions:       make(map[string]*activeSession),
		receiverBusy:   make(map[string]string),
		senderBusy:     make(map[string]string),
		awakeReceivers: make(map[string]*receiverState),
		pendingSleep:   make(map[string]*sleepWait),
		lastNoReceiver: make(map[string]time.Time),
	}
}

func (h *Hub) nextID(prefix string) string {
	h.seq++
	return fmt.Sprintf("%s_%d", prefix, h.seq)
}

func (h *Hub) now() time.Time { return h.nowFn() }

// OnReceiverConnected đánh dấu tab Acc Nhận vừa kết nối socket IPC.
func (h *Hub) OnReceiverConnected(acc model.Account) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if acc.Role != model.RoleReceiver {
		return
	}
	rs, ok := h.awakeReceivers[acc.ID]
	if !ok {
		rs = &receiverState{
			AccountID:      acc.ID,
			Server:         acc.Server,
			CharID:         acc.CharID,
			CharName:       acc.CharName,
			LockedCharID:   acc.LockedCharID,
			CharIDMismatch: acc.CharIDMismatch,
			BagFree:        acc.BagFree,
			BoxFree:        acc.BoxFree,
			StorageFull:    acc.StorageFull,
		}
		h.awakeReceivers[acc.ID] = rs
	}
	rs.Connected = true
	rs.LockedCharID = acc.LockedCharID
	rs.CharIDMismatch = acc.CharIDMismatch
	rs.StorageFull = acc.StorageFull
}

// SyncAccountFlags đồng bộ lại cờ khóa CharID / đầy kho vào RAM khi người dùng sửa khóa hoặc bấm Reset Cờ trên UI.
func (h *Hub) SyncAccountFlags(acc model.Account) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if rs, ok := h.awakeReceivers[acc.ID]; ok {
		rs.LockedCharID = acc.LockedCharID
		rs.StorageFull = acc.StorageFull
		if acc.LockedCharID > 0 && rs.CharID > 0 && rs.CharID != acc.LockedCharID {
			rs.CharIDMismatch = true
		} else {
			rs.CharIDMismatch = acc.CharIDMismatch
		}
	}
}

// OnInventorySynced xử lý ảnh chụp túi + rương thật từ Acc Nhận hoặc Acc Chuyển.
func (h *Hub) OnInventorySynced(acc model.Account, inv socket.InventorySyncedPayload, accounts []model.Account, settings model.Settings) []Effect {
	h.mu.Lock()
	defer h.mu.Unlock()

	var effects []Effect
	effects = append(effects, Effect{
		Kind:      EffectUpdateAccountState,
		AccountID: acc.ID,
		Server:    acc.Server,
		AccountPatch: &AccountStatePatch{
			AccountID:       acc.ID,
			CharID:          inv.CharID,
			CharName:        strings.TrimSpace(inv.CharName),
			BagMatchedQty:   inv.BagMatchedQty,
			BagMatchedSlots: inv.BagMatchedSlots,
			BoxMatchedQty:   inv.BoxMatchedQty,
			BoxMatchedSlots: inv.BoxMatchedSlots,
			BagFree:         inv.BagFree,
			BoxFree:         inv.BoxFree,
			MatchedItems:    inv.MatchedItems,
		},
	})

	if acc.Role == model.RoleReceiver {
		return append(effects, h.handleReceiverSyncedLocked(acc, inv, accounts, settings)...)
	}
	return append(effects, h.handleSenderSyncedLocked(acc, inv, accounts, settings)...)
}

func (h *Hub) handleReceiverSyncedLocked(acc model.Account, inv socket.InventorySyncedPayload, accounts []model.Account, settings model.Settings) []Effect {
	var effects []Effect
	rs, ok := h.awakeReceivers[acc.ID]
	if !ok {
		rs = &receiverState{AccountID: acc.ID, Server: acc.Server}
		h.awakeReceivers[acc.ID] = rs
	}
	wasAwaitingSync := !rs.AwaitSyncUntil.IsZero()
	rs.Connected = true
	rs.Synced = true
	rs.AwaitSyncUntil = time.Time{}
	rs.CharID = inv.CharID
	rs.CharName = strings.TrimSpace(inv.CharName)
	rs.LockedCharID = acc.LockedCharID
	rs.BagMatchedQty = inv.BagMatchedQty
	rs.BagMatchedSlots = inv.BagMatchedSlots
	rs.BoxMatchedQty = inv.BoxMatchedQty
	rs.BoxMatchedSlots = inv.BoxMatchedSlots
	rs.BagFree = inv.BagFree
	rs.BoxFree = inv.BoxFree

	// LỚP KHÓA CHARID ACC NHẬN: kiểm tra ghim cứng hoặc tự khóa lần đầu
	if inv.CharID <= 0 {
		effects = append(effects, Effect{
			Kind:      EffectLog,
			LogLevel:  "WARN",
			AccountID: acc.ID,
			Server:    acc.Server,
			Reason:    fmt.Sprintf("Acc Nhận %s chưa có CharID hợp lệ — tạm giữ chưa mở phiên GD", acc.Username),
		})
		return effects
	}
	if acc.LockedCharID > 0 && inv.CharID != acc.LockedCharID {
		rs.CharIDMismatch = true
		msg := fmt.Sprintf("KHÓA AN TOÀN: Acc Nhận %s ghim cứng CharID #%d nhưng nhân vật đang online có CharID #%d (%s) — CẤM GIAO DỊCH!", acc.Username, acc.LockedCharID, inv.CharID, rs.CharName)
		effects = append(effects,
			Effect{Kind: EffectMarkCharIDMismatch, AccountID: acc.ID, Server: acc.Server, Flag: true, Reason: msg},
			Effect{Kind: EffectLog, LogLevel: "ERR", AccountID: acc.ID, Server: acc.Server, Reason: msg},
			Effect{Kind: EffectAlertTelegram, Server: acc.Server, AlertTitle: "Lệch CharID Acc Nhận — Đã chặn GD", Reason: msg},
		)
		if sid := h.receiverBusy[acc.ID]; sid != "" {
			if sess, exists := h.sessions[sid]; exists {
				effects = append(effects, h.cancelSessionLocked(sess, "cancelled", msg, true, accounts, settings)...)
			}
		}
		return effects
	}

	rs.CharIDMismatch = false
	if acc.LockedCharID == 0 && settings.StrictCharIDLock {
		rs.LockedCharID = inv.CharID
		effects = append(effects,
			Effect{Kind: EffectAutoLockCharID, AccountID: acc.ID, Server: acc.Server, LockedCharID: inv.CharID, Reason: fmt.Sprintf("Tự động khóa cứng CharID #%d (%s) cho Acc Nhận %s", inv.CharID, rs.CharName, acc.Username)},
			Effect{Kind: EffectLog, LogLevel: "TRADE", AccountID: acc.ID, Server: acc.Server, Reason: fmt.Sprintf("Đã khóa cứng CharID #%d (%s) cho Acc Nhận %s", inv.CharID, rs.CharName, acc.Username)},
		)
	}

	// Đầy kho khi: client báo storage_full, hoặc túi 0 ô trống mà (tắt AutoStoreBox, hoặc rương 0 ô trống, hoặc trong túi không có ô khớp ID nào để cất vào rương).
	isFull := inv.StorageFull || (inv.BagFree == 0 && (!settings.AutoStoreBox || inv.BoxFree == 0 || inv.BagMatchedSlots == 0))
	rs.StorageFull = isFull
	if isFull {
		reason := fmt.Sprintf("Acc Nhận %s (#%d) đầy kho (túi trống %d, rương trống %d, ô mục tiêu trong túi %d)", bestName(rs.CharName, acc.Username), inv.CharID, inv.BagFree, inv.BoxFree, inv.BagMatchedSlots)
		effects = append(effects,
			Effect{Kind: EffectMarkStorageFull, AccountID: acc.ID, Server: acc.Server, Flag: true, Reason: reason},
			Effect{Kind: EffectLog, LogLevel: "WARN", AccountID: acc.ID, Server: acc.Server, Reason: reason},
		)
		if sid := h.receiverBusy[acc.ID]; sid != "" {
			if sess, exists := h.sessions[sid]; exists {
				effects = append(effects, h.cancelSessionLocked(sess, "cancelled", reason, true, accounts, settings)...)
			}
		} else {
			if wasAwaitingSync {
				effects = append(effects, Effect{
					Kind:            EffectSendPostTradeAction,
					AccountID:       acc.ID,
					PostTradeAction: &PostTradeActionData{Action: "sleep", Reason: "Kho đã đầy — đóng gọn xoay Acc Nhận kế"},
				})
			}
			effects = append(effects, h.tryScheduleLocked(accounts, settings)...)
		}
		return effects
	}

	// Nếu đang có phiên chờ Acc Nhận thức dậy & báo CharID -> bắn trade_assign ngay cho cả 2 bên!
	if sid := h.receiverBusy[acc.ID]; sid != "" {
		if sess, exists := h.sessions[sid]; exists && !sess.AssignedSent {
			sess.Session.ReceiverCharID = rs.CharID
			sess.Session.ReceiverName = bestName(rs.CharName, acc.Username)
			sess.RecvBagFree = rs.BagFree
			sess.RecvBoxFree = rs.BoxFree
			sess.RecvPreAction = decideReceiverPreAction(rs.BagFree, rs.BoxFree, rs.BagMatchedSlots, settings.AutoStoreBox)
			sess.MaxSlots = computeRoundMaxSlots(rs.BagFree, rs.BoxFree, rs.BagMatchedSlots, sess.RecvPreAction)
			sess.Session.PlannedSlots = sess.MaxSlots
			if sess.Session.GiverCharID > 0 && sess.Session.ReceiverCharID > 0 {
				sess.AssignedSent = true
				sess.Session.Stage = "navigating"
				effects = append(effects, h.buildAssignEffectsLocked(sess, settings)...)
			}
		}
	}

	effects = append(effects, h.tryScheduleLocked(accounts, settings)...)
	if wasAwaitingSync && h.receiverBusy[acc.ID] == "" && len(h.queues[acc.Server]) == 0 {
		if !settings.KeepReceiverOpen {
			h.pendingSleep[acc.ID] = &sleepWait{
				AccountID: acc.ID,
				Server:    acc.Server,
				Deadline:  h.now().Add(20 * time.Second),
			}
			effects = append(effects, Effect{
				Kind:            EffectSendPostTradeAction,
				AccountID:       acc.ID,
				PostTradeAction: &PostTradeActionData{Action: "standby", Reason: "Hết hàng đợi — chuẩn bị ngủ đông sau 20s"},
			})
		} else {
			effects = append(effects, Effect{
				Kind:            EffectSendPostTradeAction,
				AccountID:       acc.ID,
				PostTradeAction: &PostTradeActionData{Action: "standby", Reason: "Sẵn sàng đón Acc Chuyển tiếp theo"},
			})
		}
	}
	return effects
}

func (h *Hub) handleSenderSyncedLocked(acc model.Account, inv socket.InventorySyncedPayload, accounts []model.Account, settings model.Settings) []Effect {
	var effects []Effect
	if sid := h.senderBusy[acc.ID]; sid != "" {
		if sess, exists := h.sessions[sid]; exists {
			if inv.CharID > 0 {
				sess.Session.GiverCharID = inv.CharID
			}
			if strings.TrimSpace(inv.CharName) != "" {
				sess.Session.GiverName = strings.TrimSpace(inv.CharName)
			}
			sess.SenderBagQty = inv.BagMatchedQty
			sess.SenderBagSlots = inv.BagMatchedSlots
			sess.SenderBoxQty = inv.BoxMatchedQty
			sess.SenderBoxSlots = inv.BoxMatchedSlots
			sess.SenderBagFree = inv.BagFree
			if !sess.AssignedSent {
				if settings.ScanBox && inv.BoxMatchedQty > 0 && inv.BagFree > 0 {
					sess.SenderPreAction = "withdraw_items"
				} else {
					sess.SenderPreAction = "none"
				}
			}
			if !sess.AssignedSent && sess.Session.GiverCharID > 0 && sess.Session.ReceiverCharID > 0 {
				sess.AssignedSent = true
				sess.Session.Stage = "navigating"
				effects = append(effects, h.buildAssignEffectsLocked(sess, settings)...)
			}
			return effects
		}
		delete(h.senderBusy, acc.ID)
	}

	boxQty := 0
	if settings.ScanBox {
		boxQty = inv.BoxMatchedQty
	}
	totalQty := inv.BagMatchedQty + boxQty
	if totalQty <= 0 {
		reason := "Hoàn tất — không còn vật phẩm khớp ID trong túi/rương"
		effects = append(effects,
			Effect{Kind: EffectMarkTransferDone, AccountID: acc.ID, Server: acc.Server, Flag: true, Reason: reason},
			Effect{Kind: EffectLog, LogLevel: "INFO", AccountID: acc.ID, Server: acc.Server, Reason: fmt.Sprintf("Acc Chuyển %s sạch đồ (0 món khớp ID) -> tự chốt XONG", acc.Username)},
		)
		if settings.AutoStopWhenDone {
			effects = append(effects, Effect{
				Kind:            EffectSendPostTradeAction,
				AccountID:       acc.ID,
				PostTradeAction: &PostTradeActionData{Action: "done_stop", Reason: reason},
			})
		}
		return effects
	}

	if inv.BagMatchedQty == 0 && boxQty > 0 && (inv.BagFree == 0 || inv.BagBlockedFull) {
		reason := fmt.Sprintf("Hành trang đầy (0 ô trống) — không thể rút %d món khớp ID trong rương (đã dừng an toàn, không tự vứt đồ)", boxQty)
		effects = append(effects,
			Effect{Kind: EffectMarkBagBlockedFull, AccountID: acc.ID, Server: acc.Server, Flag: true, Reason: reason},
			Effect{Kind: EffectLog, LogLevel: "WARN", AccountID: acc.ID, Server: acc.Server, Reason: fmt.Sprintf("%s: %s", acc.Username, reason)},
			Effect{Kind: EffectSendPostTradeAction, AccountID: acc.ID, PostTradeAction: &PostTradeActionData{Action: "done_stop", Reason: reason}},
		)
		return effects
	}

	if inv.CharID <= 0 {
		return effects
	}

	entry := queueEntry{
		Item: model.TradeQueueItem{
			ID:              h.nextID("q"),
			Server:          acc.Server,
			AccountID:       acc.ID,
			Username:        acc.Username,
			CharID:          inv.CharID,
			CharName:        bestName(strings.TrimSpace(inv.CharName), acc.Username),
			BagMatchedQty:   inv.BagMatchedQty,
			BagMatchedSlots: inv.BagMatchedSlots,
			BoxMatchedQty:   boxQty,
			BoxMatchedSlots: inv.BoxMatchedSlots,
			EnqueuedAt:      h.now().UnixMilli(),
		},
		BagFree:    inv.BagFree,
		BoxFree:    inv.BoxFree,
		MatchedArr: inv.MatchedItems,
	}
	if h.enqueueLocked(entry, false) {
		effects = append(effects, Effect{
			Kind:      EffectLog,
			LogLevel:  "TRADE",
			AccountID: acc.ID,
			Server:    acc.Server,
			Reason:    fmt.Sprintf("Xếp hàng gom đồ %s (#%d · túi:%d · rương:%d)", entry.Item.CharName, inv.CharID, inv.BagMatchedQty, boxQty),
		})
	}
	effects = append(effects, h.tryScheduleLocked(accounts, settings)...)
	return effects
}

// EnqueueRequest tiếp nhận yêu cầu gom chủ động từ Acc Chuyển.
func (h *Hub) EnqueueRequest(acc model.Account, req socket.TradeRequestPayload, accounts []model.Account, settings model.Settings) []Effect {
	return h.OnInventorySynced(acc, socket.InventorySyncedPayload{
		CharID:          req.CharID,
		CharName:        req.CharName,
		BagMatchedQty:   req.BagMatchedQty,
		BagMatchedSlots: req.BagMatchedSlots,
		BoxMatchedQty:   req.BoxMatchedQty,
		BoxMatchedSlots: req.BoxMatchedSlots,
		BagFree:         req.BagFree,
		BoxFree:         req.BoxFree,
		MatchedItems:    req.MatchedItems,
		Reason:          "trade_request",
	}, accounts, settings)
}

func (h *Hub) enqueueLocked(entry queueEntry, front bool) bool {
	sv := entry.Item.Server
	q := h.queues[sv]
	for i := range q {
		if q[i].Item.AccountID == entry.Item.AccountID {
			q[i] = entry
			h.queues[sv] = q
			return false
		}
	}
	if front {
		h.queues[sv] = append([]queueEntry{entry}, q...)
	} else {
		h.queues[sv] = append(q, entry)
	}
	return true
}

func (h *Hub) removeQueueByAccountLocked(accountID string) {
	for sv, q := range h.queues {
		kept := q[:0]
		for _, e := range q {
			if e.Item.AccountID != accountID {
				kept = append(kept, e)
			}
		}
		if len(kept) == 0 {
			delete(h.queues, sv)
		} else {
			h.queues[sv] = kept
		}
	}
}
