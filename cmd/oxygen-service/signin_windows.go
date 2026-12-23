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

// signIn hält genau einen SYSTEM-Prozess auf dem gesicherten Desktop der Konsole am Leben. Nur so sind Bild und
// Eingabe dort möglich. Ist niemand angemeldet, ist das der Agent am Anmeldebildschirm, der ausschließlich die
// Fernsteuerung bietet. Sonst ist es der Broker ohne Netzwerkzugang, über den der Agent des Benutzers
// Sperrbildschirm und UAC-Abfragen erreicht. Beide beenden sich selbst, wenn die Lage wechselt.
type signIn struct {
	proc    syscall.Handle
	idle    bool // Agent am Anmeldebildschirm, sonst Broker
	exe     string
	built   time.Time // Stand der Programmdatei beim Start
	started time.Time
	next    time.Time
	wait    time.Duration
	logon   time.Time // letzte Windows-Anmeldung
}

func (g *signIn) check() {
	// Der Agent am Anmeldebildschirm gibt den Port von selbst ab. Darf der Agent des Benutzers ihn nicht darum bitten
	// (Konto ohne Administratorrechte), macht ihm der Dienst Platz.
	if !g.logon.IsZero() && time.Since(g.logon) > 75*time.Second {
		if g.started.Before(g.logon) && g.idle {
			g.kill()
			g.next = time.Now().Add(10 * time.Second)
		}
		g.logon = time.Time{}
	}
	if g.proc != 0 {
		if ev, _ := syscall.WaitForSingleObject(g.proc, 0); ev != syscall.WAIT_OBJECT_0 {
			if st, err := os.Stat(g.exe); err != nil || st.ModTime().Equal(g.built) {
				return // läuft
			}
			// Update eingespielt: Der Prozess soll nicht mit der alten Fassung weiterlaufen
			_ = syscall.TerminateProcess(g.proc, 0)
			_, _ = syscall.WaitForSingleObject(g.proc, 5000)
		}
		syscall.CloseHandle(g.proc)
		g.proc = 0
		if time.Since(g.started) > 5*time.Second { // regulärer Wechsel, der Nachfolger soll sofort bereitstehen
			g.wait, g.next = 0, time.Time{}
		} else {
			g.backoff()
		}
	}
	if time.Now().Before(g.next) {
		return
	}
	idle := winsession.AtSignIn()
	if !idle && winsession.ConsoleUser() == "" {
		return
	}
	exe, data := parameter("Agent"), parameter("Data")
	if exe == "" || data == "" {
		return
	}
	state := filepath.Join(os.Getenv("ProgramW6432"), "remotelyOxygen Service", "data")
	args := []string{"-secure", state} // jemand ist angemeldet: Sperrbildschirm und UAC für dessen Agenten
	if idle {
		args = []string{"-data", data, "-signin", state}
	}
	st, err := os.Stat(exe)
	if err != nil { // wird gerade ausgetauscht
		g.backoff()
		return
	}
	p, err := winsession.StartSecure(exe, args...)
	if err != nil {
		g.backoff()
		return
	}
	g.proc, g.started, g.exe, g.built, g.idle = p, time.Now(), exe, st.ModTime(), idle
}

// backoff: 2, 4, 8 … höchstens 30 Sekunden bis zum nächsten Versuch.
func (g *signIn) backoff() {
	g.wait = min(max(2*time.Second, g.wait*2), 30*time.Second)
	g.next = time.Now().Add(g.wait)
}

// wake: Sitzungswechsel (Anmeldung, Sperre, Remotedesktop). Nicht erst das Ende einer Wartezeit abwarten.
func (g *signIn) wake() { g.wait, g.next = 0, time.Time{} }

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
