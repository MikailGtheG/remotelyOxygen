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
	hub                      *chat.Hub
	notify                   uintptr // Statusfenster des Infobereichs (empfängt WM_APP-Meldungen)
	hwnd, hist, input, send  uintptr
	font, fontBold, fontHead uintptr
	brWin, brHist, brLine    uintptr // Pinsel: Fenster, Verlauf, Trennlinie
	shown                    int64   // zuletzt angezeigte Nachricht
	scale                    float64
}

// Farben (COLORREF = 0x00BBGGRR) nach docs/GESTALTUNG.md: Hellblau als Akzent, ruhige Grautöne.
const (
	clrWindow = 0xFFFFFF
	clrHist   = 0xFAF7F5 // #F5F7FA
	clrLine   = 0xE5E1DE // #DEE1E5
	clrText   = 0x1A1A1A
	clrMuted  = 0x6B6B6B
	clrAccent = 0xC06700 // #0067C0
	clrAccDn  = 0x8F4C00 // gedrückt
)

// CHARFORMAT2W und PARAFORMAT2 für den RichEdit-Verlauf.
type charFormat2 struct {
	size       uint32
	mask       uint32
	effects    uint32
	height     int32
	offset     int32
	color      uint32
	charSet    byte
	pitch      byte
	face       [32]uint16
	weight     uint16
	spacing    int16
	backColor  uint32
	lcid       uint32
	cookie     uint32
	style      int16
	kerning    uint16
	underline  byte
	animation  byte
	revAuthor  byte
	underColor byte
}

type paraFormat2 struct {
	size        uint32
	mask        uint32
	numbering   uint16
	effects     uint16
	startIndent int32
	rightIndent int32
	offset      int32
	alignment   uint16
	tabCount    int16
	tabs        [32]int32
	spaceBefore int32
	spaceAfter  int32
	lineSpacing int32
	style       int16
	spacingRule byte
	outline     byte
	shadeWeight uint16
	shadeStyle  uint16
	numStart    uint16
	numStyle    uint16
	numTab      uint16
	borderSpace uint16
	borderWidth uint16
	borders     uint16
}

type drawItem struct {
	ctlType, ctlID, itemID, action, state uint32
	hwnd, dc                              uintptr
	rc                                    struct{ l, t, r, b int32 }
	data                                  uintptr
}

func init() {
	if unsafe.Sizeof(charFormat2{}) != 116 || unsafe.Sizeof(paraFormat2{}) != 188 || unsafe.Sizeof(drawItem{}) != 64 {
		panic("unerwartete Strukturgrößen für das Chatfenster")
	}
}

var (
	procCreateSolidBrush = cg32.NewProc("CreateSolidBrush")
	procCreatePen        = cg32.NewProc("CreatePen")
	procSelectObj        = cg32.NewProc("SelectObject")
	procDeleteObj        = cg32.NewProc("DeleteObject")
	procRoundRect        = cg32.NewProc("RoundRect")
	procSetBkMode        = cg32.NewProc("SetBkMode")
	procDrawText         = cu32.NewProc("DrawTextW")
	procFillRect         = cu32.NewProc("FillRect")
	procBeginPaint       = cu32.NewProc("BeginPaint")
	procEndPaint         = cu32.NewProc("EndPaint")
	procInvalidateRect   = cu32.NewProc("InvalidateRect")
	procDwmSetAttr       = syscall.NewLazyDLL("dwmapi.dll").NewProc("DwmSetWindowAttribute")
	msftedit             = syscall.NewLazyDLL("Msftedit.dll")
)

func sendMsg(h uintptr, msg uint32, w, l uintptr) uintptr {
	r, _, _ := procSendMessage.Call(h, uintptr(msg), w, l)
	return r
}

// Kopfzeile mit Titel, darunter der Verlauf, unten Eingabe und Senden.
func (c *chatWin) px(v int) int32 { return int32(float64(v) * c.scale) }

func (c *chatWin) headH() int32 { return c.px(52) }
func (c *chatWin) footH() int32 { return c.px(60) }

// newChatWin legt das (noch unsichtbare) Fenster an und verbindet es mit dem Chat.
func newChatWin(hub *chat.Hub, notify, icon uintptr, right, bottom int32) *chatWin {
	c := &chatWin{hub: hub, notify: notify, scale: 1}
	if dpi, _, _ := procGetDpiForSystem.Call(); dpi >= 96 {
		c.scale = float64(dpi) / 96
	}
	s := c.px
	inst, _, _ := procGetModuleHandle.Call(0)
	cursor, _, _ := procLoadCursor.Call(0, 32512)
	c.brWin, _, _ = procCreateSolidBrush.Call(clrWindow)
	c.brHist, _, _ = procCreateSolidBrush.Call(clrHist)
	c.brLine, _, _ = procCreateSolidBrush.Call(clrLine)
	cls := wide("remotelyOxygenChat")
	wc := wndClassEx{style: 0x3, proc: syscall.NewCallback(c.wndProc), instance: inst, icon: icon, cursor: cursor, background: c.brWin, className: cls, iconSm: icon}
	wc.size = uint32(unsafe.Sizeof(wc))
	procRegisterClassEx.Call(uintptr(unsafe.Pointer(&wc)))
	w, h := s(420), s(520)
	x, y := right-w-s(12), bottom-h-s(12)
	c.hwnd, _, _ = procCreateWindowEx.Call(0, uintptr(unsafe.Pointer(cls)), uintptr(unsafe.Pointer(wide("remotelyOxygen – Sitzungschat"))),
		0x00CF0000|0x02000000, uintptr(x), uintptr(y), uintptr(w), uintptr(h), 0, 0, inst, 0) // WS_OVERLAPPEDWINDOW | WS_CLIPCHILDREN
	if c.hwnd == 0 {
		return nil
	}
	// Windows 11: runde Ecken und helle Titelleiste passend zum Fensterinhalt (ältere Versionen ignorieren das)
	corner, caption := uint32(2), uint32(clrWindow)
	procDwmSetAttr.Call(c.hwnd, 33, uintptr(unsafe.Pointer(&corner)), 4)
	procDwmSetAttr.Call(c.hwnd, 35, uintptr(unsafe.Pointer(&caption)), 4)
	face := uintptr(unsafe.Pointer(wide("Segoe UI")))
	c.font, _, _ = procCreateFont.Call(uintptr(-s(15)), 0, 0, 0, 400, 0, 0, 0, 1, 0, 0, 5, 0, face)
	c.fontBold, _, _ = procCreateFont.Call(uintptr(-s(15)), 0, 0, 0, 600, 0, 0, 0, 1, 0, 0, 5, 0, face)
	c.fontHead, _, _ = procCreateFont.Call(uintptr(-s(18)), 0, 0, 0, 600, 0, 0, 0, 1, 0, 0, 5, 0, face)
	const child = 0x40000000 | 0x10000000 // WS_CHILD | WS_VISIBLE
	histClass := "EDIT"
	if msftedit.Load() == nil {
		histClass = "RICHEDIT50W"
	}
	c.hist, _, _ = procCreateWindowEx.Call(0, uintptr(unsafe.Pointer(wide(histClass))), 0,
		child|0x00200000|0x4|0x40|0x800, 0, 0, 0, 0, c.hwnd, 10, inst, 0) // WS_VSCROLL ES_MULTILINE ES_AUTOVSCROLL ES_READONLY, ohne Rahmen
	c.input, _, _ = procCreateWindowEx.Call(0, uintptr(unsafe.Pointer(wide("EDIT"))), 0,
		child|0x00010000|0x80, 0, 0, 0, 0, c.hwnd, 11, inst, 0) // WS_TABSTOP ES_AUTOHSCROLL, Rahmen zeichnet das Fenster
	c.send, _, _ = procCreateWindowEx.Call(0, uintptr(unsafe.Pointer(wide("BUTTON"))), uintptr(unsafe.Pointer(wide("Senden"))),
		child|0x00010000|0xB, 0, 0, 0, 0, c.hwnd, idChatSend, inst, 0) // WS_TABSTOP BS_OWNERDRAW
	for _, ctl := range []uintptr{c.hist, c.input, c.send} {
		sendMsg(ctl, 0x30, c.font, 1) // WM_SETFONT
	}
	if histClass != "EDIT" {
		sendMsg(c.hist, 0x443, 0, clrHist) // EM_SETBKGNDCOLOR
		sendMsg(c.hist, 0x435, 0, 4<<20)   // EM_EXLIMITTEXT: ganzer Verlauf, Standard wären 32K Zeichen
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
	s := c.px
	pad, gap, ih, bw := s(14), s(8), s(32), s(88)
	top, foot := c.headH(), c.footH()
	procMoveWindow.Call(c.hist, 0, uintptr(top+1), uintptr(r.r), uintptr(max(0, r.b-top-foot-1)), 1)
	// Eingabe: Text innerhalb eines gezeichneten Rahmens (1 px), vertikal mittig
	iy := r.b - foot + (foot-ih)/2
	procMoveWindow.Call(c.input, uintptr(pad+s(8)), uintptr(iy+s(7)), uintptr(r.r-2*pad-gap-bw-s(16)), uintptr(ih-s(14)), 1)
	procMoveWindow.Call(c.send, uintptr(r.r-pad-bw), uintptr(iy), uintptr(bw), uintptr(ih), 1)
	// Innenabstand des Verlaufs
	if c.hist != 0 {
		var hr struct{ l, t, r, b int32 }
		procGetClientRect.Call(c.hist, uintptr(unsafe.Pointer(&hr)))
		hr.l, hr.t, hr.r, hr.b = hr.l+pad, hr.t+s(10), hr.r-pad, hr.b-s(10)
		sendMsg(c.hist, 0xB3, 0, uintptr(unsafe.Pointer(&hr))) // EM_SETRECT
	}
	procInvalidateRect.Call(c.hwnd, 0, 1)
}

// paint zeichnet Kopfzeile, Trennlinien und den Rahmen des Eingabefelds.
func (c *chatWin) paint() {
	var ps struct {
		dc       uintptr
		erase    int32
		rect     struct{ l, t, r, b int32 }
		restore  int32
		update   int32
		reserved [32]byte
	}
	dc, _, _ := procBeginPaint.Call(c.hwnd, uintptr(unsafe.Pointer(&ps)))
	if dc == 0 {
		return
	}
	defer procEndPaint.Call(c.hwnd, uintptr(unsafe.Pointer(&ps)))
	var r struct{ l, t, r, b int32 }
	procGetClientRect.Call(c.hwnd, uintptr(unsafe.Pointer(&r)))
	s := c.px
	procFillRect.Call(dc, uintptr(unsafe.Pointer(&r)), c.brWin)
	top, foot := c.headH(), c.footH()
	line := r
	line.t, line.b = top, top+1
	procFillRect.Call(dc, uintptr(unsafe.Pointer(&line)), c.brLine)
	line.t, line.b = r.b-foot-1, r.b-foot
	procFillRect.Call(dc, uintptr(unsafe.Pointer(&line)), c.brLine)
	procSetBkMode.Call(dc, 1)
	old, _, _ := procSelectObj.Call(dc, c.fontHead)
	procSetTextColor.Call(dc, clrText)
	t := r
	t.l, t.t, t.b = s(16), s(8), s(32)
	procDrawText.Call(dc, uintptr(unsafe.Pointer(wide("Fernwartung"))), ^uintptr(0), uintptr(unsafe.Pointer(&t)), 0x8820)
	procSelectObj.Call(dc, c.font)
	procSetTextColor.Call(dc, clrMuted)
	t.t, t.b = s(30), s(48)
	procDrawText.Call(dc, uintptr(unsafe.Pointer(wide("Ihre Antwort sehen alle, die gerade auf diesen PC zugreifen."))), ^uintptr(0), uintptr(unsafe.Pointer(&t)), 0x8820)
	procSelectObj.Call(dc, old)
	// Rahmen des Eingabefelds: abgerundet, Akzentfarbe bei Fokus
	var er struct{ l, t, r, b int32 }
	ih, bw, pad, gap := s(32), s(88), s(14), s(8)
	er.l, er.r = pad, r.r-pad-gap-bw
	er.t = r.b - foot + (foot-ih)/2
	er.b = er.t + ih
	border := uint32(clrLine)
	if fg, _, _ := cu32.NewProc("GetFocus").Call(); fg == c.input {
		border = clrAccent
	}
	pen, _, _ := procCreatePen.Call(0, 1, uintptr(border))
	op, _, _ := procSelectObj.Call(dc, pen)
	ob, _, _ := procSelectObj.Call(dc, c.brWin)
	procRoundRect.Call(dc, uintptr(er.l), uintptr(er.t), uintptr(er.r), uintptr(er.b), uintptr(s(8)), uintptr(s(8)))
	procSelectObj.Call(dc, ob)
	procSelectObj.Call(dc, op)
	procDeleteObj.Call(pen)
}

// drawSend: Senden-Knopf als gefüllte, abgerundete Fläche in der Akzentfarbe.
func (c *chatWin) drawSend(di *drawItem) {
	bg := uint32(clrAccent)
	if di.state&1 != 0 { // ODS_SELECTED
		bg = clrAccDn
	}
	procFillRect.Call(di.dc, uintptr(unsafe.Pointer(&di.rc)), c.brWin)
	br, _, _ := procCreateSolidBrush.Call(uintptr(bg))
	pen, _, _ := procCreatePen.Call(0, 1, uintptr(bg))
	ob, _, _ := procSelectObj.Call(di.dc, br)
	op, _, _ := procSelectObj.Call(di.dc, pen)
	procRoundRect.Call(di.dc, uintptr(di.rc.l), uintptr(di.rc.t), uintptr(di.rc.r), uintptr(di.rc.b), uintptr(c.px(8)), uintptr(c.px(8)))
	procSelectObj.Call(di.dc, ob)
	procSelectObj.Call(di.dc, op)
	procDeleteObj.Call(br)
	procDeleteObj.Call(pen)
	of, _, _ := procSelectObj.Call(di.dc, c.fontBold)
	procSetBkMode.Call(di.dc, 1)
	procSetTextColor.Call(di.dc, 0xFFFFFF)
	rc := di.rc
	procDrawText.Call(di.dc, uintptr(unsafe.Pointer(wide("Senden"))), ^uintptr(0), uintptr(unsafe.Pointer(&rc)), 0x25) // DT_CENTER|DT_VCENTER|DT_SINGLELINE
	procSelectObj.Call(di.dc, of)
	if di.state&0x10 != 0 { // ODS_FOCUS: Bedienung mit der Tastatur
		in := c.px(3)
		rc.l, rc.t, rc.r, rc.b = rc.l+in, rc.t+in, rc.r-in, rc.b-in
		cu32.NewProc("DrawFocusRect").Call(di.dc, uintptr(unsafe.Pointer(&rc)))
	}
}

// appendRich hängt formatierten Text an den RichEdit-Verlauf.
func (c *chatWin) appendRich(text string, color uint32, bold, italic bool, size int32, align uint16, spaceBefore int32) {
	sendMsg(c.hist, 0xB1, ^uintptr(0), ^uintptr(0)) // EM_SETSEL ans Ende
	cf := charFormat2{mask: 0x1 | 0x2 | 0x40000000 | 0x80000000 | 0x20000000, color: color, height: size}
	cf.size = uint32(unsafe.Sizeof(cf))
	copy(cf.face[:], syscall.StringToUTF16("Segoe UI"))
	if bold {
		cf.effects |= 1
	}
	if italic {
		cf.effects |= 2
	}
	sendMsg(c.hist, 0x444, 1, uintptr(unsafe.Pointer(&cf))) // EM_SETCHARFORMAT, SCF_SELECTION
	pf := paraFormat2{mask: 0x8 | 0x40 | 0x80, alignment: align, spaceBefore: spaceBefore, spaceAfter: 20}
	pf.size = uint32(unsafe.Sizeof(pf))
	sendMsg(c.hist, 0x447, 0, uintptr(unsafe.Pointer(&pf))) // EM_SETPARAFORMAT
	// RichEdit deutet Text, der mit „{\rtf“ beginnt, als formatiertes Dokument. Nachrichten kommen von außen
	// und bleiben reiner Text: führende Klammern einzeln einfügen, dann greift die Erkennung nicht.
	for strings.HasPrefix(text, "{") {
		sendMsg(c.hist, 0xC2, 0, uintptr(unsafe.Pointer(wide("{"))))
		text = text[1:]
	}
	sendMsg(c.hist, 0xC2, 0, uintptr(unsafe.Pointer(wide(text))))
}

// render baut den Verlauf: Absender und Zeit, darunter die Nachricht;
// eigene Antworten rechtsbündig, Hinweise grau und mittig.
func (c *chatWin) render() {
	st := c.hub.Since(0)
	procSetWindowText.Call(c.hist, uintptr(unsafe.Pointer(wide(""))))
	var plain strings.Builder
	for i, m := range st.Msgs {
		t := m.Time.Local().Format("15:04")
		gap := int32(160)
		if i == 0 {
			gap = 0
		}
		switch m.Side {
		case chat.System:
			c.appendRich(m.Text+" · "+t+"\r", clrMuted, false, true, 170, 3, gap)
			plain.WriteString("— " + m.Text + " (" + t + ") —\r\n\r\n")
			continue
		case chat.Local:
			c.appendRich("Sie · "+t+"\r", clrMuted, true, false, 170, 2, gap)
			c.appendRich(strings.ReplaceAll(m.Text, "\n", "\r")+"\r", clrText, false, false, 210, 2, 0)
			plain.WriteString("Sie · " + t + "\r\n")
		default:
			c.appendRich(m.From+" · "+t+"\r", clrAccent, true, false, 170, 1, gap)
			c.appendRich(strings.ReplaceAll(m.Text, "\n", "\r")+"\r", clrText, false, false, 210, 1, 0)
			plain.WriteString(m.From + " · " + t + "\r\n")
		}
		plain.WriteString(strings.ReplaceAll(m.Text, "\n", "\r\n") + "\r\n\r\n")
	}
	if msftedit.Load() != nil { // ohne RichEdit: schlichter Text im EDIT-Feld
		procSetWindowText.Call(c.hist, uintptr(unsafe.Pointer(wide(plain.String()))))
	}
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
		if l == c.input && (w>>16 == 0x0100 || w>>16 == 0x0200) { // EN_SETFOCUS / EN_KILLFOCUS: Rahmenfarbe
			procInvalidateRect.Call(c.hwnd, 0, 0)
		}
	case 0x000F: // WM_PAINT
		c.paint()
		return 0
	case 0x0014: // WM_ERASEBKGND: paint füllt selbst
		return 1
	case 0x002B: // WM_DRAWITEM: Senden-Knopf
		if w == idChatSend {
			c.drawSend(*(**drawItem)(unsafe.Pointer(&l))) // l ist ein Zeiger von Windows
			return 1
		}
	case 0x0133, 0x0138: // WM_CTLCOLOREDIT / WM_CTLCOLORSTATIC: Eingabe weiß, Verlauf (EDIT-Ersatz) wie RichEdit
		if l == c.hist {
			procSetBkColor.Call(w, clrHist)
			return c.brHist
		}
		if l == c.input {
			procSetBkColor.Call(w, clrWindow)
			procSetTextColor.Call(w, clrText)
			return c.brWin
		}
	case 0x0010: // WM_CLOSE: nur ausblenden, der Verlauf bleibt
		procShowWindow.Call(h, 0)
		return 0
	}
	r, _, _ := procDefWindowProc.Call(h, msg, w, l)
	return r
}
