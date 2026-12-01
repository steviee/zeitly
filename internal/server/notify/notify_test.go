package notify

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/steviee/zeitly/internal/i18n"
	"github.com/steviee/zeitly/internal/protocol"
	"github.com/steviee/zeitly/internal/server/store"
)

var now = time.Date(2026, 12, 1, 15, 0, 0, 0, time.Local)

func setup(t *testing.T) (*store.Store, store.Request) {
	t.Helper()
	s, err := store.Open(filepath.Join(t.TempDir(), "z.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	p, _ := s.CreatePerson("Ben")
	d, _ := s.CreateDevice("kid-pc", "", "", "h")
	s.SetAccounts(d, []protocol.Account{{UID: 1000, Username: "ben"}})
	s.AssignAccount(d, 1000, &p)
	var mins []protocol.MinuteReport
	for i := 0; i < 25; i++ {
		mins = append(mins, protocol.MinuteReport{UID: 1000, Minute: now.Add(time.Duration(-i-1) * time.Minute).Unix(), Apps: map[string]string{"rule:minecraft": "Minecraft"}})
	}
	s.RecordMinutes(d, mins)
	q, err := s.CreateRequest(p, d, 1000, 30, "Homework done", now)
	if err != nil {
		t.Fatal(err)
	}
	return s, q
}

// sendAndCapture sends the request to a fake ntfy and returns message, auth header and token.
func sendAndCapture(t *testing.T, s *store.Store, q store.Request, auth string, lang i18n.Lang) (message, string, string) {
	t.Helper()
	var got message
	var gotAuth string
	fake := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		json.NewDecoder(r.Body).Decode(&got)
	}))
	defer fake.Close()
	n := &Ntfy{BaseURL: fake.URL, Topic: "parents", AuthToken: auth, PublicURL: "http://zeitly.lan:8080/", Store: s, Now: func() time.Time { return now }, Lang: lang}
	if err := n.Request(q, "Ben", "kid-pc"); err != nil {
		t.Fatal(err)
	}
	u := got.Actions[0].URL
	token := strings.TrimSuffix(strings.TrimPrefix(u, "http://zeitly.lan:8080/a/"), "?d=15")
	return got, gotAuth, token
}

func TestNtfyPayload(t *testing.T) {
	s, q := setup(t)
	got, auth, token := sendAndCapture(t, s, q, "tk_secret", "")
	if got.Topic != "parents" || got.Title != "Ben wants 30 more minutes" || got.Message != "On kid-pc. Used 25 min today, 25 min of it Minecraft. Reason: Homework done" {
		t.Fatalf("msg=%+v", got)
	}
	if auth != "Bearer tk_secret" || got.Click != "http://zeitly.lan:8080/requests" {
		t.Fatalf("auth=%q click=%q", auth, got.Click)
	}
	labels := []string{}
	for _, a := range got.Actions {
		labels = append(labels, a.Label)
		if a.Action != "http" || a.Method != "POST" || !strings.HasPrefix(a.URL, "http://zeitly.lan:8080/a/"+token+"?d=") {
			t.Errorf("action %+v", a)
		}
	}
	if strings.Join(labels, ",") != "+15,+30,No" || len(token) != 32 {
		t.Fatalf("labels=%v token=%q", labels, token)
	}
	_, auth, _ = sendAndCapture(t, s, q, "", i18n.EN)
	if auth != "" {
		t.Fatalf("auth without token: %q", auth)
	}
}

// German keeps the wording of the German-only releases.
func TestNtfyPayloadGerman(t *testing.T) {
	s, q := setup(t)
	got, _, _ := sendAndCapture(t, s, q, "", i18n.DE)
	if got.Title != "Ben möchte 30 Minuten mehr" || got.Message != "Auf kid-pc. Heute 25 min genutzt, davon 25 min Minecraft. Grund: Homework done" {
		t.Fatalf("msg=%+v", got)
	}
	var labels []string
	for _, a := range got.Actions {
		labels = append(labels, a.Label)
	}
	if strings.Join(labels, ",") != "+15,+30,Nein" {
		t.Fatalf("labels=%v", labels)
	}
}

// FromSettings takes the language from the server setting, not from the
// process locale.
func TestFromSettingsLanguage(t *testing.T) {
	t.Setenv("LANG", "en_US.UTF-8")
	s, q := setup(t)
	var got message
	fake := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		json.NewDecoder(r.Body).Decode(&got)
	}))
	defer fake.Close()
	s.SetSetting(SettingNtfyURL, fake.URL)
	s.SetSetting(SettingNtfyTopic, "parents")
	s.SetSetting(store.SettingLanguage, "de")
	f := &FromSettings{Store: s, PublicURL: "http://zeitly.lan:8080"}
	if err := f.Request(q, "Ben", "kid-pc"); err != nil {
		t.Fatal(err)
	}
	if got.Title != "Ben möchte 30 Minuten mehr" || got.Actions[2].Label != "Nein" {
		t.Fatalf("German setting: %+v", got)
	}
	s.SetSetting(store.SettingLanguage, "en")
	if err := f.Request(q, "Ben", "kid-pc"); err != nil {
		t.Fatal(err)
	}
	if got.Title != "Ben wants 30 more minutes" || got.Actions[2].Label != "No" {
		t.Fatalf("English setting: %+v", got)
	}
}

func post(h http.Handler, path string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, path, nil))
	return rec
}

func TestActionApproves(t *testing.T) {
	s, q := setup(t)
	_, _, token := sendAndCapture(t, s, q, "", "")
	h := NewActionHandler(s)
	h.Now = func() time.Time { return now.Add(time.Hour) }

	get := httptest.NewRecorder()
	h.ServeHTTP(get, httptest.NewRequest(http.MethodGet, "/a/"+token, nil))
	if get.Code != 200 || !strings.Contains(get.Body.String(), "Ben wants 30 more minutes.") || !strings.Contains(get.Body.String(), `lang="en"`) {
		t.Fatalf("GET: %d %s", get.Code, get.Body)
	}
	if r, _ := s.GetRequest(q.ID); r.Status != store.RequestOpen {
		t.Fatal("GET decided the request")
	}

	rec := post(h, "/a/"+token+"?d=30")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "+30 minutes for Ben approved") {
		t.Fatalf("POST: %d %s", rec.Code, rec.Body)
	}
	r, _ := s.GetRequest(q.ID)
	if r.Status != store.RequestApproved || r.GrantedMin != 30 {
		t.Fatalf("request=%+v", r)
	}
	if _, g, _ := s.PersonDay(r.PersonID, time.Date(2026, 12, 1, 4, 0, 0, 0, time.Local)); g != 30 {
		t.Fatalf("granted=%d", g)
	}
	if rec := post(h, "/a/"+token+"?d=30"); rec.Code != http.StatusGone {
		t.Fatalf("second POST: %d", rec.Code)
	}
}

// The action pages follow the server language as well.
func TestActionPagesGerman(t *testing.T) {
	s, q := setup(t)
	s.SetSetting(store.SettingLanguage, "de")
	_, _, token := sendAndCapture(t, s, q, "", i18n.DE)
	h := NewActionHandler(s)
	h.Now = func() time.Time { return now }
	get := httptest.NewRecorder()
	h.ServeHTTP(get, httptest.NewRequest(http.MethodGet, "/a/"+token, nil))
	body := get.Body.String()
	if !strings.Contains(body, "Ben möchte 30 Minuten mehr. Grund: Homework done") || !strings.Contains(body, `lang="de"`) || !strings.Contains(body, ">Nein</button>") {
		t.Fatalf("GET: %s", body)
	}
	if rec := post(h, "/a/"+token+"?d=no"); !strings.Contains(rec.Body.String(), "Anfrage von Ben abgelehnt.") {
		t.Fatalf("POST: %s", rec.Body)
	}
	if rec := post(h, "/a/"+token+"?d=no"); rec.Code != http.StatusGone || !strings.Contains(rec.Body.String(), "schon entschieden") {
		t.Fatalf("gone: %d %s", rec.Code, rec.Body)
	}
}

func TestActionDenies(t *testing.T) {
	s, q := setup(t)
	_, _, token := sendAndCapture(t, s, q, "", "")
	h := NewActionHandler(s)
	h.Now = func() time.Time { return now }
	if rec := post(h, "/a/"+token+"?d=no"); rec.Code != 200 {
		t.Fatalf("%d", rec.Code)
	}
	if r, _ := s.GetRequest(q.ID); r.Status != store.RequestDenied {
		t.Fatalf("status=%s", r.Status)
	}
}

func TestActionExpired(t *testing.T) {
	s, q := setup(t)
	_, _, token := sendAndCapture(t, s, q, "", "")
	h := NewActionHandler(s)
	h.Now = func() time.Time { return now.Add(store.RequestTTL + time.Second) }
	if rec := post(h, "/a/"+token+"?d=15"); rec.Code != http.StatusGone {
		t.Fatalf("%d", rec.Code)
	}
	if rec := post(h, "/a/unknown?d=15"); rec.Code != http.StatusGone {
		t.Fatalf("unknown: %d", rec.Code)
	}
}

func TestFromSettingsWithoutTopic(t *testing.T) {
	s, q := setup(t)
	f := &FromSettings{Store: s}
	if err := f.Request(q, "Ben", "pc"); err != nil {
		t.Fatal(err)
	}
}
