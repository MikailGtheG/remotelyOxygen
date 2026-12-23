//go:build windows && (amd64 || arm64)

package winsession

import (
	"fmt"
	"runtime"
	"syscall"
	"time"
	"unsafe"
)

var (
	procRegSetValue  = advapi32.NewProc("RegSetValueExW")
	procRegDeleteVal = advapi32.NewProc("RegDeleteValueW")
	procCreateEvent  = kernel32.NewProc("CreateEventW")
	procOpenEvent    = kernel32.NewProc("OpenEventW")
	procSetEvent     = kernel32.NewProc("SetEvent")
	procSendSAS      = syscall.NewLazyDLL("sas.dll").NewProc("SendSAS")
)

// Windows nimmt Strg+Alt+Entf nur von einem Dienst an. Der Agent am Anmeldebildschirm bittet deshalb den
// Startdienst darum, über ein Ereignis ohne weiteren Inhalt.
const sasEvent = `Global\remotelyOxygen-SAS`

// RequestSAS (Agent) löst Strg+Alt+Entf über den Dienst aus.
func RequestSAS() error {
	name, _ := syscall.UTF16PtrFromString(sasEvent)
	h, _, err := procOpenEvent.Call(2, 0, uintptr(unsafe.Pointer(name))) // EVENT_MODIFY_STATE
	if h == 0 {
		return fmt.Errorf("Strg+Alt+Entf: Dienst nicht erreichbar: %w", err)
	}
	defer syscall.CloseHandle(syscall.Handle(h))
	if r, _, err := procSetEvent.Call(h); r == 0 {
		return fmt.Errorf("Strg+Alt+Entf: %w", err)
	}
	return nil
}

// ServeSAS (Dienst) führt die Anforderungen aus, aber nur am Anmeldebildschirm. Kehrt nicht zurück.
func ServeSAS() {
	name, _ := syscall.UTF16PtrFromString(sasEvent)
	h, _, _ := procCreateEvent.Call(0, 0, 0, uintptr(unsafe.Pointer(name)))
	if h == 0 {
		return
	}
	for {
		if ev, err := syscall.WaitForSingleObject(syscall.Handle(h), syscall.INFINITE); err != nil || ev != syscall.WAIT_OBJECT_0 {
			return
		}
		if AtSignIn() {
			_ = sendSAS()
		}
	}
}

// sendSAS löst Strg+Alt+Entf am Anmeldebildschirm aus (Windows Server und Domänenrechner verlangen es).
// Windows erlaubt das Diensten nur mit der Richtlinie SoftwareSASGeneration. Sie wird für den Augenblick
// gesetzt und danach auf den vorigen Stand gebracht, die Vorgabe des Rechners bleibt also unverändert.
func sendSAS() error {
	if err := procSendSAS.Find(); err != nil {
		return err
	}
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
	time.Sleep(500 * time.Millisecond)
	runtime.KeepAlive(name)
	return nil
}
