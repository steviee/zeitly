// Command zeitly-server ist der Server von zeitly: Web-UI und ntfy-Aktionen
// über HTTP, Agent-API über HTTPS mit selbstsigniertem, gepinntem Zertifikat.
//
// Umgebungsvariablen:
//
//	ZEITLY_DATA         Datenverzeichnis (Standard /data)
//	ZEITLY_HTTP         Adresse des Web-UI (Standard :8080)
//	ZEITLY_AGENT_HTTPS  Adresse der Agent-API (Standard :8443)
//	ZEITLY_PUBLIC_URL   Adresse des Web-UI im Heimnetz, für ntfy-Knöpfe
//	ZEITLY_AGENT_URL    Adresse der Agent-API, landet in der Agent-Konfiguration
//	ZEITLY_BIN          Verzeichnis mit zeitly-agent-<version> (Standard /opt/zeitly/bin)
//	TZ                  Zeitzone der Tagesgrenzen (Standard Europe/Berlin)
package main

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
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
		return fmt.Errorf("datenbank: %w", err)
	}
	defer st.Close()
	cert, fp, err := tlsutil.EnsureCert(data)
	if err != nil {
		return fmt.Errorf("zertifikat: %w", err)
	}
	signer, sshLine, err := provision.EnsureKeypair(data)
	if err != nil {
		return fmt.Errorf("ssh-schlüssel: %w", err)
	}
	if _, v, ok := api.LatestAgent(binDir); ok {
		log.Printf("agent-binary %s aus %s", v, binDir)
	} else {
		log.Printf("warnung: keine agent-binary in %s, Rechner hinzufügen und Updates gehen nicht", binDir)
	}
	if agentURL == "" {
		log.Printf("warnung: ZEITLY_AGENT_URL fehlt, Rechner hinzufügen geht nicht")
	}
	log.Printf("agent-api-zertifikat sha256 %s", fp)

	agentAPI := api.NewHandler(st, binDir, time.Now)
	agentAPI.SSHPubKey = sshLine
	agentAPI.Notifier = &notify.FromSettings{Store: st, PublicURL: publicURL, HTTP: &http.Client{Timeout: 15 * time.Second}}

	ui := &web.Server{
		Store:  st,
		SSHKey: sshLine,
		Extra:  map[string]http.Handler{"/a/": notify.NewActionHandler(st)},
	}
	if agentURL != "" {
		ui.Wizard = &web.Wizard{Signer: signer, HostKeys: provision.NewHostKeys(data), AgentURL: agentURL, CertSHA256: fp, BinDir: binDir}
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
	go func() { log.Printf("web-ui auf %s", httpAddr); errc <- httpSrv.ListenAndServe() }()
	go func() { log.Printf("agent-api auf %s", httpsAddr); errc <- apiSrv.ListenAndServeTLS("", "") }()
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
	_ = httpSrv.Shutdown(sctx)
	_ = apiSrv.Shutdown(sctx)
	return nil
}

// compactLoop fasst stündlich alte Minuten zu Tagessummen zusammen.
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
