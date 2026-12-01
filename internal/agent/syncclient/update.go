package syncclient

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
)

// maxBinary begrenzt die Größe einer Agent-Binary.
const maxBinary = 256 << 20

// FetchBinary lädt die Agent-Binary der Version, prüft den SHA-256 und
// ersetzt dst atomar. Bei einem Fehler bleibt dst unverändert.
func (c *Client) FetchBinary(ctx context.Context, version, sha string, dst string) error {
	resp, err := c.do(ctx, http.MethodGet, "/api/agent/binary/"+url.PathEscape(version), nil)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	return installVerified(resp.Body, sha, dst)
}

func installVerified(r io.Reader, sha, dst string) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(dst), ".zeitly-agent-*.tmp")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer os.Remove(tmp)
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(f, h), io.LimitReader(r, maxBinary+1))
	if err != nil {
		f.Close()
		return err
	}
	if n > maxBinary {
		f.Close()
		return fmt.Errorf("binary größer als %d bytes", maxBinary)
	}
	if got := hex.EncodeToString(h.Sum(nil)); got != normalizeFP(sha) {
		f.Close()
		return fmt.Errorf("sha256 passt nicht: erwartet %s, bekommen %s", sha, got)
	}
	if err := f.Chmod(0o755); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(tmp, dst)
}
