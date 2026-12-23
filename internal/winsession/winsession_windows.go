//go:build windows && (amd64 || arm64)

// Package winsession: Konsolensitzung und SYSTEM-Token für den Betrieb am Anmeldebildschirm.
package winsession

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"unsafe"
)

var (
	kernel32           = syscall.NewLazyDLL("kernel32.dll")
	advapi32           = syscall.NewLazyDLL("advapi32.dll")
	wtsapi32           = syscall.NewLazyDLL("wtsapi32.dll")
	procConsole        = kernel32.NewProc("WTSGetActiveConsoleSessionId")
	procUserToken      = wtsapi32.NewProc("WTSQueryUserToken")
	procDuplicate      = advapi32.NewProc("DuplicateTokenEx")
	procProcessSession = kernel32.NewProc("ProcessIdToSessionId")
	netapi32           = syscall.NewLazyDLL("netapi32.dll")
	procNetUserGetInfo = netapi32.NewProc("NetUserGetInfo")
	procNetFree        = netapi32.NewProc("NetApiBufferFree")
	procSetTokenInfo   = advapi32.NewProc("SetTokenInformation")
)

const (
	noSession      = 0xFFFFFFFF
	errorNoToken   = syscall.Errno(1008)
	tokenSessionID = 12
)

// AtSignIn: An der Konsole ist niemand angemeldet. Braucht SYSTEM-Rechte. Bei jedem Zweifel (Sitzung im
// Wechsel, anderer Fehler) lautet die Antwort nein.
func AtSignIn() bool {
	id, _, _ := procConsole.Call()
	if uint32(id) == noSession {
		return false
	}
	var tok syscall.Token
	r, _, err := procUserToken.Call(id, uintptr(unsafe.Pointer(&tok)))
	if r != 0 {
		tok.Close()
		return false
	}
	return errors.Is(err, errorNoToken)
}

// Current: Sitzung dieses Prozesses.
func Current() uint32 {
	var id uint32
	_, _, _ = procProcessSession.Call(uintptr(os.Getpid()), uintptr(unsafe.Pointer(&id)))
	return id
}

// Console: Sitzung am Bildschirm des Geräts, 0xFFFFFFFF während eines Wechsels.
func Console() uint32 {
	id, _, _ := procConsole.Call()
	return uint32(id)
}

// OnConsole: Dieser Prozess läuft in der Konsolensitzung.
func OnConsole() bool {
	id, _, _ := procConsole.Call()
	return uint32(id) != noSession && uint32(id) == Current()
}

// ConsoleUser: an der Konsole angemeldetes Konto (DOMÄNE\name), leer wenn niemand. Braucht SYSTEM-Rechte.
func ConsoleUser() string {
	id, _, _ := procConsole.Call()
	if uint32(id) == noSession {
		return ""
	}
	var tok syscall.Token
	if r, _, _ := procUserToken.Call(id, uintptr(unsafe.Pointer(&tok))); r == 0 {
		return ""
	}
	defer tok.Close()
	u, err := tok.GetTokenUser()
	if err != nil {
		return ""
	}
	name, dom, _, err := u.User.Sid.LookupAccount("")
	if err != nil {
		return ""
	}
	return dom + `\` + name
}

// FullName: vollständiger Name eines lokalen Kontos, wie ihn der Anmeldebildschirm zeigt.
func FullName(account string) string {
	dom, user, ok := strings.Cut(account, `\`)
	host, _ := os.Hostname()
	if !ok || !strings.EqualFold(dom, host) {
		return ""
	}
	name, err := syscall.UTF16PtrFromString(user)
	if err != nil {
		return ""
	}
	var info *struct{ name, comment, userComment, fullName *uint16 } // USER_INFO_10
	if r, _, _ := procNetUserGetInfo.Call(0, uintptr(unsafe.Pointer(name)), 10, uintptr(unsafe.Pointer(&info))); r != 0 || info == nil {
		return ""
	}
	defer procNetFree.Call(uintptr(unsafe.Pointer(info)))
	if info.fullName == nil {
		return ""
	}
	n := 0
	for p := unsafe.Pointer(info.fullName); n < 256 && *(*uint16)(p) != 0; p = unsafe.Add(p, 2) {
		n++
	}
	return syscall.UTF16ToString(unsafe.Slice(info.fullName, n))
}

// IsSystem: Läuft dieser Prozess als SYSTEM (S-1-5-18)?
func IsSystem() bool {
	t, err := syscall.OpenCurrentProcessToken()
	if err != nil {
		return false
	}
	defer t.Close()
	u, err := t.GetTokenUser()
	if err != nil {
		return false
	}
	s, err := u.User.Sid.String()
	return err == nil && s == "S-1-5-18"
}

// Trusted: exe liegt unter „Program Files“, wo nur Administratoren schreiben dürfen. Alles andere startet
// der Dienst nicht als SYSTEM – sonst genügte ein beschreibbarer Ordner für volle Rechte.
func Trusted(exe string) bool {
	root := os.Getenv("ProgramW6432")
	if root == "" || !filepath.IsAbs(exe) {
		return false
	}
	return strings.HasPrefix(strings.ToLower(filepath.Clean(exe)), strings.ToLower(filepath.Clean(root))+`\`)
}

// StartSecure startet exe als SYSTEM in der Konsolensitzung auf dem gesicherten Desktop.
func StartSecure(exe string, args ...string) (syscall.Handle, error) {
	if !Trusted(exe) {
		return 0, fmt.Errorf("%s liegt nicht unter „Program Files“", exe)
	}
	id, _, _ := procConsole.Call()
	session := uint32(id)
	if session == noSession {
		return 0, errors.New("keine Konsolensitzung")
	}
	self, _ := syscall.GetCurrentProcess()
	var own, tok syscall.Token
	if err := syscall.OpenProcessToken(self, syscall.TOKEN_DUPLICATE|syscall.TOKEN_QUERY, &own); err != nil {
		return 0, err
	}
	defer own.Close()
	// MAXIMUM_ALLOWED, SecurityImpersonation, TokenPrimary
	if r, _, err := procDuplicate.Call(uintptr(own), 0x02000000, 0, 2, 1, uintptr(unsafe.Pointer(&tok))); r == 0 {
		return 0, fmt.Errorf("DuplicateTokenEx: %w", err)
	}
	defer tok.Close()
	if r, _, err := procSetTokenInfo.Call(uintptr(tok), tokenSessionID, uintptr(unsafe.Pointer(&session)), 4); r == 0 {
		return 0, fmt.Errorf("Sitzung setzen: %w", err)
	}
	line := syscall.EscapeArg(exe)
	for _, a := range args {
		line += " " + syscall.EscapeArg(a)
	}
	exeW, err := syscall.UTF16PtrFromString(exe)
	if err != nil {
		return 0, err
	}
	lineW, err := syscall.UTF16PtrFromString(line)
	if err != nil {
		return 0, err
	}
	desk, _ := syscall.UTF16PtrFromString(`winsta0\Winlogon`)
	si := syscall.StartupInfo{Desktop: desk}
	si.Cb = uint32(unsafe.Sizeof(si))
	var pi syscall.ProcessInformation
	const createNoWindow = 0x08000000
	if err := syscall.CreateProcessAsUser(tok, exeW, lineW, nil, nil, false, createNoWindow, nil, nil, &si, &pi); err != nil {
		return 0, fmt.Errorf("CreateProcessAsUser: %w", err)
	}
	syscall.CloseHandle(pi.Thread)
	return pi.Process, nil
}
