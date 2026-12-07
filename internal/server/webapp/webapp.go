// Package webapp serves the parent app (web/, a SvelteKit single-page
// app) from files embedded at build time. `npm run build` in web/ writes
// them to dist/app; without a build the handler says so.
package webapp

import (
	"crypto/sha256"
	"embed"
	"encoding/base64"
	"io/fs"
	"net/http"
	"path"
	"regexp"
	"strings"
)

//go:embed all:dist
var dist embed.FS

// LegacyPrefix is where the app lived while the old template UI still
// owned /. Links and installed copies from then are sent on to /.
const LegacyPrefix = "/app"

// retireWorker replaces the service worker once registered for /app/: it
// unregisters itself and reloads its pages, which then redirect to /.
const retireWorker = `self.addEventListener('install', () => self.skipWaiting());
self.addEventListener('activate', (e) => e.waitUntil(self.registration.unregister()
  .then(() => self.clients.matchAll({ type: 'window' }))
  .then((cs) => cs.forEach((c) => c.navigate(c.url)))));
`

// fallback is the page for every route that is not a file.
const fallback = "200.html"

// Handler serves the app at /. files nil means the embedded build.
type Handler struct {
	files    fs.FS
	index    []byte
	scriptCS string // CSP script-src sources for the inline boot script
}

// New returns the handler for files (nil: the embedded build). Built
// reports whether an app build was found.
func New(files fs.FS) (h *Handler, built bool) {
	if files == nil {
		files, _ = fs.Sub(dist, "dist/app")
	}
	h = &Handler{files: files}
	b, err := fs.ReadFile(files, fallback)
	if err != nil {
		return h, false
	}
	h.index = b
	h.scriptCS = inlineHashes(b)
	return h, true
}

var inlineScript = regexp.MustCompile(`(?s)<script(?:\s[^>]*)?>(.*?)</script>`)

// inlineHashes returns 'sha256-…' sources for the inline scripts of a page,
// so the CSP can stay without 'unsafe-inline'.
func inlineHashes(page []byte) string {
	var out []string
	for _, m := range inlineScript.FindAllSubmatch(page, -1) {
		if strings.Contains(string(m[0][:strings.Index(string(m[0]), ">")]), "src=") {
			continue
		}
		sum := sha256.Sum256(m[1])
		out = append(out, "'sha256-"+base64.StdEncoding.EncodeToString(sum[:])+"'")
	}
	return strings.Join(out, " ")
}

func (h *Handler) csp() string {
	return "default-src 'self'; script-src 'self' " + h.scriptCS + "; style-src 'self' 'unsafe-inline'; img-src 'self' data:; " +
		"connect-src 'self'; manifest-src 'self'; worker-src 'self'; form-action 'self'; frame-ancestors 'none'; base-uri 'self'"
}

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if h.index == nil {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = w.Write([]byte("The parent app is not built into this server. Run `npm run build` in web/ and build the server again.\n"))
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if r.URL.Path == LegacyPrefix || strings.HasPrefix(r.URL.Path, LegacyPrefix+"/") {
		h.legacy(w, r)
		return
	}
	p := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
	hdr := w.Header()
	hdr.Set("Content-Security-Policy", h.csp())
	if p != "" && p != fallback {
		if st, err := fs.Stat(h.files, p); err == nil && !st.IsDir() {
			switch {
			case strings.HasPrefix(p, "_app/immutable/"):
				hdr.Set("Cache-Control", "public, max-age=31536000, immutable")
			case p == "service-worker.js":
				hdr.Set("Cache-Control", "no-cache")
				hdr.Set("Service-Worker-Allowed", "/")
			default:
				hdr.Set("Cache-Control", "no-cache")
			}
			if strings.HasSuffix(p, ".webmanifest") {
				hdr.Set("Content-Type", "application/manifest+json")
			}
			http.ServeFileFS(w, r, h.files, p)
			return
		}
		if path.Ext(p) != "" {
			http.NotFound(w, r) // a missing asset is not a page
			return
		}
	}
	hdr.Set("Content-Type", "text/html; charset=utf-8")
	hdr.Set("Cache-Control", "no-cache")
	_, _ = w.Write(h.index)
}

// legacy answers the old /app/… addresses.
func (h *Handler) legacy(w http.ResponseWriter, r *http.Request) {
	rest := strings.TrimPrefix(r.URL.Path, LegacyPrefix)
	if rest == "/service-worker.js" {
		w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache")
		_, _ = w.Write([]byte(retireWorker))
		return
	}
	to := path.Clean("/" + rest)
	if strings.HasSuffix(rest, "/") && to != "/" {
		to += "/"
	}
	if r.URL.RawQuery != "" {
		to += "?" + r.URL.RawQuery
	}
	http.Redirect(w, r, to, http.StatusMovedPermanently)
}
