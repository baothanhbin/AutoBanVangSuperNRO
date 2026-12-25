package manager

import (
	"testing"

	"auto-gom-vp/internal/model"
	"auto-gom-vp/internal/socket"
	"auto-gom-vp/internal/store"
)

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
