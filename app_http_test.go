package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"auto-gom-vp/internal/model"
	"auto-gom-vp/internal/store"
)

func TestTradeFormSettingsReachClient(t *testing.T) {
	dir := t.TempDir()
	st, err := store.New(dir)
	if err != nil {
		t.Fatal(err)
	}
	probe, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := probe.Addr().(*net.TCPAddr).Port
	probe.Close()
	cfg := st.GetSettings()
	cfg.SocketPort = port
	if _, err := st.SaveSettings(cfg); err != nil {
		t.Fatal(err)
	}
	app := NewApp(st, dir, nil)
	if err := app.Start(); err != nil {
		t.Fatal(err)
	}
	defer app.Shutdown()
	h := app.BuildHandler()

	body := []byte(`{"target_item_ids":[281],"rada_per_trade":7,"meet_map_id":0,"meet_zone_id":9,"partner_name":"NguoiNhan","scan_box":true}`)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/settings/save", bytes.NewReader(body)))
	if rec.Code != 200 {
		t.Fatalf("save: %d %s", rec.Code, rec.Body.String())
	}
	got := st.GetSettings()
	if len(got.TargetItemIDs) != 1 || got.TargetItemIDs[0] != 281 || got.RadaPerTrade != 7 || got.MeetMapID != 0 || got.MeetZoneID != 9 || got.PartnerName != "NguoiNhan" {
		t.Fatalf("saved form settings: %+v", got)
	}

	_, err = st.UpsertAccount(model.Account{Username: "sender", Password: "pass", Role: model.RoleSender, Server: "sv7", Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	account := st.GetAccounts()[0]
	conn, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", port), 2*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(3 * time.Second))
	fmt.Fprintf(conn, `{"type":"hello","account_id":%q,"username":"sender","role":"sender","pid":101}`+"\n", account.ID)
	line, err := bufio.NewReader(conn).ReadBytes('\n')
	if err != nil {
		t.Fatal(err)
	}
	var cmd struct {
		Cmd  string `json:"cmd"`
		Data struct {
			Settings struct {
				TargetItemIDs []int  `json:"target_item_ids"`
				RadaPerTrade  int    `json:"rada_per_trade"`
				MeetMapID     int    `json:"meet_map_id"`
				MeetZoneID    int    `json:"meet_zone_id"`
				PartnerName   string `json:"partner_name"`
			} `json:"settings"`
		} `json:"data"`
	}
	if err := json.Unmarshal(line, &cmd); err != nil {
		t.Fatal(err)
	}
	if cmd.Cmd != "config_sync" || len(cmd.Data.Settings.TargetItemIDs) != 1 || cmd.Data.Settings.TargetItemIDs[0] != 281 || cmd.Data.Settings.RadaPerTrade != 7 || cmd.Data.Settings.MeetMapID != 0 || cmd.Data.Settings.MeetZoneID != 9 || cmd.Data.Settings.PartnerName != "NguoiNhan" {
		t.Fatalf("client config_sync: %s", line)
	}
	fmt.Fprintf(conn, `{"type":"trade_progress","account_id":%q,"username":"sender","payload":{"session_id":"local-1","stage":"locked","actual_qty":4,"partner_char_id":12345}}`+"\n", account.ID)
	time.Sleep(30 * time.Millisecond)
	if len(st.GetHistory(10)) != 0 {
		t.Fatal("locked trade must not appear in history")
	}
	fmt.Fprintf(conn, `{"type":"trade_progress","account_id":%q,"username":"sender","payload":{"session_id":"local-1","stage":"completed","actual_qty":4,"partner_char_id":12345,"transferred_items":[{"item_id":281,"qty":4}]}}`+"\n", account.ID)
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) && len(st.GetHistory(10)) == 0 {
		time.Sleep(10 * time.Millisecond)
	}
	history := st.GetHistory(10)
	if len(history) != 1 || history[0].ReceiverName != "NguoiNhan" || history[0].ReceiverCharID != 12345 || history[0].TotalQty != 4 || len(history[0].Items) != 1 || history[0].Items[0].ItemID != 281 {
		t.Fatalf("trade history: %+v", history)
	}
}
