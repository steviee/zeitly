// Package i18n holds zeitly's user-facing texts and picks the language.
//
// Every text lives in a catalog keyed by a stable string ID. Each language
// registers its catalog in init() from its own file (agent_*.go, server_*.go),
// so agent and server texts can evolve independently. A test checks that
// every key exists in every language with the same format verbs.
//
// Language choice: a German locale ("de", "de_DE.UTF-8", "de-AT", "de_CH", …)
// selects German, everything else selects English.
package i18n

import (
	"fmt"
	"os"
	"sort"
	"strings"
	"time"
)

// Lang is a supported UI language.
type Lang string

const (
	EN Lang = "en"
	DE Lang = "de"
)

// Default is used when nothing better is known.
const Default = EN

// All lists the supported languages in display order.
var All = []Lang{EN, DE}

var catalogs = map[Lang]map[string]string{}

// register merges texts into a language's catalog. Duplicate keys panic so
// that two files cannot silently fight over one key.
func register(l Lang, texts map[string]string) {
	c := catalogs[l]
	if c == nil {
		c = map[string]string{}
		catalogs[l] = c
	}
	for k, v := range texts {
		if _, dup := c[k]; dup {
			panic("i18n: duplicate key " + string(l) + "/" + k)
		}
		c[k] = v
	}
}

// Parse returns the language for a locale or language tag such as
// "de_AT.UTF-8", "de-CH" or "en_US". Unknown or empty input yields Default.
func Parse(locale string) Lang {
	s := strings.ToLower(strings.TrimSpace(locale))
	if i := strings.IndexAny(s, "_-.@"); i >= 0 {
		s = s[:i]
	}
	if s == "de" {
		return DE
	}
	return Default
}

// Valid reports whether l is a supported language.
func Valid(l Lang) bool {
	for _, x := range All {
		if x == l {
			return true
		}
	}
	return false
}

// FromAcceptLanguage picks the first supported language from an HTTP
// Accept-Language header, honouring q-values. Falls back to Default.
func FromAcceptLanguage(header string) Lang {
	type cand struct {
		tag string
		q   float64
		pos int
	}
	var cands []cand
	for i, part := range strings.Split(header, ",") {
		fields := strings.Split(strings.TrimSpace(part), ";")
		tag := strings.TrimSpace(fields[0])
		if tag == "" {
			continue
		}
		q := 1.0
		for _, f := range fields[1:] {
			f = strings.TrimSpace(f)
			if strings.HasPrefix(f, "q=") {
				fmt.Sscanf(f[2:], "%g", &q)
			}
		}
		cands = append(cands, cand{tag, q, i})
	}
	sort.SliceStable(cands, func(a, b int) bool { return cands[a].q > cands[b].q })
	for _, c := range cands {
		if c.q <= 0 {
			continue
		}
		base := strings.ToLower(c.tag)
		if i := strings.IndexAny(base, "_-"); i >= 0 {
			base = base[:i]
		}
		if Valid(Lang(base)) {
			return Lang(base)
		}
	}
	return Default
}

// FromEnv picks the language from the process environment, using the usual
// precedence LC_ALL > LC_MESSAGES > LANG.
func FromEnv() Lang {
	for _, k := range []string{"LC_ALL", "LC_MESSAGES", "LANG"} {
		if v := os.Getenv(k); v != "" && v != "C" && v != "POSIX" {
			return Parse(v)
		}
	}
	return Default
}

// T returns the text for key in language l, formatted with args like
// fmt.Sprintf. Missing keys fall back to English, then to the key itself,
// so a forgotten translation never shows an empty string.
func (l Lang) T(key string, args ...any) string {
	s, ok := catalogs[l][key]
	if !ok {
		s, ok = catalogs[EN][key]
	}
	if !ok {
		s = key
	}
	if len(args) == 0 {
		return s
	}
	return fmt.Sprintf(s, args...)
}

// N returns the singular form key+".one" when n == 1 and key+".other"
// otherwise, formatted with n followed by args.
func (l Lang) N(key string, n int, args ...any) string {
	suffix := ".other"
	if n == 1 {
		suffix = ".one"
	}
	return l.T(key+suffix, append([]any{n}, args...)...)
}

// Name is the language's own name, for language switchers.
func (l Lang) Name() string {
	switch l {
	case DE:
		return "Deutsch"
	default:
		return "English"
	}
}

// Catalog returns every text whose key starts with prefix, in language l
// with English filling gaps, for programs outside Go (the status window).
func (l Lang) Catalog(prefix string) map[string]string {
	out := map[string]string{}
	for _, lang := range []Lang{EN, l} {
		for k, v := range catalogs[lang] {
			if strings.HasPrefix(k, prefix) {
				out[k] = v
			}
		}
	}
	return out
}

// When phrases a coming moment t relative to now for "Back …" sentences:
// "ab 14:00" / "ab morgen 07:00" / "ab Montag 07:00" in German, "at 14:00"
// / "tomorrow at 07:00" / "on Monday at 07:00" in English. t is shown in
// now's location.
func (l Lang) When(now, t time.Time) string {
	t = t.In(now.Location())
	clock := t.Format("15:04")
	y, m, d := now.Date()
	today := time.Date(y, m, d, 0, 0, 0, 0, now.Location())
	switch {
	case t.Before(today.AddDate(0, 0, 1)):
		return l.T("agent.when.today", clock)
	case t.Before(today.AddDate(0, 0, 2)):
		return l.T("agent.when.tomorrow", clock)
	}
	return l.T("agent.when.weekday", l.T(fmt.Sprintf("agent.weekday.%d", int(t.Weekday()))), clock)
}
