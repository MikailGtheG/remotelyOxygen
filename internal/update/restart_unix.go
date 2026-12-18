//go:build !windows

package update

import (
	"log"
	"os"
	"syscall"
)

// restart: Unter systemd beendet sich der Agent (Restart=always startet die neue Datei),
// sonst ersetzt er sich per exec durch die neue Programmdatei.
func restart(string) {
	if os.Getenv("INVOCATION_ID") != "" {
		os.Exit(75)
	}
	exe, err := os.Executable()
	if err == nil {
		err = syscall.Exec(exe, os.Args, os.Environ())
	}
	log.Printf("Neustart nach Update fehlgeschlagen: %v", err)
	os.Exit(75)
}

// RestartHelper wird nur unter Windows gebraucht.
func RestartHelper(pid int, task string, args []string) {}
