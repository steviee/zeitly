// Package notify tells the parents about time requests via ntfy and takes
// their decision through one-time links (spec 7.4).
//
// Push texts and the pages behind the action links use the server language
// (store.SettingLanguage, chosen on the Settings page), not a browser's:
// a push has no browser, and the phone that taps a button may not be the
// one that set up zeitly.
package notify

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/steviee/zeitly/internal/budget"
	"github.com/steviee/zeitly/internal/i18n"
	"github.com/steviee/zeitly/internal/server/store"
)

// Settings keys (web UI, Settings page).
const (
	SettingNtfyURL   = "ntfy_url"   // e.g. https://ntfy.sh
	SettingNtfyTopic = "ntfy_topic" // empty: no notifications
	SettingNtfyToken = "ntfy_token"
	SettingPublicURL = "public_url" // address of the web UI on the home network
)

// Sender notifies about a new request.
type Sender interface {
	Request(r store.Request, person string, device string) error
}

// Ntfy sends requests with action buttons to an ntfy topic.
type Ntfy struct {
	BaseURL, Topic, AuthToken, PublicURL string
	Store                                *store.Store
	HTTP                                 *http.Client
	Now                                  func() time.Time // nil: time.Now
	Lang                                 i18n.Lang        // language of the message; "" = i18n.Default
}

type action struct {
	Action string `json:"action"`
	Label  string `json:"label"`
	URL    string `json:"url"`
	Method string `json:"method,omitempty"`
	Clear  bool   `json:"clear,omitempty"`
}

type message struct {
	Topic    string   `json:"topic"`
	Title    string   `json:"title"`
	Message  string   `json:"message"`
	Click    string   `json:"click,omitempty"`
	Tags     []string `json:"tags,omitempty"`
	Priority int      `json:"priority,omitempty"`
	Actions  []action `json:"actions"`
}

// Request creates a one-time token and sends the message.
func (n *Ntfy) Request(r store.Request, person, device string) error {
	token, err := newToken()
	if err != nil {
		return err
	}
	if err := n.Store.AddActionToken(hashToken(token), r.ID, r.CreatedAt.Add(store.RequestTTL)); err != nil {
		return err
	}
	base := strings.TrimRight(n.PublicURL, "/")
	link := func(d string) string { return base + "/a/" + token + "?d=" + d }
	l := n.lang()
	body := l.T("ntfy.on_device", device)
	if u := n.usageToday(l, r.PersonID); u != "" {
		body += " " + u
	}
	if r.Reason != "" {
		body += " " + l.T("ntfy.reason", r.Reason)
	}
	msg := message{
		Topic:    n.Topic,
		Title:    l.N("ntfy.title", r.Minutes, person),
		Message:  body,
		Click:    base + "/requests",
		Tags:     []string{"hourglass_flowing_sand"},
		Priority: 4,
		Actions: []action{
			{Action: "http", Label: l.T("ntfy.add", 15), URL: link("15"), Method: http.MethodPost, Clear: true},
			{Action: "http", Label: l.T("ntfy.add", 30), URL: link("30"), Method: http.MethodPost, Clear: true},
			{Action: "http", Label: l.T("ntfy.no"), URL: link("no"), Method: http.MethodPost, Clear: true},
		},
	}
	b, err := json.Marshal(msg)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(n.BaseURL, "/")+"/", bytes.NewReader(b))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	if n.AuthToken != "" {
		req.Header.Set("Authorization", "Bearer "+n.AuthToken)
	}
	client := n.HTTP
	if client == nil {
		client = http.DefaultClient
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 300))
		return fmt.Errorf("ntfy: http %d: %s", resp.StatusCode, bytes.TrimSpace(msg))
	}
	return nil
}

func (n *Ntfy) lang() i18n.Lang {
	if i18n.Valid(n.Lang) {
		return n.Lang
	}
	return i18n.Default
}

// FromSettings reads the ntfy settings (and the server language) anew for
// every request, so changes in the UI apply at once. Without a topic,
// nothing is sent.
type FromSettings struct {
	Store     *store.Store
	HTTP      *http.Client
	PublicURL string // default if nothing is set in the UI
}

func (f *FromSettings) Request(r store.Request, person, device string) error {
	get := func(k string) string { v, _ := f.Store.Setting(k); return strings.TrimSpace(v) }
	topic := get(SettingNtfyTopic)
	if topic == "" {
		return nil
	}
	base := get(SettingNtfyURL)
	if base == "" {
		base = "https://ntfy.sh"
	}
	public := get(SettingPublicURL)
	if public == "" {
		public = f.PublicURL
	}
	n := &Ntfy{BaseURL: base, Topic: topic, AuthToken: get(SettingNtfyToken), PublicURL: public, Store: f.Store, HTTP: f.HTTP,
		Lang: f.Store.Language()}
	return n.Request(r, person, device)
}

// usageToday describes a person's usage today for the parents, e.g.
// "Used 2 h 10 min today, 40 min of it Minecraft."
func (n *Ntfy) usageToday(l i18n.Lang, personID int64) string {
	p, err := n.Store.GetPerson(personID)
	if err != nil {
		return ""
	}
	now := time.Now()
	if n.Now != nil {
		now = n.Now()
	}
	start := budget.DayStart(now, p.ResetHHMM)
	used, _, err := n.Store.PersonDay(personID, start)
	if err != nil {
		return ""
	}
	text := l.T("ntfy.used_today", fmtMin(l, used))
	if apps, err := n.Store.AppUsage(personID, start, start.AddDate(0, 0, 1)); err == nil && len(apps) > 0 && used > 0 {
		text = l.T("ntfy.used_today_app", fmtMin(l, used), fmtMin(l, apps[0].Minutes), apps[0].Name)
	}
	return text
}

// fmtMin formats minutes as "1 h 20 min".
func fmtMin(l i18n.Lang, n int) string {
	if n < 60 {
		return l.T("server.dur.min", n)
	}
	if n%60 == 0 {
		return l.T("server.dur.h", n/60)
	}
	return l.T("server.dur.hmin", n/60, n%60)
}
