package web

import (
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/steviee/zeitly/internal/server/store"
)

var testNow = time.Date(2026, 12, 1, 15, 0, 0, 0, time.Local)

type client struct {
	t    *testing.T
	srv  *httptest.Server
	http *http.Client
	st   *store.Store
}

func newClient(t *testing.T) *client {
	t.Helper()
	return newClientWith(t, nil)
}

// newClientWith is newClient with a hook to adjust the server.
func newClientWith(t *testing.T, adjust func(*Server)) *client {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "z.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	s := &Server{Store: st, Now: func() time.Time { return testNow }}
	if adjust != nil {
		adjust(s)
	}
	srv := httptest.NewServer(s.Handler())
	t.Cleanup(srv.Close)
	jar, _ := cookiejar.New(nil)
	hc := &http.Client{Jar: jar, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	return &client{t: t, srv: srv, http: hc, st: st}
}

func (c *client) get(path string) (*http.Response, string) {
	c.t.Helper()
	resp, err := c.http.Get(c.srv.URL + path)
	if err != nil {
		c.t.Fatal(err)
	}
	defer resp.Body.Close()
	var b strings.Builder
	buf := make([]byte, 32<<10)
	for {
		n, err := resp.Body.Read(buf)
		b.Write(buf[:n])
		if err != nil {
			break
		}
	}
	return resp, b.String()
}

func TestPasswordHash(t *testing.T) {
	h, err := HashPassword("geheim123")
	if err != nil || !strings.HasPrefix(h, "$argon2id$v=19$m=65536,t=3,p=2$") {
		t.Fatalf("%q %v", h, err)
	}
	if !CheckPassword(h, "geheim123") || CheckPassword(h, "geheim124") || CheckPassword("kaputt", "x") {
		t.Fatal("CheckPassword")
	}
}
