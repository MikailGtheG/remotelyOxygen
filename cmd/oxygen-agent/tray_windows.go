//go:build windows && (amd64 || arm64)

package main

import (
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"syscall"
	"unsafe"

	"github.com/MikailGtheG/remotelyOxygen/internal/web"
)

func init() { runAgent = runWithTray }

type iconData struct {
	size            uint32
	window          uintptr
	id, flags, code uint32
	icon            uintptr
	tip             [128]uint16
	state, mask     uint32
	info            [256]uint16
	version         uint32
	title           [64]uint16
	infoFlags       uint32
	guid            [16]byte
	balloon         uintptr
}

type winMessage struct {
	window uintptr
	id     uint32
	w, l   uintptr
	time   uint32
	x, y   int32
	extra  uint32
}

func wide(s string) *uint16 {
	p, _ := syscall.UTF16PtrFromString(s)
	return p
}

func runWithTray(srv *http.Server, ln net.Listener, ws *web.Server) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	u := syscall.NewLazyDLL("user32.dll")
	call := u.NewProc
	notify := syscall.NewLazyDLL("shell32.dll").NewProc("Shell_NotifyIconW")
	// Das Statusfenster ist bei Fernzugriff auch ohne geöffnete Menüleiste sichtbar.
	// Wie bei RA unten rechts über dem Infobereich: Arbeitsbereich ohne Taskleiste abfragen
	const bw, bh, margin = 400, 48, 12
	var work struct{ left, top, right, bottom int32 }
	x, y := int32(12), int32(12)
	if ok, _, _ := call("SystemParametersInfoW").Call(0x30, 0, uintptr(unsafe.Pointer(&work)), 0); ok != 0 { // SPI_GETWORKAREA
		x, y = work.right-bw-margin, work.bottom-bh-margin
	}
	hwnd, _, err := call("CreateWindowExW").Call(0x08000088, uintptr(unsafe.Pointer(wide("STATIC"))),
		uintptr(unsafe.Pointer(wide("remotelyOxygen"))), 0x80800201, uintptr(x), uintptr(y), bw, bh, 0, 0, 0, 0)
	if hwnd == 0 {
		log.Fatalf("Statusfenster: %v", err)
	}
	defer call("DestroyWindow").Call(hwnd)
	right, bottom := x+bw+margin, y+bh+margin
	chatWin := newChatWin(ws.Chat(), hwnd, right, bottom)
	icon, _, _ := call("LoadIconW").Call(0, 32512)
	d := iconData{window: hwnd, id: 1, flags: 7, code: 0x8010, icon: icon}
	d.size = uint32(unsafe.Sizeof(d))
	_, port, _ := net.SplitHostPort(ln.Addr().String())
	status := "remotelyOxygen · HTTPS-Port " + port
	copy(d.tip[:], syscall.StringToUTF16(status))
	add := func() bool {
		ok, _, _ := notify.Call(0, uintptr(unsafe.Pointer(&d)))
		return ok != 0
	}
	installed := add()
	defer notify.Call(2, uintptr(unsafe.Pointer(&d)))
	timer, _, _ := call("SetTimer").Call(hwnd, 1, 500, 0)
	if timer == 0 {
		log.Fatal("Statusanzeige konnte nicht gestartet werden")
	}
	defer call("KillTimer").Call(hwnd, timer)
	taskbar, _, _ := call("RegisterWindowMessageW").Call(uintptr(unsafe.Pointer(wide("TaskbarCreated"))))
	var original uintptr
	var restart bool
	last := ""
	refresh := func() {
		names := ws.RemoteUsers()
		label := status
		if len(names) != 0 {
			label = fmt.Sprintf("Fernzugriff aktiv (%d) · %s", len(names), strings.Join(names, ", "))
		}
		if label != last {
			call("SetWindowTextW").Call(hwnd, uintptr(unsafe.Pointer(wide(label))))
			last = label
		}
		if len(names) > 0 || !installed {
			call("ShowWindow").Call(hwnd, 4)
		} else {
			call("ShowWindow").Call(hwnd, 0)
		}
	}
	menu := func() {
		m, _, _ := call("CreatePopupMenu").Call()
		if m == 0 {
			return
		}
		defer call("DestroyMenu").Call(m)
		for i, item := range []string{"Status anzeigen", "Agent neu starten", "Agent beenden", "Chat öffnen"} {
			if i == 3 && chatWin == nil {
				continue
			}
			call("AppendMenuW").Call(m, 0, uintptr(i+1), uintptr(unsafe.Pointer(wide(item))))
		}
		var pt struct{ x, y int32 }
		call("GetCursorPos").Call(uintptr(unsafe.Pointer(&pt)))
		call("SetForegroundWindow").Call(hwnd)
		id, _, _ := call("TrackPopupMenu").Call(m, 0x102, uintptr(pt.x), uintptr(pt.y), 0, hwnd, 0, 0)
		switch id {
		case 1:
			peers := ws.RemotePeers()
			info := fmt.Sprintf("%s\nVersion %s\n\nAktive Fernzugriffe: %d\n%s", status, version, len(peers), strings.Join(peers, "\n"))
			call("MessageBoxW").Call(hwnd, uintptr(unsafe.Pointer(wide(info))), uintptr(unsafe.Pointer(wide("remotelyOxygen"))), 0x40)
		case 2, 3:
			restart = id == 2
			call("PostQuitMessage").Call(0)
		case 4:
			chatWin.open(true)
		}
	}
	proc := syscall.NewCallback(func(h, msg, w, l uintptr) uintptr {
		switch {
		case msg == 0x113:
			if !installed {
				installed = add()
			}
			refresh()
		case msg == 0x8010 && (l == 0x205 || l == 0x202), msg == 0x205:
			menu()
		case msg == wmAppChatOpen && chatWin != nil:
			chatWin.open(false)
		case msg == wmAppChatRefresh && chatWin != nil:
			if visible, _, _ := procIsWindowVisible.Call(chatWin.hwnd); visible != 0 {
				chatWin.render()
			}
		case msg == taskbar && taskbar != 0:
			installed = add()
			refresh()
		case msg == 0x10:
			return 0
		default:
			v, _, _ := call("CallWindowProcW").Call(original, h, msg, w, l)
			return v
		}
		return 0
	})
	original, _, err = call("SetWindowLongPtrW").Call(hwnd, ^uintptr(3), proc)
	if original == 0 {
		log.Fatalf("Fensterprozedur: %v", err)
	}
	refresh()
	go func() {
		if err := srv.ServeTLS(ln, "", ""); err != nil && err != http.ErrServerClosed {
			log.Printf("HTTPS: %v", err)
			call("PostMessageW").Call(hwnd, 0x12, 0, 0)
		}
	}()
	var msg winMessage
	for {
		r, _, _ := call("GetMessageW").Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0)
		if int32(r) <= 0 {
			break
		}
		if chatWin != nil && chatWin.dialogMessage(unsafe.Pointer(&msg)) {
			continue
		}
		call("TranslateMessage").Call(uintptr(unsafe.Pointer(&msg)))
		call("DispatchMessageW").Call(uintptr(unsafe.Pointer(&msg)))
	}
	log.Printf("Lokales Beenden, Neustart: %t", restart)
	_ = srv.Close()
	if restart {
		exe, err := os.Executable()
		if err == nil {
			err = exec.Command(exe, os.Args[1:]...).Start()
		}
		if err != nil {
			call("MessageBoxW").Call(hwnd, uintptr(unsafe.Pointer(wide("Neustart fehlgeschlagen: "+err.Error()))), uintptr(unsafe.Pointer(wide(status))), 0x10)
		}
	}
}
