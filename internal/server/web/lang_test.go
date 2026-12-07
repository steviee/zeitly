package web

import (
	"net/http"
	"net/http/httptest"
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

// The browser that runs the setup decides the default language of push
// notifications.
func TestSetupStoresLanguage(t *testing.T) {
	for accept, want := range map[string]i18n.Lang{"de-CH,de;q=0.9": i18n.DE, "en-GB": i18n.EN, "": i18n.EN} {
		c := newClient(t)
		req, _ := http.NewRequest(http.MethodPost, c.srv.URL+"/api/v1/auth/setup", strings.NewReader(`{"name":"mama","password":"geheim123"}`))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Sec-Fetch-Site", "same-origin")
		req.Header.Set("Accept-Language", accept)
		resp, err := c.http.Do(req)
		if err != nil || resp.StatusCode != http.StatusCreated {
			t.Fatalf("setup: %v %v", resp, err)
		}
		if v, _ := c.st.Setting(store.SettingLanguage); v != string(want) {
			t.Errorf("Accept-Language %q: language setting %q, want %s", accept, v, want)
		}
	}
}
