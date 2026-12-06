package window

import (
	"encoding/json"
	"regexp"
	"strconv"
	"testing"

	"github.com/steviee/zeitly/internal/i18n"
)

// TestScriptExitCode: Go and the script agree on the "not available" code.
func TestScriptExitCode(t *testing.T) {
	if !regexp.MustCompile(`const EXIT_MISSING = ` + strconv.Itoa(ExitMissing) + `;`).MatchString(Script) {
		t.Fatal("EXIT_MISSING in status-window.js differs from ExitMissing")
	}
}

// TestScriptKeysExist: every text key the script uses is in the catalog it
// gets, in every language.
func TestScriptKeysExist(t *testing.T) {
	keys := regexp.MustCompile(`\b[TN]\('(agent\.[a-z0-9_.]+)'`).FindAllStringSubmatch(Script, -1)
	if len(keys) < 20 {
		t.Fatalf("only %d keys found", len(keys))
	}
	for _, l := range i18n.All {
		var texts map[string]string
		if err := json.Unmarshal([]byte(Texts(l)), &texts); err != nil {
			t.Fatal(err)
		}
		for _, k := range keys {
			key := k[1]
			if k[0][0] == 'N' {
				key += ".other"
			}
			if _, ok := texts[key]; !ok {
				t.Errorf("%s: %s missing", l, key)
			}
		}
	}
}
