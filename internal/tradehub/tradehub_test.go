package tradehub

import (
	"testing"
	"time"

	"auto-gom-vp/internal/model"
	"auto-gom-vp/internal/socket"
)

func hasEffect(effs []Effect, kind string, accID string) *Effect {
	for i := range effs {
		if effs[i].Kind == kind && (accID == "" || effs[i].AccountID == accID) {
			return &effs[i]
		}
	}
	return nil
}

func TestStrictCharIDMismatchBlocksTrade(t *testing.T) {
	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	hub := NewHub(func() time.Time { return now })
	cfg := model.DefaultSettings()
	cfg.TargetItemIDs = []int{457}

	recv := model.Account{ID: "r1", Username: "kho1", Role: model.RoleReceiver, Server: "sv7", Enabled: true, LockedCharID: 999001}
	send := model.Account{ID: "s1", Username: "clone1", Role: model.RoleSender, Server: "sv7", Enabled: true}
	accs := []model.Account{recv, send}

	// Receiver logs in with WRONG CharID (999002 != 999001)
	effs := hub.OnInventorySynced(recv, socket.InventorySyncedPayload{
		CharID: 999002, CharName: "FakeKho", BagFree: 15, BoxFree: 20,
	}, accs, cfg)
	if hasEffect(effs, EffectMarkCharIDMismatch, "r1") == nil {
		t.Fatalf("expected EffectMarkCharIDMismatch when live CharID != LockedCharID")
	}

	// Sender arrives with items: MUST NOT get trade_assign to mismatched receiver!
	effs2 := hub.OnInventorySynced(send, socket.InventorySyncedPayload{
		CharID: 111001, CharName: "Sender1", BagMatchedQty: 10, BagMatchedSlots: 1, BagFree: 10,
	}, accs, cfg)
	if hasEffect(effs2, EffectSendTradeAssign, "") != nil {
		t.Fatalf("MUST NOT assign trade to a CharID-mismatched receiver!")
	}
}

func TestAutoLockReceiverCharIDAndBoxWithdrawFlow(t *testing.T) {
	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	hub := NewHub(func() time.Time { return now })
	cfg := model.DefaultSettings()
	cfg.TargetItemIDs = []int{457, 14}
	cfg.ScanBox = true
	cfg.StrictCharIDLock = true

	recv := model.Account{ID: "r1", Username: "kho1", Role: model.RoleReceiver, Server: "sv7", Enabled: true}
	send := model.Account{ID: "s1", Username: "clone1", Role: model.RoleSender, Server: "sv7", Enabled: true}
	accs := []model.Account{recv, send}

	// Receiver comes online -> auto-locks CharID #888777
	effR := hub.OnInventorySynced(recv, socket.InventorySyncedPayload{
		CharID: 888777, CharName: "KhoChinh", BagFree: 12, BoxFree: 18,
	}, accs, cfg)
	lockEff := hasEffect(effR, EffectAutoLockCharID, "r1")
	if lockEff == nil || lockEff.LockedCharID != 888777 {
		t.Fatalf("expected auto lock CharID 888777, got %+v", lockEff)
	}
	accs[0].LockedCharID = 888777

	// Sender logs in with items ONLY in Box (bag=0, box=50, bagFree=8) -> must assign PreAction=withdraw_items!
	effS := hub.OnInventorySynced(send, socket.InventorySyncedPayload{
		CharID: 222333, CharName: "CloneA", BagMatchedQty: 0, BoxMatchedQty: 50, BoxMatchedSlots: 2, BagFree: 8, BoxFree: 10,
	}, accs, cfg)
	assignGiver := hasEffect(effS, EffectSendTradeAssign, "s1")
	assignRecv := hasEffect(effS, EffectSendTradeAssign, "r1")
	if assignGiver == nil || assignRecv == nil {
		t.Fatalf("expected trade_assign for both giver and receiver")
	}
	if assignGiver.Assign.PartnerCharID != 888777 || assignRecv.Assign.PartnerCharID != 222333 {
		t.Fatalf("expected strict CharIDs 888777/222333, got giver->%d recv->%d", assignGiver.Assign.PartnerCharID, assignRecv.Assign.PartnerCharID)
	}
	if assignGiver.Assign.PreAction != "withdraw_items" {
		t.Fatalf("expected giver pre_action=withdraw_items, got %q", assignGiver.Assign.PreAction)
	}

	// Complete round 1 with 20 transferred and 30 still remaining:
	// Sender finishes at 450ms -> Hub MUST NOT preempt Receiver's VerifyingResult (waits until Receiver sends InventorySynced)!
	sid := assignGiver.SessionID
	effDone := hub.OnTradeProgress("s1", socket.TradeProgressPayload{
		SessionID:          sid,
		Stage:              "completed",
		ActualQty:          20,
		TransferredItems:   []model.ItemCount{{ItemID: 457, Qty: 20}},
		GiverAfterBagQty:   30,
		GiverAfterBagSlots: 1,
		GiverAfterBoxQty:   0,
		GiverBagFree:       10,
	}, accs, cfg)
	if hasEffect(effDone, EffectRecordHistory, "") == nil {
		t.Fatalf("expected history record on completion")
	}
	if hasEffect(effDone, EffectSendTradeAssign, "r1") != nil {
		t.Fatalf("MUST NOT fire round 2 trade_assign before Receiver finishes VerifyingResult & sends InventorySynced!")
	}
	if hasEffect(effDone, EffectMarkStorageFull, "r1") != nil {
		t.Fatalf("MUST NOT falsely mark Receiver full from Sender report")
	}

	// Receiver finishes VerifyingResult at 1100ms & sends REAL InventorySynced -> Hub immediately assigns Round 2!
	effRecvSync := hub.OnInventorySynced(accs[0], socket.InventorySyncedPayload{
		CharID: 888777, CharName: "KhoChinh", BagFree: 12, BoxFree: 18, BagMatchedQty: 20, BagMatchedSlots: 1,
	}, accs, cfg)
	nextAssign := hasEffect(effRecvSync, EffectSendTradeAssign, "s1")
	if nextAssign == nil || nextAssign.Assign.PreAction != "none" {
		t.Fatalf("expected round 2 trade_assign with pre_action=none after receiver InventorySynced, got %+v", nextAssign)
	}

	// Complete round 2 with 0 remaining -> must mark transfer done & done_stop!
	effDone2 := hub.OnTradeProgress("s1", socket.TradeProgressPayload{
		SessionID:        nextAssign.SessionID,
		Stage:            "completed",
		ActualQty:        30,
		TransferredItems: []model.ItemCount{{ItemID: 457, Qty: 30}},
		GiverAfterBagQty: 0,
		GiverAfterBoxQty: 0,
		GiverBagFree:     12,
	}, accs, cfg)
	if hasEffect(effDone2, EffectMarkTransferDone, "s1") == nil {
		t.Fatalf("expected EffectMarkTransferDone when remaining == 0")
	}
	post := hasEffect(effDone2, EffectSendPostTradeAction, "s1")
	if post == nil || post.PostTradeAction.Action != "done_stop" {
		t.Fatalf("expected done_stop post action, got %+v", post)
	}
}

func TestSenderZeroItemsAndBagBlockedFull(t *testing.T) {
	now := time.Now()
	hub := NewHub(func() time.Time { return now })
	cfg := model.DefaultSettings()
	cfg.TargetItemIDs = []int{457}
	cfg.ScanBox = true

	sEmpty := model.Account{ID: "s0", Username: "empty", Role: model.RoleSender, Server: "sv7", Enabled: true}
	sBlocked := model.Account{ID: "sb", Username: "blocked", Role: model.RoleSender, Server: "sv7", Enabled: true}
	accs := []model.Account{sEmpty, sBlocked}

	e0 := hub.OnInventorySynced(sEmpty, socket.InventorySyncedPayload{CharID: 101, CharName: "E0", BagFree: 5, BoxFree: 5}, accs, cfg)
	if hasEffect(e0, EffectMarkTransferDone, "s0") == nil {
		t.Fatalf("expected immediate done for 0 matched items")
	}

	eb := hub.OnInventorySynced(sBlocked, socket.InventorySyncedPayload{CharID: 102, CharName: "SB", BagMatchedQty: 0, BoxMatchedQty: 15, BagFree: 0, BoxFree: 5}, accs, cfg)
	if hasEffect(eb, EffectMarkBagBlockedFull, "sb") == nil {
		t.Fatalf("expected bag_blocked_full when bagFree==0 and items only in box")
	}
}

func TestReceiverFullFailoverToSecondReceiver(t *testing.T) {
	now := time.Now()
	hub := NewHub(func() time.Time { return now })
	cfg := model.DefaultSettings()
	cfg.TargetItemIDs = []int{457}
	cfg.AutoStoreBox = true

	r1 := model.Account{ID: "r1", Username: "kho1", Role: model.RoleReceiver, Server: "sv7", Enabled: true}
	r2 := model.Account{ID: "r2", Username: "kho2", Role: model.RoleReceiver, Server: "sv7", Enabled: true}
	s1 := model.Account{ID: "s1", Username: "send1", Role: model.RoleSender, Server: "sv7", Enabled: true}
	accs := []model.Account{r1, r2, s1}

	// r1 is completely full (bagFree=0, boxFree=0)
	e1 := hub.OnInventorySynced(r1, socket.InventorySyncedPayload{CharID: 7001, CharName: "Kho1", BagFree: 0, BoxFree: 0}, accs, cfg)
	if hasEffect(e1, EffectMarkStorageFull, "r1") == nil {
		t.Fatalf("expected r1 marked full")
	}
	accs[0].StorageFull = true

	// r2 has space
	hub.OnInventorySynced(r2, socket.InventorySyncedPayload{CharID: 7002, CharName: "Kho2", BagFree: 10, BoxFree: 15}, accs, cfg)

	// s1 arrives -> must match with r2 (#7002), NOT r1!
	es := hub.OnInventorySynced(s1, socket.InventorySyncedPayload{CharID: 5001, CharName: "Send1", BagMatchedQty: 5, BagMatchedSlots: 1, BagFree: 10}, accs, cfg)
	ag := hasEffect(es, EffectSendTradeAssign, "s1")
	if ag == nil || ag.Assign.PartnerCharID != 7002 {
		t.Fatalf("expected failover to r2 (#7002), got %+v", ag)
	}
}

func TestReceiverBagFullZeroMatchedSlotsMarksStorageFull(t *testing.T) {
	hub := NewHub(func() time.Time { return time.Now() })
	cfg := model.DefaultSettings()
	cfg.TargetItemIDs = []int{457}
	cfg.AutoStoreBox = true

	r1 := model.Account{ID: "r1", Username: "kho1", Role: model.RoleReceiver, Server: "sv7", Enabled: true}
	accs := []model.Account{r1}

	// BagFree=0, BoxFree=20, but BagMatchedSlots=0 (bag full of unrelated items -> nothing to move to box!)
	eff := hub.OnInventorySynced(r1, socket.InventorySyncedPayload{
		CharID: 7101, CharName: "KhoFullJunk", BagFree: 0, BoxFree: 20, BagMatchedSlots: 0,
	}, accs, cfg)
	if hasEffect(eff, EffectMarkStorageFull, "r1") == nil {
		t.Fatalf("expected EffectMarkStorageFull when BagFree==0 and BagMatchedSlots==0")
	}
}

func TestReceiverDisconnectRequeuesSenderToSecondReceiver(t *testing.T) {
	hub := NewHub(func() time.Time { return time.Now() })
	cfg := model.DefaultSettings()
	cfg.TargetItemIDs = []int{457}

	r1 := model.Account{ID: "r1", Username: "kho1", Role: model.RoleReceiver, Server: "sv7", Enabled: true}
	r2 := model.Account{ID: "r2", Username: "kho2", Role: model.RoleReceiver, Server: "sv7", Enabled: true}
	s1 := model.Account{ID: "s1", Username: "send1", Role: model.RoleSender, Server: "sv7", Enabled: true}
	accs := []model.Account{r1, r2, s1}

	hub.OnInventorySynced(r1, socket.InventorySyncedPayload{CharID: 8001, CharName: "Kho1", BagFree: 15, BoxFree: 15}, accs, cfg)
	hub.OnInventorySynced(r2, socket.InventorySyncedPayload{CharID: 8002, CharName: "Kho2", BagFree: 10, BoxFree: 15}, accs, cfg)

	// s1 pairs with r1 (more free space)
	e1 := hub.OnInventorySynced(s1, socket.InventorySyncedPayload{CharID: 6001, CharName: "Send1", BagMatchedQty: 12, BagMatchedSlots: 2, BagFree: 8}, accs, cfg)
	ag1 := hasEffect(e1, EffectSendTradeAssign, "s1")
	if ag1 == nil || ag1.Assign.PartnerCharID != 8001 {
		t.Fatalf("expected initial assign to r1 (#8001), got %+v", ag1)
	}

	// r1 disconnects mid-trade -> s1 MUST be re-enqueued & immediately re-assigned to r2 (#8002)!
	e2 := hub.OnDisconnect("r1", accs, cfg)
	ag2 := hasEffect(e2, EffectSendTradeAssign, "s1")
	if ag2 == nil || ag2.Assign.PartnerCharID != 8002 {
		t.Fatalf("expected failover re-assign to r2 (#8002) after r1 disconnect, got %+v", ag2)
	}
}

func TestMultiRoundStackableNeverFalselyMarksStorageFull(t *testing.T) {
	now := time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC)
	hub := NewHub(func() time.Time { return now })
	cfg := model.DefaultSettings()
	cfg.TargetItemIDs = []int{457} // Thỏi Vàng (stackable -> takes 0 extra slots!)
	cfg.AutoStoreBox = true

	r1 := model.Account{ID: "r1", Username: "kho1", Role: model.RoleReceiver, Server: "sv7", Enabled: true}
	s1 := model.Account{ID: "s1", Username: "send1", Role: model.RoleSender, Server: "sv7", Enabled: true}
	accs := []model.Account{r1, s1}

	hub.OnInventorySynced(r1, socket.InventorySyncedPayload{CharID: 9001, CharName: "Kho1", BagFree: 5, BoxFree: 10, BagMatchedSlots: 1}, accs, cfg)
	eInit := hub.OnInventorySynced(s1, socket.InventorySyncedPayload{CharID: 6002, CharName: "Send1", BagMatchedQty: 1000, BagMatchedSlots: 10, BagFree: 2}, accs, cfg)
	curAssign := hasEffect(eInit, EffectSendTradeAssign, "s1")
	if curAssign == nil {
		t.Fatalf("expected initial assign")
	}

	// Simulate 10 consecutive rounds of stackable item: Receiver always stays at BagFree=5 -> MUST NEVER falsely mark StorageFull!
	for round := 1; round <= 10; round++ {
		rem := 1000 - round*100
		effS := hub.OnTradeProgress("s1", socket.TradeProgressPayload{
			SessionID:          curAssign.SessionID,
			Stage:              "completed",
			ActualQty:          100,
			TransferredItems:   []model.ItemCount{{ItemID: 457, Qty: 100}},
			GiverAfterBagQty:   rem,
			GiverAfterBagSlots: (rem + 99) / 100,
			GiverBagFree:       10,
		}, accs, cfg)
		if hasEffect(effS, EffectMarkStorageFull, "r1") != nil {
			t.Fatalf("round %d: falsely marked StorageFull on stackable items!", round)
		}
		if hasEffect(effS, EffectSendTradeAssign, "r1") != nil {
			t.Fatalf("round %d: must not preempt Receiver before InventorySynced!", round)
		}
		// Receiver finishes VerifyingResult & reports real BagFree=5
		effR := hub.OnInventorySynced(r1, socket.InventorySyncedPayload{
			CharID: 9001, CharName: "Kho1", BagFree: 5, BoxFree: 10, BagMatchedQty: round * 100, BagMatchedSlots: 1,
		}, accs, cfg)
		if hasEffect(effR, EffectMarkStorageFull, "r1") != nil {
			t.Fatalf("round %d: Receiver falsely full with BagFree=5", round)
		}
		if rem > 0 {
			curAssign = hasEffect(effR, EffectSendTradeAssign, "s1")
			if curAssign == nil {
				t.Fatalf("round %d: expected next round assign after Receiver sync", round)
			}
			rAssign := hasEffect(effR, EffectSendTradeAssign, "r1")
			if rAssign == nil || rAssign.Assign.PreAction != "none" {
				t.Fatalf("round %d: expected PreAction=none with BagFree=5, got %+v", round, rAssign)
			}
		}
	}
}

func TestRealBagFullTriggersStoreItemsAndAwaitSyncTimeoutRecovers(t *testing.T) {
	now := time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC)
	hub := NewHub(func() time.Time { return now })
	cfg := model.DefaultSettings()
	cfg.TargetItemIDs = []int{457}
	cfg.AutoStoreBox = true

	r1 := model.Account{ID: "r1", Username: "kho1", Role: model.RoleReceiver, Server: "sv7", Enabled: true}
	s1 := model.Account{ID: "s1", Username: "send1", Role: model.RoleSender, Server: "sv7", Enabled: true}
	accs := []model.Account{r1, s1}

	hub.OnInventorySynced(r1, socket.InventorySyncedPayload{CharID: 9001, CharName: "Kho1", BagFree: 8, BoxFree: 10}, accs, cfg)
	e1 := hub.OnInventorySynced(s1, socket.InventorySyncedPayload{CharID: 6002, CharName: "Send1", BagMatchedQty: 100, BagMatchedSlots: 10, BagFree: 2}, accs, cfg)
	ag1 := hasEffect(e1, EffectSendTradeAssign, "s1")
	if ag1 == nil {
		t.Fatalf("expected round 1 assign")
	}

	// Sender completes round 1; Receiver reports REAL InventorySynced with BagFree=0, BoxFree=10, BagMatchedSlots=8 -> Round 2 MUST use store_items!
	hub.OnTradeProgress("s1", socket.TradeProgressPayload{
		SessionID: ag1.SessionID, Stage: "completed", ActualQty: 80,
		TransferredItems: []model.ItemCount{{ItemID: 457, Qty: 80}},
		GiverAfterBagQty: 20, GiverAfterBagSlots: 2, GiverBagFree: 10,
	}, accs, cfg)
	eR := hub.OnInventorySynced(r1, socket.InventorySyncedPayload{
		CharID: 9001, CharName: "Kho1", BagFree: 0, BoxFree: 10, BagMatchedQty: 80, BagMatchedSlots: 8,
	}, accs, cfg)
	recvAssign2 := hasEffect(eR, EffectSendTradeAssign, "r1")
	if recvAssign2 == nil || recvAssign2.Assign.PreAction != "store_items" {
		t.Fatalf("expected receiver round 2 pre_action=store_items on real BagFree=0, got %+v", recvAssign2)
	}

	// Round 2 completes, but Receiver's InventorySynced is dropped -> after 4s Tick() MUST emit EffectSendSyncInventory and recover!
	hub.OnTradeProgress("s1", socket.TradeProgressPayload{
		SessionID: recvAssign2.SessionID, Stage: "completed", ActualQty: 10,
		TransferredItems: []model.ItemCount{{ItemID: 457, Qty: 10}},
		GiverAfterBagQty: 10, GiverAfterBagSlots: 1, GiverBagFree: 11,
	}, accs, cfg)
	now = now.Add(5 * time.Second)
	effTick := hub.Tick(accs, cfg)
	if hasEffect(effTick, EffectSendSyncInventory, "r1") == nil {
		t.Fatalf("expected EffectSendSyncInventory safety nudge after 4s timeout")
	}
	if hasEffect(effTick, EffectSendTradeAssign, "s1") == nil {
		t.Fatalf("expected round 3 assign recovery after await-sync timeout")
	}
}

func TestAwaitingSyncDoesNotWakeBackupReceiverUnlessReallyFull(t *testing.T) {
	now := time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC)
	hub := NewHub(func() time.Time { return now })
	cfg := model.DefaultSettings()
	cfg.TargetItemIDs = []int{457}

	r1 := model.Account{ID: "r1", Username: "kho1", Role: model.RoleReceiver, Server: "sv7", Enabled: true}
	r2 := model.Account{ID: "r2", Username: "kho2_backup", Role: model.RoleReceiver, Server: "sv7", Enabled: true}
	s1 := model.Account{ID: "s1", Username: "send1", Role: model.RoleSender, Server: "sv7", Enabled: true}
	accs := []model.Account{r1, r2, s1}

	// Only r1 is awake; r2 is sleeping offline backup
	hub.OnInventorySynced(r1, socket.InventorySyncedPayload{CharID: 9101, CharName: "Kho1", BagFree: 10, BoxFree: 10}, accs, cfg)
	e1 := hub.OnInventorySynced(s1, socket.InventorySyncedPayload{CharID: 6101, CharName: "Send1", BagMatchedQty: 50, BagMatchedSlots: 2, BagFree: 5}, accs, cfg)
	ag1 := hasEffect(e1, EffectSendTradeAssign, "s1")
	if ag1 == nil || ag1.Assign.PartnerCharID != 9101 {
		t.Fatalf("expected assign to r1 (#9101), got %+v", ag1)
	}

	// Sender completes round 1 (20 left) while r1 is awaiting post-trade sync (~650ms) -> MUST NOT wake sleeping backup r2!
	e2 := hub.OnTradeProgress("s1", socket.TradeProgressPayload{
		SessionID: ag1.SessionID, Stage: "completed", ActualQty: 30,
		TransferredItems: []model.ItemCount{{ItemID: 457, Qty: 30}},
		GiverAfterBagQty: 20, GiverAfterBagSlots: 1, GiverBagFree: 6,
	}, accs, cfg)
	if hasEffect(e2, EffectWakeReceiver, "r2") != nil {
		t.Fatalf("MUST NOT wake backup receiver r2 while r1 is merely awaiting post-trade InventorySynced!")
	}

	// Now suppose r1 sends real InventorySynced reporting TRUE StorageFull (BagFree=0, BoxFree=0) -> NOW r2 backup MUST be woken!
	e3 := hub.OnInventorySynced(r1, socket.InventorySyncedPayload{
		CharID: 9101, CharName: "Kho1", BagFree: 0, BoxFree: 0, BagMatchedQty: 30, BagMatchedSlots: 1,
	}, accs, cfg)
	if hasEffect(e3, EffectMarkStorageFull, "r1") == nil {
		t.Fatalf("expected r1 marked really full")
	}
	if hasEffect(e3, EffectWakeReceiver, "r2") == nil {
		t.Fatalf("expected backup receiver r2 to be woken once r1 reports true StorageFull")
	}
}

func TestSyncAccountFlagsUnblocksOnlineReceiver(t *testing.T) {
	hub := NewHub(func() time.Time { return time.Now() })
	cfg := model.DefaultSettings()
	cfg.TargetItemIDs = []int{457}

	r1 := model.Account{ID: "r1", Username: "kho1", Role: model.RoleReceiver, Server: "sv7", Enabled: true, LockedCharID: 111}
	s1 := model.Account{ID: "s1", Username: "send1", Role: model.RoleSender, Server: "sv7", Enabled: true}
	accs := []model.Account{r1, s1}

	// Online with wrong CharID 222 -> mismatch blocks
	hub.OnInventorySynced(r1, socket.InventorySyncedPayload{CharID: 222, CharName: "KhoReal", BagFree: 10, BoxFree: 10}, accs, cfg)
	hub.OnInventorySynced(s1, socket.InventorySyncedPayload{CharID: 555, CharName: "Send1", BagMatchedQty: 5, BagMatchedSlots: 1, BagFree: 10}, accs, cfg)

	// User updates LockedCharID to 222 and calls SyncAccountFlags + Schedule -> must immediately unblock & assign!
	accs[0].LockedCharID = 222
	accs[0].CharIDMismatch = false
	hub.SyncAccountFlags(accs[0])
	effs := hub.Schedule(accs, cfg)
	ag := hasEffect(effs, EffectSendTradeAssign, "s1")
	if ag == nil || ag.Assign.PartnerCharID != 222 {
		t.Fatalf("expected unblocked receiver #222 to be assigned after SyncAccountFlags, got %+v", ag)
	}
}

func TestLateBoxSyncUpdatesSenderPreActionBeforeAssign(t *testing.T) {
	hub := NewHub(func() time.Time { return time.Now() })
	cfg := model.DefaultSettings()
	cfg.TargetItemIDs = []int{457}
	cfg.ScanBox = true

	r1 := model.Account{ID: "r1", Username: "kho1", Role: model.RoleReceiver, Server: "sv7", Enabled: true}
	s1 := model.Account{ID: "s1", Username: "send1", Role: model.RoleSender, Server: "sv7", Enabled: true}
	accs := []model.Account{r1, s1}

	// Sender initially syncs with BagMatchedQty=5, BoxMatchedQty=0 while Receiver is still waking up
	e1 := hub.OnInventorySynced(s1, socket.InventorySyncedPayload{CharID: 5001, CharName: "Send1", BagMatchedQty: 5, BagMatchedSlots: 1, BoxMatchedQty: 0, BagFree: 10}, accs, cfg)
	if hasEffect(e1, EffectWakeReceiver, "r1") == nil {
		t.Fatalf("expected receiver r1 wake effect")
	}

	// Late cmd -35 arrives on Sender reporting BoxMatchedQty=20 BEFORE Receiver finishes syncing!
	hub.OnInventorySynced(s1, socket.InventorySyncedPayload{CharID: 5001, CharName: "Send1", BagMatchedQty: 5, BagMatchedSlots: 1, BoxMatchedQty: 20, BoxMatchedSlots: 2, BagFree: 10}, accs, cfg)

	// Now Receiver finishes syncing -> Sender's trade_assign MUST carry pre_action="withdraw_items"!
	e2 := hub.OnInventorySynced(r1, socket.InventorySyncedPayload{CharID: 9001, CharName: "Kho1", BagFree: 10, BoxFree: 10}, accs, cfg)
	ag := hasEffect(e2, EffectSendTradeAssign, "s1")
	if ag == nil || ag.Assign.PreAction != "withdraw_items" {
		t.Fatalf("expected late box sync to upgrade SenderPreAction to withdraw_items, got %+v", ag)
	}
}
