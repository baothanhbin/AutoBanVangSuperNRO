package store

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"auto-gom-vp/internal/model"
)

func TestParseTargetItemIDs(t *testing.T) {
	got := ParseTargetItemIDs("457, 14-16; 457 380\n933-934, bad, -1, 99999")
	want := []int{14, 15, 16, 380, 457, 933, 934}
	if len(got) != len(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("idx %d: got %d, want %d", i, got[i], want[i])
		}
	}
}

func TestVaultEncryptAndReload(t *testing.T) {
	dir := t.TempDir()
	st, err := New(dir)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	acc, err := st.UpsertAccount(model.Account{
		Username:     "kho01@gmail.com",
		Password:     "SecretPass!123",
		Role:         model.RoleReceiver,
		Server:       "7",
		LockedCharID: 1234567,
	})
	if err != nil {
		t.Fatalf("UpsertAccount: %v", err)
	}
	if acc.Server != "sv7" || acc.Role != model.RoleReceiver || acc.LockedCharID != 1234567 {
		t.Fatalf("unexpected normalized account: %+v", acc)
	}

	raw, err := os.ReadFile(filepath.Join(dir, "accounts.json"))
	if err != nil {
		t.Fatalf("ReadFile accounts.json: %v", err)
	}
	if strings.Contains(string(raw), "SecretPass!123") {
		t.Fatalf("plaintext password leaked to disk!")
	}

	st2, err := New(dir)
	if err != nil {
		t.Fatalf("reload New: %v", err)
	}
	got, ok := st2.GetAccountByID(acc.ID)
	if !ok || got.Password != "SecretPass!123" || got.LockedCharID != 1234567 {
		t.Fatalf("reloaded account mismatch: %+v", got)
	}
}

func TestRadaTradeCounterAcrossAccountsAndReset(t *testing.T) {
	st, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	now := model.NowMillis()
	for _, rec := range []model.TradeHistoryRecord{
		{ID: "a", GiverID: "acc-a", Timestamp: now - 2, Status: "success", Items: []model.ItemCount{{ItemID: 281, Qty: 16}, {ItemID: 381, Qty: 3}}},
		{ID: "b", GiverID: "acc-b", Timestamp: now - 1, Status: "success", Items: []model.ItemCount{{ItemID: 281, Qty: 12}}},
		{ID: "cancel", GiverID: "acc-c", Timestamp: now, Status: "cancelled", Items: []model.ItemCount{{ItemID: 281, Qty: 4}}},
	} {
		if err := st.AppendHistory(rec); err != nil {
			t.Fatal(err)
		}
	}
	if got := st.CountTradedRada(); got != 28 {
		t.Fatalf("got %d rada, want 28", got)
	}
	if err := st.ResetRadaCounter(); err != nil {
		t.Fatal(err)
	}
	if got := st.CountTradedRada(); got != 0 {
		t.Fatalf("reset counter = %d, want 0", got)
	}
	if len(st.GetHistory(0)) != 3 {
		t.Fatal("reset deleted trade history")
	}
	if err := st.AppendHistory(model.TradeHistoryRecord{ID: "after", Timestamp: st.GetSettings().RadaCountResetAt + 1, Status: "success", Items: []model.ItemCount{{ItemID: 281, Qty: 5}}}); err != nil {
		t.Fatal(err)
	}
	if got := st.CountTradedRada(); got != 5 {
		t.Fatalf("counter after reset = %d, want 5", got)
	}
}

func TestExportHistoryCSV(t *testing.T) {
	st, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	_ = st.AppendHistory(model.TradeHistoryRecord{
		ID:             "hist_1",
		Server:         "sv7",
		GiverName:      "sender1",
		GiverCharID:    111,
		ReceiverName:   "kho1",
		ReceiverCharID: 999,
		Items:          []model.ItemCount{{ItemID: 457, Name: "Thoi Vang", Qty: 50}},
		TotalQty:       50,
		MeetMapID:      5,
		MeetZoneID:     4,
		Status:         "success",
	})
	csvBytes, err := st.ExportHistoryCSV()
	if err != nil {
		t.Fatal(err)
	}
	s := string(csvBytes)
	if !strings.Contains(s, "999") || !strings.Contains(s, "ID 457") || !strings.Contains(s, "sender1") {
		t.Fatalf("unexpected csv: %s", s)
	}
}

func TestDeleteHistoryOneRecord(t *testing.T) {
	st, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	_ = st.AppendHistory(model.TradeHistoryRecord{ID: "first", Status: "success"})
	_ = st.AppendHistory(model.TradeHistoryRecord{ID: "second", Status: "success"})
	deleted, err := st.DeleteHistory("first")
	if err != nil || !deleted {
		t.Fatalf("delete failed: %v, %v", deleted, err)
	}
	got := st.GetHistory(0)
	if len(got) != 1 || got[0].ID != "second" {
		t.Fatalf("unexpected history: %+v", got)
	}
	reloaded, err := New(st.dir)
	if err != nil {
		t.Fatal(err)
	}
	if got := reloaded.GetHistory(0); len(got) != 1 || got[0].ID != "second" {
		t.Fatalf("deletion not persisted: %+v", got)
	}
}

func TestUpsertPreservesLockedCharIDOnReimport(t *testing.T) {
	st, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	acc, err := st.UpsertAccount(model.Account{
		Username: "kho1", Password: "p1", Role: model.RoleReceiver, Server: "sv7", LockedCharID: 888777, CharID: 888777, CharName: "KhoA",
	})
	if err != nil {
		t.Fatal(err)
	}
	// Re-import same username+server with updated password & LockedCharID=0 -> MUST keep 888777!
	acc2, err := st.UpsertAccount(model.Account{
		Username: "kho1", Password: "p2", Role: model.RoleReceiver, Server: "sv7", LockedCharID: 0,
	})
	if err != nil {
		t.Fatal(err)
	}
	if acc2.ID != acc.ID || acc2.LockedCharID != 888777 || acc2.CharID != 888777 || acc2.Password != "p2" {
		t.Fatalf("reimport wiped locked char data: %+v", acc2)
	}
}
