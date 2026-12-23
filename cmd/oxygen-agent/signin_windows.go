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
	listenWait = 100 * time.Second
	serveSecure = runBroker
	runSignIn = serveSignIn
	requestPort = func() ([]byte, error) {
		return desktop.RequestYield(filepath.Join(signInDir, secureSocket))
	}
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
	ln, err := listenSecure(state)
	if err != nil {
		return err
	}
	go watchService()
	go func() {
		for range time.Tick(200 * time.Millisecond) {
			if !winsession.OnConsole() || winsession.AtSignIn() {
				ln.Close()
				os.Exit(0)
			}
		}
	}()
	log.Printf("Gesicherter Desktop bereit in Sitzung %d", winsession.Current())
	return desktop.ServeSecure(ln, nil)
}

func listenSecure(state string) (net.Listener, error) {
	path := filepath.Join(state, secureSocket)
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	return net.Listen("unix", path) // erbt die Rechte des Ordners: SYSTEM und Administratoren
}

// startSignIn: Der Dienst hat diesen Prozess als SYSTEM auf dem Desktop des Anmeldebildschirms gestartet.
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
	return nil
}

// serveSignIn bedient Fernsteuerung und Broker am Anmeldebildschirm bis zur Übergabe an den Agenten des Benutzers.
func serveSignIn(k *portKeeper, state string) {
	done := func() { os.Exit(0) } // der Dienst startet den passenden Nachfolger
	k.quit = done
	if ln, err := listenSecure(state); err != nil {
		log.Printf("Anmeldebildschirm: Broker nicht verfügbar: %v", err)
	} else {
		go func() { log.Printf("Anmeldebildschirm: Broker beendet: %v", desktop.ServeSecure(ln, k.yield)) }()
	}
	go k.run()
	var since time.Time // Windows-Anmeldung erfolgt, Desktop wird geladen
	for range time.Tick(200 * time.Millisecond) {
		switch {
		case !winsession.OnConsole():
			done()
		case winsession.AtSignIn():
			if !since.IsZero() {
				since = time.Time{}
				k.ws.SetPhase("")
			}
		case !k.serving() && since.IsZero(): // nur Broker: Der Dienst startet den für die neue Sitzung
			done()
		case since.IsZero():
			log.Print("Anmeldebildschirm: Benutzer angemeldet, warte auf dessen Agenten")
			since = time.Now()
			k.ws.SetPhase("logon")
		case time.Since(since) > logonLimit:
			log.Print("Anmeldebildschirm: kein Agent für das angemeldete Konto")
			done()
		}
	}
}
