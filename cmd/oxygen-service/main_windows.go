//go:build windows && (amd64 || arm64)

// Der Systemdienst steuert zwei feste Aufgaben (Agent und Helfer des Benutzers). Ist niemand angemeldet,
// startet er zusätzlich den Agenten am Anmeldebildschirm (signin_windows.go). Weder Webserver noch
// Dateioperationen oder Fenster laufen in Sitzung 0.
package main

import (
	"context"
	"encoding/base64"
	"encoding/binary"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"
	"unicode/utf16"
	"unsafe"

	"github.com/MikailGtheG/remotelyOxygen/internal/winsession"
)

type serviceStatus struct {
	kind, state, controls, code, specific, checkpoint, hint uint32
}

var (
	manager  = syscall.NewLazyDLL("advapi32.dll")
	name, _  = syscall.UTF16PtrFromString("remotelyOxygen")
	stop     = make(chan struct{}, 1)
	logon    = make(chan struct{}, 1)
	wake     = make(chan struct{}, 1)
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
		select {
		case wake <- struct{}{}:
		default:
		}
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

// Die beiden Sitzungsprozesse beobachten STOP_PENDING und beenden sich
// regulär. Erst nach Ablauf der Frist greift die Aufgabenplanung ein.
func waitStopped() bool {
	const script = `
$ErrorActionPreference = 'Stop'
$scheduler = New-Object -ComObject Schedule.Service
$scheduler.Connect()
$root = $scheduler.GetFolder('\')
$tasks = @($root.GetTask('remotelyOxygen'), $root.GetTask('remotelyOxygen-Helfer'))
for ($i = 0; $i -lt 35; $i++) {
    if ($tasks[0].State -eq 3 -and $tasks[1].State -eq 3) { exit 0 }
    Start-Sleep -Milliseconds 200
}
exit 1
`
	wide := utf16.Encode([]rune(script))
	data := make([]byte, len(wide)*2)
	for i, v := range wide {
		binary.LittleEndian.PutUint16(data[i*2:], v)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	bin := filepath.Join(os.Getenv("SystemRoot"), "System32", "WindowsPowerShell", "v1.0", "powershell.exe")
	return exec.CommandContext(ctx, bin, "-NoProfile", "-NonInteractive", "-EncodedCommand", base64.StdEncoding.EncodeToString(data)).Run() == nil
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
	go winsession.ServeSAS()
	var gate signIn
	gate.check() // vor den Aufgaben: am Anmeldebildschirm zählt jede Sekunde
	tasks("/Run")
	tick := time.NewTicker(500 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-tick.C:
			gate.check()
		case <-wake:
			gate.wake()
			gate.check()
		case <-logon:
			gate.logon = time.Now()
			go tasks("/Run") // dauert, währenddessen wechselt die Sitzung
		case <-stop:
			report(serviceStatus{state: 3, checkpoint: 1, hint: 25000})
			gate.kill()
			if !waitStopped() {
				tasks("/End")
			}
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
