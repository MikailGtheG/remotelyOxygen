//go:build windows && (amd64 || arm64)

package desktop

import (
	"fmt"
	"sync"
	"syscall"
	"time"
	"unsafe"
)

var (
	advapi           = syscall.NewLazyDLL("advapi32.dll")
	procRegSetValue  = advapi.NewProc("RegSetValueExW")
	procRegDeleteVal = advapi.NewProc("RegDeleteValueW")
	sasMu            sync.Mutex
)

// sasAsService löst Strg+Alt+Entf am Anmeldebildschirm aus (Windows Server und Domänenrechner verlangen es).
// Windows erlaubt das Diensten nur mit der Richtlinie SoftwareSASGeneration. Sie wird für den Augenblick
// gesetzt und danach auf den vorigen Stand gebracht, die Vorgabe des Rechners bleibt also unverändert.
func sasAsService() error {
	sasMu.Lock()
	defer sasMu.Unlock()
	path, _ := syscall.UTF16PtrFromString(`SOFTWARE\Microsoft\Windows\CurrentVersion\Policies\System`)
	name, _ := syscall.UTF16PtrFromString("SoftwareSASGeneration")
	var key syscall.Handle
	if err := syscall.RegOpenKeyEx(syscall.HKEY_LOCAL_MACHINE, path, 0, syscall.KEY_QUERY_VALUE|syscall.KEY_SET_VALUE, &key); err != nil {
		return fmt.Errorf("Strg+Alt+Entf: %w", err)
	}
	defer syscall.RegCloseKey(key)
	set := func(v uint32) error {
		if r, _, _ := procRegSetValue.Call(uintptr(key), uintptr(unsafe.Pointer(name)), 0, syscall.REG_DWORD, uintptr(unsafe.Pointer(&v)), 4); r != 0 {
			return syscall.Errno(r)
		}
		return nil
	}
	var old, typ uint32
	size := uint32(4)
	had := syscall.RegQueryValueEx(key, name, nil, &typ, (*byte)(unsafe.Pointer(&old)), &size) == nil && typ == syscall.REG_DWORD
	if !had || old&1 == 0 { // Bit 0: Dienste dürfen
		if err := set(old&2 | 1); err != nil {
			return fmt.Errorf("Strg+Alt+Entf: %w", err)
		}
		defer func() {
			if had {
				_ = set(old)
			} else {
				procRegDeleteVal.Call(uintptr(key), uintptr(unsafe.Pointer(name)))
			}
		}()
	}
	procSendSAS.Call(0) // AsUser = FALSE: Aufruf als Dienst
	time.Sleep(300 * time.Millisecond)
	return nil
}
