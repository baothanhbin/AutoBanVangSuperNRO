package manager

import (
	"testing"

	"auto-gom-vp/internal/model"
	"auto-gom-vp/internal/socket"
	"auto-gom-vp/internal/store"
)

func TestEffectiveRadaTradeLimit(t *testing.T) {
	cases := []struct {
		name    string
		goal    int
		traded  int
		perTurn int
		want    int
	}{
		{"last turn", 35, 30, 16, 5},
		{"normal turn", 35, 10, 16, 16},
		{"at goal", 35, 35, 16, 0},
		{"past goal", 35, 36, 16, 0},
		{"unlimited", 0, 30, 16, 16},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := effectiveRadaTradeLimit(model.Settings{RadaTradeGoal: tc.goal, RadaPerTrade: tc.perTurn}, tc.traded)
			if got != tc.want {
				t.Fatalf("got trade limit %d, want %d", got, tc.want)
			}
		})
	}
}

func TestManagerApplyAutoLockAndMismatch(t *testing.T) {
	dir := t.TempDir()
	st, err := store.New(dir)
	if err != nil {
		t.Fatal(err)
	}
	recv, err := st.UpsertAccount(model.Account{
		Username: "kho_main", Password: "123", Role: model.RoleReceiver, Server: "sv7", Enabled: true,
	})
	if err != nil {
		t.Fatal(err)
	}

	mgr := New(st, dir, nil)
	defer mgr.cancel()

	// First sync auto-locks CharID #555444
	mgr.onInventorySynced(recv.ID, socket.InventorySyncedPayload{
		CharID: 555444, CharName: "KhoBoss", BagFree: 15, BoxFree: 20,
	})
	got, ok := st.GetAccountByID(recv.ID)
	if !ok || got.LockedCharID != 555444 || got.CharIDMismatch {
		t.Fatalf("expected auto-locked CharID 555444, got %+v", got)
	}

	// Second sync with WRONG CharID #666777 triggers hard mismatch flag
	mgr.onInventorySynced(recv.ID, socket.InventorySyncedPayload{
		CharID: 666777, CharName: "FakeChar", BagFree: 15, BoxFree: 20,
	})
	got2, _ := st.GetAccountByID(recv.ID)
	if !got2.CharIDMismatch {
		t.Fatalf("expected CharIDMismatch=true when live CharID != LockedCharID")
	}
}

func TestInventoryScanWaitsForBoxAndPersistsRada(t *testing.T) {
	dir := t.TempDir()
	st, err := store.New(dir)
	if err != nil {
		t.Fatal(err)
	}
	acc, err := st.UpsertAccount(model.Account{Username: "sender", Password: "secret", Role: model.RoleSender, Server: "super3"})
	if err != nil {
		t.Fatal(err)
	}
	mgr := New(st, dir, nil)
	defer mgr.cancel()
	mgr.scanAccounts[acc.ID] = true
	inv := socket.InventorySyncedPayload{CharID: 123, BagMatchedQty: 4, BoxMatchedQty: 7, MatchedItems: []model.ItemCount{{ItemID: 281, Qty: 11}}}
	mgr.onInventorySynced(acc.ID, inv)
	before, _ := st.GetAccountByID(acc.ID)
	if before.LastInventorySync != 0 {
		t.Fatal("saved incomplete box snapshot")
	}
	inv.BoxReady = true
	mgr.onInventorySynced(acc.ID, inv)
	after, _ := st.GetAccountByID(acc.ID)
	if after.LastInventorySync == 0 || after.BagMatchedQty != 4 || after.BoxMatchedQty != 7 || len(after.LastInventoryTargetIDs) != 1 || after.LastInventoryTargetIDs[0] != 281 {
		t.Fatalf("bad persisted scan: %+v", after)
	}
}

func TestAutoGoalPausesEveryRunningAccountAndKeepsManualPause(t *testing.T) {
	dir := t.TempDir()
	st, err := store.New(dir)
	if err != nil {
		t.Fatal(err)
	}
	first, err := st.UpsertAccount(model.Account{Username: "first", Role: model.RoleSender, Server: "sv1"})
	if err != nil {
		t.Fatal(err)
	}
	second, err := st.UpsertAccount(model.Account{Username: "second", Role: model.RoleSender, Server: "sv1"})
	if err != nil {
		t.Fatal(err)
	}
	cfg := st.GetSettings()
	cfg.RadaTradeGoal = 5
	cfg.PartnerName = "receiver"
	if _, err := st.SaveSettings(cfg); err != nil {
		t.Fatal(err)
	}
	mgr := New(st, dir, nil)
	defer mgr.cancel()
	mgr.runtimes[first.ID] = &model.AccountRuntime{AccountID: first.ID, Running: true}
	mgr.runtimes[second.ID] = &model.AccountRuntime{AccountID: second.ID, Running: true}
	if err := mgr.SetAutoPaused(first.ID, true); err != nil {
		t.Fatal(err)
	}
	mgr.onTradeProgress(second.ID, socket.TradeProgressPayload{Stage: "completed", SessionID: "trade", ActualQty: 5, PartnerCharID: 123, TransferredItems: []model.ItemCount{{ItemID: 281, Qty: 5}}})
	if st.CountTradedRada() != 5 {
		t.Fatal("completed trade was not counted")
	}
	if !mgr.runtimes[first.ID].AutoPaused || !mgr.runtimes[second.ID].GoalAutoPaused {
		t.Fatal("goal did not pause both accounts")
	}
	if err := mgr.SetAutoPaused(second.ID, false); err == nil {
		t.Fatal("resumed auto after reaching goal")
	}
	if err := st.ResetRadaCounter(); err != nil {
		t.Fatal(err)
	}
	mgr.RefreshAutoControl()
	if !mgr.runtimes[first.ID].AutoPaused || mgr.runtimes[second.ID].AutoPaused {
		t.Fatal("reset did not preserve manual pause and release goal pause")
	}
}
