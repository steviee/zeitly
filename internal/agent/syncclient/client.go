// Package syncclient talks to the server's agent API: HTTPS with a pinned,
// self-signed certificate and a device token (spec 5, 7.5).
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
	"strconv"
	"strings"
	"time"

	"github.com/steviee/zeitly/internal/protocol"
)

const configFile = "config.json"

// Config is the connection to the server, stored in /var/lib/zeitly/config.json.
type Config struct {
	ServerURL  string `json:"server_url"`  // e.g. https://192.168.1.10:8443
	Token      string `json:"token"`       // device token (bearer)
	CertSHA256 string `json:"cert_sha256"` // SHA-256 of the leaf certificate, hex
}

// LoadConfig reads the configuration from dir.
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
		return c, fmt.Errorf("%s: server_url, token and cert_sha256 are required", configFile)
	}
	return c, nil
}

// Fingerprint returns the SHA-256 of a certificate (DER) as hex.
func Fingerprint(der []byte) string {
	sum := sha256.Sum256(der)
	return hex.EncodeToString(sum[:])
}

// normalizeFP allows upper/lower case and colons.
func normalizeFP(s string) string {
	return strings.ToLower(strings.ReplaceAll(strings.TrimSpace(s), ":", ""))
}

// ErrPin reports a certificate that does not match the pin.
var ErrPin = errors.New("certificate does not match the stored fingerprint")

// APIError is an error answer from the server. Msg is the answer's text,
// for example "already open".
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

// Client is the pinned HTTPS client.
type Client struct {
	cfg  Config
	http *http.Client
	long *http.Client // for Wait: no 30 s limit, the context sets it
}

// NewClient builds a client that only accepts the certificate with the
// pinned fingerprint. The chain is deliberately not verified: the
// certificate is self-signed and the pin replaces the CA.
func NewClient(c Config) *Client {
	want := normalizeFP(c.CertSHA256)
	tlsCfg := &tls.Config{
		MinVersion:         tls.VersionTLS12,
		InsecureSkipVerify: true, // replaced by VerifyPeerCertificate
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
	return &Client{cfg: c, http: &http.Client{Transport: tr, Timeout: 30 * time.Second}, long: &http.Client{Transport: tr}}
}

func (c *Client) url(path string) string {
	return strings.TrimRight(c.cfg.ServerURL, "/") + path
}

func (c *Client) do(ctx context.Context, method, path string, body any) (*http.Response, error) {
	return c.doWith(c.http, ctx, method, path, body)
}

func (c *Client) doWith(hc *http.Client, ctx context.Context, method, path string, body any) (*http.Response, error) {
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
	resp, err := hc.Do(req)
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

// Sync sends the sync and returns the server's answer.
func (c *Client) Sync(ctx context.Context, r protocol.SyncRequest) (protocol.SyncResponse, error) {
	var out protocol.SyncResponse
	resp, err := c.do(ctx, http.MethodPost, "/api/agent/sync", r)
	if err != nil {
		return out, err
	}
	defer resp.Body.Close()
	if err := json.NewDecoder(io.LimitReader(resp.Body, 8<<20)).Decode(&out); err != nil {
		return out, fmt.Errorf("sync answer: %w", err)
	}
	return out, nil
}

// Request sends a time request.
func (c *Client) Request(ctx context.Context, r protocol.TimeRequest) error {
	resp, err := c.do(ctx, http.MethodPost, "/api/agent/request", r)
	if err != nil {
		return err
	}
	resp.Body.Close()
	return nil
}

// Wait is the long poll on which the server pushes news: it returns when
// something changed on the server since generation gen, or after about 50
// seconds without news. Servers without push answer 404 (an *APIError).
func (c *Client) Wait(ctx context.Context, gen int64) (protocol.WaitResponse, error) {
	var out protocol.WaitResponse
	resp, err := c.doWith(c.long, ctx, http.MethodGet, "/api/agent/wait?gen="+strconv.FormatInt(gen, 10), nil)
	if err != nil {
		return out, err
	}
	defer resp.Body.Close()
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<10)).Decode(&out); err != nil {
		return out, fmt.Errorf("wait answer: %w", err)
	}
	return out, nil
}

// Enroll connects a newly installed agent with a one-time code from the
// parent app and returns the device token. The client needs no token yet.
func (c *Client) Enroll(ctx context.Context, r protocol.EnrollRequest) (protocol.EnrollResponse, error) {
	var out protocol.EnrollResponse
	resp, err := c.do(ctx, http.MethodPost, "/api/agent/enroll", r)
	if err != nil {
		return out, err
	}
	defer resp.Body.Close()
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<10)).Decode(&out); err != nil {
		return out, fmt.Errorf("enroll answer: %w", err)
	}
	if out.Token == "" {
		return out, errors.New("enroll answer without token")
	}
	return out, nil
}

// SaveConfig writes the configuration to dir (mode 0600, atomically).
func SaveConfig(dir string, c Config) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	b, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".config-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err := f.Write(append(b, '\n')); err != nil {
		f.Close()
		return err
	}
	if err := f.Chmod(0o600); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(f.Name(), filepath.Join(dir, configFile))
}
