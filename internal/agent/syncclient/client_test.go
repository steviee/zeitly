package syncclient

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/steviee/zeitly/internal/protocol"
)

func newServer(t *testing.T, h http.HandlerFunc) (*httptest.Server, string) {
	t.Helper()
	srv := httptest.NewTLSServer(h)
	t.Cleanup(srv.Close)
	return srv, Fingerprint(srv.Certificate().Raw)
}

func TestPinnedTLS(t *testing.T) {
	var gotAuth string
	srv, fp := newServer(t, func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		if r.URL.Path != "/api/agent/sync" {
			http.NotFound(w, r)
			return
		}
		var req protocol.SyncRequest
		json.NewDecoder(r.Body).Decode(&req)
		json.NewEncoder(w).Encode(protocol.SyncResponse{ServerTime: 42, Desired: protocol.DesiredState{AgentVersion: req.AgentVersion}})
	})

	c := NewClient(Config{ServerURL: srv.URL, Token: "tok", CertSHA256: strings.ToUpper(fp)})
	resp, err := c.Sync(context.Background(), protocol.SyncRequest{AgentVersion: "v1"})
	if err != nil {
		t.Fatal(err)
	}
	if resp.ServerTime != 42 || resp.Desired.AgentVersion != "v1" || gotAuth != "Bearer tok" {
		t.Fatalf("resp=%+v auth=%q", resp, gotAuth)
	}

	bad := NewClient(Config{ServerURL: srv.URL, Token: "tok", CertSHA256: strings.Repeat("ab", 32)})
	if _, err := bad.Sync(context.Background(), protocol.SyncRequest{}); err == nil || !errors.Is(err, ErrPin) {
		t.Fatalf("wrong pin: err=%v", err)
	}
}

func TestRequestError(t *testing.T) {
	srv, fp := newServer(t, func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "already open", http.StatusConflict)
	})
	c := NewClient(Config{ServerURL: srv.URL, Token: "t", CertSHA256: fp})
	err := c.Request(context.Background(), protocol.TimeRequest{UID: 1000, Minutes: 15})
	var ae *APIError
	if !errors.As(err, &ae) || ae.Status != http.StatusConflict || err.Error() != "already open" {
		t.Fatalf("err=%v", err)
	}
}

func TestFetchBinary(t *testing.T) {
	payload := []byte("#!/bin/true new version")
	sum := sha256.Sum256(payload)
	srv, fp := newServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/agent/binary/v2" {
			http.NotFound(w, r)
			return
		}
		w.Write(payload)
	})
	c := NewClient(Config{ServerURL: srv.URL, Token: "t", CertSHA256: fp})
	dst := filepath.Join(t.TempDir(), "zeitly-agent")
	os.WriteFile(dst, []byte("alt"), 0o755)
	if err := c.FetchBinary(context.Background(), "v2", hex.EncodeToString(sum[:]), dst); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(dst)
	fi, _ := os.Stat(dst)
	if string(b) != string(payload) || fi.Mode().Perm() != 0o755 {
		t.Fatalf("content=%q mode=%v", b, fi.Mode())
	}
}

func TestFetchBinaryHashMismatch(t *testing.T) {
	srv, fp := newServer(t, func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("manipuliert")) })
	c := NewClient(Config{ServerURL: srv.URL, Token: "t", CertSHA256: fp})
	dir := t.TempDir()
	dst := filepath.Join(dir, "zeitly-agent")
	os.WriteFile(dst, []byte("alt"), 0o755)
	if err := c.FetchBinary(context.Background(), "v2", strings.Repeat("00", 32), dst); err == nil {
		t.Fatal("no error for a wrong hash")
	}
	if b, _ := os.ReadFile(dst); string(b) != "alt" {
		t.Fatalf("target changed: %q", b)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 1 {
		t.Fatalf("leftovers in the directory: %v", entries)
	}
}

func TestLoadConfig(t *testing.T) {
	dir := t.TempDir()
	if _, err := LoadConfig(dir); err == nil {
		t.Fatal("missing file without an error")
	}
	os.WriteFile(filepath.Join(dir, "config.json"), []byte(`{"server_url":"https://s:8443","token":"t","cert_sha256":"aa"}`), 0o600)
	c, err := LoadConfig(dir)
	if err != nil || c.ServerURL != "https://s:8443" {
		t.Fatalf("%+v %v", c, err)
	}
}

func TestWait(t *testing.T) {
	var gotGen string
	srv, fp := newServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/agent/wait" || r.Method != http.MethodGet {
			http.NotFound(w, r)
			return
		}
		gotGen = r.URL.Query().Get("gen")
		json.NewEncoder(w).Encode(protocol.WaitResponse{Gen: 7, Changed: true})
	})
	c := NewClient(Config{ServerURL: srv.URL, Token: "t", CertSHA256: fp})
	resp, err := c.Wait(context.Background(), -1)
	if err != nil || resp.Gen != 7 || !resp.Changed || gotGen != "-1" {
		t.Fatalf("resp=%+v err=%v gen=%q", resp, err, gotGen)
	}

	old, fp2 := newServer(t, http.NotFound)
	_, err = NewClient(Config{ServerURL: old.URL, Token: "t", CertSHA256: fp2}).Wait(context.Background(), 1)
	var ae *APIError
	if !errors.As(err, &ae) || ae.Status != http.StatusNotFound {
		t.Fatalf("old server: %v", err)
	}
}

func TestEnrollAndSaveConfig(t *testing.T) {
	srv, fp := newServer(t, func(w http.ResponseWriter, r *http.Request) {
		var req protocol.EnrollRequest
		json.NewDecoder(r.Body).Decode(&req)
		if r.URL.Path != "/api/agent/enroll" || req.Code != "abcd" || req.Hostname != "pc" {
			http.Error(w, "invalid or expired code", http.StatusForbidden)
			return
		}
		json.NewEncoder(w).Encode(protocol.EnrollResponse{Token: "new-token"})
	})
	c := NewClient(Config{ServerURL: srv.URL, CertSHA256: fp})
	if _, err := c.Enroll(context.Background(), protocol.EnrollRequest{Code: "wrong", Hostname: "pc"}); err == nil || err.Error() != "invalid or expired code" {
		t.Fatalf("wrong code: %v", err)
	}
	resp, err := c.Enroll(context.Background(), protocol.EnrollRequest{Code: "abcd", Hostname: "pc"})
	if err != nil || resp.Token != "new-token" {
		t.Fatalf("%+v %v", resp, err)
	}
	dir := filepath.Join(t.TempDir(), "zeitly")
	cfg := Config{ServerURL: srv.URL, Token: resp.Token, CertSHA256: fp}
	if err := SaveConfig(dir, cfg); err != nil {
		t.Fatal(err)
	}
	if got, err := LoadConfig(dir); err != nil || got != cfg {
		t.Fatalf("%+v %v", got, err)
	}
	if fi, _ := os.Stat(filepath.Join(dir, "config.json")); fi.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v", fi.Mode())
	}
}
