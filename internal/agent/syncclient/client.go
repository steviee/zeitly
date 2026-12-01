// Package syncclient spricht mit der Agent-API des Servers: HTTPS mit
// gepinntem, selbstsigniertem Zertifikat und Geräte-Token (Spec 5, 7.5).
package syncclient

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/steviee/zeitly/internal/protocol"
)

const configFile = "config.json"

// Config ist die Verbindung zum Server, abgelegt in /var/lib/zeitly/config.json.
type Config struct {
	ServerURL  string `json:"server_url"`  // z. B. https://192.168.1.10:8443
	Token      string `json:"token"`       // Geräte-Token (Bearer)
	CertSHA256 string `json:"cert_sha256"` // SHA-256 des Leaf-Zertifikats, hex
}

// LoadConfig liest die Konfiguration aus dir.
func LoadConfig(dir string) (Config, error) {
	var c Config
	b, err := os.ReadFile(filepath.Join(dir, configFile))
	if err != nil {
		return c, err
	}
	if err := json.Unmarshal(b, &c); err != nil {
		return c, fmt.Errorf("%s: %w", configFile, err)
	}
	if c.ServerURL == "" || c.Token == "" || c.CertSHA256 == "" {
		return c, fmt.Errorf("%s: server_url, token und cert_sha256 sind nötig", configFile)
	}
	return c, nil
}

// Fingerprint liefert den SHA-256 eines Zertifikats (DER) als Hex.
func Fingerprint(der []byte) string {
	sum := sha256.Sum256(der)
	return hex.EncodeToString(sum[:])
}

// normalizeFP erlaubt Groß-/Kleinschreibung und Doppelpunkte.
func normalizeFP(s string) string {
	return strings.ToLower(strings.ReplaceAll(strings.TrimSpace(s), ":", ""))
}

// ErrPin meldet ein Zertifikat, das nicht zum Pin passt.
var ErrPin = errors.New("zertifikat passt nicht zum gespeicherten fingerabdruck")

// APIError ist eine Fehlerantwort des Servers. Msg ist der Text der Antwort,
// z. B. "bereits offen".
type APIError struct {
	Status int
	Msg    string
}

func (e *APIError) Error() string {
	if e.Msg != "" {
		return e.Msg
	}
	return fmt.Sprintf("server: http %d", e.Status)
}

// Client ist der gepinnte HTTPS-Client.
type Client struct {
	cfg  Config
	http *http.Client
}

// NewClient baut einen Client, der nur das Zertifikat mit dem gepinnten
// Fingerabdruck akzeptiert. Die Kette wird bewusst nicht geprüft: das
// Zertifikat ist selbstsigniert, der Pin ersetzt die CA.
func NewClient(c Config) *Client {
	want := normalizeFP(c.CertSHA256)
	tlsCfg := &tls.Config{
		MinVersion:         tls.VersionTLS12,
		InsecureSkipVerify: true, // ersetzt durch VerifyPeerCertificate
		VerifyPeerCertificate: func(raw [][]byte, _ [][]*x509.Certificate) error {
			if len(raw) == 0 || Fingerprint(raw[0]) != want {
				return ErrPin
			}
			return nil
		},
	}
	tr := &http.Transport{
		TLSClientConfig:     tlsCfg,
		TLSHandshakeTimeout: 10 * time.Second,
		IdleConnTimeout:     90 * time.Second,
		MaxIdleConns:        2,
	}
	return &Client{cfg: c, http: &http.Client{Transport: tr, Timeout: 30 * time.Second}}
}

func (c *Client) url(path string) string {
	return strings.TrimRight(c.cfg.ServerURL, "/") + path
}

func (c *Client) do(ctx context.Context, method, path string, body any) (*http.Response, error) {
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.url(path), rd)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+c.cfg.Token)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode/100 != 2 {
		defer resp.Body.Close()
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return nil, &APIError{Status: resp.StatusCode, Msg: strings.TrimSpace(string(msg))}
	}
	return resp, nil
}

// Sync schickt den Abgleich und liefert die Antwort des Servers.
func (c *Client) Sync(ctx context.Context, r protocol.SyncRequest) (protocol.SyncResponse, error) {
	var out protocol.SyncResponse
	resp, err := c.do(ctx, http.MethodPost, "/api/agent/sync", r)
	if err != nil {
		return out, err
	}
	defer resp.Body.Close()
	if err := json.NewDecoder(io.LimitReader(resp.Body, 8<<20)).Decode(&out); err != nil {
		return out, fmt.Errorf("sync-antwort: %w", err)
	}
	return out, nil
}

// Request schickt eine Zeitanfrage.
func (c *Client) Request(ctx context.Context, r protocol.TimeRequest) error {
	resp, err := c.do(ctx, http.MethodPost, "/api/agent/request", r)
	if err != nil {
		return err
	}
	resp.Body.Close()
	return nil
}
