//go:build windows && (amd64 || arm64)

package main

import (
	"os"
	"strings"
	"syscall"
	"unsafe"

	"github.com/MikailGtheG/remotelyOxygen/internal/chat"
)

// Chatfenster für den Benutzer am Rechner (wie der Chat von RA): Verlauf oben, Eingabe und „Senden“ unten.
// Neue Nachrichten öffnen das Fenster, ohne den Fokus zu stehlen; es blinkt in der Taskleiste.
// Gelesen gilt eine Nachricht erst, wenn das Fenster im Vordergrund war.

const (
	wmAppChatOpen    = 0x8001 // WM_APP+1: Nachricht aus dem Browser
	wmAppChatRefresh = 0x8002 // WM_APP+2: Verlauf oder Lesestand geändert
	idChatSend       = 1      // IDOK: Enter im Eingabefeld (IsDialogMessage) und Knopf „Senden“
)

var (
	cu32                 = syscall.NewLazyDLL("user32.dll")
	ck32                 = syscall.NewLazyDLL("kernel32.dll")
	cg32                 = syscall.NewLazyDLL("gdi32.dll")
	procRegisterClassEx  = cu32.NewProc("RegisterClassExW")
	procCreateWindowEx   = cu32.NewProc("CreateWindowExW")
	procDefWindowProc    = cu32.NewProc("DefWindowProcW")
	procShowWindow       = cu32.NewProc("ShowWindow")
	procMoveWindow       = cu32.NewProc("MoveWindow")
	procSendMessage      = cu32.NewProc("SendMessageW")
	procPostMessage      = cu32.NewProc("PostMessageW")
	procSetWindowText    = cu32.NewProc("SetWindowTextW")
	procGetWindowText    = cu32.NewProc("GetWindowTextW")
	procGetWindowTextLen = cu32.NewProc("GetWindowTextLengthW")
	procGetClientRect    = cu32.NewProc("GetClientRect")
	procGetForeground    = cu32.NewProc("GetForegroundWindow")
	procSetForeground    = cu32.NewProc("SetForegroundWindow")
	procSetFocus         = cu32.NewProc("SetFocus")
	procIsWindowVisible  = cu32.NewProc("IsWindowVisible")
	procIsDialogMessage  = cu32.NewProc("IsDialogMessageW")
	procFlashWindowEx    = cu32.NewProc("FlashWindowEx")
	procLoadCursor       = cu32.NewProc("LoadCursorW")
	procSetTextColor     = cg32.NewProc("SetTextColor")
	procGetDpiForSystem  = cu32.NewProc("GetDpiForSystem")
	procGetSysColorBrush = cu32.NewProc("GetSysColorBrush")
	procGetModuleHandle  = ck32.NewProc("GetModuleHandleW")
	procRtlMoveMemory    = ck32.NewProc("RtlMoveMemory")
	procCreateFont       = cg32.NewProc("CreateFontW")
	procSetBkColor       = cg32.NewProc("SetBkColor")
)

type wndClassEx struct {
	size       uint32
	style      uint32
	proc       uintptr
	clsExtra   int32
	wndExtra   int32
	instance   uintptr
	icon       uintptr
	cursor     uintptr
	background uintptr
	menuName   *uint16
	className  *uint16
	iconSm     uintptr
}

type flashInfo struct {
	size    uint32
	hwnd    uintptr
	flags   uint32
	count   uint32
	timeout uint32
}

type chatWin struct {
	hub                     *chat.Hub
	notify                  uintptr // Statusfenster des Infobereichs (empfängt WM_APP-Meldungen)
	hwnd, hist, input, send uintptr
	font, heading, bold     uintptr
	shown                   int64 // zuletzt angezeigte Nachricht
	scale                   float64
}

func sendMsg(h uintptr, msg uint32, w, l uintptr) uintptr {
	r, _, _ := procSendMessage.Call(h, uintptr(msg), w, l)
	return r
}

// newChatWin legt das (noch unsichtbare) Fenster an und verbindet es mit dem Chat.
func newChatWin(hub *chat.Hub, notify, icon uintptr, right, bottom int32) *chatWin {
	c := &chatWin{hub: hub, notify: notify, scale: 1}
	if dpi, _, _ := procGetDpiForSystem.Call(); dpi >= 96 {
		c.scale = float64(dpi) / 96
	}
	s := func(v int) int32 { return int32(float64(v) * c.scale) }
	inst, _, _ := procGetModuleHandle.Call(0)
	cursor, _, _ := procLoadCursor.Call(0, 32512)
	bg, _, _ := cg32.NewProc("CreateSolidBrush").Call(0xfaf8f7) // Oxygen Silber
	cls := wide("remotelyOxygenChat")
	wc := wndClassEx{proc: syscall.NewCallback(c.wndProc), instance: inst, icon: icon, cursor: cursor, background: bg, className: cls, iconSm: icon}
	wc.size = uint32(unsafe.Sizeof(wc))
	procRegisterClassEx.Call(uintptr(unsafe.Pointer(&wc)))
	w, h := s(424), s(488)
	x, y := right-w-s(12), bottom-h-s(12)
	c.hwnd, _, _ = procCreateWindowEx.Call(0, uintptr(unsafe.Pointer(cls)), uintptr(unsafe.Pointer(wide("remotelyOxygen   ·   Sitzungschat"))),
		0x00CF0000, uintptr(x), uintptr(y), uintptr(w), uintptr(h), 0, 0, inst, 0) // WS_OVERLAPPEDWINDOW
	if c.hwnd == 0 {
		return nil
	}
	c.font, _, _ = procCreateFont.Call(uintptr(-s(15)), 0, 0, 0, 400, 0, 0, 0, 1, 0, 0, 5, 0, uintptr(unsafe.Pointer(wide("Segoe UI"))))
	const child = 0x40000000 | 0x10000000 // WS_CHILD | WS_VISIBLE
	c.bold, _, _ = procCreateFont.Call(uintptr(-s(18)), 0, 0, 0, 600, 0, 0, 0, 1, 0, 0, 5, 0, uintptr(unsafe.Pointer(wide("Segoe UI"))))
	c.heading, _, _ = procCreateWindowEx.Call(0, uintptr(unsafe.Pointer(wide("STATIC"))), uintptr(unsafe.Pointer(wide("Fernwartung   ·   Nachrichten"))),
		child|0x200, 0, 0, 0, 0, c.hwnd, 12, inst, 0)
	sendMsg(c.heading, 0x30, c.bold, 1)
	c.hist, _, _ = procCreateWindowEx.Call(0, uintptr(unsafe.Pointer(wide("EDIT"))), 0,
		child|0x00200000|0x4|0x40|0x800, 0, 0, 0, 0, c.hwnd, 10, inst, 0) // WS_VSCROLL ES_MULTILINE ES_AUTOVSCROLL ES_READONLY
	c.input, _, _ = procCreateWindowEx.Call(0, uintptr(unsafe.Pointer(wide("EDIT"))), 0,
		child|0x00010000|0x80, 0, 0, 0, 0, c.hwnd, 11, inst, 0) // WS_TABSTOP ES_AUTOHSCROLL
	c.send, _, _ = procCreateWindowEx.Call(0, uintptr(unsafe.Pointer(wide("BUTTON"))), uintptr(unsafe.Pointer(wide("Senden"))),
		child|0x00010000|0x1, 0, 0, 0, 0, c.hwnd, idChatSend, inst, 0) // WS_TABSTOP BS_DEFPUSHBUTTON
	for _, ctl := range []uintptr{c.hist, c.input, c.send} {
		sendMsg(ctl, 0x30, c.font, 1) // WM_SETFONT
	}
	for _, field := range []uintptr{c.hist, c.input} {
		inset := uintptr(s(10))
		sendMsg(field, 0xd3, 3, inset|inset<<16) // EM_SETMARGINS
	}
	sendMsg(c.input, 0xC5, chat.MaxText, 0)                                                        // EM_LIMITTEXT
	sendMsg(c.input, 0x1501, 1, uintptr(unsafe.Pointer(wide("Antwort schreiben – Enter sendet")))) // EM_SETCUEBANNER
	c.layout()

	user := os.Getenv("USERNAME")
	if d := os.Getenv("USERDOMAIN"); d != "" && user != "" {
		user = d + `\` + user
	}
	hub.SetLocal(user, true)
	hub.OnRemote(func() { procPostMessage.Call(notify, wmAppChatOpen, 0, 0) })
	updates, _ := hub.Subscribe()
	go func() {
		for range updates {
			procPostMessage.Call(notify, wmAppChatRefresh, 0, 0)
		}
	}()
	return c
}

func (c *chatWin) layout() {
	var r struct{ l, t, r, b int32 }
	procGetClientRect.Call(c.hwnd, uintptr(unsafe.Pointer(&r)))
	s := func(v int) int32 { return int32(float64(v) * c.scale) }
	pad, gap, ih, bw := s(16), s(12), s(36), s(104)
	header := s(44)
	procMoveWindow.Call(c.heading, uintptr(pad), 0, uintptr(r.r-2*pad), uintptr(header), 1)
	procMoveWindow.Call(c.hist, uintptr(pad), uintptr(header), uintptr(r.r-2*pad), uintptr(r.b-pad-header-gap-ih), 1)
	procMoveWindow.Call(c.input, uintptr(pad), uintptr(r.b-pad-ih), uintptr(r.r-2*pad-gap-bw), uintptr(ih), 1)
	procMoveWindow.Call(c.send, uintptr(r.r-pad-bw), uintptr(r.b-pad-ih), uintptr(bw), uintptr(ih), 1)
}

// render baut den Verlauf als Text: „Name · 14:32“, darunter die Nachricht; Hinweise in Gedankenstrichen.
func (c *chatWin) render() {
	st := c.hub.Since(0)
	var b strings.Builder
	for _, m := range st.Msgs {
		t := m.Time.Local().Format("15:04")
		switch m.Side {
		case chat.System:
			b.WriteString("— " + m.Text + " (" + t + ") —\r\n\r\n")
			continue
		case chat.Local:
			b.WriteString("Sie · " + t + "\r\n")
		default:
			b.WriteString(m.From + " · " + t + "\r\n")
		}
		b.WriteString(strings.ReplaceAll(m.Text, "\n", "\r\n") + "\r\n\r\n")
	}
	procSetWindowText.Call(c.hist, uintptr(unsafe.Pointer(wide(b.String()))))
	n := sendMsg(c.hist, 0x0E, 0, 0) // WM_GETTEXTLENGTH
	sendMsg(c.hist, 0xB1, n, n)      // EM_SETSEL ans Ende
	sendMsg(c.hist, 0xB7, 0, 0)      // EM_SCROLLCARET
	if len(st.Msgs) > 0 {
		c.shown = st.Msgs[len(st.Msgs)-1].ID
	}
	c.markRead()
}

func (c *chatWin) markRead() {
	if fg, _, _ := procGetForeground.Call(); fg == c.hwnd {
		c.hub.MarkReadLocal(c.shown)
	}
}

// open zeigt das Fenster ohne Fokuswechsel und lässt es in der Taskleiste blinken.
func (c *chatWin) open(activate bool) {
	c.render()
	if visible, _, _ := procIsWindowVisible.Call(c.hwnd); visible == 0 {
		procShowWindow.Call(c.hwnd, 4) // SW_SHOWNOACTIVATE
	}
	if activate {
		procShowWindow.Call(c.hwnd, 9) // SW_RESTORE
		procSetForeground.Call(c.hwnd)
		procSetFocus.Call(c.input)
		return
	}
	if fg, _, _ := procGetForeground.Call(); fg != c.hwnd {
		fi := flashInfo{hwnd: c.hwnd, flags: 3 | 0xC} // FLASHW_ALL | FLASHW_TIMERNOFG
		fi.size = uint32(unsafe.Sizeof(fi))
		procFlashWindowEx.Call(uintptr(unsafe.Pointer(&fi)))
	}
}

func (c *chatWin) submit() {
	n, _, _ := procGetWindowTextLen.Call(c.input)
	if n == 0 {
		return
	}
	buf := make([]uint16, n+1)
	procGetWindowText.Call(c.input, uintptr(unsafe.Pointer(&buf[0])), n+1)
	if _, err := c.hub.SendLocal(syscall.UTF16ToString(buf)); err == nil {
		procSetWindowText.Call(c.input, uintptr(unsafe.Pointer(wide(""))))
	}
	procSetFocus.Call(c.input)
}

// dialogMessage: Tab und Enter wie in einem Dialog (Enter = IDOK = „Senden“).
func (c *chatWin) dialogMessage(msg unsafe.Pointer) bool {
	r, _, _ := procIsDialogMessage.Call(c.hwnd, uintptr(msg))
	return r != 0
}

func (c *chatWin) wndProc(h, msg, w, l uintptr) uintptr {
	switch msg {
	case 0x0005: // WM_SIZE
		if c.hist != 0 {
			c.layout()
		}
		return 0
	case 0x0006: // WM_ACTIVATE: wer das Fenster ansieht, hat gelesen
		if w&0xFFFF != 0 {
			c.hub.MarkReadLocal(c.shown)
			procSetFocus.Call(c.input)
		}
	case 0x0024: // WM_GETMINMAXINFO: nicht kleiner als bedienbar
		// MINMAXINFO.ptMinTrackSize liegt hinter drei POINTs (Offset 24)
		min := [2]int32{int32(300 * c.scale), int32(260 * c.scale)}
		procRtlMoveMemory.Call(l+24, uintptr(unsafe.Pointer(&min)), 8)
		return 0
	case 0x0111: // WM_COMMAND
		if w&0xFFFF == idChatSend {
			c.submit()
			return 0
		}
	case 0x0138: // WM_CTLCOLORSTATIC: Verlauf weiß wie ein Eingabefeld, obwohl schreibgeschützt
		if l == c.heading {
			procSetTextColor.Call(w, 0xc87800)
			procSetBkColor.Call(w, 0xfaf8f7)
			br, _, _ := cg32.NewProc("GetStockObject").Call(18) // DC_BRUSH
			cg32.NewProc("SetDCBrushColor").Call(w, 0xfaf8f7)
			return br
		}
		if l == c.hist {
			procSetTextColor.Call(w, 0x241f1b)
			procSetBkColor.Call(w, 0xFFFFFF)
			br, _, _ := procGetSysColorBrush.Call(5) // COLOR_WINDOW
			return br
		}
	case 0x0010: // WM_CLOSE: nur ausblenden, der Verlauf bleibt
		procShowWindow.Call(h, 0)
		return 0
	}
	r, _, _ := procDefWindowProc.Call(h, msg, w, l)
	return r
}
