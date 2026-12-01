// Package notify benachrichtigt die Eltern per ntfy über Zeitanfragen und
// nimmt ihre Entscheidung über Einmal-Links entgegen (Spec 7.4).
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

	"github.com/steviee/zeitly/internal/server/store"
)

// Einstellungs-Schlüssel (Web-UI, Einstellungen).
const (
	SettingNtfyURL   = "ntfy_url"   // z. B. https://ntfy.sh
	SettingNtfyTopic = "ntfy_topic" // leer: keine Benachrichtigung
	SettingNtfyToken = "ntfy_token"
	SettingPublicURL = "public_url" // Adresse des Web-UI im Heimnetz
)

// Sender benachrichtigt über eine neue Anfrage.
type Sender interface {
	Request(r store.Request, person string, device string) error
}

// Ntfy schickt Anfragen mit Aktionsknöpfen an ein ntfy-Topic.
type Ntfy struct {
	BaseURL, Topic, AuthToken, PublicURL string
	Store                                *store.Store
	HTTP                                 *http.Client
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

// Request legt ein Einmal-Token an und schickt die Nachricht.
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
	body := fmt.Sprintf("Auf %s.", device)
	if r.Reason != "" {
		body = fmt.Sprintf("Auf %s. Grund: %s", device, r.Reason)
	}
	msg := message{
		Topic:    n.Topic,
		Title:    fmt.Sprintf("%s möchte %d Minuten mehr", person, r.Minutes),
		Message:  body,
		Click:    base + "/requests",
		Tags:     []string{"hourglass_flowing_sand"},
		Priority: 4,
		Actions: []action{
			{Action: "http", Label: "+15", URL: link("15"), Method: http.MethodPost, Clear: true},
			{Action: "http", Label: "+30", URL: link("30"), Method: http.MethodPost, Clear: true},
			{Action: "http", Label: "Nein", URL: link("no"), Method: http.MethodPost, Clear: true},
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

// FromSettings liest die ntfy-Einstellungen bei jeder Anfrage neu, damit
// Änderungen im UI sofort gelten. Ohne Topic wird nichts verschickt.
type FromSettings struct {
	Store     *store.Store
	HTTP      *http.Client
	PublicURL string // Standard, falls im UI nichts eingetragen ist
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
	n := &Ntfy{BaseURL: base, Topic: topic, AuthToken: get(SettingNtfyToken), PublicURL: public, Store: f.Store, HTTP: f.HTTP}
	return n.Request(r, person, device)
}
