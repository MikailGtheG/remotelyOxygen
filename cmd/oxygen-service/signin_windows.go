//go:build windows && (amd64 || arm64)

package main

import (
	"os"
	"path/filepath"
	"syscall"
	"time"
	"unsafe"

	"github.com/MikailGtheG/remotelyOxygen/internal/winsession"
)

// signIn hält den Agenten am Anmeldebildschirm am Leben, solange niemand an der Konsole angemeldet ist.
// Der Agent läuft als SYSTEM (nur so sind Bild und Eingabe dort möglich) und bietet ausschließlich die
// Fernsteuerung. Meldet sich jemand an, beendet er sich selbst.
type signIn struct {
	proc    syscall.Handle
	started time.Time
	next    time.Time
	wait    time.Duration
}

func (g *signIn) check() {
	if g.proc != 0 {
		if ev, _ := syscall.WaitForSingleObject(g.proc, 0); ev != syscall.WAIT_OBJECT_0 {
			return // läuft
		}
		syscall.CloseHandle(g.proc)
		g.proc = 0
		if time.Since(g.started) > time.Minute {
			g.wait = 0
		}
		g.backoff()
	}
	if time.Now().Before(g.next) || !winsession.AtSignIn() {
		return
	}
	exe, data := parameter("Agent"), parameter("Data")
	if exe == "" || data == "" {
		return
	}
	state := filepath.Join(os.Getenv("ProgramW6432"), "remotelyOxygen Service", "data")
	p, err := winsession.StartAtSignIn(exe, "-data", data, "-signin", state)
	if err != nil {
		g.backoff()
		return
	}
	g.proc, g.started = p, time.Now()
}

// backoff: 2, 4, 8 … höchstens 30 Sekunden bis zum nächsten Versuch.
func (g *signIn) backoff() {
	g.wait = min(max(2*time.Second, g.wait*2), 30*time.Second)
	g.next = time.Now().Add(g.wait)
}

// release gibt den Port bei jeder Anmeldung frei – auch per Remotedesktop, wenn die Konsole leer bleibt –
// und lässt dem Agenten des Benutzers Zeit zum Start.
func (g *signIn) release() {
	g.kill()
	g.wait, g.next = 0, time.Now().Add(30*time.Second)
}

func (g *signIn) kill() {
	if g.proc == 0 {
		return
	}
	_ = syscall.TerminateProcess(g.proc, 0)
	_, _ = syscall.WaitForSingleObject(g.proc, 5000)
	syscall.CloseHandle(g.proc)
	g.proc = 0
}

// parameter liest einen Wert, den das Setup beim Dienst hinterlegt hat (nur Administratoren können ihn ändern).
func parameter(value string) string {
	path, _ := syscall.UTF16PtrFromString(`SYSTEM\CurrentControlSet\Services\remotelyOxygen\Parameters`)
	var key syscall.Handle
	if syscall.RegOpenKeyEx(syscall.HKEY_LOCAL_MACHINE, path, 0, syscall.KEY_QUERY_VALUE, &key) != nil {
		return ""
	}
	defer syscall.RegCloseKey(key)
	n, _ := syscall.UTF16PtrFromString(value)
	var buf [1024]uint16
	var typ uint32
	size := uint32(len(buf)*2 - 2)
	if syscall.RegQueryValueEx(key, n, nil, &typ, (*byte)(unsafe.Pointer(&buf[0])), &size) != nil || typ != syscall.REG_SZ {
		return ""
	}
	return syscall.UTF16ToString(buf[:])
}
