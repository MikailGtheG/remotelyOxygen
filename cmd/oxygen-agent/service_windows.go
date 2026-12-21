//go:build windows && (amd64 || arm64)

package main

import (
	"os"
	"syscall"
	"time"
	"unsafe"
)

// Beide Programme laufen in der Benutzersitzung. Sie benötigen ausschließlich
// Leserechte am Dienst und geben ihre Ports bei einem Dienststopp selbst frei.
func watchService() {
	dll := syscall.NewLazyDLL("advapi32.dll")
	closeHandle := dll.NewProc("CloseServiceHandle")
	manager, _, _ := dll.NewProc("OpenSCManagerW").Call(0, 0, 1)
	if manager == 0 {
		return
	}
	defer closeHandle.Call(manager)
	service, _, _ := dll.NewProc("OpenServiceW").Call(manager, uintptr(unsafe.Pointer(wide("remotelyOxygen"))), 4)
	if service == 0 {
		return
	}
	defer closeHandle.Call(service)
	query := dll.NewProc("QueryServiceStatus")
	var state [7]uint32
	for {
		ok, _, _ := query.Call(service, uintptr(unsafe.Pointer(&state[0])))
		if ok == 0 {
			return
		}
		if state[1] == 3 || state[1] == 1 { // STOP_PENDING oder STOPPED
			os.Exit(0)
		}
		time.Sleep(500 * time.Millisecond)
	}
}
