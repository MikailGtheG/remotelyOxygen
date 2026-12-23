//go:build oxyfake && !windows

package main

// Windows-Anmeldung und Remotedesktop mit zwei Prozessen nachgestellt (test/handover.py): „-signin <Ordner>“ startet den
// Agenten am Anmeldebildschirm, OXY_TEST_SOCKET verbindet den Agenten des Benutzers mit ihm.

import (
	"log"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/MikailGtheG/remotelyOxygen/internal/desktop"
)

func init() {
	if sock := os.Getenv("OXY_TEST_SOCKET"); sock != "" {
		requestPort = func() ([]byte, error) { return desktop.RequestYield(sock) }
		listenWait = 20 * time.Second
	}
	prepareSignIn = func(data, state string) error { return nil }
	runSignIn = func(k *portKeeper, state string) {
		d, err := desktop.New()
		if err != nil {
			log.Fatal(err)
		}
		ln, err := net.Listen("unix", filepath.Join(state, "secure.sock"))
		if err != nil {
			log.Fatal(err)
		}
		k.quit = func() { os.Exit(0) }
		go func() { _ = desktop.ServeFake(ln, d, k.yield) }()
		c := make(chan os.Signal, 1)
		signal.Notify(c, syscall.SIGUSR1) // jemand hat sich bei Windows angemeldet
		go func() {
			for range c {
				k.ws.SetPhase("logon")
			}
		}()
		k.run()
		time.Sleep(5 * time.Second)
	}
	testSwitches = func(d desktop.Desktop) { // SIGUSR2: Remotedesktop übernimmt die Sitzung bzw. gibt sie zurück
		f, ok := d.(*desktop.FakeDesktop)
		if !ok {
			return
		}
		c := make(chan os.Signal, 1)
		signal.Notify(c, syscall.SIGUSR2)
		go func() {
			for range c {
				f.SetAway(!f.Away())
			}
		}()
	}
}
