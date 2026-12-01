package notify

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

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
	q, err := s.CreateRequest(p, d, 1000, 30, "Hausaufgaben fertig", now)
	if err != nil {
		t.Fatal(err)
	}
	return s, q
}

// sendAndCapture schickt die Anfrage an einen Fake-ntfy und liefert Nachricht und Token.
func sendAndCapture(t *testing.T, s *store.Store, q store.Request, auth string) (message, string, string) {
	t.Helper()
	var got message
	var gotAuth string
	fake := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		json.NewDecoder(r.Body).Decode(&got)
	}))
	defer fake.Close()
	n := &Ntfy{BaseURL: fake.URL, Topic: "eltern", AuthToken: auth, PublicURL: "http://zeitly.lan:8080/", Store: s, Now: func() time.Time { return now }}
	if err := n.Request(q, "Ben", "kid-pc"); err != nil {
		t.Fatal(err)
	}
	u := got.Actions[0].URL
	token := strings.TrimSuffix(strings.TrimPrefix(u, "http://zeitly.lan:8080/a/"), "?d=15")
	return got, gotAuth, token
}

func TestNtfyPayload(t *testing.T) {
	s, q := setup(t)
	got, auth, token := sendAndCapture(t, s, q, "tk_geheim")
	if got.Topic != "eltern" || got.Title != "Ben möchte 30 Minuten mehr" || got.Message != "Auf kid-pc. Heute 25 min genutzt, davon 25 min Minecraft. Grund: Hausaufgaben fertig" {
		t.Fatalf("msg=%+v", got)
	}
	if auth != "Bearer tk_geheim" || got.Click != "http://zeitly.lan:8080/requests" {
		t.Fatalf("auth=%q click=%q", auth, got.Click)
	}
	labels := []string{}
	for _, a := range got.Actions {
		labels = append(labels, a.Label)
		if a.Action != "http" || a.Method != "POST" || !strings.HasPrefix(a.URL, "http://zeitly.lan:8080/a/"+token+"?d=") {
			t.Errorf("aktion %+v", a)
		}
	}
	if strings.Join(labels, ",") != "+15,+30,Nein" || len(token) != 32 {
		t.Fatalf("labels=%v token=%q", labels, token)
	}
	_, auth, _ = sendAndCapture(t, s, q, "")
	if auth != "" {
		t.Fatalf("auth ohne token: %q", auth)
	}
}

func post(h http.Handler, path string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, path, nil))
	return rec
}

func TestActionApproves(t *testing.T) {
	s, q := setup(t)
	_, _, token := sendAndCapture(t, s, q, "")
	h := NewActionHandler(s)
	h.Now = func() time.Time { return now.Add(time.Hour) }

	get := httptest.NewRecorder()
	h.ServeHTTP(get, httptest.NewRequest(http.MethodGet, "/a/"+token, nil))
	if get.Code != 200 || !strings.Contains(get.Body.String(), "Ben möchte 30 Minuten mehr") {
		t.Fatalf("GET: %d %s", get.Code, get.Body)
	}
	if r, _ := s.GetRequest(q.ID); r.Status != store.RequestOpen {
		t.Fatal("GET hat entschieden")
	}

	rec := post(h, "/a/"+token+"?d=30")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "+30 Minuten für Ben genehmigt") {
		t.Fatalf("POST: %d %s", rec.Code, rec.Body)
	}
	r, _ := s.GetRequest(q.ID)
	if r.Status != store.RequestApproved || r.GrantedMin != 30 {
		t.Fatalf("request=%+v", r)
	}
	if _, g, _ := s.PersonDay(r.PersonID, time.Date(2026, 12, 1, 4, 0, 0, 0, time.Local)); g != 30 {
		t.Fatalf("gutschrift=%d", g)
	}
	if rec := post(h, "/a/"+token+"?d=30"); rec.Code != http.StatusGone {
		t.Fatalf("zweiter POST: %d", rec.Code)
	}
}

func TestActionDenies(t *testing.T) {
	s, q := setup(t)
	_, _, token := sendAndCapture(t, s, q, "")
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
	_, _, token := sendAndCapture(t, s, q, "")
	h := NewActionHandler(s)
	h.Now = func() time.Time { return now.Add(store.RequestTTL + time.Second) }
	if rec := post(h, "/a/"+token+"?d=15"); rec.Code != http.StatusGone {
		t.Fatalf("%d", rec.Code)
	}
	if rec := post(h, "/a/unbekannt?d=15"); rec.Code != http.StatusGone {
		t.Fatalf("unbekannt: %d", rec.Code)
	}
}

func TestFromSettingsWithoutTopic(t *testing.T) {
	s, q := setup(t)
	f := &FromSettings{Store: s}
	if err := f.Request(q, "Ben", "pc"); err != nil {
		t.Fatal(err)
	}
}
