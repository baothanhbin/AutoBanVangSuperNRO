package tradehub

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"auto-gom-vp/internal/model"
	"auto-gom-vp/internal/socket"
)

// OnMeetZoneLocked xử lý khi 1 bên tới điểm hẹn trước chốt được khu vắng -> báo đối tác.
func (h *Hub) OnMeetZoneLocked(accountID string, z socket.MeetZoneLockedPayload, accounts []model.Account, settings model.Settings) []Effect {
	h.mu.Lock()
	defer h.mu.Unlock()

	sess := h.findSessionLocked(z.SessionID, accountID)
	if sess == nil || z.MeetZoneID < 0 {
		return nil
	}
	mapID := z.MeetMapID
	if mapID <= 0 {
		mapID = sess.Session.MeetMapID
	}

	if sess.Session.MeetZoneID >= 0 {
		return []Effect{{
			Kind:      EffectSendZoneUpdate,
			AccountID: accountID,
			SessionID: sess.Session.SessionID,
			ZoneUpdate: &TradeZoneUpdateData{
				SessionID:  sess.Session.SessionID,
				MeetMapID:  sess.Session.MeetMapID,
				MeetZoneID: sess.Session.MeetZoneID,
			},
		}}
	}

	sess.Session.MeetMapID = mapID
	sess.Session.MeetZoneID = z.MeetZoneID
	sess.Session.Stage = "zone_locked"
	partnerID := sess.partnerOf(accountID)

	return []Effect{
		{
			Kind:      EffectSendZoneUpdate,
			AccountID: partnerID,
			SessionID: sess.Session.SessionID,
			ZoneUpdate: &TradeZoneUpdateData{
				SessionID:  sess.Session.SessionID,
				MeetMapID:  mapID,
				MeetZoneID: z.MeetZoneID,
			},
		},
		{
			Kind:      EffectLog,
			LogLevel:  "TRADE",
			AccountID: accountID,
			Server:    sess.Session.Server,
			Reason:    fmt.Sprintf("Chốt khu vắng K%d (Map %d, %d/%d người) → đồng bộ đối tác", z.MeetZoneID, mapID, z.ZonePlayers, z.ZoneMax),
		},
	}
}

// OnMeetZoneFailed đổi khu vắng khác khi khu hẹn đầy hoặc lỗi.
func (h *Hub) OnMeetZoneFailed(accountID string, f socket.MeetZoneFailedPayload, accounts []model.Account, settings model.Settings) []Effect {
	h.mu.Lock()
	defer h.mu.Unlock()

	sess := h.findSessionLocked(f.SessionID, accountID)
	if sess == nil {
		return nil
	}
	if f.MeetZoneID >= 0 {
		sess.FailedZones[f.MeetZoneID] = true
	}
	sess.Session.RetryCount++
	if sess.Session.RetryCount > 4 {
		return h.cancelSessionLocked(sess, "failed", "Đổi khu hẹn thất bại quá 4 lần ("+f.Reason+")", true, accounts, settings)
	}

	sess.Session.MeetZoneID = -1
	sess.Session.Stage = "navigating"
	partnerID := sess.partnerOf(accountID)
	if sess.ZonePickerID != "" {
		sess.ZonePickerID = sess.partnerOf(sess.ZonePickerID)
	} else {
		sess.ZonePickerID = partnerID
	}

	effects := []Effect{
		{Kind: EffectLog, LogLevel: "WARN", AccountID: accountID, Server: sess.Session.Server, Reason: fmt.Sprintf("Khu hẹn K%d lỗi (%s) → đổi khu khác (lần %d)", f.MeetZoneID, f.Reason, sess.Session.RetryCount)},
		{Kind: EffectSendZoneUpdate, AccountID: accountID, SessionID: sess.Session.SessionID, ZoneUpdate: &TradeZoneUpdateData{SessionID: sess.Session.SessionID, MeetMapID: sess.Session.MeetMapID, MeetZoneID: -1}},
		{Kind: EffectSendZoneUpdate, AccountID: partnerID, SessionID: sess.Session.SessionID, ZoneUpdate: &TradeZoneUpdateData{SessionID: sess.Session.SessionID, MeetMapID: sess.Session.MeetMapID, MeetZoneID: -1}},
	}
	effects = append(effects, h.buildAssignEffectsLocked(sess, settings)...)
	return effects
}

// OnTradeProgress nhận báo tiến độ từng bước trong phiên GD.
func (h *Hub) OnTradeProgress(accountID string, p socket.TradeProgressPayload, accounts []model.Account, settings model.Settings) []Effect {
	h.mu.Lock()
	defer h.mu.Unlock()

	sess := h.findSessionLocked(p.SessionID, accountID)
	if sess == nil {
		return nil
	}
	switch strings.ToLower(strings.TrimSpace(p.Stage)) {
	case "arrived", "invited", "accepted", "items_put", "locked", "confirmed":
		sess.Session.Stage = strings.ToLower(strings.TrimSpace(p.Stage))
		return nil
	case "failed", "cancelled":
		reason := strings.TrimSpace(p.Reason)
		if reason == "" {
			reason = "Phiên GD bị hủy"
		}
		low := strings.ToLower(reason)
		requeue := !strings.Contains(low, "từ chối") && !strings.Contains(low, "không còn vật phẩm")
		return h.cancelSessionLocked(sess, strings.ToLower(strings.TrimSpace(p.Stage)), reason, requeue, accounts, settings)
	case "completed":
		return h.completeSessionLocked(sess, accountID, p, accounts, settings)
	default:
		return nil
	}
}

// OnDisconnect xử lý khi 1 acc rớt mạng giữa chừng.
func (h *Hub) OnDisconnect(accountID string, accounts []model.Account, settings model.Settings) []Effect {
	h.mu.Lock()
	defer h.mu.Unlock()

	delete(h.awakeReceivers, accountID)
	delete(h.pendingSleep, accountID)
	h.removeQueueByAccountLocked(accountID)

	sess := h.findSessionLocked("", accountID)
	if sess == nil {
		return nil
	}
	// Nếu Acc Nhận ngắt kết nối -> đẩy lại Acc Chuyển vào hàng đợi để tự failover sang Acc Nhận kế
	requeueSender := accountID != sess.SenderID
	return h.cancelSessionLocked(sess, "cancelled", "Đối tác ngắt kết nối giữa phiên", requeueSender, accounts, settings)
}

// Cancel hủy phiên giao dịch theo sessionID, accountID hoặc toàn bộ.
func (h *Hub) Cancel(sessionID, accountID string, cancelAll bool, reason string, accounts []model.Account, settings model.Settings) []Effect {
	h.mu.Lock()
	defer h.mu.Unlock()

	if strings.TrimSpace(reason) == "" {
		reason = "Người dùng hủy phiên giao dịch"
	}
	var targets []*activeSession
	if cancelAll {
		h.queues = make(map[string][]queueEntry)
		for _, s := range h.sessions {
			targets = append(targets, s)
		}
	} else if sessionID != "" {
		if s, ok := h.sessions[sessionID]; ok {
			targets = append(targets, s)
		}
	} else if accountID != "" {
		h.removeQueueByAccountLocked(accountID)
		if s := h.findSessionLocked("", accountID); s != nil {
			targets = append(targets, s)
		}
	}

	var effects []Effect
	for _, s := range targets {
		effects = append(effects, h.cancelSessionLocked(s, "cancelled", reason, false, accounts, settings)...)
	}
	return effects
}

// Schedule kích hoạt ghép phiên ngay.
func (h *Hub) Schedule(accounts []model.Account, settings model.Settings) []Effect {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.tryScheduleLocked(accounts, settings)
}

// Tick watchdog timeout phiên GD & ngủ đông Acc Nhận khi rảnh.
func (h *Hub) Tick(accounts []model.Account, settings model.Settings) []Effect {
	h.mu.Lock()
	defer h.mu.Unlock()

	now := h.now()
	var effects []Effect
	var timedOut []*activeSession
	for _, sess := range h.sessions {
		if !sess.DeadlineTime.IsZero() && !now.Before(sess.DeadlineTime) {
			timedOut = append(timedOut, sess)
		}
	}
	for _, sess := range timedOut {
		timeoutSec := positiveOr(settings.TradeTimeoutSec, 100)
		effects = append(effects, h.cancelSessionLocked(sess, "timeout", fmt.Sprintf("Quá hạn phiên GD (%ds) — tự hủy chống kẹt", timeoutSec), true, accounts, settings)...)
		effects = append(effects, Effect{
			Kind:       EffectAlertTelegram,
			Server:     sess.Session.Server,
			AlertTitle: "Timeout phiên gom vật phẩm",
			Reason:     fmt.Sprintf("Phiên %s (%s → %s) quá %ds, đã tự hủy giải phóng hàng đợi.", sess.Session.SessionID, sess.Session.GiverName, sess.Session.ReceiverName, timeoutSec),
		})
	}
	for id, rs := range h.awakeReceivers {
		if rs.Connected && !rs.Synced && !rs.AwaitSyncUntil.IsZero() && !now.Before(rs.AwaitSyncUntil) {
			rs.AwaitSyncUntil = time.Time{}
			if rs.CharID > 0 {
				rs.Synced = true
			}
			effects = append(effects, Effect{Kind: EffectSendSyncInventory, AccountID: id, Server: rs.Server, Reason: "Nhắc Acc Nhận đồng bộ tồn kho sau GD"})
		}
	}
	for id, sw := range h.pendingSleep {
		if !now.Before(sw.Deadline) {
			delete(h.pendingSleep, id)
			delete(h.awakeReceivers, id)
			effects = append(effects, Effect{Kind: EffectSleepReceiver, AccountID: id, Server: sw.Server, Reason: "Hết hàng đợi — đóng gọn Acc Nhận"})
		}
	}
	effects = append(effects, h.tryScheduleLocked(accounts, settings)...)
	return effects
}

// Snapshot ảnh chụp phiên đang chạy & hàng đợi cho Web UI.
func (h *Hub) Snapshot() model.TradeStatusSnapshot {
	h.mu.Lock()
	defer h.mu.Unlock()

	snap := model.TradeStatusSnapshot{
		Sessions: make([]model.TradeSession, 0, len(h.sessions)),
		Queue:    make([]model.TradeQueueItem, 0),
	}
	for _, s := range h.sessions {
		cp := s.Session
		cp.TargetItemIDs = append([]int(nil), s.Session.TargetItemIDs...)
		snap.Sessions = append(snap.Sessions, cp)
	}
	sort.Slice(snap.Sessions, func(i, j int) bool {
		return snap.Sessions[i].StartedAt < snap.Sessions[j].StartedAt
	})
	servers := make([]string, 0, len(h.queues))
	for sv := range h.queues {
		servers = append(servers, sv)
	}
	sort.Strings(servers)
	for _, sv := range servers {
		for _, e := range h.queues[sv] {
			snap.Queue = append(snap.Queue, e.Item)
		}
	}
	return snap
}
