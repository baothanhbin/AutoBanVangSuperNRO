package sheets

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"auto-gom-vp/internal/model"
	"auto-gom-vp/internal/store"
)

const historyTab = "'Lịch sử giao dịch'!A:K"

var historyHeader = []interface{}{"ID", "Thời gian", "Tài khoản gửi", "Người nhận", "ID vật phẩm", "Số lượng", "Máy chủ", "Account ID", "CharID người nhận", "Chi tiết vật phẩm", "Trạng thái"}

func cell(row []interface{}, i int) string {
	if i >= len(row) || row[i] == nil {
		return ""
	}
	return strings.TrimSpace(fmt.Sprint(row[i]))
}

func historyRow(rec model.TradeHistoryRecord) []interface{} {
	items, _ := json.Marshal(rec.Items)
	ids := make([]string, 0, len(rec.Items))
	for _, it := range rec.Items {
		ids = append(ids, strconv.Itoa(it.ItemID))
	}
	return []interface{}{rec.ID, time.UnixMilli(rec.Timestamp).Format(time.RFC3339), rec.GiverName, rec.ReceiverName, strings.Join(ids, ","), rec.TotalQty, rec.Server, rec.GiverID, rec.ReceiverCharID, string(items), rec.Status}
}

func parseHistory(row []interface{}) (model.TradeHistoryRecord, bool) {
	id := cell(row, 0)
	if id == "" || id == "ID" {
		return model.TradeHistoryRecord{}, false
	}
	t, err := time.Parse(time.RFC3339, cell(row, 1))
	if err != nil {
		return model.TradeHistoryRecord{}, false
	}
	qty, _ := strconv.Atoi(cell(row, 5))
	charID, _ := strconv.Atoi(cell(row, 8))
	var items []model.ItemCount
	_ = json.Unmarshal([]byte(cell(row, 9)), &items)
	return model.TradeHistoryRecord{ID: id, Timestamp: t.UnixMilli(), GiverName: cell(row, 2), ReceiverName: cell(row, 3), TotalQty: qty, Server: cell(row, 6), GiverID: cell(row, 7), ReceiverCharID: charID, Items: items, Status: cell(row, 10)}, true
}

// SyncHistory tải lịch sử Sheet trước khi giao diện mở, rồi bổ sung các giao dịch chỉ có trên máy này.
func (c *Client) SyncHistory(ctx context.Context, st *store.Store) error {
	rows, err := c.Get(ctx, historyTab)
	if err != nil {
		return err
	}
	if len(rows) == 0 {
		if err = c.Update(ctx, "'Lịch sử giao dịch'!A1:K1", [][]interface{}{historyHeader}); err != nil {
			return err
		}
	}
	remote := make(map[string]bool)
	for _, row := range rows {
		rec, ok := parseHistory(row)
		if !ok {
			continue
		}
		remote[rec.ID] = true
		found := false
		for _, local := range st.GetHistory(0) {
			if local.ID == rec.ID {
				found = true
				break
			}
		}
		if !found {
			if err = st.AppendHistory(rec); err != nil {
				return err
			}
		}
	}
	for _, local := range st.GetHistory(0) {
		if remote[local.ID] || local.Status != "success" {
			continue
		}
		if err = c.AppendTrade(ctx, local); err != nil {
			return err
		}
	}
	return nil
}

func (c *Client) AppendTrade(ctx context.Context, rec model.TradeHistoryRecord) error {
	return c.Append(ctx, historyTab, [][]interface{}{historyRow(rec)})
}

// UpdateRada tìm tài khoản ở cột B tab Acc và cập nhật đúng ô cột D.
func (c *Client) UpdateRada(ctx context.Context, username string, qty int) error {
	rows, err := c.Get(ctx, "'Acc'!B1:D1000")
	if err != nil {
		return err
	}
	matched := 0
	for i, row := range rows {
		if !strings.EqualFold(cell(row, 0), strings.TrimSpace(username)) {
			continue
		}
		if err = c.Update(ctx, fmt.Sprintf("'Acc'!D%d", i+1), [][]interface{}{{qty}}); err != nil {
			return err
		}
		matched++
	}
	if matched == 0 {
		return fmt.Errorf("không tìm thấy tài khoản trong cột B tab Acc")
	}
	return nil
}

func CountRada(items []model.ItemCount) int {
	for _, it := range items {
		if it.ItemID == model.RadaItemID {
			return it.Qty
		}
	}
	return 0
}

func (c *Client) DeleteTrade(ctx context.Context, id string) error {
	rows, err := c.Get(ctx, "'Lịch sử giao dịch'!A1:A")
	if err != nil {
		return err
	}
	for i, row := range rows {
		if cell(row, 0) == id {
			return c.Clear(ctx, fmt.Sprintf("'Lịch sử giao dịch'!A%d:K%d", i+1, i+1))
		}
	}
	return nil
}

func (c *Client) ClearTrades(ctx context.Context) error {
	return c.Clear(ctx, "'Lịch sử giao dịch'!A2:K")
}
