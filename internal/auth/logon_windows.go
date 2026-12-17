//go:build windows

package auth

// Anmeldung mit Windows-Konto: LogonUserW prüft das Passwort, danach lesen wir die Gruppen-SIDs aus
// dem Token und schließen es sofort wieder. Passwörter werden nicht gespeichert.

import (
	"errors"
	"strings"
	"syscall"
	"unsafe"
)

var (
	advapi32                   = syscall.NewLazyDLL("advapi32.dll")
	kernel32                   = syscall.NewLazyDLL("kernel32.dll")
	procLogonUserW             = advapi32.NewProc("LogonUserW")
	procGetTokenInformation    = advapi32.NewProc("GetTokenInformation")
	procConvertSidToStringSidW = advapi32.NewProc("ConvertSidToStringSidW")
	procLookupAccountSidW      = advapi32.NewProc("LookupAccountSidW")
	procLocalFree              = kernel32.NewProc("LocalFree")
	procCloseHandle            = kernel32.NewProc("CloseHandle")
)

const (
	logon32LogonNetwork    = 3
	logon32ProviderDefault = 0
	tokenUser              = 1
	tokenGroups            = 2
	seGroupEnabled         = 0x00000004
	seGroupUseForDenyOnly  = 0x00000010
)

type sidAndAttributes struct {
	Sid        uintptr
	Attributes uint32
}

// ErrBadCredentials wird für jeden Fehlschlag geliefert – ohne Unterscheidung, ob das Konto existiert.
var ErrBadCredentials = errors.New("Anmeldung fehlgeschlagen")

// SplitAccount: "DOMÄNE\name", "name@domäne" oder "name" (lokales Konto, Domäne ".").
func SplitAccount(account string) (user, domain string) {
	if i := strings.IndexByte(account, '\\'); i >= 0 {
		return account[i+1:], account[:i]
	}
	if strings.Contains(account, "@") {
		return account, "" // UPN: Domäne muss leer sein
	}
	return account, "."
}

// WindowsLogon prüft Benutzername/Passwort und liefert Anzeigename und alle SIDs (Benutzer + Gruppen).
func WindowsLogon(account, password string) (string, []string, error) {
	user, domain := SplitAccount(strings.TrimSpace(account))
	if user == "" || password == "" || len(password) > 512 {
		return "", nil, ErrBadCredentials
	}
	u16, err1 := syscall.UTF16PtrFromString(user)
	p16, err2 := syscall.UTF16PtrFromString(password)
	if err1 != nil || err2 != nil {
		return "", nil, ErrBadCredentials
	}
	var d16 *uint16
	if domain != "" {
		if d16, err1 = syscall.UTF16PtrFromString(domain); err1 != nil {
			return "", nil, ErrBadCredentials
		}
	}
	var token uintptr
	r, _, _ := procLogonUserW.Call(uintptr(unsafe.Pointer(u16)), uintptr(unsafe.Pointer(d16)),
		uintptr(unsafe.Pointer(p16)), logon32LogonNetwork, logon32ProviderDefault, uintptr(unsafe.Pointer(&token)))
	if r == 0 {
		return "", nil, ErrBadCredentials
	}
	defer procCloseHandle.Call(token)

	var sids []string
	name := account
	if b, err := tokenInfo(token, tokenUser); err == nil && len(b) >= int(unsafe.Sizeof(sidAndAttributes{})) {
		sa := (*sidAndAttributes)(unsafe.Pointer(&b[0]))
		if s, err := sidString(sa.Sid); err == nil {
			sids = append(sids, s)
		}
		if n := accountName(sa.Sid); n != "" {
			name = n
		}
	}
	b, err := tokenInfo(token, tokenGroups)
	if err != nil {
		return "", nil, err
	}
	count := *(*uint32)(unsafe.Pointer(&b[0]))
	off := unsafe.Sizeof(uintptr(0)) // TOKEN_GROUPS: DWORD GroupCount + Ausrichtung
	sz := unsafe.Sizeof(sidAndAttributes{})
	if uintptr(len(b)) < off+uintptr(count)*sz {
		return "", nil, errors.New("TokenGroups unvollständig")
	}
	for i := uint32(0); i < count; i++ {
		ga := (*sidAndAttributes)(unsafe.Pointer(&b[off+uintptr(i)*sz]))
		// Bei Netzwerk-Anmeldungen filtert UAC lokale Admins: Administratoren steht dann als
		// "deny only" im Token. Für die Zugangsprüfung zählt die Mitgliedschaft.
		if ga.Attributes&(seGroupEnabled|seGroupUseForDenyOnly) == 0 {
			continue
		}
		if s, err := sidString(ga.Sid); err == nil {
			sids = append(sids, s)
		}
	}
	return name, sids, nil
}

func tokenInfo(token uintptr, class uint32) ([]byte, error) {
	var need uint32
	procGetTokenInformation.Call(token, uintptr(class), 0, 0, uintptr(unsafe.Pointer(&need)))
	if need == 0 || need > 1<<20 {
		return nil, errors.New("GetTokenInformation: Größe unbekannt")
	}
	buf := make([]byte, need)
	r, _, err := procGetTokenInformation.Call(token, uintptr(class), uintptr(unsafe.Pointer(&buf[0])),
		uintptr(need), uintptr(unsafe.Pointer(&need)))
	if r == 0 {
		return nil, err
	}
	return buf, nil
}

func sidString(sid uintptr) (string, error) {
	var p *uint16
	r, _, err := procConvertSidToStringSidW.Call(sid, uintptr(unsafe.Pointer(&p)))
	if r == 0 {
		return "", err
	}
	defer procLocalFree.Call(uintptr(unsafe.Pointer(p)))
	return utf16PtrToString(p), nil
}

func accountName(sid uintptr) string {
	var name, dom [256]uint16
	nl, dl := uint32(len(name)), uint32(len(dom))
	var use uint32
	r, _, _ := procLookupAccountSidW.Call(0, sid, uintptr(unsafe.Pointer(&name[0])), uintptr(unsafe.Pointer(&nl)),
		uintptr(unsafe.Pointer(&dom[0])), uintptr(unsafe.Pointer(&dl)), uintptr(unsafe.Pointer(&use)))
	if r == 0 {
		return ""
	}
	return syscall.UTF16ToString(dom[:dl]) + `\` + syscall.UTF16ToString(name[:nl])
}

func utf16PtrToString(p *uint16) string {
	if p == nil {
		return ""
	}
	var s []uint16
	for ptr := unsafe.Pointer(p); ; ptr = unsafe.Add(ptr, 2) {
		c := *(*uint16)(ptr)
		if c == 0 {
			return syscall.UTF16ToString(s)
		}
		s = append(s, c)
		if len(s) > 1024 {
			return syscall.UTF16ToString(s)
		}
	}
}

// WindowsLogonAvailable meldet, ob die Windows-Anmeldung auf dieser Plattform existiert.
const WindowsLogonAvailable = true
