// oxygen-agent – remotelyOxygen-Agent: Fernsteuerung, Dateien, Terminal und Systemverwaltung im Browser.
package main

import (
	"crypto/tls"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"time"

	remotelyoxygen "github.com/MikailGtheG/remotelyOxygen"
	"github.com/MikailGtheG/remotelyOxygen/internal/audit"
	"github.com/MikailGtheG/remotelyOxygen/internal/auth"
	"github.com/MikailGtheG/remotelyOxygen/internal/config"
	"github.com/MikailGtheG/remotelyOxygen/internal/desktop"
	"github.com/MikailGtheG/remotelyOxygen/internal/web"
)

// version wird beim Release-Build per -ldflags "-X main.version=…" gesetzt.
var version = "0.1.0-dev"

func main() {
	dataDir := flag.String("data", config.DefaultDir(), "Verzeichnis für Konfiguration, Zertifikat und Logs")
	listen := flag.String("listen", "", "Adresse, z. B. :2000 (überschreibt config.json)")
	initOnly := flag.Bool("init", false, "Konfiguration und Zertifikat anlegen, Fingerabdruck ausgeben, beenden")
	auditStdout := flag.Bool("audit-stdout", false, "Audit-Ereignisse zusätzlich als JSON Lines auf stdout ausgeben")
	showVersion := flag.Bool("version", false, "Version anzeigen")
	flag.Parse()
	if *showVersion {
		fmt.Println("oxygen-agent", version)
		return
	}

	cfg, err := config.Load(*dataDir)
	if err != nil {
		fmt.Fprintln(os.Stderr, "Konfiguration:", err)
		os.Exit(1)
	}
	if lf, err := os.OpenFile(filepath.Join(cfg.Dir, "agent.log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600); err == nil {
		log.SetOutput(io.MultiWriter(os.Stderr, lf))
	}
	if *listen != "" {
		cfg.Listen = *listen
	}
	certFile, keyFile, fp, err := cfg.EnsureCert()
	if err != nil {
		log.Fatalf("Zertifikat: %v", err)
	}
	if *initOnly {
		fmt.Println("Zertifikat SHA-256:", fp)
		return
	}
	al, err := audit.Open(filepath.Join(cfg.Dir, "audit.log"))
	if err != nil {
		log.Fatalf("Audit-Log: %v", err)
	}

	if *auditStdout {
		al.Mirror(os.Stdout)
	}

	opts := web.Options{Cfg: cfg, Version: version, Audit: al}
	if d, err := desktop.New(); err == nil {
		opts.Desktop = d
	} else {
		log.Printf("Fernsteuerung deaktiviert: %v", err)
	}
	if auth.WindowsLogonAvailable && cfg.WindowsAuthEnabled() {
		opts.Password = auth.WindowsLogon
	}
	if cfg.OIDC != nil {
		opts.OIDC = auth.NewOIDC(*cfg.OIDC, oidcHTTPClient())
	}
	testHooks(&opts) // nur im Test-Build (Tag oxyfake) belegt
	if opts.Password == nil && opts.OIDC == nil {
		log.Fatal("Keine Anmeldemethode aktiv: unter Linux \"oidc\" in config.json eintragen")
	}
	ui, err := fs.Sub(remotelyoxygen.WebFS, "web")
	if err != nil {
		log.Fatal(err)
	}
	opts.UI = ui

	srv := &http.Server{
		Handler:           web.New(opts).Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       2 * time.Minute,
		MaxHeaderBytes:    64 << 10,
		ErrorLog:          log.New(io.Discard, "", 0), // TLS-Handshake-Rauschen (selbstsigniert) nicht loggen
		TLSConfig: &tls.Config{
			MinVersion: tls.VersionTLS12,
			// TLS 1.2 nur mit ECDHE und AEAD; TLS 1.3 nutzt ohnehin nur AEAD-Suites.
			CipherSuites: []uint16{
				tls.TLS_ECDHE_ECDSA_WITH_AES_128_GCM_SHA256, tls.TLS_ECDHE_ECDSA_WITH_AES_256_GCM_SHA384,
				tls.TLS_ECDHE_ECDSA_WITH_CHACHA20_POLY1305, tls.TLS_ECDHE_RSA_WITH_AES_128_GCM_SHA256,
				tls.TLS_ECDHE_RSA_WITH_AES_256_GCM_SHA384, tls.TLS_ECDHE_RSA_WITH_CHACHA20_POLY1305,
			},
		},
	}
	ln, err := net.Listen("tcp", cfg.Listen)
	if err != nil {
		log.Fatalf("Port %s: %v", cfg.Listen, err)
	}
	log.Printf("remotelyOxygen %s auf https://%s – Zertifikat SHA-256 %s", version, cfg.Listen, fp)
	log.Fatal(srv.ServeTLS(ln, certFile, keyFile))
}
