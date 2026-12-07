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

// seed creates Ben with an account on kid-pc and 30 used minutes.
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
	for _, want := range []string{"Ben", "1 h 30 min left", "Warhammer 40,000: Space Marine 2", "active", `<html lang="en">`} {
		if !strings.Contains(body, want) {
			t.Errorf("overview without %q", want)
		}
	}
	_, partial := c.get("/?partial=1")
	if strings.Contains(partial, "<html") || !strings.Contains(partial, "data-refresh") {
		t.Fatal("partial refresh returns the whole page")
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
		t.Fatalf("granted=%d", g)
	}
	if _, body := c.get("/"); !strings.Contains(body, "2 h left") {
		t.Fatal("time left not increased")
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
	if _, body := c.get("/"); !strings.Contains(body, "locked until 20:00") || !strings.Contains(body, "Unlock") {
		t.Fatal("lock not shown")
	}
	c.post("/persons/"+id+"/unlock", url.Values{"csrf": {c.csrf("/")}})
	if l, _ := c.st.ActiveLock(p, testNow); l != nil {
		t.Fatal("not unlocked")
	}
}

func TestPersonPage(t *testing.T) {
	c := loggedIn(t)
	p, _ := seed(t, c)
	id := strconv.FormatInt(p, 10)
	_, body := c.get("/persons/" + id)
	if !strings.Contains(body, "This account has admin rights and can get around zeitly.") {
		t.Fatal("warning missing")
	}
	if !strings.Contains(body, "Warhammer") || !strings.Contains(body, "ben") {
		t.Fatal("apps or accounts missing")
	}
	c.post("/persons/"+id, url.Values{"csrf": {c.csrf("/persons/" + id)}, "name": {"Ben"}, "unlimited": {"on"},
		"reset": {"05:00"}, "no_admin": {"on"}, "net_grace": {"3"}, "net_countdown": {"10"}})
	got, _ := c.st.GetPerson(p)
	if got.BudgetMin != nil || got.ResetHHMM != "05:00" || !got.NoAdmin || got.NetLock || got.NetGraceSec != 180 || got.NetCountdownSec != 600 {
		t.Fatalf("saved: %+v", got)
	}
	if _, body := c.get("/persons/" + id); strings.Contains(body, "admin rights") {
		t.Fatal("warning despite \"No admin\"")
	}
}

func TestDeviceAssignment(t *testing.T) {
	c := loggedIn(t)
	p, d := seed(t, c)
	c.st.SetAccounts(d, []protocol.Account{{UID: 1000, Username: "ben"}, {UID: 1001, Username: "parent"}, {UID: 1002, Username: "guest"}})
	path := "/devices/" + strconv.FormatInt(d, 10)
	_, body := c.get(path)
	if !strings.Contains(body, "New account – not assigned yet") || !strings.Contains(body, "USB stick") {
		t.Fatal("hints missing")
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
	q, _ := c.st.CreateRequest(p, d, 1000, 30, "Homework done", testNow)
	_, body := c.get("/")
	if !strings.Contains(body, "Homework done") || !strings.Contains(body, "Open requests") || !strings.Contains(body, "<strong>Ben</strong> wants 30 more minutes") {
		t.Fatal("request not on the overview")
	}
	c.post("/requests/"+strconv.FormatInt(q.ID, 10)+"/decide", url.Values{"csrf": {c.csrf("/")}, "d": {"15"}})
	got, _ := c.st.GetRequest(q.ID)
	if got.Status != "approved" || got.GrantedMin != 15 || got.DecidedBy != "mama" {
		t.Fatalf("request=%+v", got)
	}
	if _, body := c.get("/requests"); !strings.Contains(body, "+15 min") {
		t.Fatal("history missing")
	}
}

func TestSettings(t *testing.T) {
	c := loggedIn(t)
	c.post("/settings", url.Values{"csrf": {c.csrf("/settings")}, "ntfy_topic": {"parents"}, "public_url": {"http://zeitly.lan:8080"}})
	if v, _ := c.st.Setting("ntfy_topic"); v != "parents" {
		t.Fatalf("topic=%q", v)
	}
	c.post("/settings/rules", url.Values{"csrf": {c.csrf("/settings")}, "name": {"Hytale"}, "key": {"hytale"}, "cmdline_regex": {"("}})
	if r, _ := c.st.ListAppRules(); len(r) != 0 {
		t.Fatal("invalid pattern saved")
	}
	c.post("/settings/rules", url.Values{"csrf": {c.csrf("/settings")}, "name": {"Hytale"}, "key": {"hytale"}, "cmdline_regex": {"hytale"}})
	if r, _ := c.st.ListAppRules(); len(r) != 1 {
		t.Fatal("rule missing")
	}
	_, body := c.get("/settings")
	if !strings.Contains(body, "Minecraft") || !strings.Contains(body, "Hytale") {
		t.Fatal("rules not shown")
	}
}

func TestPersonFromAccount(t *testing.T) {
	c := loggedIn(t)
	_, d := seed(t, c)
	c.st.SetAccounts(d, []protocol.Account{{UID: 1000, Username: "ben"}, {UID: 1001, Username: "max.mustermann"}})
	path := "/devices/" + strconv.FormatInt(d, 10)
	_, body := c.get(path)
	if !strings.Contains(body, "create new person “Max Mustermann”") {
		t.Fatal("option missing")
	}
	if strings.Count(body, `value="new"`) != 1 {
		t.Fatal("option shown for an assigned account too")
	}
	c.post(path, url.Values{"csrf": {c.csrf(path)}, "account_1001": {"new"}})
	acc, _ := c.st.Accounts(d)
	if acc[1].PersonID == nil {
		t.Fatalf("not assigned: %+v", acc[1])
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
	if _, body := c.get("/"); !strings.Contains(body, "Allow requests again") {
		t.Fatal("button to allow requests again missing")
	}
	c.post("/persons/"+id+"/requests-off", url.Values{"csrf": {c.csrf("/")}, "on": {"0"}})
	if got, _ = c.st.GetPerson(p); !got.RequestsOffUntil.IsZero() {
		t.Fatal("not allowed again")
	}
}

// A grant near the end of a time window also opens the window.
func TestGrantOpensWindow(t *testing.T) {
	c := loggedIn(t)
	p, _ := seed(t, c)
	end := testNow.Add(10 * time.Minute)
	from := 0
	to := end.Hour()*60 + end.Minute()
	if err := c.st.SetWindows(p, int(testNow.Weekday()), []protocol.Window{{From: from, To: to}}); err != nil {
		t.Fatal(err)
	}
	resp, _ := c.post("/persons/"+strconv.FormatInt(p, 10)+"/grant", url.Values{"csrf": {c.csrf("/")}, "minutes": {"30"}, "back": {"/"}})
	until, err := c.st.WindowUntil(p, testNow)
	if err != nil || !until.Equal(testNow.Add(30*time.Minute)) {
		t.Fatalf("window until %v, %v", until, err)
	}
	if loc, _ := url.QueryUnescape(resp.Header.Get("Location")); !strings.Contains(loc, "time window extended until "+until.Format("15:04")) {
		t.Fatalf("flash does not mention the window: %s", loc)
	}
}
