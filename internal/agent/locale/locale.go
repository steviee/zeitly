// Package locale picks the language for texts that the agent (running as
// root) shows to one specific account: notifications, dialogs and login
// denials.
//
// Order:
//  1. the account's own language from AccountsService
//     (<root>/var/lib/AccountsService/users/<name>, key Languages= or the
//     older Language= in [User]);
//     GNOME writes it when the user picks a language in Settings;
//  2. the system locale from <root>/etc/locale.conf (LC_MESSAGES wins over
//     LANG);
//  3. English.
//
// Nothing is cached: the files are tiny and read again on every call, so a
// language change takes effect with the next notification or login.
package locale

import (
	"bufio"
	"os"
	"path/filepath"
	"strings"

	"github.com/steviee/zeitly/internal/i18n"
)

const (
	accountsDir = "var/lib/AccountsService/users"
	localeConf  = "etc/locale.conf"
)

// ForUser returns the language for the account name. root is the file
// system root ("/" in production, a temp dir in tests); an empty root
// means "no files", i.e. English.
func ForUser(root, name string) i18n.Lang {
	if root == "" {
		return i18n.Default
	}
	if l, ok := accountLanguage(root, name); ok {
		return i18n.Parse(l)
	}
	if l, ok := systemLocale(root); ok {
		return i18n.Parse(l)
	}
	return i18n.Default
}

// validName rejects names that could escape the AccountsService directory.
func validName(name string) bool {
	return name != "" && name != "." && name != ".." && !strings.ContainsAny(name, "/\x00")
}

// accountLanguage reads Language= from the account's AccountsService file.
// An empty value means "use the system default" and yields ok=false.
func accountLanguage(root, name string) (string, bool) {
	if !validName(name) {
		return "", false
	}
	f, err := os.Open(filepath.Join(root, accountsDir, name))
	if err != nil {
		return "", false
	}
	defer f.Close()
	// Current AccountsService writes "Languages=de_DE.UTF-8;" (a ';'-separated
	// list); older versions wrote "Language=de_DE.UTF-8". Both may be present;
	// the newer key wins.
	section, language, languages := "", "", ""
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || line[0] == '#' || line[0] == ';' {
			continue
		}
		if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
			section = line[1 : len(line)-1]
			continue
		}
		if section != "User" {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		switch strings.TrimSpace(k) {
		case "Language":
			language = firstOfList(v)
		case "Languages":
			languages = firstOfList(v)
		}
	}
	if languages != "" {
		return languages, true
	}
	return language, language != ""
}

// firstOfList returns the first entry of a ';'- or ':'-separated list of
// locale preferences, or "" if there is none.
func firstOfList(v string) string {
	for _, part := range strings.FieldsFunc(v, func(r rune) bool { return r == ';' || r == ':' }) {
		if p := strings.TrimSpace(part); p != "" {
			return p
		}
	}
	return ""
}

// systemLocale reads LC_MESSAGES or LANG from locale.conf. LC_MESSAGES
// wins because it governs the language of messages.
func systemLocale(root string) (string, bool) {
	f, err := os.Open(filepath.Join(root, localeConf))
	if err != nil {
		return "", false
	}
	defer f.Close()
	vals := map[string]string{}
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || line[0] == '#' {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		vals[strings.TrimSpace(k)] = strings.Trim(strings.TrimSpace(v), `"'`)
	}
	for _, k := range []string{"LC_MESSAGES", "LANG"} {
		if v := vals[k]; v != "" {
			return v, true
		}
	}
	return "", false
}
