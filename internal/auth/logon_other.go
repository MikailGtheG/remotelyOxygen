//go:build !windows

package auth

import "errors"

var ErrBadCredentials = errors.New("Anmeldung fehlgeschlagen")

// WindowsLogon gibt es nur unter Windows. Lokale Linux-Konten (PAM) folgen in Phase 3.
func WindowsLogon(account, password string) (string, []string, error) {
	return "", nil, errors.New("Windows-Anmeldung auf dieser Plattform nicht verfügbar")
}

const WindowsLogonAvailable = false
