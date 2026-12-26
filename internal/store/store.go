package store

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"auto-gom-vp/internal/model"
)

const (
	maxHistoryRecords = 2000
	vaultPrefix       = "enc:v1:"
)

// Store quản lý toàn bộ dữ liệu bền vững (tài khoản mã hóa AES-256-GCM, cài đặt, proxy, server, lịch sử gom).
type Store struct {
	mu       sync.RWMutex
	dir      string
	vaultKey []byte

	Accounts []model.Account            `json:"accounts"`
	Settings model.Settings             `json:"settings"`
	Proxies  []model.ProxyItem          `json:"proxies"`
	Servers  []model.ServerConfig       `json:"servers"`
	History  []model.TradeHistoryRecord `json:"history"`
}

// New mở hoặc khởi tạo thư mục data/ kèm khóa mã hóa AES-256 cục bộ.
func New(dir string) (*Store, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	key, err := loadOrCreateVaultKey(filepath.Join(dir, ".vault.key"))
	if err != nil {
		return nil, err
	}
	s := &Store{
		dir:      dir,
		vaultKey: key,
		Settings: model.DefaultSettings(),
		Servers:  DefaultOfficialServers(),
	}
	s.loadAll()
	return s, nil
}

func loadOrCreateVaultKey(path string) ([]byte, error) {
	if raw, err := os.ReadFile(path); err == nil {
		dec, err2 := base64.StdEncoding.DecodeString(strings.TrimSpace(string(raw)))
		if err2 == nil && len(dec) == 32 {
			return dec, nil
		}
	}
	key := make([]byte, 32)
	if _, err := io.ReadFull(rand.Reader, key); err != nil {
		return nil, err
	}
	enc := base64.StdEncoding.EncodeToString(key)
	if err := atomicWriteFile(path, []byte(enc), 0o600); err != nil {
		return nil, err
	}
	return key, nil
}

func (s *Store) encrypt(plain string) (string, error) {
	if plain == "" {
		return "", nil
	}
	blk, err := aes.NewCipher(s.vaultKey)
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(blk)
	if err != nil {
		return "", err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return "", err
	}
	ct := gcm.Seal(nonce, nonce, []byte(plain), nil)
	return vaultPrefix + base64.StdEncoding.EncodeToString(ct), nil
}

func (s *Store) decrypt(enc string) (string, error) {
	if enc == "" {
		return "", nil
	}
	if !strings.HasPrefix(enc, vaultPrefix) {
		return enc, nil
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(enc, vaultPrefix))
	if err != nil {
		return "", err
	}
	blk, err := aes.NewCipher(s.vaultKey)
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(blk)
	if err != nil {
		return "", err
	}
	ns := gcm.NonceSize()
	if len(raw) < ns {
		return "", errors.New("ciphertext quá ngắn")
	}
	pt, err := gcm.Open(nil, raw[:ns], raw[ns:], nil)
	if err != nil {
		return "", err
	}
	return string(pt), nil
}

func atomicWriteFile(path string, data []byte, perm os.FileMode) error {
	tmp := fmt.Sprintf("%s.tmp.%d", path, time.Now().UnixNano())
	if err := os.WriteFile(tmp, data, perm); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(path)
		if err2 := os.Rename(tmp, path); err2 != nil {
			_ = os.Remove(tmp)
			return err2
		}
	}
	return nil
}

func (s *Store) loadAll() {
	s.mu.Lock()
	defer s.mu.Unlock()

	if raw, err := os.ReadFile(filepath.Join(s.dir, "settings.json")); err == nil {
		var cfg model.Settings
		if json.Unmarshal(raw, &cfg) == nil {
			s.Settings = NormalizeSettings(cfg)
		}
	}
	if raw, err := os.ReadFile(filepath.Join(s.dir, "servers.json")); err == nil {
		var svs []model.ServerConfig
		if json.Unmarshal(raw, &svs) == nil && len(svs) > 0 {
			s.Servers = svs
		}
	}
	if s.syncOfficialServersLocked() {
		_ = s.saveJSONLocked("servers.json", s.Servers)
	}
	if raw, err := os.ReadFile(filepath.Join(s.dir, "proxies.json")); err == nil {
		var ps []model.ProxyItem
		if json.Unmarshal(raw, &ps) == nil {
			s.Proxies = ps
		}
	}
	if raw, err := os.ReadFile(filepath.Join(s.dir, "accounts.json")); err == nil {
		var accs []model.Account
		if json.Unmarshal(raw, &accs) == nil {
			for i := range accs {
				accs[i] = NormalizeAccount(accs[i])
				if accs[i].PasswordEnc != "" {
					if pt, err2 := s.decrypt(accs[i].PasswordEnc); err2 == nil {
						accs[i].Password = pt
					}
				}
			}
			s.Accounts = accs
		}
	}
	if raw, err := os.ReadFile(filepath.Join(s.dir, "history.json")); err == nil {
		var hist []model.TradeHistoryRecord
		if json.Unmarshal(raw, &hist) == nil {
			if len(hist) > maxHistoryRecords {
				hist = hist[:maxHistoryRecords]
			}
			s.History = hist
		}
	}
}

func (s *Store) saveJSONLocked(name string, v interface{}) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return atomicWriteFile(filepath.Join(s.dir, name), b, 0o600)
}

func (s *Store) saveAccountsLocked() error {
	disk := make([]model.Account, len(s.Accounts))
	for i, a := range s.Accounts {
		cp := a
		if cp.Password != "" {
			if enc, err := s.encrypt(cp.Password); err == nil {
				cp.PasswordEnc = enc
			}
		}
		cp.Password = ""
		disk[i] = cp
	}
	return s.saveJSONLocked("accounts.json", disk)
}

// GetSettings trả bản sao cấu hình hiện tại.
func (s *Store) GetSettings() model.Settings {
	s.mu.RLock()
	defer s.mu.RUnlock()
	cp := s.Settings
	cp.TargetItemIDs = append([]int(nil), s.Settings.TargetItemIDs...)
	return cp
}

// SaveSettings chuẩn hóa & lưu cấu hình mới xuống settings.json.
func (s *Store) SaveSettings(cfg model.Settings) (model.Settings, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	cfg = NormalizeSettings(cfg)
	s.Settings = cfg
	return cfg, s.saveJSONLocked("settings.json", cfg)
}

// GetHistory trả bản sao lịch sử gom đồ (mới nhất trước).
func (s *Store) GetHistory(limit int) []model.TradeHistoryRecord {
	s.mu.RLock()
	defer s.mu.RUnlock()
	n := len(s.History)
	if limit > 0 && limit < n {
		n = limit
	}
	out := make([]model.TradeHistoryRecord, n)
	copy(out, s.History[:n])
	return out
}

// CountTradedRada đếm rada ID 281 đã giao dịch thành công từ mốc reset, trên mọi tài khoản.
func (s *Store) CountTradedRada() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	total := 0
	for _, rec := range s.History {
		if rec.Status != "success" || rec.Timestamp <= s.Settings.RadaCountResetAt {
			continue
		}
		for _, item := range rec.Items {
			if item.ItemID == model.RadaItemID && item.Qty > 0 {
				total += item.Qty
			}
		}
	}
	return total
}

// ResetRadaCounter giữ nguyên lịch sử và chỉ đặt mốc tính mới.
func (s *Store) ResetRadaCounter() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.Settings.RadaCountResetAt = model.NowMillis()
	return s.saveJSONLocked("settings.json", s.Settings)
}

// AppendHistory thêm 1 bản ghi giao dịch vào đầu danh sách lịch sử (ring buffer 2000 bản ghi).
func (s *Store) AppendHistory(rec model.TradeHistoryRecord) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if rec.Timestamp == 0 {
		rec.Timestamp = model.NowMillis()
	}
	s.History = append([]model.TradeHistoryRecord{rec}, s.History...)
	if len(s.History) > maxHistoryRecords {
		s.History = s.History[:maxHistoryRecords]
	}
	return s.saveJSONLocked("history.json", s.History)
}

// ClearHistory xóa toàn bộ lịch sử giao dịch.
func (s *Store) ClearHistory() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.History = nil
	return s.saveJSONLocked("history.json", []model.TradeHistoryRecord{})
}

// DeleteHistory xóa đúng một bản ghi theo ID.
func (s *Store) DeleteHistory(id string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, rec := range s.History {
		if rec.ID != id {
			continue
		}
		s.History = append(s.History[:i], s.History[i+1:]...)
		return true, s.saveJSONLocked("history.json", s.History)
	}
	return false, nil
}

// ExportHistoryCSV xuất lịch sử gom vật phẩm ra UTF-8 BOM CSV mở thẳng bằng Excel không lỗi font.
func (s *Store) ExportHistoryCSV() ([]byte, error) {
	s.mu.RLock()
	recs := make([]model.TradeHistoryRecord, len(s.History))
	copy(recs, s.History)
	s.mu.RUnlock()

	var buf bytes.Buffer
	buf.Write([]byte{0xEF, 0xBB, 0xBF}) // UTF-8 BOM for Excel
	w := csv.NewWriter(&buf)
	_ = w.Write([]string{
		"ThoiGian", "Server", "AccChuyen", "CharID_Chuyen",
		"AccNhan", "CharID_Nhan", "ChiTietVatPham", "TongSL",
		"Map", "Khu", "TrangThai", "GhiChu",
	})
	for _, r := range recs {
		ts := time.UnixMilli(r.Timestamp).Format("2006-01-02 15:04:05")
		parts := make([]string, 0, len(r.Items))
		for _, it := range r.Items {
			label := fmt.Sprintf("ID %d", it.ItemID)
			if it.Name != "" {
				label = fmt.Sprintf("%s (ID %d)", it.Name, it.ItemID)
			}
			parts = append(parts, fmt.Sprintf("%s x%d", label, it.Qty))
		}
		_ = w.Write([]string{
			ts,
			r.Server,
			r.GiverName,
			strconv.Itoa(r.GiverCharID),
			r.ReceiverName,
			strconv.Itoa(r.ReceiverCharID),
			strings.Join(parts, "; "),
			strconv.Itoa(r.TotalQty),
			strconv.Itoa(r.MeetMapID),
			strconv.Itoa(r.MeetZoneID),
			r.Status,
			r.Note,
		})
	}
	w.Flush()
	return buf.Bytes(), w.Error()
}
