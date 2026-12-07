package i18n

import (
	"regexp"
	"sort"
	"testing"
	"time"
)

func TestParse(t *testing.T) {
	cases := map[string]Lang{
		"de_DE.UTF-8": DE, "de_AT.UTF-8": DE, "de_CH.UTF-8": DE, "de-CH": DE, "de": DE,
		"DE_de": DE, "en_US.UTF-8": EN, "fr_FR": EN, "": EN, "C": EN, "deu": EN,
	}
	for in, want := range cases {
		if got := Parse(in); got != want {
			t.Errorf("Parse(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestFromAcceptLanguage(t *testing.T) {
	cases := map[string]Lang{
		"de-AT,de;q=0.9,en;q=0.8": DE,
		"en-US,en;q=0.9,de;q=0.8": EN,
		"fr-FR,de;q=0.7":          DE,
		"fr-FR":                   EN,
		"en;q=0.5,de;q=0.9":       DE,
		"de;q=0,en":               EN,
		"":                        EN,
	}
	for in, want := range cases {
		if got := FromAcceptLanguage(in); got != want {
			t.Errorf("FromAcceptLanguage(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestFallback(t *testing.T) {
	if got := DE.T("no.such.key"); got != "no.such.key" {
		t.Errorf("missing key: got %q", got)
	}
}

var verb = regexp.MustCompile(`%(\[\d+\])?[-+# 0]*\d*(\.\d+)?[a-zA-Z%]`)

func verbs(s string) []string {
	v := verb.FindAllString(s, -1)
	sort.Strings(v)
	return v
}

// TestCatalogsComplete: every key exists in every language and uses the
// same format verbs, so no language can crash or drop a value.
func TestCatalogsComplete(t *testing.T) {
	for _, l := range All {
		for _, other := range All {
			for k, v := range catalogs[l] {
				ov, ok := catalogs[other][k]
				if !ok {
					t.Errorf("key %q exists in %s but not in %s", k, l, other)
					continue
				}
				a, b := verbs(v), verbs(ov)
				if len(a) != len(b) {
					t.Errorf("key %q: verbs %v (%s) vs %v (%s)", k, a, l, b, other)
					continue
				}
				for i := range a {
					if a[i] != b[i] {
						t.Errorf("key %q: verbs %v (%s) vs %v (%s)", k, a, l, b, other)
						break
					}
				}
			}
		}
	}
}

func TestCatalogFillsGapsWithEnglish(t *testing.T) {
	c := DE.Catalog("agent.window.")
	if c["agent.window.request.send"] != "Anfrage senden" || len(c) != len(EN.Catalog("agent.window.")) {
		t.Fatalf("catalog: %v", c)
	}
	if _, ok := c["agent.status.ask"]; ok {
		t.Fatal("key outside the prefix")
	}
}

func TestWhen(t *testing.T) {
	loc, _ := time.LoadLocation("Europe/Berlin")
	now := time.Date(2026, 12, 7, 21, 0, 0, 0, loc) // Monday
	cases := []struct {
		at     time.Time
		de, en string
	}{
		{time.Date(2026, 12, 7, 22, 0, 0, 0, loc), "ab 22:00", "at 22:00"},
		{time.Date(2026, 12, 8, 7, 0, 0, 0, loc), "ab morgen 07:00", "tomorrow at 07:00"},
		{time.Date(2026, 12, 11, 7, 0, 0, 0, loc), "ab Freitag 07:00", "on Friday at 07:00"},
		{time.Date(2026, 12, 13, 7, 0, 0, 0, loc), "ab Sonntag 07:00", "on Sunday at 07:00"},
	}
	for _, c := range cases {
		if got := DE.When(now, c.at); got != c.de {
			t.Errorf("de %s: %q", c.at, got)
		}
		if got := EN.When(now, c.at); got != c.en {
			t.Errorf("en %s: %q", c.at, got)
		}
	}
}
