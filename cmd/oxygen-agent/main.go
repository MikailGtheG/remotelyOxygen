// oxygen-agent – remotelyOxygen-Agent: Fernsteuerung, Dateien, Terminal und Systemverwaltung im Browser.
package main

import (
	"context"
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
	"strconv"
	"strings"
	"time"

	remotelyoxygen "github.com/MikailGtheG/remotelyOxygen"
	"github.com/MikailGtheG/remotelyOxygen/internal/audit"
	"github.com/MikailGtheG/remotelyOxygen/internal/auth"
	"github.com/MikailGtheG/remotelyOxygen/internal/config"
	"github.com/MikailGtheG/remotelyOxygen/internal/desktop"
	"github.com/MikailGtheG/remotelyOxygen/internal/update"
	"github.com/MikailGtheG/remotelyOxygen/internal/web"
)

// version wird beim Release-Build per -ldflags "-X main.version=…" gesetzt.
var version = "0.2.0-dev"

// attachLocalChat verbindet den Chat mit der Gegenstelle vor Ort (Windows: Chatfenster im Infobereich).
var attachLocalChat func(ws *web.Server)

var runAgent = func(srv *http.Server, ln net.Listener, _ *web.Server) {
	log.Fatal(srv.ServeTLS(ln, "", ""))
}

var runHelper func()

func main() {
	if runHelper != nil && len(os.Args) == 2 && os.Args[1] == "-helper" {
		runHelper()
		return
	}
	// Neustart-Hilfe nach einem Update (Windows): läuft getrennt vom alten Prozess, bevor irgendetwas anderes passiert.
	if len(os.Args) > 2 && os.Args[1] == "-update-restart" {
		pid, _ := strconv.Atoi(os.Args[2])
		task, rest := "remotelyOxygen", os.Args[3:]
		if len(rest) >= 2 && rest[0] == "-update-task" {
			task, rest = rest[1], rest[2:]
		}
		if len(rest) > 0 && rest[0] == "--" {
			rest = rest[1:]
		}
		update.RestartHelper(pid, task, rest)
		return
	}
	dataDir := flag.String("data", config.DefaultDir(), "Verzeichnis für Konfiguration, Zertifikat und Logs")
	listen := flag.String("listen", "", "Adresse, z. B. :2000 (überschreibt config.json)")
	initOnly := flag.Bool("init", false, "Konfiguration und Zertifikat anlegen, Fingerabdruck ausgeben, beenden")
	showVersion := flag.Bool("version", false, "Version anzeigen")
	vddInstall := flag.String("vdd-install", "", "Setup: virtuellen Monitor aus dieser INF installieren (deaktiviert), beenden")
	vddRemove := flag.Bool("vdd-remove", false, "Setup: virtuellen Monitor entfernen, beenden")
	flag.Parse()
	if *showVersion {
		fmt.Println("oxygen-agent", version)
		return
	}
	if *vddInstall != "" || *vddRemove {
		os.Exit(vddSetup(*vddInstall, *vddRemove))
	}
	// Nach einem Update: Startversuche zählen, bei wiederholtem Scheitern alte Version zurückholen
	update.Boot(*dataDir, version, "")

	cfg, err := config.Load(*dataDir)
	if err != nil {
		fmt.Fprintln(os.Stderr, "Konfiguration:", err)
		os.Exit(1)
	}
	logPath := filepath.Join(cfg.Dir, "agent.log")
	// Log klein halten: über 10 MB wird es beim Start zu agent.log.1 (ein älterer Stand wird ersetzt)
	if st, err := os.Stat(logPath); err == nil && st.Size() > 10<<20 {
		_ = os.Rename(logPath, logPath+".1")
	}
	if lf, err := os.OpenFile(logPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600); err == nil {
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

	if cfg.AuditKeepDays > 0 {
		go func() {
			for {
				if n, err := al.Prune(cfg.AuditKeepDays); err == nil && n > 0 {
					log.Printf("Audit-Log: %d alte Einträge entfernt", n)
				}
				time.Sleep(24 * time.Hour)
			}
		}()
	}
	upd, err := update.New(cfg.Dir, version, cfg.Update)
	if err != nil {
		log.Printf("Updates deaktiviert: %v", err)
	} else {
		upd.Audit = func(a string, d map[string]string) { al.Write(a, "", "", d) }
		if strings.HasSuffix(version, "-dev") {
			log.Printf("Entwicklungsversion: automatische Updates aus")
		} else {
			go upd.Run(context.Background())
		}
	}

	opts := web.Options{Cfg: cfg, Version: version, Audit: al, Updater: upd}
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
	attachVirtual(&opts, *dataDir)
	testHooks(&opts) // nur im Test-Build (Tag oxyfake) belegt
	if opts.Password == nil && opts.OIDC == nil {
		log.Fatal("Keine Anmeldemethode aktiv: unter Linux \"oidc\" in config.json eintragen")
	}
	ui, err := fs.Sub(remotelyoxygen.WebFS, "web")
	if err != nil {
		log.Fatal(err)
	}
	opts.UI = ui

	ws := web.New(opts)
	if err := ws.LoadCert(certFile, keyFile); err != nil {
		log.Fatalf("Zertifikat: %v", err)
	}
	srv := &http.Server{
		Handler:           ws.Handler(),
		ReadTimeout:       0, // Uploads und Datenströme dürfen lange dauern; Kopfzeilen sind begrenzt
		WriteTimeout:      0,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       2 * time.Minute,
		MaxHeaderBytes:    64 << 10,
		ErrorLog:          log.New(io.Discard, "", 0), // TLS-Handshake-Rauschen (selbstsigniert) nicht loggen
		TLSConfig: &tls.Config{
			MinVersion:     tls.VersionTLS12,
			GetCertificate: ws.GetCertificate, // Zertifikatswechsel über die Oberfläche ohne Neustart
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
	if attachLocalChat != nil {
		attachLocalChat(ws)
	}
	runAgent(srv, ln, ws)
}
