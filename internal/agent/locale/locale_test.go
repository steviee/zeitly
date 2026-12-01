package locale

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/steviee/zeitly/internal/i18n"
)

func write(t *testing.T, root, rel, content string) {
	t.Helper()
	p := filepath.Join(root, rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func account(lang string) string {
	return "[User]\nLanguage=" + lang + "\nXSession=gnome\nSystemAccount=false\n"
}

func TestForUser(t *testing.T) {
	cases := []struct {
		name    string
		account string // AccountsService file content; "" = no file
		conf    string // locale.conf content; "" = no file
		want    i18n.Lang
	}{
		{"nothing at all", "", "", i18n.EN},
		{"account German", account("de_DE.UTF-8"), "", i18n.DE},
		{"account Austrian", account("de_AT.UTF-8"), "", i18n.DE},
		{"account Swiss", account("de_CH.UTF-8"), "", i18n.DE},
		{"account French", account("fr_FR.UTF-8"), "", i18n.EN},
		{"account wins over system", account("en_US.UTF-8"), "LANG=de_DE.UTF-8\n", i18n.EN},
		{"account German over English system", account("de_DE.UTF-8"), "LANG=en_US.UTF-8\n", i18n.DE},
		{"empty account language falls back to system", account(""), "LANG=de_DE.UTF-8\n", i18n.DE},
		{"no Language key falls back to system", "[User]\nXSession=gnome\n", "LANG=de_CH.UTF-8\n", i18n.DE},
		{"Language outside [User] is ignored", "[Other]\nLanguage=de_DE.UTF-8\n", "", i18n.EN},
		{"language list uses first entry", account("de_AT.UTF-8:en_US.UTF-8"), "", i18n.DE},
		// Current AccountsService (as written by SetLanguage on CachyOS):
		{"Languages key", "[User]\nLanguages=en_US.UTF-8;\nSession=\n", "LANG=de_DE.UTF-8\n", i18n.EN},
		{"Languages list", "[User]\nLanguages=de_CH.UTF-8;en_US.UTF-8;\n", "", i18n.DE},
		{"Languages wins over Language", "[User]\nLanguage=de_DE.UTF-8\nLanguages=en_US.UTF-8;\n", "", i18n.EN},
		{"empty Languages falls back to Language", "[User]\nLanguages=\nLanguage=de_DE.UTF-8\n", "LANG=en_US.UTF-8\n", i18n.DE},
		{"empty Languages falls back to system", "[User]\nLanguages=;\n", "LANG=de_AT.UTF-8\n", i18n.DE},
		{"system German", "", "LANG=de_DE.UTF-8\n", i18n.DE},
		{"system quoted", "", "LANG=\"de_AT.UTF-8\"\n", i18n.DE},
		{"system French", "", "LANG=fr_FR.UTF-8\n", i18n.EN},
		{"LC_MESSAGES wins over LANG", "", "LANG=de_DE.UTF-8\nLC_MESSAGES=en_US.UTF-8\n", i18n.EN},
		{"LC_MESSAGES German", "", "LANG=en_US.UTF-8\nLC_MESSAGES=de_DE.UTF-8\n", i18n.DE},
		{"comments ignored", "", "# LANG=de_DE.UTF-8\nLANG=en_GB.UTF-8\n", i18n.EN},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			root := t.TempDir()
			if c.account != "" {
				write(t, root, "var/lib/AccountsService/users/kid", c.account)
			}
			if c.conf != "" {
				write(t, root, "etc/locale.conf", c.conf)
			}
			if got := ForUser(root, "kid"); got != c.want {
				t.Errorf("got %q, want %q", got, c.want)
			}
		})
	}
}

func TestForUserOtherAccount(t *testing.T) {
	root := t.TempDir()
	write(t, root, "var/lib/AccountsService/users/anna", account("de_DE.UTF-8"))
	write(t, root, "etc/locale.conf", "LANG=en_US.UTF-8\n")
	if got := ForUser(root, "anna"); got != i18n.DE {
		t.Errorf("anna: %q", got)
	}
	if got := ForUser(root, "ben"); got != i18n.EN {
		t.Errorf("ben must use the system locale: %q", got)
	}
}

func TestForUserRejectsPaths(t *testing.T) {
	root := t.TempDir()
	write(t, root, "var/lib/AccountsService/evil", account("de_DE.UTF-8"))
	for _, name := range []string{"../evil", "..", "a/b", ""} {
		if got := ForUser(root, name); got != i18n.EN {
			t.Errorf("%q: %q", name, got)
		}
	}
}

func TestEmptyRootIsEnglish(t *testing.T) {
	if got := ForUser("", "kid"); got != i18n.EN {
		t.Errorf("got %q", got)
	}
}
