//go:build windows && (amd64 || arm64)

// Der Systemdienst steuert nur die zwei festen Aufgaben. Weder Webserver noch
// Dateioperationen oder Fenster laufen unter dem Dienstkonto in Sitzung 0.
package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"
	"unsafe"
)

type serviceStatus struct {
	kind, state, controls, code, specific, checkpoint, hint uint32
}

var (
	manager  = syscall.NewLazyDLL("advapi32.dll")
	name, _  = syscall.UTF16PtrFromString("remotelyOxygen")
	stop     = make(chan struct{}, 1)
	logon    = make(chan struct{}, 1)
	setState = manager.NewProc("SetServiceStatus")
)

func control(code, event, data, ctx uintptr) uintptr {
	switch code {
	case 1, 5: // STOP, SHUTDOWN
		select {
		case stop <- struct{}{}:
		default:
		}
	case 14: // SESSIONCHANGE
		if event == 5 { // WTS_SESSION_LOGON
			select {
			case logon <- struct{}{}:
			default:
			}
		}
	case 4: // INTERROGATE
	default:
		return 120
	}
	return 0
}

func tasks(action string) {
	bin := filepath.Join(os.Getenv("SystemRoot"), "System32", "schtasks.exe")
	for _, task := range []string{"remotelyOxygen", "remotelyOxygen-Helfer"} {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		// Beim Booten ist noch kein Benutzer angemeldet. In diesem Fall
		// erfolgt der nächste Versuch bei der Anmeldebenachrichtigung.
		_ = exec.CommandContext(ctx, bin, action, "/TN", task).Run()
		cancel()
	}
}

func run(argc, argv uintptr) uintptr {
	handle, _, _ := manager.NewProc("RegisterServiceCtrlHandlerExW").Call(
		uintptr(unsafe.Pointer(name)), syscall.NewCallback(control), 0)
	if handle == 0 {
		return 0
	}
	report := func(s serviceStatus) {
		s.kind = 0x10 // SERVICE_WIN32_OWN_PROCESS
		setState.Call(handle, uintptr(unsafe.Pointer(&s)))
	}
	report(serviceStatus{state: 4, controls: 0x85}) // STOP, SHUTDOWN, SESSIONCHANGE
	tasks("/Run")
	for {
		select {
		case <-logon:
			tasks("/Run")
		case <-stop:
			report(serviceStatus{state: 3, checkpoint: 1, hint: 15000})
			tasks("/End")
			report(serviceStatus{state: 1})
			return 0
		}
	}
}

func main() {
	table := [2]struct {
		name *uint16
		proc uintptr
	}{{name, syscall.NewCallback(run)}, {}}
	ok, _, _ := manager.NewProc("StartServiceCtrlDispatcherW").Call(uintptr(unsafe.Pointer(&table[0])))
	if ok == 0 {
		os.Exit(1)
	}
}
