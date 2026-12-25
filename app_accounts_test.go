package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"auto-gom-vp/internal/store"
)

func TestImportSharedAccounts(t *testing.T) {
	dir := t.TempDir()
	st, err := store.New(dir)
	if err != nil {
		t.Fatal(err)
	}
	a := &App{store: st, sseSubs: make(map[chan struct{}]struct{})}
	password := "example shared password"
	req := ImportSharedAccountsRequest{
		Raw:      "| first@example.com |\r\n| --------------- |\r\nsecond@example.com\nFIRST@example.com",
		Password: password,
		Server:   "sv3",
	}
	count, err := a.ImportSharedAccounts(req)
	if err != nil || count != 2 {
		t.Fatalf("import count=%d, err=%v", count, err)
	}
	accounts := st.GetAccounts()
	if len(accounts) != 2 {
		t.Fatalf("got %d accounts, want 2", len(accounts))
	}
	for _, acc := range accounts {
		if acc.Password != password || acc.Server != "sv3" || acc.Role != "sender" {
			t.Fatalf("account import mismatch for %s", acc.Username)
		}
	}
	raw, err := os.ReadFile(filepath.Join(dir, "accounts.json"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), password) {
		t.Fatal("shared password saved as plaintext")
	}

	bad := req
	bad.Raw = "third@example.com\ninvalid account"
	if count, err := a.ImportSharedAccounts(bad); err == nil || count != 0 {
		t.Fatalf("invalid list should add nothing: count=%d, err=%v", count, err)
	}
	if len(st.GetAccounts()) != 2 {
		t.Fatal("invalid list changed accounts")
	}
}
