//go:build !windows

package main

import (
	"errors"
	"os"
	"os/exec"
	"syscall"
)

func isAddrInUse(err error) bool { return errors.Is(err, syscall.EADDRINUSE) }

// Linux/macOS (Entwicklung): Rückfrage mit zenity, falls vorhanden. Der Test-Build (oxyfake) bestätigt selbst.
func init() {
	approve = func(origin string) bool {
		if autoApprove {
			return true
		}
		if _, err := exec.LookPath("zenity"); err != nil {
			return false
		}
		cmd := exec.Command("zenity", "--question", "--title=remotelyOxygen-Helfer",
			"--text=Die Weboberfläche "+origin+" möchte auf die Dateien dieses Computers zugreifen. Zulassen?")
		cmd.Env = os.Environ()
		return cmd.Run() == nil
	}
}
