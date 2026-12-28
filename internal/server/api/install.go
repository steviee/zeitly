package api

import (
	_ "embed"
	"net/http"
	"strings"
	"text/template"

	"github.com/steviee/zeitly/internal/i18n"
)

// The one-command install (one-command spec): the parent app shows
//
//	curl -sSk --pinnedpubkey 'sha256//…' https://server:8443/install/<code> | sudo sh
//
// The script and the agent binary come from this server, over the
// connection whose key curl pins. Both only need a valid one-time code; the
// code is used up by the enroll call at the end of the script.

//go:embed install.sh.tmpl
var installScript string

// InstallCommand is the command that installs and connects a PC.
func InstallCommand(agentURL, keyPin, code string) string {
	return "curl -sSk --pinnedpubkey '" + keyPin + "' '" + strings.TrimRight(agentURL, "/") + "/install/" + code + "' | sudo sh"
}

func shQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// scriptError answers with a script that only prints the reason: the answer
// goes straight into a shell.
func scriptError(w http.ResponseWriter, status int, msg string) {
	w.Header().Set("Content-Type", "text/x-shellscript; charset=utf-8")
	w.WriteHeader(status)
	_, _ = w.Write([]byte("printf 'zeitly: %s\\n' " + shQuote(msg) + " >&2; exit 1\n"))
}

// installAllowed checks the code in the path without using it up.
func (h *Handler) installAllowed(w http.ResponseWriter, r *http.Request, lang i18n.Lang) bool {
	if h.Enroll == nil || h.AgentURL == "" {
		scriptError(w, http.StatusNotFound, lang.T("install.off"))
		return false
	}
	ok, throttled := h.Enroll.check(r.PathValue("code"), h.Now())
	switch {
	case throttled:
		scriptError(w, http.StatusTooManyRequests, lang.T("install.throttled"))
	case !ok:
		scriptError(w, http.StatusForbidden, lang.T("install.code"))
	}
	return ok
}

func (h *Handler) installScript(w http.ResponseWriter, r *http.Request) {
	lang := h.Store.Language()
	if !h.installAllowed(w, r, lang) {
		return
	}
	bin, ok := h.agentBinary()
	if !ok {
		scriptError(w, http.StatusInternalServerError, lang.T("install.no_agent"))
		return
	}
	tmpl, err := template.New("install").Funcs(template.FuncMap{
		"q": shQuote,
		"t": func(key string, args ...any) string { return lang.T(key, args...) },
	}).Parse(installScript)
	if err != nil {
		internal(w, err)
		return
	}
	w.Header().Set("Content-Type", "text/x-shellscript; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_ = tmpl.Execute(w, map[string]string{
		"Server": strings.TrimRight(h.AgentURL, "/"), "Code": r.PathValue("code"),
		"Fingerprint": h.CertSHA256, "Pin": h.KeyPin, "SHA256": bin.sha, "Version": bin.version,
	})
}

func (h *Handler) installBinary(w http.ResponseWriter, r *http.Request) {
	if !h.installAllowed(w, r, h.Store.Language()) {
		return
	}
	bin, ok := h.agentBinary()
	if !ok {
		http.NotFound(w, r)
		return
	}
	h.serveBinary(w, r, bin.path)
}
