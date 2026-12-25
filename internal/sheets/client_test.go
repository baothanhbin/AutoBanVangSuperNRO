package sheets

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"os"
	"path/filepath"
	"testing"
)

func TestOpenUsesLocalSheetConfig(t *testing.T) {
	dir := t.TempDir()
	key, err := rsa.GenerateKey(rand.Reader, 1024)
	if err != nil {
		t.Fatal(err)
	}
	privateKey := string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)}))
	creds, err := json.Marshal(map[string]string{"client_email": "test@example.com", "private_key": privateKey})
	if err != nil {
		t.Fatal(err)
	}
	keyPath := filepath.Join(dir, "credentials.json")
	configPath := filepath.Join(dir, "sheet-config.json")
	if err := os.WriteFile(keyPath, creds, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(configPath, []byte(`{"spreadsheet_id":"local-test-sheet"}`), 0600); err != nil {
		t.Fatal(err)
	}
	client, err := Open(keyPath, configPath)
	if err != nil {
		t.Fatal(err)
	}
	if client.spreadsheetID != "local-test-sheet" {
		t.Fatal("Sheet ID was not loaded from local config")
	}
	if err := os.WriteFile(configPath, []byte(`{"spreadsheet_id":"invalid/id"}`), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(keyPath, configPath); err == nil {
		t.Fatal("invalid Sheet ID accepted")
	}
}
