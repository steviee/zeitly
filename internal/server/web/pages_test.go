package web

import (
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/steviee/zeitly/internal/budget"
	"github.com/steviee/zeitly/internal/protocol"
)

// seed legt Ben mit Konto auf kid-pc und 30 genutzten Minuten an.
func seed(t *testing.T, c *client) (person, device int64) {
	t.Helper()
	person, _ = c.st.CreatePerson("Ben")
	p, _ := c.st.GetPerson(person)
	b := 120
	p.BudgetMin = &b
	c.st.UpdatePerson(p)
	device, _ = c.st.CreateDevice("kid-pc", "kid-pc", "root", "h")
	c.st.SetAccounts(device, []protocol.Account{{UID: 1000, Username: "ben"}, {UID: 1001, Username: "parent"}})
	c.st.AssignAccount(device, 1000, &person)
	var mins []protocol.MinuteReport
	for i := 0; i < 30; i++ {
		mins = append(mins, protocol.MinuteReport{UID: 1000, Minute: testNow.Add(time.Duration(i-30) * time.Minute).Unix(),
			Apps: map[string]string{"steam:2183900": "Warhammer 40,000: Space Marine 2"}})
	}
	c.st.RecordMinutes(device, mins)
	c.st.DeviceSeen(device, "kid-pc", "v1", nil, testNow)
	return
}

func TestOverview(t *testing.T) {
	c := loggedIn(t)
	seed(t, c)
	resp, body := c.get("/")
	if resp.StatusCode != 200 {
		t.Fatalf("%d", resp.StatusCode)
	}
	for _, want := range []string{"Ben", "1 h 30 min übrig", "Warhammer 40,000: Space Marine 2", "aktiv"} {
		if !strings.Contains(body, want) {
			t.Errorf("Übersicht ohne %q", want)
		}
	}
	_, partial := c.get("/?partial=1")
	if strings.Contains(partial, "<html") || !strings.Contains(partial, "data-refresh") {
		t.Fatal("Teil-Aktualisierung liefert ganze Seite")
	}
}

func TestGrantButton(t *testing.T) {
	c := loggedIn(t)
	p, _ := seed(t, c)
	resp, _ := c.post("/persons/"+strconv.FormatInt(p, 10)+"/grant", url.Values{"csrf": {c.csrf("/")}, "minutes": {"30"}, "back": {"/"}})
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("%d", resp.StatusCode)
	}
	if _, g, _ := c.st.PersonDay(p, budget.DayStart(testNow, "04:00")); g != 30 {
		t.Fatalf("gutschrift=%d", g)
	}
	if _, body := c.get("/"); !strings.Contains(body, "2 h übrig") {
		t.Fatal("Restzeit nicht erhöht")
	}
}

func TestLockUntil(t *testing.T) {
	c := loggedIn(t)
	p, _ := seed(t, c)
	id := strconv.FormatInt(p, 10)
	c.post("/persons/"+id+"/lock", url.Values{"csrf": {c.csrf("/")}, "until": {"20:00"}})
	l, _ := c.st.ActiveLock(p, testNow)
	want := time.Date(2026, 12, 1, 20, 0, 0, 0, time.Local)
	if l == nil || l.Until == nil || !l.Until.Equal(want) {
		t.Fatalf("lock=%+v", l)
	}
	if _, body := c.get("/"); !strings.Contains(body, "gesperrt bis 20:00") || !strings.Contains(body, "Entsperren") {
		t.Fatal("Sperre nicht angezeigt")
	}
	c.post("/persons/"+id+"/unlock", url.Values{"csrf": {c.csrf("/")}})
	if l, _ := c.st.ActiveLock(p, testNow); l != nil {
		t.Fatal("nicht entsperrt")
	}
}

func TestPersonPage(t *testing.T) {
	c := loggedIn(t)
	p, _ := seed(t, c)
	id := strconv.FormatInt(p, 10)
	_, body := c.get("/persons/" + id)
	if !strings.Contains(body, "Dieses Konto hat Admin-Rechte und kann zeitly umgehen.") {
		t.Fatal("Warnhinweis fehlt")
	}
	if !strings.Contains(body, "Warhammer") || !strings.Contains(body, "ben") {
		t.Fatal("Apps oder Konten fehlen")
	}
	c.post("/persons/"+id, url.Values{"csrf": {c.csrf("/persons/" + id)}, "name": {"Ben"}, "unlimited": {"on"},
		"reset": {"05:00"}, "no_admin": {"on"}, "net_grace": {"3"}, "net_countdown": {"10"}})
	got, _ := c.st.GetPerson(p)
	if got.BudgetMin != nil || got.ResetHHMM != "05:00" || !got.NoAdmin || got.NetLock || got.NetGraceSec != 180 || got.NetCountdownSec != 600 {
		t.Fatalf("gespeichert: %+v", got)
	}
	if _, body := c.get("/persons/" + id); strings.Contains(body, "Admin-Rechte") {
		t.Fatal("Warnhinweis trotz „Kein Admin“")
	}
}

func TestDeviceAssignment(t *testing.T) {
	c := loggedIn(t)
	p, d := seed(t, c)
	c.st.SetAccounts(d, []protocol.Account{{UID: 1000, Username: "ben"}, {UID: 1001, Username: "parent"}, {UID: 1002, Username: "gast"}})
	path := "/devices/" + strconv.FormatInt(d, 10)
	_, body := c.get(path)
	if !strings.Contains(body, "Neues Konto – noch nicht zugeordnet") || !strings.Contains(body, "USB-Stick") {
		t.Fatal("Hinweise fehlen")
	}
	c.post(path, url.Values{"csrf": {c.csrf(path)}, "account_1001": {"none"}, "account_1002": {strconv.FormatInt(p, 10)}, "auto_updates": {"on"}})
	acc, _ := c.st.Accounts(d)
	if !acc[1].Decided || acc[1].PersonID != nil || acc[2].PersonID == nil || *acc[2].PersonID != p || acc[0].PersonID == nil {
		t.Fatalf("accounts=%+v", acc)
	}
	dev, _ := c.st.GetDevice(d)
	if !dev.AutoUpdates {
		t.Fatal("auto_updates")
	}
}

func TestRequestDecision(t *testing.T) {
	c := loggedIn(t)
	p, d := seed(t, c)
	q, _ := c.st.CreateRequest(p, d, 1000, 30, "Hausaufgaben fertig", testNow)
	_, body := c.get("/")
	if !strings.Contains(body, "Hausaufgaben fertig") || !strings.Contains(body, "Offene Anfragen") {
		t.Fatal("Anfrage nicht in der Übersicht")
	}
	c.post("/requests/"+strconv.FormatInt(q.ID, 10)+"/decide", url.Values{"csrf": {c.csrf("/")}, "d": {"15"}})
	got, _ := c.st.GetRequest(q.ID)
	if got.Status != "approved" || got.GrantedMin != 15 || got.DecidedBy != "mama" {
		t.Fatalf("request=%+v", got)
	}
	if _, body := c.get("/requests"); !strings.Contains(body, "+15 min") {
		t.Fatal("Verlauf fehlt")
	}
}

func TestSettings(t *testing.T) {
	c := loggedIn(t)
	c.post("/settings", url.Values{"csrf": {c.csrf("/settings")}, "ntfy_topic": {"eltern"}, "public_url": {"http://zeitly.lan:8080"}})
	if v, _ := c.st.Setting("ntfy_topic"); v != "eltern" {
		t.Fatalf("topic=%q", v)
	}
	c.post("/settings/rules", url.Values{"csrf": {c.csrf("/settings")}, "name": {"Hytale"}, "key": {"hytale"}, "cmdline_regex": {"("}})
	if r, _ := c.st.ListAppRules(); len(r) != 0 {
		t.Fatal("ungültiges Muster gespeichert")
	}
	c.post("/settings/rules", url.Values{"csrf": {c.csrf("/settings")}, "name": {"Hytale"}, "key": {"hytale"}, "cmdline_regex": {"hytale"}})
	if r, _ := c.st.ListAppRules(); len(r) != 1 {
		t.Fatal("Regel fehlt")
	}
	_, body := c.get("/settings")
	if !strings.Contains(body, "Minecraft") || !strings.Contains(body, "Hytale") {
		t.Fatal("Regeln nicht angezeigt")
	}
}

func TestPersonFromAccount(t *testing.T) {
	c := loggedIn(t)
	_, d := seed(t, c)
	c.st.SetAccounts(d, []protocol.Account{{UID: 1000, Username: "ben"}, {UID: 1001, Username: "max.mustermann"}})
	path := "/devices/" + strconv.FormatInt(d, 10)
	_, body := c.get(path)
	if !strings.Contains(body, "neue Person „Max Mustermann“ anlegen") {
		t.Fatal("Option fehlt")
	}
	if strings.Count(body, `value="new"`) != 1 {
		t.Fatal("Option auch bei schon zugeordnetem Konto")
	}
	c.post(path, url.Values{"csrf": {c.csrf(path)}, "account_1001": {"new"}})
	acc, _ := c.st.Accounts(d)
	if acc[1].PersonID == nil {
		t.Fatalf("nicht zugeordnet: %+v", acc[1])
	}
	p, _ := c.st.GetPerson(*acc[1].PersonID)
	if p.Name != "Max Mustermann" || p.BudgetMin != nil {
		t.Fatalf("person=%+v", p)
	}
}

func TestRequestSettings(t *testing.T) {
	c := loggedIn(t)
	p, _ := seed(t, c)
	id := strconv.FormatInt(p, 10)
	c.post("/persons/"+id, url.Values{"csrf": {c.csrf("/persons/" + id)}, "name": {"Ben"}, "budget": {"120"},
		"request_daily_max": {"3"}, "request_cooldown_min": {"15"}, "net_grace": {"2"}, "net_countdown": {"15"}})
	got, _ := c.st.GetPerson(p)
	if got.RequestDailyMax != 3 || got.RequestCooldownMin != 15 {
		t.Fatalf("person=%+v", got)
	}
	c.post("/persons/"+id+"/requests-off", url.Values{"csrf": {c.csrf("/")}, "on": {"1"}})
	got, _ = c.st.GetPerson(p)
	if want := time.Date(2026, 12, 2, 4, 0, 0, 0, time.Local); !got.RequestsOffUntil.Equal(want) {
		t.Fatalf("off until %v", got.RequestsOffUntil)
	}
	if _, body := c.get("/"); !strings.Contains(body, "Anfragen wieder erlauben") {
		t.Fatal("Knopf zum Wiedererlauben fehlt")
	}
	c.post("/persons/"+id+"/requests-off", url.Values{"csrf": {c.csrf("/")}, "on": {"0"}})
	if got, _ = c.st.GetPerson(p); !got.RequestsOffUntil.IsZero() {
		t.Fatal("nicht wieder erlaubt")
	}
}
