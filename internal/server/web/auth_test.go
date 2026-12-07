package web

import (
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"regexp"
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

var csrfRe = regexp.MustCompile(`name="csrf" value="([0-9a-f]+)"`)

// csrf fetches the token from a page.
func (c *client) csrf(path string) string {
	c.t.Helper()
	_, body := c.get(path)
	m := csrfRe.FindStringSubmatch(body)
	if m == nil {
		c.t.Fatalf("no csrf on %s", path)
	}
	return m[1]
}

func (c *client) post(path string, form url.Values) (*http.Response, string) {
	c.t.Helper()
	resp, err := c.http.PostForm(c.srv.URL+path, form)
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

// loggedIn sets up an admin and logs them in.
func loggedIn(t *testing.T) *client {
	c := newClient(t)
	resp, _ := c.post("/setup", url.Values{"csrf": {c.csrf("/setup")}, "name": {"mama"}, "password": {"geheim123"}, "password2": {"geheim123"}})
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("setup: %d", resp.StatusCode)
	}
	return c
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

func TestSetupFlow(t *testing.T) {
	c := newClient(t)
	resp, _ := c.get("/")
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/setup" {
		t.Fatalf("without admin: %d %s", resp.StatusCode, resp.Header.Get("Location"))
	}
	if resp, _ := c.post("/setup", url.Values{"name": {"mama"}, "password": {"geheim123"}, "password2": {"geheim123"}}); resp.StatusCode != http.StatusForbidden {
		t.Fatalf("setup without csrf: %d", resp.StatusCode)
	}
	resp, body := c.post("/setup", url.Values{"csrf": {c.csrf("/setup")}, "name": {"mama"}, "password": {"kurz"}, "password2": {"kurz"}})
	if resp.StatusCode != http.StatusBadRequest || !strings.Contains(body, "at least 8 characters") {
		t.Fatalf("short password: %d", resp.StatusCode)
	}
	resp, _ = c.post("/setup", url.Values{"csrf": {c.csrf("/setup")}, "name": {"mama"}, "password": {"geheim123"}, "password2": {"geheim123"}})
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("setup: %d", resp.StatusCode)
	}
	if resp, _ := c.get("/setup"); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("setup after setup: %d", resp.StatusCode)
	}
	if resp, _ := c.get("/"); resp.StatusCode != http.StatusOK {
		t.Fatalf("logged in after setup: %d", resp.StatusCode)
	}
}

func TestLogin(t *testing.T) {
	c := loggedIn(t)
	other := &client{t: t, srv: c.srv, st: c.st}
	jar, _ := cookiejar.New(nil)
	other.http = &http.Client{Jar: jar, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

	resp, _ := other.get("/devices")
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/login" {
		t.Fatalf("without cookie: %d %s", resp.StatusCode, resp.Header.Get("Location"))
	}
	resp, body := other.post("/login", url.Values{"csrf": {other.csrf("/login")}, "name": {"mama"}, "password": {"wrong"}})
	if resp.StatusCode != http.StatusUnauthorized || !strings.Contains(body, "Login failed") {
		t.Fatalf("wrong password: %d", resp.StatusCode)
	}
	resp, _ = other.post("/login", url.Values{"csrf": {other.csrf("/login")}, "name": {"nobody"}, "password": {"geheim123"}})
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unknown name: %d", resp.StatusCode)
	}
	resp, _ = other.post("/login", url.Values{"csrf": {other.csrf("/login")}, "name": {"mama"}, "password": {"geheim123"}})
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("login: %d", resp.StatusCode)
	}
	cookie := ""
	for _, ck := range resp.Cookies() {
		if ck.Name == sessionCookie {
			cookie = ck.Raw
		}
	}
	if !strings.Contains(cookie, "HttpOnly") || !strings.Contains(cookie, "SameSite=Lax") {
		t.Fatalf("cookie: %s", cookie)
	}
	if resp, _ := other.get("/devices"); resp.StatusCode != http.StatusOK {
		t.Fatalf("after login: %d", resp.StatusCode)
	}
	// Logging out ends the session.
	other.post("/logout", url.Values{"csrf": {other.csrf("/devices")}})
	if resp, _ := other.get("/devices"); resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("after logout: %d", resp.StatusCode)
	}
}

func TestPostWithoutCSRF(t *testing.T) {
	c := loggedIn(t)
	if resp, _ := c.post("/persons", url.Values{"name": {"Ben"}}); resp.StatusCode != http.StatusForbidden {
		t.Fatalf("without csrf: %d", resp.StatusCode)
	}
	if resp, _ := c.post("/persons", url.Values{"name": {"Ben"}, "csrf": {"0123"}}); resp.StatusCode != http.StatusForbidden {
		t.Fatalf("wrong csrf: %d", resp.StatusCode)
	}
	if list, _ := c.st.ListPersons(); len(list) != 0 {
		t.Fatal("person created despite missing csrf")
	}
}

func regexpFind(t *testing.T, s, re string) string {
	t.Helper()
	m := regexp.MustCompile(re).FindStringSubmatch(s)
	if m == nil {
		t.Fatalf("%s not found", re)
	}
	return m[1]
}
