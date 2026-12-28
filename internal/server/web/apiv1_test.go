package web

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/steviee/zeitly/internal/agent/syncclient"
	"github.com/steviee/zeitly/internal/protocol"
	"github.com/steviee/zeitly/internal/server/api"
	"github.com/steviee/zeitly/internal/server/provision"
)

// call sends a JSON request like the parent app does (same origin) and
// decodes the answer into out (if not nil).
func (c *client) call(method, path string, in, out any) *http.Response {
	c.t.Helper()
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			c.t.Fatal(err)
		}
		body = bytes.NewReader(b)
	}
	req, _ := http.NewRequest(method, c.srv.URL+path, body)
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("Origin", c.srv.URL)
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	resp, err := c.http.Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	if out != nil && resp.StatusCode < 300 {
		if err := json.Unmarshal(b, out); err != nil {
			c.t.Fatalf("%s %s: %v in %s", method, path, err, b)
		}
	}
	if out != nil && resp.StatusCode >= 300 {
		if e, ok := out.(*apiError); ok {
			_ = json.Unmarshal(b, e)
		}
	}
	return resp
}

func apiClient(t *testing.T, adjust func(*Server)) *client {
	t.Helper()
	c := newClientWith(t, adjust)
	var st authState
	c.call("GET", "/api/v1/auth", nil, &st)
	if !st.SetupNeeded || !st.SetupHere || st.SignedIn {
		t.Fatalf("auth state before setup: %+v", st)
	}
	if resp := c.call("POST", "/api/v1/auth/setup", credentials{Name: "mama", Password: "geheim123"}, nil); resp.StatusCode != http.StatusCreated {
		t.Fatalf("setup: %d", resp.StatusCode)
	}
	return c
}

func TestAPIAuth(t *testing.T) {
	c := newClient(t)
	var e apiError
	if resp := c.call("GET", "/api/v1/persons", nil, &e); resp.StatusCode != http.StatusUnauthorized || e.Error != "unauthorized" {
		t.Fatalf("anonymous: %d %+v", resp.StatusCode, e)
	}
	if resp := c.call("POST", "/api/v1/auth/setup", credentials{Name: "mama", Password: "kurz"}, &e); resp.StatusCode != 422 || e.Error != "password_short" {
		t.Fatalf("short password: %d %+v", resp.StatusCode, e)
	}
	c.call("POST", "/api/v1/auth/setup", credentials{Name: "mama", Password: "geheim123"}, nil)
	if resp := c.call("POST", "/api/v1/auth/setup", credentials{Name: "papa", Password: "geheim123"}, &e); resp.StatusCode != http.StatusConflict {
		t.Fatalf("second setup: %d", resp.StatusCode)
	}
	var me meView
	if resp := c.call("GET", "/api/v1/me", nil, &me); resp.StatusCode != 200 || me.Name != "mama" {
		t.Fatalf("me: %d %+v", resp.StatusCode, me)
	}
	if resp := c.call("PATCH", "/api/v1/me", map[string]string{"language": "de"}, nil); resp.StatusCode != http.StatusNoContent {
		t.Fatalf("language: %d", resp.StatusCode)
	}
	c.call("GET", "/api/v1/persons/99", nil, &e)
	if !strings.Contains(e.Message, "Nicht gefunden") {
		t.Fatalf("German error text: %+v", e)
	}

	// Sessions: list, sign out, sign in again, revoke the old one.
	c.call("POST", "/api/v1/auth/logout", map[string]any{}, nil)
	if resp := c.call("GET", "/api/v1/me", nil, nil); resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("after logout: %d", resp.StatusCode)
	}
	if resp := c.call("POST", "/api/v1/auth/login", credentials{Name: "mama", Password: "falsch123"}, &e); resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("wrong password: %d", resp.StatusCode)
	}
	if resp := c.call("POST", "/api/v1/auth/login", credentials{Name: "mama", Password: "geheim123"}, nil); resp.StatusCode != http.StatusNoContent {
		t.Fatalf("login: %d", resp.StatusCode)
	}
	other := newClientOn(t, c)
	other.call("POST", "/api/v1/auth/login", credentials{Name: "mama", Password: "geheim123"}, nil)
	var list []sessionJSON
	c.call("GET", "/api/v1/sessions", nil, &list)
	if len(list) != 2 {
		t.Fatalf("sessions: %+v", list)
	}
	var otherID int64
	for _, s := range list {
		if !s.Current {
			otherID = s.ID
		}
	}
	if resp := c.call("DELETE", "/api/v1/sessions/"+itoa(otherID), nil, nil); resp.StatusCode != http.StatusNoContent {
		t.Fatalf("revoke: %d", resp.StatusCode)
	}
	if resp := other.call("GET", "/api/v1/me", nil, nil); resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("revoked session still works: %d", resp.StatusCode)
	}
	if resp := c.call("GET", "/api/v1/me", nil, nil); resp.StatusCode != 200 {
		t.Fatalf("own session gone: %d", resp.StatusCode)
	}
}

// newClientOn is a second browser (own cookie jar) on c's server.
func newClientOn(t *testing.T, c *client) *client {
	jar, _ := cookiejar.New(nil)
	return &client{t: t, srv: c.srv, st: c.st, http: &http.Client{Jar: jar}}
}

func itoa(n int64) string { b, _ := json.Marshal(n); return string(b) }

func TestAPICrossOrigin(t *testing.T) {
	c := apiClient(t, nil)
	person, _ := c.st.CreatePerson("Ben")
	send := func(contentType, origin, site string) int {
		req, _ := http.NewRequest("POST", c.srv.URL+"/api/v1/persons/"+itoa(person)+"/grant", strings.NewReader(`{"minutes":30}`))
		if contentType != "" {
			req.Header.Set("Content-Type", contentType)
		}
		if origin != "" {
			req.Header.Set("Origin", origin)
		}
		if site != "" {
			req.Header.Set("Sec-Fetch-Site", site)
		}
		resp, err := c.http.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	if code := send("application/json", c.srv.URL, "same-origin"); code != 200 {
		t.Fatalf("same origin: %d", code)
	}
	for _, x := range []struct{ ct, origin, site string }{
		{"text/plain", "", ""},
		{"application/x-www-form-urlencoded", c.srv.URL, "same-origin"},
		{"application/json", "https://evil.example", ""},
		{"application/json", "", "cross-site"},
		{"application/json", "", "same-site"},
	} {
		if code := send(x.ct, x.origin, x.site); code != http.StatusForbidden {
			t.Errorf("%+v: %d, want 403", x, code)
		}
	}
}

func TestAPIPersons(t *testing.T) {
	c := apiClient(t, nil)
	person, device := seed(t, c)
	var list []personJSON
	c.call("GET", "/api/v1/persons", nil, &list)
	if len(list) != 1 || list[0].Name != "Ben" || list[0].Today.UsedMin != 30 || list[0].Today.LeftMin == nil || *list[0].Today.LeftMin != 90 {
		t.Fatalf("persons: %+v", list)
	}
	if list[0].Today.EndsBy != "budget" || !list[0].Today.EndsAt.Equal(testNow.Add(90*time.Minute)) {
		t.Fatalf("ends: %+v", list[0].Today)
	}
	path := "/api/v1/persons/" + itoa(person)

	// A used-up budget ends nothing more today, even inside a time window.
	var used personDetailJSON
	c.call("PATCH", path, map[string]any{"budget_min": 30}, &used)
	if used.Today.Status != statusUsedUp || used.Today.EndsAt != nil || *used.Today.LeftMin != 0 {
		t.Fatalf("used up: %+v", used.Today)
	}
	c.call("PATCH", path, map[string]any{"budget_min": 120}, &used)

	// PATCH: missing fields stay, null budget means no limit.
	var d personDetailJSON
	if resp := c.call("PATCH", path, map[string]any{"request_daily_max": 3}, &d); resp.StatusCode != 200 || *d.Rules.RequestDailyMax != 3 || d.Rules.BudgetMin == nil {
		t.Fatalf("patch: %d %+v", resp.StatusCode, d.Rules)
	}
	c.call("PATCH", path, map[string]any{"budget_min": nil}, &d)
	if d.Rules.BudgetMin != nil || d.Today.LeftMin != nil {
		t.Fatalf("no limit: %+v", d.Rules)
	}
	var e apiError
	if resp := c.call("PATCH", path, map[string]any{"budget_min": 5000}, &e); resp.StatusCode != 422 || e.Error != "out_of_range" {
		t.Fatalf("range: %d %+v", resp.StatusCode, e)
	}
	if resp := c.call("PATCH", path, map[string]any{"budgt_min": 5}, &e); resp.StatusCode != 400 || e.Error != "bad_json" {
		t.Fatalf("typo: %d %+v", resp.StatusCode, e)
	}
	c.call("PATCH", path, map[string]any{"budget_min": 120}, nil)

	// Schedule: Tuesday (testNow) 14:00–16:00 → the window ends first.
	week := scheduleJSON{}
	week.Days[2] = []windowSpan{{"14:00", "16:00"}, {"18:00", "24:00"}}
	var got scheduleJSON
	if resp := c.call("PUT", path+"/schedule", week, &got); resp.StatusCode != 200 || len(got.Days[2]) != 2 || got.Days[2][1].To != "24:00" || got.Days[0] == nil {
		t.Fatalf("schedule: %d %+v", resp.StatusCode, got)
	}
	c.call("GET", path, nil, &d)
	if d.Today.EndsBy != "window" || !d.Today.Window.HasWindows || !d.Today.Window.Open || d.Today.Note == "" {
		t.Fatalf("window today: %+v", d.Today)
	}
	week.Days[3] = []windowSpan{{"14:00", "16:00"}, {"15:00", "17:00"}}
	if resp := c.call("PUT", path+"/schedule", week, &e); resp.StatusCode != 422 || e.Error != "window_overlap" {
		t.Fatalf("overlap: %d %+v", resp.StatusCode, e)
	}

	// Grant near the window end opens it longer.
	var g grantJSON
	if resp := c.call("POST", path+"/grant", map[string]int{"minutes": 90}, &g); resp.StatusCode != 200 || g.WindowUntil == nil {
		t.Fatalf("grant: %d %+v", resp.StatusCode, g)
	}

	// Lock and unlock.
	until := testNow.Add(time.Hour)
	c.call("POST", path+"/lock", map[string]any{"until": until}, nil)
	c.call("GET", path, nil, &d)
	if !d.Today.Locked || d.Today.Status != statusLocked {
		t.Fatalf("locked: %+v", d.Today)
	}
	c.call("POST", path+"/unlock", map[string]any{}, nil)
	c.call("GET", path, nil, &d)
	if d.Today.Locked {
		t.Fatal("still locked")
	}

	// Usage.
	var u usageJSON
	c.call("GET", path+"/usage?days=7", nil, &u)
	if len(u.Days) != 7 || u.Days[6].Minutes != 30 || len(u.Apps) != 1 {
		t.Fatalf("usage: %+v", u)
	}
	var today usageJSON
	c.call("GET", path+"/usage?period=today", nil, &today)
	if len(today.Hours) != 24 || today.Hours[14].Minutes != 30 || today.Hours[15].Minutes != 0 ||
		len(today.Days) != 1 || today.Days[0].Minutes != 30 || today.Days[0].Start.Hour() != 0 || len(today.Apps) != 1 || today.NoAppMin != 0 {
		t.Fatalf("usage today: %+v", today)
	}

	// A request shows up in the overview and is decided once.
	q, _ := c.st.CreateRequest(person, device, 1000, 30, "Hausaufgaben", testNow)
	var ov overviewJSON
	c.call("GET", "/api/v1/overview", nil, &ov)
	if len(ov.Requests) != 1 || ov.Requests[0].Reason != "Hausaufgaben" || ov.Requests[0].Person != "Ben" {
		t.Fatalf("overview: %+v", ov)
	}
	if resp := c.call("POST", "/api/v1/requests/"+itoa(q.ID)+"/decide", map[string]any{"approve": true, "minutes": 30}, nil); resp.StatusCode != 200 {
		t.Fatalf("decide: %d", resp.StatusCode)
	}
	if resp := c.call("POST", "/api/v1/requests/"+itoa(q.ID)+"/decide", map[string]any{"approve": false}, &e); resp.StatusCode != http.StatusConflict {
		t.Fatalf("decide twice: %d", resp.StatusCode)
	}
	var done []requestJSON
	c.call("GET", "/api/v1/requests?state=done", nil, &done)
	if len(done) != 1 || done[0].Status != "approved" || done[0].DecidedBy != "mama" {
		t.Fatalf("done: %+v", done)
	}

	if resp := c.call("DELETE", path, nil, nil); resp.StatusCode != http.StatusNoContent {
		t.Fatalf("delete: %d", resp.StatusCode)
	}
}

func TestAPIDevicesAndSettings(t *testing.T) {
	c := apiClient(t, nil)
	_, device := seed(t, c)
	path := "/api/v1/devices/" + itoa(device)
	var d deviceDetailJSON
	c.call("GET", path, nil, &d)
	if d.Hostname != "kid-pc" || !d.Online || len(d.Accounts) != 2 {
		t.Fatalf("device: %+v", d)
	}
	var e apiError
	if resp := c.call("PATCH", path, map[string]any{"accounts": []assignJSON{{UID: 4242}}}, &e); resp.StatusCode != 422 || e.Error != "account" {
		t.Fatalf("unknown account: %d %+v", resp.StatusCode, e)
	}
	c.call("PATCH", path, map[string]any{"auto_updates": false, "accounts": []assignJSON{{UID: 1001, NewPerson: "Mia"}}}, &d)
	if d.AutoUpdates || d.Accounts[1].PersonID == nil {
		t.Fatalf("patched: %+v", d)
	}
	c.st.AddEvents(device, []protocol.Event{{ID: "e1", Kind: protocol.EventLocked, At: testNow.Unix(), Data: map[string]string{"reason": "locked_window"}}})
	c.call("GET", path, nil, &d)
	if len(d.Events) != 1 || !strings.Contains(d.Events[0].Text, "outside the time windows") {
		t.Fatalf("events: %+v", d.Events)
	}
	c.call("POST", path+"/uninstall", map[string]any{}, nil)
	c.call("GET", path, nil, &d)
	if !d.Uninstall {
		t.Fatal("uninstall not pending")
	}

	var s settingsJSON
	c.call("PATCH", "/api/v1/settings", map[string]any{"ntfy_topic": "zeitly-x", "ntfy_token": "geheim", "language": "de"}, &s)
	if s.NtfyTopic != "zeitly-x" || !s.NtfyTokenSet || s.Language != "de" {
		t.Fatalf("settings: %+v", s)
	}
	if resp := c.call("PATCH", "/api/v1/settings", map[string]any{"language": "xx"}, &e); resp.StatusCode != 422 {
		t.Fatalf("language: %d", resp.StatusCode)
	}

	var p parentJSON
	if resp := c.call("POST", "/api/v1/parents", credentials{Name: "papa", Password: "geheim123"}, &p); resp.StatusCode != http.StatusCreated {
		t.Fatalf("add parent: %d", resp.StatusCode)
	}
	if resp := c.call("POST", "/api/v1/parents", credentials{Name: "papa", Password: "geheim123"}, &e); resp.StatusCode != http.StatusConflict {
		t.Fatalf("duplicate parent: %d", resp.StatusCode)
	}
	var parents []parentJSON
	c.call("GET", "/api/v1/parents", nil, &parents)
	if len(parents) != 2 || !parents[0].Self {
		t.Fatalf("parents: %+v", parents)
	}
	if resp := c.call("DELETE", "/api/v1/parents/"+itoa(parents[0].ID), nil, &e); resp.StatusCode != http.StatusConflict {
		t.Fatalf("self delete: %d", resp.StatusCode)
	}
	c.call("DELETE", "/api/v1/parents/"+itoa(p.ID), nil, nil)

	var rule appRuleJSON
	if resp := c.call("POST", "/api/v1/app-rules", appRuleJSON{Key: "x", Name: "X", CmdlineRegex: "(("}, &e); resp.StatusCode != 422 || e.Error != "rule_invalid" {
		t.Fatalf("bad regex: %d %+v", resp.StatusCode, e)
	}
	c.call("POST", "/api/v1/app-rules", appRuleJSON{Key: "minetest", Name: "Minetest", CmdlineRegex: "minetest"}, &rule)
	var rules struct {
		BuiltIn []appRuleJSON `json:"built_in"`
		Custom  []appRuleJSON `json:"custom"`
	}
	c.call("GET", "/api/v1/app-rules", nil, &rules)
	if len(rules.Custom) != 1 || rules.Custom[0].ID != rule.ID || len(rules.BuiltIn) == 0 {
		t.Fatalf("rules: %+v", rules)
	}
}

func TestAPIWizard(t *testing.T) {
	bin := t.TempDir()
	os.WriteFile(filepath.Join(bin, "zeitly-agent-v1"), []byte("ELF"), 0o755)
	host := &fakeHost{}
	c := apiClient(t, func(s *Server) {
		s.Wizard = &Wizard{AgentURL: "https://zeitly.lan:8443", CertSHA256: "ff", BinDir: bin,
			Dial: func(h, u string, pw []byte) (provision.Runner, error) { host.pw = string(pw); return host, nil }}
	})
	var e apiError
	if resp := c.call("POST", "/api/v1/wizard", map[string]string{"host": "a b"}, &e); resp.StatusCode != 422 || e.Error != "wizard_input" {
		t.Fatalf("input: %d %+v", resp.StatusCode, e)
	}
	var wz wizardJSON
	if resp := c.call("POST", "/api/v1/wizard", map[string]string{"host": "testbox.site", "user": "parent", "sudo_password": "pw"}, &wz); resp.StatusCode != http.StatusCreated {
		t.Fatalf("connect: %d", resp.StatusCode)
	}
	if host.pw != "pw" || len(wz.Accounts) == 0 || wz.Hostname != "testbox" {
		t.Fatalf("connected: %+v", wz)
	}
	for _, a := range wz.Accounts {
		if a.UID == 0 {
			t.Fatal("root offered as a kid's account")
		}
	}
	if resp := c.call("POST", "/api/v1/wizard/"+wz.ID, map[string]any{"accounts": []assignJSON{{UID: 1000, NewPerson: "Alex"}}}, &wz); resp.StatusCode != http.StatusAccepted || wz.DeviceID == 0 || wz.Reported {
		t.Fatalf("install: %d %+v", resp.StatusCode, wz)
	}
	acc, _ := c.st.Accounts(wz.DeviceID)
	if len(acc) != 2 || acc[0].PersonID == nil || acc[1].PersonID != nil || !acc[1].Decided {
		t.Fatalf("accounts: %+v", acc)
	}
	var cfg syncclient.Config
	if err := json.Unmarshal(host.config, &cfg); err != nil || cfg.ServerURL != "https://zeitly.lan:8443" || cfg.CertSHA256 != "ff" {
		t.Fatalf("config: %s", host.config)
	}
	if d, err := c.st.DeviceByToken(api.HashToken(cfg.Token)); err != nil || d.ID != wz.DeviceID || d.SSHUser != "parent" {
		t.Fatalf("device=%+v err=%v", d, err)
	}
	for _, cmd := range host.cmds {
		if strings.Contains(cmd, "pw") && !strings.Contains(cmd, "pwd") {
			t.Fatalf("password in command: %s", cmd)
		}
	}
	if resp := c.call("POST", "/api/v1/wizard/"+wz.ID, map[string]any{}, &e); resp.StatusCode != http.StatusConflict {
		t.Fatalf("install twice: %d", resp.StatusCode)
	}
	c.st.DeviceSeen(wz.DeviceID, "testbox", "v1", nil, testNow)
	c.call("GET", "/api/v1/wizard/"+wz.ID, nil, &wz)
	if !wz.Reported || wz.Device == nil {
		t.Fatalf("reported: %+v", wz)
	}
	if resp := c.call("GET", "/api/v1/wizard/nope", nil, &e); resp.StatusCode != http.StatusGone {
		t.Fatalf("unknown run: %d", resp.StatusCode)
	}
}

func TestAPIEvents(t *testing.T) {
	old := eventsPing
	eventsPing = 200 * time.Millisecond
	defer func() { eventsPing = old }()
	live := api.NewHub()
	c := apiClient(t, func(s *Server) { s.Live = live })
	req, _ := http.NewRequest("GET", c.srv.URL+"/api/v1/events", nil)
	resp, err := c.http.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if ct := resp.Header.Get("Content-Type"); ct != "text/event-stream" {
		t.Fatalf("content type %q", ct)
	}
	lines := make(chan string, 100)
	go func() {
		sc := bufio.NewScanner(resp.Body)
		for sc.Scan() {
			lines <- sc.Text()
		}
		close(lines)
	}()
	expect := func(want string) {
		t.Helper()
		timeout := time.After(3 * time.Second)
		for {
			select {
			case l, ok := <-lines:
				if !ok {
					t.Fatalf("stream ended before %q", want)
				}
				if l == want {
					return
				}
			case <-timeout:
				t.Fatalf("no %q", want)
			}
		}
	}
	expect("event: hello")
	expect(": ping")
	// A change through the API wakes the stream.
	person, _ := c.st.CreatePerson("Ben")
	c.call("POST", "/api/v1/persons/"+itoa(person)+"/grant", map[string]int{"minutes": 10}, nil)
	expect("event: change")
	// So does an agent sync (main wires api.Handler.Reported to Live.Kick).
	live.Kick()
	expect("event: change")
	// Signing out ends the stream.
	c.call("POST", "/api/v1/auth/logout", map[string]any{}, nil)
	expect("event: signed_out")
}

// TestOpenAPICoversRoutes checks that docs/api/openapi.yaml names every
// route of the API with its method, and every error code.
func TestOpenAPICoversRoutes(t *testing.T) {
	spec, err := os.ReadFile("../../../docs/api/openapi.yaml")
	if err != nil {
		t.Fatal(err)
	}
	// path -> methods, from the indentation of the YAML.
	doc := map[string]map[string]bool{}
	var cur string
	for _, line := range strings.Split(string(spec), "\n") {
		if strings.HasPrefix(line, "  /") && strings.HasSuffix(line, ":") {
			cur = strings.TrimSuffix(strings.TrimSpace(line), ":")
			doc[cur] = map[string]bool{}
		} else if cur != "" && len(line) > 4 && line[:4] == "    " && line[4] != ' ' {
			doc[cur][strings.ToUpper(strings.TrimSuffix(strings.TrimSpace(line), ":"))] = true
		} else if line != "" && line[0] != ' ' {
			cur = ""
		}
	}
	src, err := os.ReadFile("apiv1.go")
	if err != nil {
		t.Fatal(err)
	}
	re := regexp.MustCompile(`(?:open|auth)\("([A-Z]+) /api/v1(/[^"]*)"`)
	n := 0
	for _, m := range re.FindAllStringSubmatch(string(src), -1) {
		n++
		if !doc[m[2]][m[1]] {
			t.Errorf("openapi.yaml lacks %s %s", m[1], m[2])
		}
	}
	if n < 40 {
		t.Fatalf("only %d routes found", n)
	}
	files, _ := filepath.Glob("apiv1*.go")
	codes := regexp.MustCompile(`apiFail\(w, r, http\.Status\w+, "(\w+)"`)
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		b, _ := os.ReadFile(f)
		for _, m := range codes.FindAllStringSubmatch(string(b), -1) {
			if !regexp.MustCompile(`[\[ ]` + m[1] + `[,\]]`).Match(spec) {
				t.Errorf("openapi.yaml lacks error code %s", m[1])
			}
		}
	}
}

func TestAPIReviewAdditions(t *testing.T) {
	c := apiClient(t, nil)
	person, device := seed(t, c)
	path := "/api/v1/persons/" + itoa(person)

	// Undo: a fresh grant can be taken back, a second undo is too late.
	var g grantJSON
	c.call("POST", path+"/grant", map[string]int{"minutes": 15}, &g)
	if g.ID == 0 {
		t.Fatalf("grant without id: %+v", g)
	}
	if resp := c.call("DELETE", path+"/grants/"+itoa(g.ID), nil, nil); resp.StatusCode != http.StatusNoContent {
		t.Fatalf("undo: %d", resp.StatusCode)
	}
	var e apiError
	if resp := c.call("DELETE", path+"/grants/"+itoa(g.ID), nil, &e); resp.StatusCode != http.StatusConflict || e.Error != "undo_too_late" {
		t.Fatalf("undo twice: %d %+v", resp.StatusCode, e)
	}
	if _, granted, _ := c.st.PersonDay(person, testNow.Add(-time.Hour)); granted != 0 {
		t.Fatalf("granted after undo: %d", granted)
	}

	// A notification's token decides without a session.
	q, _ := c.st.CreateRequest(person, device, 1000, 30, "Hausaufgaben fertig", testNow)
	c.st.AddActionToken(hashToken("tok-1"), q.ID, testNow.Add(time.Hour))
	anon := newClientOn(t, c)
	var rq requestJSON
	if resp := anon.call("GET", "/api/v1/action/tok-1", nil, &rq); resp.StatusCode != 200 || rq.Person != "Ben" || rq.Minutes != 30 {
		t.Fatalf("action view: %d %+v", resp.StatusCode, rq)
	}
	if resp := anon.call("GET", "/api/v1/action/wrong", nil, &e); resp.StatusCode != http.StatusGone {
		t.Fatalf("wrong token: %d", resp.StatusCode)
	}
	// The other parent was quicker: 409 says who.
	c.call("POST", "/api/v1/requests/"+itoa(q.ID)+"/decide", map[string]any{"approve": true, "minutes": 30}, nil)
	if resp := anon.call("POST", "/api/v1/action/tok-1", map[string]any{"approve": false}, &e); resp.StatusCode != http.StatusGone {
		t.Fatalf("used token: %d %+v", resp.StatusCode, e)
	}
	q2, _ := c.st.CreateRequest(person, device, 1000, 15, "", testNow.Add(time.Minute))
	c.st.AddActionToken(hashToken("tok-2"), q2.ID, testNow.Add(time.Hour))
	c.call("POST", "/api/v1/requests/"+itoa(q2.ID)+"/decide", map[string]any{"approve": false}, nil)
	c.st.AddActionToken(hashToken("tok-3"), q2.ID, testNow.Add(time.Hour)) // a token that outlived the decision
	if resp := anon.call("GET", "/api/v1/action/tok-3", nil, &e); resp.StatusCode != http.StatusConflict || !strings.Contains(e.Message, "mama") {
		t.Fatalf("decided elsewhere: %d %+v", resp.StatusCode, e)
	}
	q3, _ := c.st.CreateRequest(person, device, 1000, 60, "", testNow.Add(2*time.Minute))
	c.st.AddActionToken(hashToken("tok-4"), q3.ID, testNow.Add(time.Hour))
	// A token grants no more than the notification offered.
	if resp := anon.call("POST", "/api/v1/action/tok-4", map[string]any{"approve": true, "minutes": 600}, &e); resp.StatusCode != http.StatusUnprocessableEntity || e.Error != "token_minutes" {
		t.Fatalf("600 min by token: %d %+v", resp.StatusCode, e)
	}
	if resp := anon.call("POST", "/api/v1/action/tok-4", map[string]any{"approve": true, "minutes": 60}, nil); resp.StatusCode != 200 {
		t.Fatalf("decide by token: %d", resp.StatusCode)
	}
	if got, _ := c.st.GetRequest(q3.ID); got.Status != "approved" || got.DecidedBy != DecidedByNotification {
		t.Fatalf("token decision: %+v", got)
	}

	// The day's chronicle, newest first, in plain words.
	c.call("POST", path+"/lock", map[string]any{"until": testNow.Add(time.Hour)}, nil)
	c.st.AddEvents(device, []protocol.Event{
		{ID: "x1", Kind: protocol.EventLocked, At: testNow.Add(-time.Minute).Unix(), Data: map[string]string{"uid": "1000", "reason": "locked_window"}},
		{ID: "x2", Kind: protocol.EventLocked, At: testNow.Add(-time.Minute).Unix(), Data: map[string]string{"uid": "1001", "reason": "locked_budget"}},
	})
	var day struct {
		Entries []timelineEntry `json:"entries"`
	}
	if resp := c.call("GET", path+"/timeline", nil, &day); resp.StatusCode != 200 {
		t.Fatalf("timeline: %d", resp.StatusCode)
	}
	kinds := map[string]int{}
	var all []string
	for _, x := range day.Entries {
		kinds[x.Kind]++
		all = append(all, x.Kind+": "+x.Text)
	}
	if kinds["used"] != 1 || kinds["request"] != 3 || kinds["approved"] != 2 || kinds["denied"] != 1 || kinds["lock"] != 1 || kinds["locked"] != 1 || kinds["grant"] != 0 {
		t.Fatalf("timeline kinds %v:\n%s", kinds, strings.Join(all, "\n"))
	}
	if !strings.Contains(strings.Join(all, "\n"), "from a notification") || !strings.Contains(strings.Join(all, "\n"), "outside the time windows (kid-pc)") {
		t.Fatalf("timeline texts:\n%s", strings.Join(all, "\n"))
	}
	if resp := c.call("GET", path+"/timeline?day=2099-01-01", nil, &e); resp.StatusCode != 422 {
		t.Fatalf("future day: %d", resp.StatusCode)
	}
	if resp := c.call("GET", path+"/timeline?day=2026-11-30", nil, &day); resp.StatusCode != 200 || len(day.Entries) != 0 {
		t.Fatalf("yesterday: %d %+v", resp.StatusCode, day.Entries)
	}
}

// seed adds a kid (Ben, 120 minutes a day) with an account on a computer
// that has reported half an hour of use.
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

func TestAPIEnroll(t *testing.T) {
	var e apiError
	c := apiClient(t, nil)
	if resp := c.call("POST", "/api/v1/devices/enroll", map[string]any{}, &e); resp.StatusCode != http.StatusNotFound || e.Error != "wizard_off" {
		t.Fatalf("without wizard: %d %+v", resp.StatusCode, e)
	}
	enroll := &api.Enrollments{}
	c = apiClient(t, func(s *Server) {
		s.Wizard = &Wizard{AgentURL: "https://zeitly.lan:8443", CertSHA256: "ff", KeyPin: "sha256//cGlu", Enroll: enroll}
	})
	var out enrollJSON
	if resp := c.call("POST", "/api/v1/devices/enroll", map[string]any{}, &out); resp.StatusCode != http.StatusCreated {
		t.Fatalf("enroll: %d", resp.StatusCode)
	}
	if out.PackageCommand != "sudo zeitly-agent enroll https://zeitly.lan:8443 "+out.Code+" ff" ||
		out.Command != "curl -sSk --pinnedpubkey 'sha256//cGlu' 'https://zeitly.lan:8443/install/"+out.Code+"' | sudo sh" || out.ExpiresAt.IsZero() {
		t.Fatalf("%+v", out)
	}
	var st enrollStatusJSON
	if c.call("GET", "/api/v1/devices/enroll/"+out.Code, nil, &st); st.State != "waiting" || st.DeviceID != 0 {
		t.Fatalf("%+v", st)
	}
	if c.call("GET", "/api/v1/devices/enroll/nope", nil, &st); st.State != "expired" {
		t.Fatalf("%+v", st)
	}
}

func TestAPIWizardDialErrors(t *testing.T) {
	var dialErr error
	hk := provision.NewHostKeys(t.TempDir())
	os.WriteFile(hk.Path, []byte("kid-pc ssh-ed25519 OLD\nother ssh-ed25519 KEEP\n"), 0o600)
	c := apiClient(t, func(s *Server) {
		s.Wizard = &Wizard{AgentURL: "https://zeitly.lan:8443", HostKeys: hk,
			Dial: func(h, u string, pw []byte) (provision.Runner, error) { return nil, dialErr }}
	})
	for err, want := range map[error]string{provision.ErrAuth: "wizard_auth", provision.ErrUnreachable: "wizard_unreachable",
		provision.ErrHostKey: "wizard_host_key", os.ErrInvalid: "wizard_connect"} {
		dialErr = err
		var e apiError
		if c.call("POST", "/api/v1/wizard", map[string]any{"host": "kid-pc"}, &e); e.Error != want {
			t.Errorf("%v: %+v", err, e)
		}
	}
	if b, _ := os.ReadFile(hk.Path); !strings.Contains(string(b), "OLD") {
		t.Fatal("host key forgotten without the parent's word")
	}
	c.call("POST", "/api/v1/wizard", map[string]any{"host": "kid-pc", "forget_host_key": true}, nil)
	if b, _ := os.ReadFile(hk.Path); string(b) != "other ssh-ed25519 KEEP\n" {
		t.Fatalf("known_hosts: %q", b)
	}
}
