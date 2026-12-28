// Command zeitly-server is zeitly's server: the parent app and ntfy actions over
// HTTP, agent API over HTTPS with a self-signed, pinned certificate.
//
// Environment variables:
//
//	ZEITLY_DATA         data directory (default /data)
//	ZEITLY_HTTP         address of the parent app (default :8080)
//	ZEITLY_AGENT_HTTPS  address of the agent API (default :8443)
//	ZEITLY_PUBLIC_URL   address of the parent app on the home network, for ntfy links
//	ZEITLY_AGENT_URL    address of the agent API, written to the agent configuration
//	ZEITLY_BIN          directory with zeitly-agent-<version> (default /opt/zeitly/bin)
//	ZEITLY_SSH_FROM     IPs/CIDRs (comma-separated) the server's SSH key on the
//	                    PCs is limited to (from="..." in authorized_keys)
//	ZEITLY_TRUSTED_PROXY IPs/CIDRs of reverse proxies (comma-separated) whose
//	                    X-Forwarded-For/-Proto are believed; needed when the
//	                    web UI is published through a proxy
//	TZ                  time zone of the day boundaries (default Europe/Berlin)
//
// The app follows each browser's language (cookie or Accept-Language).
// Push notifications use the language chosen in the settings; the
// process locale is not used, because a container has none worth reading.
package main

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/steviee/zeitly/internal/server/api"
	"github.com/steviee/zeitly/internal/server/notify"
	"github.com/steviee/zeitly/internal/server/provision"
	"github.com/steviee/zeitly/internal/server/store"
	"github.com/steviee/zeitly/internal/server/tlsutil"
	"github.com/steviee/zeitly/internal/server/web"
)

var version = "dev"

func env(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func main() {
	if len(os.Args) > 1 && (os.Args[1] == "--version" || os.Args[1] == "version") {
		fmt.Println(version)
		return
	}
	log.SetFlags(log.LstdFlags)
	if err := run(); err != nil {
		log.Fatalf("zeitly-server: %v", err)
	}
}

func run() error {
	if os.Getenv("TZ") == "" {
		if loc, err := time.LoadLocation("Europe/Berlin"); err == nil {
			time.Local = loc
		}
	}
	data := env("ZEITLY_DATA", "/data")
	httpAddr := env("ZEITLY_HTTP", ":8080")
	httpsAddr := env("ZEITLY_AGENT_HTTPS", ":8443")
	binDir := env("ZEITLY_BIN", "/opt/zeitly/bin")
	publicURL := os.Getenv("ZEITLY_PUBLIC_URL")
	agentURL := os.Getenv("ZEITLY_AGENT_URL")
	if err := os.MkdirAll(data, 0o700); err != nil {
		return err
	}

	st, err := store.Open(filepath.Join(data, "zeitly.db"))
	if err != nil {
		return fmt.Errorf("database: %w", err)
	}
	defer st.Close()
	cert, fp, err := tlsutil.EnsureCert(data)
	if err != nil {
		return fmt.Errorf("certificate: %w", err)
	}
	keyPin, err := tlsutil.KeyPin(cert)
	if err != nil {
		return fmt.Errorf("certificate: %w", err)
	}
	signer, sshLine, err := provision.EnsureKeypair(data)
	if err != nil {
		return fmt.Errorf("ssh key: %w", err)
	}
	if sshLine, err = restrictKey(sshLine, os.Getenv("ZEITLY_SSH_FROM")); err != nil {
		return fmt.Errorf("ZEITLY_SSH_FROM: %w", err)
	}
	if _, v, ok := api.LatestAgent(binDir); ok {
		log.Printf("agent binary %s from %s", v, binDir)
	} else {
		log.Printf("warning: no agent binary in %s, adding devices and agent updates will not work", binDir)
	}
	if agentURL == "" {
		log.Printf("warning: ZEITLY_AGENT_URL is not set, adding devices will not work")
	}
	log.Printf("agent API certificate sha256 %s", fp)

	agentAPI := api.NewHandler(st, binDir, time.Now)
	agentAPI.SSHPubKey = sshLine
	enroll := &api.Enrollments{}
	agentAPI.Enroll = enroll
	agentAPI.AgentURL, agentAPI.CertSHA256, agentAPI.KeyPin = agentURL, fp, keyPin
	hub := api.NewHub()
	agentAPI.Hub = hub
	live := api.NewHub() // wakes the parent app's event streams
	agentAPI.Reported = live.Kick
	agentAPI.Notifier = &notify.FromSettings{Store: st, PublicURL: publicURL, HTTP: &http.Client{Timeout: 15 * time.Second}}

	ui := &web.Server{
		Store:    st,
		SSHKey:   sshLine,
		OnChange: hub.Kick,
		Live:     live,
		Extra:    map[string]http.Handler{"/a/": notify.NewActionHandler(st)},
	}
	proxies, err := web.ParseProxies(os.Getenv("ZEITLY_TRUSTED_PROXY"))
	if err != nil {
		return fmt.Errorf("ZEITLY_TRUSTED_PROXY: %w", err)
	}
	ui.Guard = &web.Guard{TrustedProxies: proxies}
	if u, err := url.Parse(publicURL); err == nil && u.Host != "" {
		ui.Guard.PublicURL = u
	}
	if n, err := st.AdminCount(); err == nil && n == 0 {
		ui.SetupCode = setupCode()
		log.Printf("no parent login yet: set up from the home network, or open /setup?code=%s", ui.SetupCode)
	}
	if agentURL != "" {
		ui.Wizard = &web.Wizard{Signer: signer, HostKeys: provision.NewHostKeys(data), AgentURL: agentURL, CertSHA256: fp, KeyPin: keyPin, BinDir: binDir, Enroll: enroll}
	}
	if publicURL != "" {
		if v, _ := st.Setting(notify.SettingPublicURL); v == "" {
			_ = st.SetSetting(notify.SettingPublicURL, publicURL)
		}
	}

	httpSrv := &http.Server{Addr: httpAddr, Handler: ui.Handler(), ReadHeaderTimeout: 10 * time.Second}
	apiSrv := &http.Server{
		Addr: httpsAddr, Handler: agentAPI, ReadHeaderTimeout: 10 * time.Second,
		TLSConfig: &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12},
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()
	errc := make(chan error, 2)
	go func() { log.Printf("web UI on %s", httpAddr); errc <- httpSrv.ListenAndServe() }()
	go func() { log.Printf("agent API on %s", httpsAddr); errc <- apiSrv.ListenAndServeTLS("", "") }()
	go compactLoop(ctx, st)

	select {
	case <-ctx.Done():
	case err := <-errc:
		if !errors.Is(err, http.ErrServerClosed) {
			return err
		}
	}
	sctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	hub.Close()  // release the agents' long polls
	live.Close() // end the parent app's event streams
	_ = httpSrv.Shutdown(sctx)
	_ = apiSrv.Shutdown(sctx)
	return nil
}

// compactLoop folds old minutes into daily totals once an hour.
func compactLoop(ctx context.Context, st *store.Store) {
	t := time.NewTicker(time.Hour)
	defer t.Stop()
	for {
		if err := st.Compact(time.Now()); err != nil {
			log.Printf("compact: %v", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// setupCode returns a random code that allows the first setup from outside
// the home network.
func setupCode() string {
	b := make([]byte, 12)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}

// restrictKey prefixes the authorized_keys line with from="..." when from
// lists addresses (security review: the key opens root on every PC, so it
// should only work from the server). The agents replace an older line of
// the same key on their next sync.
func restrictKey(line, from string) (string, error) {
	var list []string
	for _, f := range strings.Split(from, ",") {
		if f = strings.TrimSpace(f); f == "" {
			continue
		}
		if _, err := web.ParseProxies(f); err != nil {
			return "", err
		}
		list = append(list, f)
	}
	if len(list) == 0 {
		return line, nil
	}
	return `from="` + strings.Join(list, ",") + `" ` + line, nil
}
