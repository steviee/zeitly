package web

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"github.com/steviee/zeitly/internal/i18n"
	"github.com/steviee/zeitly/internal/server/store"
)

func TestRequestLang(t *testing.T) {
	cases := []struct {
		cookie, accept string
		want           i18n.Lang
	}{
		{"", "", i18n.EN},
		{"", "de-AT,de;q=0.9,en;q=0.5", i18n.DE},
		{"en", "de-DE,de;q=0.9", i18n.EN}, // cookie beats Accept-Language
		{"de", "en-US", i18n.DE},
		{"xx", "de", i18n.DE}, // unknown cookie value is ignored
	}
	for _, c := range cases {
		r := httptest.NewRequest(http.MethodGet, "/", nil)
		if c.accept != "" {
			r.Header.Set("Accept-Language", c.accept)
		}
		if c.cookie != "" {
			r.AddCookie(&http.Cookie{Name: langCookie, Value: c.cookie})
		}
		if got := requestLang(r); got != c.want {
			t.Errorf("cookie %q accept %q: got %s, want %s", c.cookie, c.accept, got, c.want)
		}
	}
}

// getLang fetches path with an Accept-Language header.
func (c *client) getLang(path, accept string) (*http.Response, string) {
	c.t.Helper()
	req, _ := http.NewRequest(http.MethodGet, c.srv.URL+path, nil)
	req.Header.Set("Accept-Language", accept)
	resp, err := c.http.Do(req)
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

// The switcher's cookie overrides the browser language, and the German UI
// keeps the original German wording.
func TestLanguageSwitcher(t *testing.T) {
	c := loggedIn(t)
	seed(t, c)
	_, body := c.getLang("/", "de-DE,de;q=0.9")
	for _, want := range []string{`<html lang="de">`, "1 h 30 min übrig", "aktiv", "Übersicht", "Heute keine Anfragen mehr", `href="/lang/en?back=%2f"`} {
		if !strings.Contains(body, want) {
			t.Errorf("German overview without %q", want)
		}
	}
	resp, _ := c.get("/lang/en?back=/devices")
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/devices" {
		t.Fatalf("switch: %d %s", resp.StatusCode, resp.Header.Get("Location"))
	}
	_, body = c.getLang("/", "de-DE,de;q=0.9")
	if !strings.Contains(body, `<html lang="en">`) || !strings.Contains(body, "1 h 30 min left") {
		t.Fatal("cookie does not override Accept-Language")
	}
	if resp, _ := c.get("/lang/en?back=//evil.example"); resp.Header.Get("Location") != "/" {
		t.Fatalf("open redirect: %s", resp.Header.Get("Location"))
	}
	if resp, _ := c.get("/lang/fr"); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("unknown language: %d", resp.StatusCode)
	}
	// The switcher works before login, too.
	other := newClient(t)
	if resp, _ := other.get("/lang/de?back=/setup"); resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("switch before login: %d", resp.StatusCode)
	}
	if _, body := other.get("/setup"); !strings.Contains(body, "Lege das erste Eltern-Login an.") {
		t.Fatal("setup page not German after switching")
	}
}

func TestGermanDevicePage(t *testing.T) {
	c := loggedIn(t)
	_, d := seed(t, c)
	_, body := c.getLang("/devices/"+strconv.FormatInt(d, 10), "de")
	for _, want := range []string{"Neues Konto – noch nicht zugeordnet", "USB-Stick", "Sollzustand", "neue Person „Parent“ anlegen"} {
		if !strings.Contains(body, want) {
			t.Errorf("German device page without %q", want)
		}
	}
}

// The browser that runs the setup decides the default language of push
// notifications.
func TestSetupStoresLanguage(t *testing.T) {
	for accept, want := range map[string]i18n.Lang{"de-CH,de;q=0.9": i18n.DE, "en-GB": i18n.EN, "": i18n.EN} {
		c := newClient(t)
		csrf := c.csrf("/setup")
		req, _ := http.NewRequest(http.MethodPost, c.srv.URL+"/setup", strings.NewReader(url.Values{
			"csrf": {csrf}, "name": {"mama"}, "password": {"geheim123"}, "password2": {"geheim123"}}.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("Accept-Language", accept)
		resp, err := c.http.Do(req)
		if err != nil || resp.StatusCode != http.StatusSeeOther {
			t.Fatalf("setup: %v %v", resp, err)
		}
		if v, _ := c.st.Setting(store.SettingLanguage); v != string(want) {
			t.Errorf("Accept-Language %q: language setting %q, want %s", accept, v, want)
		}
	}
}

func TestSettingsLanguage(t *testing.T) {
	c := loggedIn(t)
	if _, body := c.get("/settings"); !strings.Contains(body, `<option value="en" selected>English</option>`) {
		t.Fatal("language select does not show the setting")
	}
	c.post("/settings", url.Values{"csrf": {c.csrf("/settings")}, "language": {"de"}})
	if l := c.st.Language(); l != i18n.DE {
		t.Fatalf("language=%s", l)
	}
	c.post("/settings", url.Values{"csrf": {c.csrf("/settings")}, "language": {"fr"}})
	if l := c.st.Language(); l != i18n.DE {
		t.Fatalf("invalid language stored: %s", l)
	}
}
