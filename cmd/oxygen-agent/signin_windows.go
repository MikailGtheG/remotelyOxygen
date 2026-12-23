//go:build windows && (amd64 || arm64)

package main

import (
	"errors"
	"fmt"
	"log"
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
}

// startSignIn: Der Dienst hat diesen Prozess als SYSTEM auf dem Desktop des Anmeldebildschirms gestartet.
// Sobald sich jemand anmeldet, beendet er sich und überlässt den Port dem Agenten des Benutzers.
func startSignIn(data, state string) error {
	if !winsession.IsSystem() {
		return errors.New("nur für den Startdienst")
	}
	// Konfiguration und Zertifikat nur lesen, niemals anlegen: Der Benutzer hat im Datenordner Schreibrechte,
	// SYSTEM darf dort nichts erzeugen (EnsureCert würde fehlende Schlüssel sonst als SYSTEM schreiben).
	// Nur echte Dateien, keine Verknüpfungen.
	for _, f := range []string{"config.json", "cert.pem", "key.pem"} {
		fi, err := os.Lstat(filepath.Join(data, f))
		if err != nil {
			return fmt.Errorf("noch nicht eingerichtet: %w", err)
		}
		if !fi.Mode().IsRegular() {
			return fmt.Errorf("%s ist keine gewöhnliche Datei", f)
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
