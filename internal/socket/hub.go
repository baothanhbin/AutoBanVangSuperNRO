package socket

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"sync"
	"time"

	"auto-gom-vp/internal/model"
)

const DefaultPort = model.DefaultSocketPort

// ClientMsg gói tin NDJSON từ Client (C# / Rust) -> Go Hub (127.0.0.1:20328).
type ClientMsg struct {
	Type      string          `json:"type"`
	AccountID string          `json:"account_id"`
	Username  string          `json:"username"`
	Role      string          `json:"role,omitempty"`
	PID       int             `json:"pid,omitempty"`
	BuildSig  string          `json:"sig,omitempty"`
	Payload   json.RawMessage `json:"payload,omitempty"`
}

// TelemetryPayload trạng thái live đẩy định kỳ từ Client GomVP.
type TelemetryPayload struct {
	CharID          int               `json:"char_id"`
	CharName        string            `json:"char_name"`
	Gender          int               `json:"gender"`
	Role            string            `json:"role,omitempty"`
	MapID           int               `json:"map_id"`
	MapName         string            `json:"map_name"`
	ZoneID          int               `json:"zone_id"`
	ZonePlayers     int               `json:"zone_players"`
	ZoneMax         int               `json:"zone_max"`
	CX              int               `json:"cx"`
	CY              int               `json:"cy"`
	HP              int64             `json:"hp"`
	HPMax           int64             `json:"hp_max"`
	MP              int64             `json:"mp"`
	MPMax           int64             `json:"mp_max"`
	Gold            int64             `json:"gold"`
	BagUsed         int               `json:"bag_used"`
	BagMax          int               `json:"bag_max"`
	BagFree         int               `json:"bag_free"`
	BoxUsed         int               `json:"box_used"`
	BoxMax          int               `json:"box_max"`
	BoxFree         int               `json:"box_free"`
	BagMatchedQty   int               `json:"bag_matched_qty"`
	BagMatchedSlots int               `json:"bag_matched_slots"`
	BoxMatchedQty   int               `json:"box_matched_qty"`
	BoxMatchedSlots int               `json:"box_matched_slots"`
	MatchedItems    []model.ItemCount `json:"matched_items,omitempty"`
	FSMState        string            `json:"fsm_state"`
	StatusText      string            `json:"status_text"`
	Paused          bool              `json:"paused"`
	BlackScreen     bool              `json:"black_screen"`
	ActiveProxy     string            `json:"active_proxy"`
}

// TradeRequestPayload Acc Chuyển gửi lên Trade Hub khi phát hiện đồ khớp TargetItemIDs trong túi hoặc rương.
type TradeRequestPayload struct {
	CharID          int               `json:"char_id"`
	CharName        string            `json:"char_name"`
	BagMatchedQty   int               `json:"bag_matched_qty"`
	BagMatchedSlots int               `json:"bag_matched_slots"`
	BoxMatchedQty   int               `json:"box_matched_qty"`
	BoxMatchedSlots int               `json:"box_matched_slots"`
	BagFree         int               `json:"bag_free"`
	BoxFree         int               `json:"box_free"`
	MatchedItems    []model.ItemCount `json:"matched_items,omitempty"`
}

// MeetZoneLockedPayload acc tới điểm hẹn trước chốt khu vắng báo Go Hub chuyển tiếp sang đối tác.
type MeetZoneLockedPayload struct {
	SessionID   string `json:"session_id"`
	MeetMapID   int    `json:"meet_map_id"`
	MeetZoneID  int    `json:"meet_zone_id"`
	ZonePlayers int    `json:"zone_players"`
	ZoneMax     int    `json:"zone_max"`
}

// MeetZoneFailedPayload acc báo không thể vào khu hẹn để chọn khu khác hoặc hủy.
type MeetZoneFailedPayload struct {
	SessionID  string `json:"session_id"`
	MeetMapID  int    `json:"meet_map_id"`
	MeetZoneID int    `json:"meet_zone_id"`
	Reason     string `json:"reason"`
}

// TradeProgressPayload báo tiến độ từng bước trong phiên giao dịch gom đồ 1-1.
type TradeProgressPayload struct {
	SessionID               string            `json:"session_id"`
	PartnerCharID           int               `json:"partner_char_id,omitempty"`
	Stage                   string            `json:"stage"` // "arrived"|"invited"|"accepted"|"items_put"|"locked"|"confirmed"|"completed"|"failed"|"cancelled"
	ActualQty               int               `json:"actual_qty,omitempty"`
	TransferredItems        []model.ItemCount `json:"transferred_items,omitempty"`
	GiverAfterBagQty        int               `json:"giver_after_bag_qty,omitempty"`
	GiverAfterBagSlots      int               `json:"giver_after_bag_slots,omitempty"`
	GiverAfterBoxQty        int               `json:"giver_after_box_qty,omitempty"`
	GiverAfterBoxSlots      int               `json:"giver_after_box_slots,omitempty"`
	GiverBagFree            int               `json:"giver_bag_free,omitempty"`
	ReceiverAfterBag        int               `json:"receiver_after_bag,omitempty"`
	ReceiverAfterBox        int               `json:"receiver_after_box,omitempty"`
	ReceiverBagMatchedSlots int               `json:"receiver_bag_matched_slots,omitempty"`
	ReceiverBagFree         int               `json:"receiver_bag_free,omitempty"`
	ReceiverBoxFree         int               `json:"receiver_box_free,omitempty"`
	Reason                  string            `json:"reason,omitempty"`
}

// InventorySyncedPayload ảnh chụp túi + rương thật (ngay sau login, sau cất/rút rương, sau GD).
type InventorySyncedPayload struct {
	CharID          int               `json:"char_id"`
	CharName        string            `json:"char_name"`
	BagMatchedQty   int               `json:"bag_matched_qty"`
	BagMatchedSlots int               `json:"bag_matched_slots"`
	BoxMatchedQty   int               `json:"box_matched_qty"`
	BoxMatchedSlots int               `json:"box_matched_slots"`
	BagFree         int               `json:"bag_free"`
	BoxFree         int               `json:"box_free"`
	BoxReady        bool              `json:"box_ready"`
	MatchedItems    []model.ItemCount `json:"matched_items,omitempty"`
	StorageFull     bool              `json:"storage_full"`
	BagBlockedFull  bool              `json:"bag_blocked_full"`
	ReadyToSleep    bool              `json:"ready_to_sleep"`
	Reason          string            `json:"reason,omitempty"`
}

// EventPayload sự kiện nóng chung từ Client Mod.
type EventPayload struct {
	Kind    string `json:"kind"` // "login_status"|"login_heartbeat"|"maint_notice"|"server_maintenance"|"stuck"|"fatal_error"|"bag_blocked_full"
	Message string `json:"message"`
}

// CaptchaPayload ảnh PNG base64 từ Client gửi lên Go QLTK giải hộ.
type CaptchaPayload struct {
	RequestID string `json:"request_id"`
	ImageB64  string `json:"image_b64"`
	Hint      string `json:"hint,omitempty"`
}

// ServerCmd gói tin NDJSON từ Go Hub -> Client Mod.
type ServerCmd struct {
	Cmd  string      `json:"cmd"`
	Data interface{} `json:"data,omitempty"`
}

type clientConn struct {
	accountID string
	conn      net.Conn
	writeMu   sync.Mutex
}

func (c *clientConn) send(cmd ServerCmd) error {
	b, err := json.Marshal(cmd)
	if err != nil {
		return err
	}
	b = append(b, '\n')
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	_ = c.conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
	_, err = c.conn.Write(b)
	return err
}

// Handlers callback khi nhận gói từ Client hoặc khi ngắt kết nối.
type Handlers struct {
	CanAcceptHello    func(accountID, username, role string, pid int, sig string) bool
	OnHello           func(accountID, username, role string, pid int, sig string)
	OnTelemetry       func(accountID string, t TelemetryPayload)
	OnTradeRequest    func(accountID string, req TradeRequestPayload)
	OnMeetZoneLocked  func(accountID string, z MeetZoneLockedPayload)
	OnMeetZoneFailed  func(accountID string, f MeetZoneFailedPayload)
	OnTradeProgress   func(accountID string, p TradeProgressPayload)
	OnInventorySynced func(accountID string, inv InventorySyncedPayload)
	OnEvent           func(accountID string, e EventPayload)
	OnCaptcha         func(accountID string, req CaptchaPayload)
	OnDisconnect      func(accountID string)
}

// Hub quản lý kết nối TCP NDJSON duy nhất trên 127.0.0.1:20328.
type Hub struct {
	port     int
	handlers Handlers

	mu       sync.RWMutex
	listener net.Listener
	clients  map[string]*clientConn
	closed   bool
}

func NewHub(port int, handlers Handlers) *Hub {
	if port <= 0 {
		port = DefaultPort
	}
	return &Hub{
		port:     port,
		handlers: handlers,
		clients:  make(map[string]*clientConn),
	}
}

func (h *Hub) Port() int { return h.port }

func (h *Hub) Start(ctx context.Context) error {
	addr := fmt.Sprintf("127.0.0.1:%d", h.port)
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return fmt.Errorf("không mở được cổng Socket %s: %w", addr, err)
	}
	h.mu.Lock()
	h.listener = ln
	h.mu.Unlock()

	go func() {
		<-ctx.Done()
		h.Close()
	}()

	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				h.mu.RLock()
				closed := h.closed
				h.mu.RUnlock()
				if closed {
					return
				}
				continue
			}
			go h.serveConn(conn)
		}
	}()
	return nil
}

func (h *Hub) Close() {
	h.mu.Lock()
	h.closed = true
	ln := h.listener
	conns := make([]*clientConn, 0, len(h.clients))
	for _, c := range h.clients {
		conns = append(conns, c)
	}
	h.clients = make(map[string]*clientConn)
	h.mu.Unlock()

	if ln != nil {
		_ = ln.Close()
	}
	for _, c := range conns {
		_ = c.conn.Close()
	}
}

func (h *Hub) IsConnected(accountID string) bool {
	h.mu.RLock()
	_, ok := h.clients[accountID]
	h.mu.RUnlock()
	return ok
}

func (h *Hub) Send(accountID string, cmd ServerCmd) error {
	h.mu.RLock()
	c, ok := h.clients[accountID]
	h.mu.RUnlock()
	if !ok {
		return fmt.Errorf("tài khoản %s chưa kết nối socket", accountID)
	}
	return c.send(cmd)
}

func (h *Hub) Broadcast(cmd ServerCmd) {
	h.mu.RLock()
	list := make([]*clientConn, 0, len(h.clients))
	for _, c := range h.clients {
		list = append(list, c)
	}
	h.mu.RUnlock()
	for _, c := range list {
		_ = c.send(cmd)
	}
}

func (h *Hub) serveConn(conn net.Conn) {
	defer conn.Close()
	cc := &clientConn{conn: conn}
	var accountID string
	registered := false

	sc := bufio.NewScanner(conn)
	sc.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)

	for sc.Scan() {
		line := sc.Bytes()
		if len(line) == 0 {
			continue
		}
		var msg ClientMsg
		if err := json.Unmarshal(line, &msg); err != nil {
			continue
		}
		if msg.Type == "hello" {
			if msg.AccountID == "" {
				return
			}
			if h.handlers.CanAcceptHello != nil && !h.handlers.CanAcceptHello(msg.AccountID, msg.Username, msg.Role, msg.PID, msg.BuildSig) {
				_ = cc.send(ServerCmd{Cmd: "exit", Data: map[string]string{"reason": "rejected_hello"}})
				return
			}
			accountID = msg.AccountID
			cc.accountID = accountID
			h.mu.Lock()
			if old, exists := h.clients[accountID]; exists && old != cc {
				_ = old.conn.Close()
			}
			h.clients[accountID] = cc
			h.mu.Unlock()
			registered = true
			if h.handlers.OnHello != nil {
				h.handlers.OnHello(msg.AccountID, msg.Username, msg.Role, msg.PID, msg.BuildSig)
			}
			continue
		}
		if !registered {
			continue
		}
		switch msg.Type {
		case "telemetry":
			var p TelemetryPayload
			if json.Unmarshal(msg.Payload, &p) == nil && h.handlers.OnTelemetry != nil {
				h.handlers.OnTelemetry(accountID, p)
			}
		case "trade_request":
			var p TradeRequestPayload
			if json.Unmarshal(msg.Payload, &p) == nil && h.handlers.OnTradeRequest != nil {
				h.handlers.OnTradeRequest(accountID, p)
			}
		case "meet_zone_locked":
			var p MeetZoneLockedPayload
			if json.Unmarshal(msg.Payload, &p) == nil && h.handlers.OnMeetZoneLocked != nil {
				h.handlers.OnMeetZoneLocked(accountID, p)
			}
		case "meet_zone_failed":
			var p MeetZoneFailedPayload
			if json.Unmarshal(msg.Payload, &p) == nil && h.handlers.OnMeetZoneFailed != nil {
				h.handlers.OnMeetZoneFailed(accountID, p)
			}
		case "trade_progress":
			var p TradeProgressPayload
			if json.Unmarshal(msg.Payload, &p) == nil && h.handlers.OnTradeProgress != nil {
				h.handlers.OnTradeProgress(accountID, p)
			}
		case "inventory_synced":
			var p InventorySyncedPayload
			if json.Unmarshal(msg.Payload, &p) == nil && h.handlers.OnInventorySynced != nil {
				h.handlers.OnInventorySynced(accountID, p)
			}
		case "event":
			var p EventPayload
			if json.Unmarshal(msg.Payload, &p) == nil && h.handlers.OnEvent != nil {
				h.handlers.OnEvent(accountID, p)
			}
		case "captcha_request":
			var p CaptchaPayload
			if json.Unmarshal(msg.Payload, &p) == nil && h.handlers.OnCaptcha != nil {
				h.handlers.OnCaptcha(accountID, p)
			}
		}
	}

	if registered && accountID != "" {
		removed := false
		h.mu.Lock()
		if cur, ok := h.clients[accountID]; ok && cur == cc {
			delete(h.clients, accountID)
			removed = true
		}
		h.mu.Unlock()
		if removed && h.handlers.OnDisconnect != nil {
			h.handlers.OnDisconnect(accountID)
		}
	}
}
