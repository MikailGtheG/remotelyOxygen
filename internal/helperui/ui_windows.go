//go:build windows && (amd64 || arm64)

package helperui

import (
	"log"
	"net"
	"net/http"
	"os"
	"runtime"
	"strings"
	"syscall"
	"unsafe"

	"github.com/MikailGtheG/remotelyOxygen/internal/helper"
	"github.com/MikailGtheG/remotelyOxygen/internal/trayicon"
)

var (
	u32              = syscall.NewLazyDLL("user32.dll")
	procMessageBox   = u32.NewProc("MessageBoxW")
	procCreateWindow = u32.NewProc("CreateWindowExW")
	procDestroy      = u32.NewProc("DestroyWindow")
	procSetWndLong   = u32.NewProc("SetWindowLongPtrW")
	procCallWndProc  = u32.NewProc("CallWindowProcW")
	procGetMessage   = u32.NewProc("GetMessageW")
	procTranslate    = u32.NewProc("TranslateMessage")
	procDispatch     = u32.NewProc("DispatchMessageW")
	procPostQuit     = u32.NewProc("PostQuitMessage")
	procCreateMenu   = u32.NewProc("CreatePopupMenu")
	procAppendMenu   = u32.NewProc("AppendMenuW")
	procTrackMenu    = u32.NewProc("TrackPopupMenu")
	procDestroyMenu  = u32.NewProc("DestroyMenu")
	procCursorPos    = u32.NewProc("GetCursorPos")
	procForeground   = u32.NewProc("SetForegroundWindow")
	procRegisterMsg  = u32.NewProc("RegisterWindowMessageW")
	procNotifyIcon   = syscall.NewLazyDLL("shell32.dll").NewProc("Shell_NotifyIconW")
)

func w16(s string) *uint16 { p, _ := syscall.UTF16PtrFromString(s); return p }

func msgBox(text string, flags uintptr) uintptr {
	r, _, _ := procMessageBox.Call(0, uintptr(unsafe.Pointer(w16(text))), uintptr(unsafe.Pointer(w16("remotelyOxygen-Helfer"))), flags)
	return r
}

// Approve fragt am lokalen Desktop nach. Die Vorauswahl ist immer „Nein“.
func Approve(origin string) bool {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	_, user := Who()
	text := "Die Weboberfläche\n\n    " + origin + "\n\nmöchte auf die Dateien dieses Computers zugreifen – auf alle Laufwerke, mit den Rechten von " + user + ".\n\n" +
		"Nur zulassen, wenn Sie das gerade selbst im Browser angefordert haben. Die Freigabe gilt für diese Seite, bis Sie sie im Infobereich aufheben."
	return msgBox(text, 0x4|0x20|0x100|0x40000|0x10000) == 6 // MB_YESNO|MB_ICONQUESTION|MB_DEFBUTTON2|MB_TOPMOST|MB_SETFOREGROUND → IDYES
}

type notifyData struct {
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

type winMsg struct {
	window uintptr
	id     uint32
	w, l   uintptr
	time   uint32
	x, y   int32
	extra  uint32
}

// Run: Symbol im Infobereich (Status, Kopplungen, Beenden); der HTTP-Dienst läuft daneben.
func Run(s *helper.Server, srv *http.Server, listener net.Listener) {
	runtime.LockOSThread()
	go func() {
		if err := srv.Serve(listener); err != nil && err != http.ErrServerClosed {
			log.Printf("Helfer: %v", err)
		}
	}()
	hwnd, _, _ := procCreateWindow.Call(0, uintptr(unsafe.Pointer(w16("STATIC"))), 0, 0, 0, 0, 0, 0, 0, 0, 0, 0)
	if hwnd == 0 {
		_ = srv.Close()
		return
	}
	defer procDestroy.Call(hwnd)
	icon, release := trayicon.Helper.Load()
	defer release()
	d := notifyData{window: hwnd, id: 1, flags: 7, code: 0x8010, icon: icon}
	d.size = uint32(unsafe.Sizeof(d))
	copy(d.tip[:], syscall.StringToUTF16("remotelyOxygen-Helfer – Dateizugriff für die Weboberfläche"))
	procNotifyIcon.Call(0, uintptr(unsafe.Pointer(&d)))
	defer procNotifyIcon.Call(2, uintptr(unsafe.Pointer(&d)))
	taskbar, _, _ := procRegisterMsg.Call(uintptr(unsafe.Pointer(w16("TaskbarCreated"))))

	menu := func() {
		m, _, _ := procCreateMenu.Call()
		if m == 0 {
			return
		}
		defer procDestroyMenu.Call(m)
		for i, t := range []string{"Gekoppelte Seiten anzeigen", "Alle Kopplungen aufheben", "Beenden"} {
			procAppendMenu.Call(m, 0, uintptr(i+1), uintptr(unsafe.Pointer(w16(t))))
		}
		var pt struct{ x, y int32 }
		procCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
		procForeground.Call(hwnd)
		id, _, _ := procTrackMenu.Call(m, 0x102, uintptr(pt.x), uintptr(pt.y), 0, hwnd, 0)
		switch id {
		case 1:
			list := s.Pairings()
			text := "Keine Seite ist gekoppelt."
			if len(list) > 0 {
				text = "Diese Weboberflächen dürfen auf die Dateien dieses Computers zugreifen:\n\n" + strings.Join(list, "\n")
			}
			msgBox(text, 0x40)
		case 2:
			if msgBox("Alle Kopplungen aufheben? Jede Weboberfläche muss danach erneut bestätigt werden.", 0x4|0x30|0x100) == 6 {
				_ = s.Forget()
			}
		case 3:
			procPostQuit.Call(0)
		}
	}
	var original uintptr
	proc := syscall.NewCallback(func(h, msg, w, l uintptr) uintptr {
		switch {
		case msg == 0x8010 && (l == 0x205 || l == 0x202): // Klick auf das Symbol
			menu()
			return 0
		case msg == taskbar && taskbar != 0: // Explorer neu gestartet
			procNotifyIcon.Call(0, uintptr(unsafe.Pointer(&d)))
			return 0
		}
		r, _, _ := procCallWndProc.Call(original, h, msg, w, l)
		return r
	})
	original, _, _ = procSetWndLong.Call(hwnd, ^uintptr(3), proc)
	var msg winMsg
	for {
		r, _, _ := procGetMessage.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0)
		if int32(r) <= 0 {
			break
		}
		procTranslate.Call(uintptr(unsafe.Pointer(&msg)))
		procDispatch.Call(uintptr(unsafe.Pointer(&msg)))
	}
	_ = srv.Close()
}

func Who() (string, string) {
	host, _ := os.Hostname()
	user := os.Getenv("USERNAME")
	if d := os.Getenv("USERDOMAIN"); d != "" && user != "" {
		user = d + `\` + user
	}
	if user == "" {
		user = os.Getenv("USER")
	}
	return host, user
}
