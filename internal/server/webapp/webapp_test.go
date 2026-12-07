package webapp

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
)

func TestHandler(t *testing.T) {
	boot := "\n\t__sveltekit_x = {};\n"
	sum := sha256.Sum256([]byte(boot))
	files := fstest.MapFS{
		"200.html":                      {Data: []byte(`<html><script type="module" src="/app/x.js"></script><script>` + boot + `</script></html>`)},
		"_app/immutable/entry/start.js": {Data: []byte("x")},
		"service-worker.js":             {Data: []byte("sw")},
		"manifest.webmanifest":          {Data: []byte("{}")},
	}
	h, built := New(files)
	if !built {
		t.Fatal("not built")
	}
	get := func(p string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", p, nil))
		return w
	}
	w := get("/persons/3")
	if w.Code != 200 || !strings.Contains(w.Body.String(), "__sveltekit_x") {
		t.Fatalf("fallback: %d %s", w.Code, w.Body)
	}
	if csp := w.Header().Get("Content-Security-Policy"); !strings.Contains(csp, "'sha256-"+base64.StdEncoding.EncodeToString(sum[:])+"'") || strings.Count(csp, "sha256-") != 1 {
		t.Fatalf("csp: %s", csp)
	}
	if w := get("/_app/immutable/entry/start.js"); w.Code != 200 || !strings.Contains(w.Header().Get("Cache-Control"), "immutable") {
		t.Fatalf("immutable: %d %v", w.Code, w.Header())
	}
	if w := get("/service-worker.js"); w.Header().Get("Service-Worker-Allowed") != "/" || w.Body.String() != "sw" {
		t.Fatalf("sw: %v", w.Header())
	}
	// The old /app/ addresses: redirects, and a worker that retires itself.
	if w := get("/app/persons/3?x=1"); w.Code != 301 || w.Header().Get("Location") != "/persons/3?x=1" {
		t.Fatalf("legacy: %d %v", w.Code, w.Header())
	}
	if w := get("/app"); w.Code != 301 || w.Header().Get("Location") != "/" {
		t.Fatalf("legacy root: %d %v", w.Code, w.Header())
	}
	if w := get("/app/service-worker.js"); w.Code != 200 || !strings.Contains(w.Body.String(), "unregister") {
		t.Fatalf("legacy sw: %d %s", w.Code, w.Body)
	}
	if w := get("/manifest.webmanifest"); w.Header().Get("Content-Type") != "application/manifest+json" {
		t.Fatalf("manifest: %v", w.Header())
	}
	if w := get("/missing.js"); w.Code != 404 {
		t.Fatalf("missing asset: %d", w.Code)
	}
	if w := get("/x/../../etc/passwd"); w.Code != 200 || !strings.Contains(w.Body.String(), "__sveltekit_x") {
		t.Fatalf("traversal: %d", w.Code)
	}
	if h, built := New(fstest.MapFS{}); built {
		t.Fatal("empty build")
	} else if w := httptest.NewRecorder(); true {
		h.ServeHTTP(w, httptest.NewRequest("GET", "/", nil))
		if w.Code != 503 {
			t.Fatalf("unbuilt: %d", w.Code)
		}
	}
}

// The app's two catalogs must have the same keys, so no screen falls
// back to English or shows a raw key in one language.
func TestCatalogsMatch(t *testing.T) {
	load := func(lang string) map[string]string {
		b, err := os.ReadFile(filepath.Join("..", "..", "..", "web", "src", "lib", "i18n", lang+".json"))
		if err != nil {
			t.Fatal(err)
		}
		var m map[string]string
		if err := json.Unmarshal(b, &m); err != nil {
			t.Fatalf("%s.json: %v", lang, err)
		}
		return m
	}
	de, en := load("de"), load("en")
	for k := range de {
		if _, ok := en[k]; !ok {
			t.Errorf("en.json lacks %q", k)
		}
	}
	for k := range en {
		if _, ok := de[k]; !ok {
			t.Errorf("de.json lacks %q", k)
		}
	}
	for k, v := range de {
		if strings.Count(v, "{") != strings.Count(en[k], "{") {
			t.Errorf("%q: placeholders differ between de and en", k)
		}
	}
}
