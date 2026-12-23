//go:build windows && (amd64 || arm64)

package main

import (
	"errors"
	"fmt"
	"log"
	"net"
	"os"
	"path/filepath"
	"time"

	"github.com/MikailGtheG/remotelyOxygen/internal/desktop"
	"github.com/MikailGtheG/remotelyOxygen/internal/winsession"
)

func init() {
	if pf := os.Getenv("ProgramW6432"); pf != "" {
		signInDir = filepath.Join(pf, "remotelyOxygen Service", "data")
	}
	prepareSignIn = startSignIn
	serveSecure = runBroker
	withSecure = func(d desktop.Desktop) desktop.Desktop {
		if signInDir == "" {
			return d
		}
		return desktop.WithSecure(d, filepath.Join(signInDir, secureSocket))
	}
}

const secureSocket = "secure.sock"

// runBroker stellt dem Agenten des angemeldeten Benutzers den gesicherten Desktop bereit. Der Prozess gehört
// zu genau einer Konsolensitzung und endet mit ihr, der Dienst startet dann den passenden Nachfolger.
func runBroker(state string) error {
	if !winsession.IsSystem() {
		return errors.New("nur für den Startdienst")
	}
	if lf, err := os.OpenFile(filepath.Join(state, "secure.log"), os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600); err == nil {
		log.SetOutput(lf)
	}
	path := filepath.Join(state, secureSocket)
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	ln, err := net.Listen("unix", path) // erbt die Rechte des Ordners: SYSTEM und Administratoren
	if err != nil {
		return err
	}
	go watchService()
	go func() {
		for range time.Tick(500 * time.Millisecond) {
			if !winsession.OnConsole() || winsession.AtSignIn() {
				ln.Close()
				os.Exit(0)
			}
		}
	}()
	log.Printf("Gesicherter Desktop bereit in Sitzung %d", winsession.Current())
	return desktop.ServeSecure(ln)
}

// startSignIn: Der Dienst hat diesen Prozess als SYSTEM auf dem Desktop des Anmeldebildschirms gestartet.
// Sobald sich jemand anmeldet, beendet er sich und überlässt den Port dem Agenten des Benutzers.
func startSignIn(data, state string) error {
	if !winsession.IsSystem() {
		return errors.New("nur für den Startdienst")
	}
	// Konfiguration und Zertifikat nur lesen, niemals anlegen
	for _, f := range []string{"config.json"} {
		if _, err := os.Stat(filepath.Join(data, f)); err != nil {
			return fmt.Errorf("noch nicht eingerichtet: %w", err)
		}
	}
	if err := os.MkdirAll(state, 0o700); err != nil {
		return err
	}
	desktop.SignIn = true
	go watchService()
	go func() {
		for range time.Tick(500 * time.Millisecond) {
			if !winsession.AtSignIn() {
				log.Print("Anmeldebildschirm: Benutzer angemeldet, Agent des Benutzers übernimmt")
				os.Exit(0)
			}
		}
	}()
	return nil
}
