package sheets

import (
	"auto-gom-vp/internal/model"
	"testing"
)

func TestHistoryRowRoundTrip(t *testing.T) {
	want := model.TradeHistoryRecord{ID: "trade-1", Timestamp: 1730000000000, GiverName: "sender", ReceiverName: "recipient", TotalQty: 16, Server: "super3", GiverID: "acc-1", ReceiverCharID: 123, Items: []model.ItemCount{{ItemID: 281, Qty: 16}}, Status: "success"}
	got, ok := parseHistory(historyRow(want))
	if !ok || got.ID != want.ID || got.Timestamp != want.Timestamp || got.TotalQty != 16 || got.ReceiverCharID != 123 || len(got.Items) != 1 || got.Items[0].ItemID != 281 {
		t.Fatalf("history round trip failed: %+v", got)
	}
}

func TestCountRada(t *testing.T) {
	if CountRada([]model.ItemCount{{ItemID: 123, Qty: 8}, {ItemID: 281, Qty: 19}}) != 19 {
		t.Fatal("wrong Rada quantity")
	}
}
