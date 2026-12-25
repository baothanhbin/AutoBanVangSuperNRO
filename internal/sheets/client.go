package sheets

import (
	"bytes"
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"
)

type credentials struct {
	Email      string `json:"client_email"`
	PrivateKey string `json:"private_key"`
	TokenURI   string `json:"token_uri"`
}

type Client struct {
	creds         credentials
	spreadsheetID string
	key           *rsa.PrivateKey
	http          *http.Client
	mu            sync.Mutex
	token         string
	expires       time.Time
}

func Open(path, configPath string) (*Client, error) {
	configRaw, err := os.ReadFile(configPath)
	if err != nil {
		return nil, fmt.Errorf("đọc cấu hình Sheet: %w", err)
	}
	var config struct {
		SpreadsheetID string `json:"spreadsheet_id"`
	}
	if err := json.Unmarshal(configRaw, &config); err != nil {
		return nil, fmt.Errorf("cấu hình Sheet không hợp lệ: %w", err)
	}
	if config.SpreadsheetID == "" || strings.Trim(config.SpreadsheetID, "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789_-") != "" {
		return nil, fmt.Errorf("spreadsheet_id không hợp lệ trong cấu hình Sheet")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var cr credentials
	if err = json.Unmarshal(raw, &cr); err != nil {
		return nil, err
	}
	if cr.Email == "" || cr.PrivateKey == "" {
		return nil, fmt.Errorf("service account JSON thiếu email hoặc private_key")
	}
	if cr.TokenURI == "" {
		cr.TokenURI = "https://oauth2.googleapis.com/token"
	}
	if cr.TokenURI != "https://oauth2.googleapis.com/token" {
		return nil, fmt.Errorf("token_uri không phải Google OAuth")
	}
	block, _ := pem.Decode([]byte(cr.PrivateKey))
	if block == nil {
		return nil, fmt.Errorf("private_key không hợp lệ")
	}
	var key *rsa.PrivateKey
	if parsed, e := x509.ParsePKCS8PrivateKey(block.Bytes); e == nil {
		key, _ = parsed.(*rsa.PrivateKey)
	}
	if key == nil {
		key, err = x509.ParsePKCS1PrivateKey(block.Bytes)
		if err != nil {
			return nil, err
		}
	}
	return &Client{creds: cr, spreadsheetID: config.SpreadsheetID, key: key, http: &http.Client{Timeout: 12 * time.Second}}, nil
}

func (c *Client) accessToken(ctx context.Context) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.token != "" && time.Until(c.expires) > time.Minute {
		return c.token, nil
	}
	now := time.Now().Unix()
	encode := base64.RawURLEncoding.EncodeToString
	h, _ := json.Marshal(map[string]string{"alg": "RS256", "typ": "JWT"})
	p, _ := json.Marshal(map[string]interface{}{"iss": c.creds.Email, "scope": "https://www.googleapis.com/auth/spreadsheets", "aud": c.creds.TokenURI, "iat": now, "exp": now + 3600})
	unsigned := encode(h) + "." + encode(p)
	digest := sha256.Sum256([]byte(unsigned))
	sig, err := rsa.SignPKCS1v15(rand.Reader, c.key, crypto.SHA256, digest[:])
	if err != nil {
		return "", err
	}
	form := url.Values{"grant_type": {"urn:ietf:params:oauth:grant-type:jwt-bearer"}, "assertion": {unsigned + "." + encode(sig)}}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.creds.TokenURI, strings.NewReader(form.Encode()))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := c.http.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return "", fmt.Errorf("Google OAuth HTTP %d", resp.StatusCode)
	}
	var result struct {
		AccessToken string `json:"access_token"`
		ExpiresIn   int    `json:"expires_in"`
	}
	if err = json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&result); err != nil {
		return "", err
	}
	if result.AccessToken == "" {
		return "", fmt.Errorf("Google OAuth không trả token")
	}
	c.token = result.AccessToken
	c.expires = time.Now().Add(time.Duration(result.ExpiresIn) * time.Second)
	return c.token, nil
}

type valuesReply struct {
	Values [][]interface{} `json:"values"`
}

func (c *Client) request(ctx context.Context, method, endpoint string, body interface{}, out interface{}) error {
	token, err := c.accessToken(ctx)
	if err != nil {
		return err
	}
	var reader io.Reader
	if body != nil {
		raw, e := json.Marshal(body)
		if e != nil {
			return e
		}
		reader = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, "https://sheets.googleapis.com/v4/spreadsheets/"+c.spreadsheetID+endpoint, reader)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return fmt.Errorf("Sheets API HTTP %d: %s", resp.StatusCode, string(b))
	}
	if out != nil {
		return json.NewDecoder(io.LimitReader(resp.Body, 8<<20)).Decode(out)
	}
	return nil
}

func (c *Client) Get(ctx context.Context, rangeA1 string) ([][]interface{}, error) {
	var reply valuesReply
	err := c.request(ctx, http.MethodGet, "/values/"+url.PathEscape(rangeA1), nil, &reply)
	return reply.Values, err
}

func (c *Client) Update(ctx context.Context, rangeA1 string, rows [][]interface{}) error {
	body := map[string]interface{}{"range": rangeA1, "majorDimension": "ROWS", "values": rows}
	return c.request(ctx, http.MethodPut, "/values/"+url.PathEscape(rangeA1)+"?valueInputOption=RAW", body, nil)
}

func (c *Client) Append(ctx context.Context, rangeA1 string, rows [][]interface{}) error {
	body := map[string]interface{}{"range": rangeA1, "majorDimension": "ROWS", "values": rows}
	return c.request(ctx, http.MethodPost, "/values/"+url.PathEscape(rangeA1)+":append?valueInputOption=RAW&insertDataOption=INSERT_ROWS", body, nil)
}

func (c *Client) Clear(ctx context.Context, rangeA1 string) error {
	return c.request(ctx, http.MethodPost, "/values/"+url.PathEscape(rangeA1)+":clear", map[string]interface{}{}, nil)
}
