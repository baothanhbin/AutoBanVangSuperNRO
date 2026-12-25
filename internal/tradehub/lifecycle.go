package tradehub

import (
	"fmt"
	"time"

	"auto-gom-vp/internal/model"
	"auto-gom-vp/internal/socket"
)

func (h *Hub) releaseSessionLocked(sess *activeSession) {
	delete(h.sessions, sess.Session.SessionID)
	if h.senderBusy[sess.SenderID] == sess.Session.SessionID {
		delete(h.senderBusy, sess.SenderID)
	}
	if h.receiverBusy[sess.ReceiverID] == sess.Session.SessionID {
		delete(h.receiverBusy, sess.ReceiverID)
	}
}

func (h *Hub) cancelSessionLocked(sess *activeSession, status, reason string, requeueSender bool, accounts []model.Account, settings model.Settings) []Effect {
	h.releaseSessionLocked(sess)
	if requeueSender && sess.SenderID != "" && sess.Session.GiverCharID > 0 {
		boxQty := sess.SenderBoxQty
		if !settings.ScanBox {
			boxQty = 0
		}
		if sess.SenderBagQty+boxQty > 0 {
			h.enqueueLocked(queueEntry{
				Item: model.TradeQueueItem{
					ID:              h.nextID("q"),
					Server:          sess.Session.Server,
					AccountID:       sess.SenderID,
					Username:        sess.SenderUsername,
					CharID:          sess.Session.GiverCharID,
					CharName:        sess.Session.GiverName,
					BagMatchedQty:   sess.SenderBagQty,
					BagMatchedSlots: sess.SenderBagSlots,
					BoxMatchedQty:   boxQty,
					BoxMatchedSlots: sess.SenderBoxSlots,
					EnqueuedAt:      h.now().UnixMilli(),
				},
				BagFree: sess.SenderBagFree,
			}, false)
		}
	}
	rec := &model.TradeHistoryRecord{
		ID:             h.nextID("hist"),
		Timestamp:      h.now().UnixMilli(),
		Server:         sess.Session.Server,
		GiverID:        sess.SenderID,
		GiverName:      sess.Session.GiverName,
		GiverCharID:    sess.Session.GiverCharID,
		ReceiverID:     sess.ReceiverID,
		ReceiverName:   sess.Session.ReceiverName,
		ReceiverCharID: sess.Session.ReceiverCharID,
		TotalQty:       0,
		MeetMapID:      sess.Session.MeetMapID,
		MeetZoneID:     sess.Session.MeetZoneID,
		Status:         status,
		Note:           reason,
	}
	effects := []Effect{
		{Kind: EffectSendTradeCancel, AccountID: sess.SenderID, SessionID: sess.Session.SessionID, Reason: reason},
		{Kind: EffectSendTradeCancel, AccountID: sess.ReceiverID, SessionID: sess.Session.SessionID, Reason: reason},
		{Kind: EffectRecordHistory, Server: sess.Session.Server, SessionID: sess.Session.SessionID, History: rec},
		{Kind: EffectLog, LogLevel: "WARN", AccountID: sess.SenderID, Server: sess.Session.Server, Reason: fmt.Sprintf("Hủy phiên %s (%s → %s): %s", sess.Session.SessionID, sess.Session.GiverName, sess.Session.ReceiverName, reason)},
	}
	effects = append(effects, h.tryScheduleLocked(accounts, settings)...)
	return effects
}

func (h *Hub) completeSessionLocked(sess *activeSession, reporterID string, p socket.TradeProgressPayload, accounts []model.Account, settings model.Settings) []Effect {
	totalQty := p.ActualQty
	if totalQty <= 0 {
		for _, it := range p.TransferredItems {
			totalQty += it.Qty
		}
	}

	rec := &model.TradeHistoryRecord{
		ID:             h.nextID("hist"),
		Timestamp:      h.now().UnixMilli(),
		Server:         sess.Session.Server,
		GiverID:        sess.SenderID,
		GiverName:      sess.Session.GiverName,
		GiverCharID:    sess.Session.GiverCharID,
		ReceiverID:     sess.ReceiverID,
		ReceiverName:   sess.Session.ReceiverName,
		ReceiverCharID: sess.Session.ReceiverCharID,
		Items:          append([]model.ItemCount(nil), p.TransferredItems...),
		TotalQty:       totalQty,
		MeetMapID:      sess.Session.MeetMapID,
		MeetZoneID:     sess.Session.MeetZoneID,
		Status:         "success",
		Note:           p.Reason,
	}

	var effects []Effect
	effects = append(effects,
		Effect{Kind: EffectRecordHistory, Server: sess.Session.Server, SessionID: sess.Session.SessionID, History: rec},
		Effect{
			Kind:      EffectLog,
			LogLevel:  "TRADE",
			AccountID: sess.SenderID,
			Server:    sess.Session.Server,
			Reason:    fmt.Sprintf("Gom thành công %d món: %s (#%d) → %s (#%d)", totalQty, sess.Session.GiverName, sess.Session.GiverCharID, sess.Session.ReceiverName, sess.Session.ReceiverCharID),
		},
	)

	// Đồng bộ tồn kho Acc Nhận theo dữ liệu thật:
	// - Nếu chính Acc Nhận báo completed: cập nhật trực tiếp BagFree/BoxFree/BagMatchedSlots thật.
	// - Nếu Acc Chuyển báo completed trước (450ms < 1100ms): KHÔNG trừ mò BagFree và KHÔNG bắn trade_assign đè mất VerifyingResult của Acc Nhận;
	//   đánh dấu chờ InventorySynced("trade_completed") thật từ Acc Nhận (tối đa 4s safety net trong Tick).
	receiverAwaitingSync := false
	if rs, ok := h.awakeReceivers[sess.ReceiverID]; ok {
		if reporterID == sess.ReceiverID && (p.ReceiverBagFree > 0 || p.ReceiverBoxFree > 0 || p.ReceiverAfterBag > 0) {
			rs.BagFree = p.ReceiverBagFree
			rs.BoxFree = p.ReceiverBoxFree
			rs.BagMatchedQty = p.ReceiverAfterBag
			rs.BoxMatchedQty = p.ReceiverAfterBox
			if p.ReceiverBagMatchedSlots > 0 {
				rs.BagMatchedSlots = p.ReceiverBagMatchedSlots
			}
			rs.Synced = true
			rs.AwaitSyncUntil = time.Time{}
			if rs.BagFree == 0 && (!settings.AutoStoreBox || rs.BoxFree == 0 || rs.BagMatchedSlots == 0) {
				rs.StorageFull = true
			}
		} else {
			rs.Synced = false
			rs.AwaitSyncUntil = h.now().Add(4 * time.Second)
			receiverAwaitingSync = true
		}
	}

	h.releaseSessionLocked(sess)

	// Quyết định bước tiếp cho Acc Chuyển
	giverBagAfter := p.GiverAfterBagQty
	giverBagSlots := p.GiverAfterBagSlots
	giverBoxAfter := p.GiverAfterBoxQty
	giverBoxSlots := p.GiverAfterBoxSlots
	giverBagFree := p.GiverBagFree
	if reporterID != sess.SenderID {
		// Nếu Acc Nhận báo completed trước, giữ tạm để Acc Chuyển gửi InventorySynced chốt chính xác
		giverBagAfter = sess.SenderBagQty - totalQty
		if giverBagAfter < 0 {
			giverBagAfter = 0
		}
		giverBagSlots = sess.SenderBagSlots
		if giverBagAfter == 0 {
			giverBagSlots = 0
		}
		giverBoxAfter = sess.SenderBoxQty
		giverBoxSlots = sess.SenderBoxSlots
		giverBagFree = sess.SenderBagFree
		if giverBagFree <= 0 {
			giverBagFree = 1
		}
	}
	if !settings.ScanBox {
		giverBoxAfter = 0
		giverBoxSlots = 0
	}

	remainTotal := giverBagAfter + giverBoxAfter
	if remainTotal <= 0 {
		doneReason := "Đã chuyển sạch toàn bộ vật phẩm khớp ID"
		effects = append(effects, Effect{Kind: EffectMarkTransferDone, AccountID: sess.SenderID, Server: sess.Session.Server, Flag: true, Reason: doneReason})
		if settings.AutoStopWhenDone {
			effects = append(effects, Effect{
				Kind:            EffectSendPostTradeAction,
				AccountID:       sess.SenderID,
				SessionID:       sess.Session.SessionID,
				PostTradeAction: &PostTradeActionData{SessionID: sess.Session.SessionID, Action: "done_stop", Reason: doneReason},
			})
		} else {
			effects = append(effects, Effect{
				Kind:            EffectSendPostTradeAction,
				AccountID:       sess.SenderID,
				SessionID:       sess.Session.SessionID,
				PostTradeAction: &PostTradeActionData{SessionID: sess.Session.SessionID, Action: "standby", Reason: doneReason},
			})
		}
	} else if giverBagAfter == 0 && giverBoxAfter > 0 && giverBagFree == 0 {
		blkReason := fmt.Sprintf("Hành trang đầy (0 ô trống) — còn %d món trong rương không rút được", giverBoxAfter)
		effects = append(effects,
			Effect{Kind: EffectMarkBagBlockedFull, AccountID: sess.SenderID, Server: sess.Session.Server, Flag: true, Reason: blkReason},
			Effect{Kind: EffectSendPostTradeAction, AccountID: sess.SenderID, SessionID: sess.Session.SessionID, PostTradeAction: &PostTradeActionData{SessionID: sess.Session.SessionID, Action: "done_stop", Reason: blkReason}},
		)
	} else {
		// Còn đồ (vượt số ô mỗi lượt hoặc còn trong rương): đẩy lên đầu hàng đợi (giữ đủ BagMatchedSlots/BoxMatchedSlots) chạy tiếp lượt kế!
		if giverBagAfter > 0 && giverBagSlots <= 0 {
			giverBagSlots = 1
		}
		if giverBoxAfter > 0 && giverBoxSlots <= 0 {
			giverBoxSlots = 1
		}
		h.enqueueLocked(queueEntry{
			Item: model.TradeQueueItem{
				ID:              h.nextID("q"),
				Server:          sess.Session.Server,
				AccountID:       sess.SenderID,
				Username:        sess.SenderUsername,
				CharID:          sess.Session.GiverCharID,
				CharName:        sess.Session.GiverName,
				BagMatchedQty:   giverBagAfter,
				BagMatchedSlots: giverBagSlots,
				BoxMatchedQty:   giverBoxAfter,
				BoxMatchedSlots: giverBoxSlots,
				EnqueuedAt:      h.now().UnixMilli(),
			},
			BagFree: giverBagFree,
		}, true)
		effects = append(effects, Effect{
			Kind:            EffectSendPostTradeAction,
			AccountID:       sess.SenderID,
			SessionID:       sess.Session.SessionID,
			PostTradeAction: &PostTradeActionData{SessionID: sess.Session.SessionID, Action: "stay_for_next", Reason: fmt.Sprintf("Còn %d món (túi:%d, rương:%d) -> giao tiếp lượt kế", remainTotal, giverBagAfter, giverBoxAfter)},
		})
	}

	// Quyết định bước tiếp cho Acc Nhận (chỉ chốt ngay khi đã có số liệu thật từ Acc Nhận; nếu đang chờ sync thì để handleReceiverSyncedLocked xử lý)
	if !receiverAwaitingSync {
		if rs, ok := h.awakeReceivers[sess.ReceiverID]; ok {
			if rs.StorageFull {
				effects = append(effects,
					Effect{Kind: EffectMarkStorageFull, AccountID: sess.ReceiverID, Server: sess.Session.Server, Flag: true, Reason: "Acc Nhận đã đầy cả hành trang & rương"},
					Effect{Kind: EffectSendPostTradeAction, AccountID: sess.ReceiverID, SessionID: sess.Session.SessionID, PostTradeAction: &PostTradeActionData{SessionID: sess.Session.SessionID, Action: "sleep", Reason: "Kho đã đầy — đóng gọn xoay Acc Nhận kế"}},
				)
			} else if len(h.queues[sess.Session.Server]) == 0 && !settings.KeepReceiverOpen {
				h.pendingSleep[sess.ReceiverID] = &sleepWait{
					AccountID: sess.ReceiverID,
					Server:    sess.Session.Server,
					Deadline:  h.now().Add(20 * time.Second),
				}
				effects = append(effects, Effect{
					Kind:            EffectSendPostTradeAction,
					AccountID:       sess.ReceiverID,
					SessionID:       sess.Session.SessionID,
					PostTradeAction: &PostTradeActionData{SessionID: sess.Session.SessionID, Action: "standby", Reason: "Hết hàng đợi — chuẩn bị ngủ đông sau 20s"},
				})
			} else {
				effects = append(effects, Effect{
					Kind:            EffectSendPostTradeAction,
					AccountID:       sess.ReceiverID,
					SessionID:       sess.Session.SessionID,
					PostTradeAction: &PostTradeActionData{SessionID: sess.Session.SessionID, Action: "standby", Reason: "Sẵn sàng đón Acc Chuyển tiếp theo"},
				})
			}
		}
	}

	effects = append(effects, h.tryScheduleLocked(accounts, settings)...)
	return effects
}
