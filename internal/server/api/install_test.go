package api

import (
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func (e *env) get(path string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	e.h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
	return rec
}

func TestInstallScript(t *testing.T) {
	e := newEnv(t)
	e.h.Enroll = &Enrollments{}
	e.h.AgentURL, e.h.CertSHA256, e.h.KeyPin = "https://zeitly.example:8443/", "ff", "sha256//cGlu"
	e.h.BinDir = t.TempDir()
	os.WriteFile(filepath.Join(e.h.BinDir, "zeitly-agent-9.9.9"), []byte("ELF"), 0o755)
	code, _ := e.h.Enroll.New(now)

	for _, lang := range []string{"en", "de"} {
		e.s.SetSetting("language", lang)
		rec := e.get("/install/" + code)
		body := rec.Body.String()
		if rec.Code != http.StatusOK || !strings.HasSuffix(body, "main </dev/null\n") {
			t.Fatalf("%s: %d\n%s", lang, rec.Code, body)
		}
		for _, want := range []string{"SERVER='https://zeitly.example:8443'\n", "CODE='" + code + "'", "PIN='sha256//cGlu'", "9.9.9"} {
			if !strings.Contains(body, want) {
				t.Errorf("%s: %q missing", lang, want)
			}
		}
		if strings.Contains(body, "install.") && strings.Contains(body, "'install.") {
			t.Errorf("%s: untranslated text", lang)
		}
		sh := exec.Command("sh", "-n")
		sh.Stdin = strings.NewReader(body)
		if out, err := sh.CombinedOutput(); err != nil {
			t.Errorf("%s: %v %s", lang, err, out)
		}
	}
	// Fetching does not use up the code.
	if rec := e.get("/install/" + code + "/agent"); rec.Code != http.StatusOK || rec.Body.String() != "ELF" {
		t.Fatalf("agent: %d %q", rec.Code, rec.Body)
	}
	if ok, _ := e.h.Enroll.take(code, now); !ok {
		t.Fatal("code used up by the download")
	}
	if rec := e.get("/install/" + code + "/agent"); rec.Code != http.StatusForbidden {
		t.Fatalf("agent without a valid code: %d", rec.Code)
	}
	// The error is a script too: it goes into a shell.
	sh := exec.Command("sh")
	sh.Stdin = strings.NewReader(e.get("/install/" + code).Body.String())
	if out, err := sh.CombinedOutput(); err == nil || !strings.HasPrefix(string(out), "zeitly: ") {
		t.Fatalf("%v %s", err, out)
	}
}
