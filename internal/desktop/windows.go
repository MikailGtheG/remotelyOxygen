//go:build windows && (amd64 || arm64)

package desktop

// Windows-Backend: Bildschirmaufnahme per GDI (inkl. Mauszeiger), Eingaben per SendInput.
// Phase 1: Läuft im Benutzerkontext. Phase 2: im Sitzungs-Helfer (SYSTEM-Token in der Benutzersitzung).

import (
	"errors"
	"fmt"
	"image"
	"strings"
	"sync"
	"syscall"
	"unicode/utf16"
	"unsafe"

	"github.com/MikailGtheG/remotelyOxygen/internal/winsession"
)

var (
	user32 = syscall.NewLazyDLL("user32.dll")
	gdi32  = syscall.NewLazyDLL("gdi32.dll")
	sasDLL = syscall.NewLazyDLL("sas.dll")

	procGetSystemMetrics              = user32.NewProc("GetSystemMetrics")
	procGetDC                         = user32.NewProc("GetDC")
	procReleaseDC                     = user32.NewProc("ReleaseDC")
	procGetCursorInfo                 = user32.NewProc("GetCursorInfo")
	procGetIconInfo                   = user32.NewProc("GetIconInfo")
	procDrawIconEx                    = user32.NewProc("DrawIconEx")
	procSendInput                     = user32.NewProc("SendInput")
	procMapVirtualKeyW                = user32.NewProc("MapVirtualKeyW")
	procSetProcessDpiAwarenessContext = user32.NewProc("SetProcessDpiAwarenessContext")
	procSetProcessDPIAware            = user32.NewProc("SetProcessDPIAware")
	procCreateCompatibleDC            = gdi32.NewProc("CreateCompatibleDC")
	procCreateDIBSection              = gdi32.NewProc("CreateDIBSection")
	procSelectObject                  = gdi32.NewProc("SelectObject")
	procBitBlt                        = gdi32.NewProc("BitBlt")
	procDeleteObject                  = gdi32.NewProc("DeleteObject")
	procDeleteDC                      = gdi32.NewProc("DeleteDC")
	procGdiFlush                      = gdi32.NewProc("GdiFlush")
	procSendSAS                       = sasDLL.NewProc("SendSAS")
	procOpenInputDesktop              = user32.NewProc("OpenInputDesktop")
	procCloseDesktop                  = user32.NewProc("CloseDesktop")
	procLockWorkStation               = user32.NewProc("LockWorkStation")
	procGetUserObjectInformationW     = user32.NewProc("GetUserObjectInformationW")
)

const (
	smCXScreen        = 0
	smCYScreen        = 1
	smXVirtualScreen  = 76
	smYVirtualScreen  = 77
	smCXVirtualScreen = 78
	smCYVirtualScreen = 79

	srcCopy    = 0x00CC0020
	captureBlt = 0x40000000
	diNormal   = 3

	inputMouse    = 0
	inputKeyboard = 1

	mouseMove       = 0x0001
	mouseLeftDown   = 0x0002
	mouseLeftUp     = 0x0004
	mouseRightDown  = 0x0008
	mouseRightUp    = 0x0010
	mouseMiddleDown = 0x0020
	mouseMiddleUp   = 0x0040
	mouseWheel      = 0x0800
	mouseHWheel     = 0x1000
	mouseVirtual    = 0x4000
	mouseAbsolute   = 0x8000

	keyExtended = 0x0001
	keyUp       = 0x0002
	keyUnicode  = 0x0004
	keyScancode = 0x0008
)

type bitmapInfoHeader struct {
	Size          uint32
	Width         int32
	Height        int32
	Planes        uint16
	BitCount      uint16
	Compression   uint32
	SizeImage     uint32
	XPelsPerMeter int32
	YPelsPerMeter int32
	ClrUsed       uint32
	ClrImportant  uint32
}

type bitmapInfo struct {
	Header bitmapInfoHeader
	Colors [1]uint32
}

type point struct{ X, Y int32 }

type cursorInfo struct {
	Size   uint32
	Flags  uint32
	Cursor uintptr
	Pos    point
}

type iconInfo struct {
	Icon     int32
	XHotspot uint32
	YHotspot uint32
	Mask     uintptr
	Color    uintptr
}

type mouseInput struct {
	Dx, Dy    int32
	MouseData uint32
	Flags     uint32
	Time      uint32
	ExtraInfo uintptr
}

type keybdInput struct {
	Vk, Scan  uint16
	Flags     uint32
	Time      uint32
	ExtraInfo uintptr
}

// INPUT: DWORD type + Union (größtes Mitglied MOUSEINPUT, 32 Byte auf 64 Bit) = 40 Byte.
type input struct {
	Type uint32
	_    uint32
	U    [4]uint64
}

func init() {
	if unsafe.Sizeof(input{}) != 40 || unsafe.Sizeof(mouseInput{}) != 32 || unsafe.Sizeof(cursorInfo{}) != 24 {
		panic("unerwartete Strukturgrößen für SendInput/GetCursorInfo")
	}
}

type winDesktop struct {
	mu             sync.Mutex
	memDC, bmp     uintptr
	bits           unsafe.Pointer
	bw, bh         int
	vx, vy, vw, vh int
}

func New() (Desktop, error) {
	// Ohne DPI-Awareness liefert Windows bei Skalierung >100 % verkleinerte Bilder und falsche Koordinaten.
	if procSetProcessDpiAwarenessContext.Find() == nil {
		procSetProcessDpiAwarenessContext.Call(^uintptr(3)) // DPI_AWARENESS_CONTEXT_PER_MONITOR_AWARE_V2 (-4)
	} else if procSetProcessDPIAware.Find() == nil {
		procSetProcessDPIAware.Call()
	}
	d := &winDesktop{}
	d.geometry()
	// Auch ohne aktive Anzeige starten. Bei jedem Abruf die Geometrie neu lesen.
	return d, nil
}

func metric(i int) int {
	r, _, _ := procGetSystemMetrics.Call(uintptr(i))
	return int(int32(r))
}

func (d *winDesktop) geometry() {
	d.vx, d.vy = metric(smXVirtualScreen), metric(smYVirtualScreen)
	d.vw, d.vh = metric(smCXVirtualScreen), metric(smCYVirtualScreen)
}

func (d *winDesktop) freeBitmap() {
	if d.bmp != 0 {
		procDeleteObject.Call(d.bmp)
		d.bmp = 0
	}
	if d.memDC != 0 {
		procDeleteDC.Call(d.memDC)
		d.memDC = 0
	}
	d.bits = nil
}

func (d *winDesktop) Capture() (*image.RGBA, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.geometry()
	vw, vh := d.vw, d.vh
	if vw <= 0 || vh <= 0 {
		return nil, errors.New("Bildschirmgröße 0")
	}
	screen, _, _ := procGetDC.Call(0)
	if screen == 0 {
		return nil, errors.New("GetDC fehlgeschlagen")
	}
	defer procReleaseDC.Call(0, screen)

	if d.memDC == 0 || d.bw != vw || d.bh != vh {
		d.freeBitmap()
		mem, _, _ := procCreateCompatibleDC.Call(screen)
		if mem == 0 {
			return nil, errors.New("CreateCompatibleDC fehlgeschlagen")
		}
		bi := bitmapInfo{Header: bitmapInfoHeader{
			Size: uint32(unsafe.Sizeof(bitmapInfoHeader{})), Width: int32(vw), Height: -int32(vh), // negativ = top-down
			Planes: 1, BitCount: 32,
		}}
		var bits unsafe.Pointer
		bmp, _, _ := procCreateDIBSection.Call(mem, uintptr(unsafe.Pointer(&bi)), 0, uintptr(unsafe.Pointer(&bits)), 0, 0)
		if bmp == 0 || bits == nil {
			procDeleteDC.Call(mem)
			return nil, errors.New("CreateDIBSection fehlgeschlagen")
		}
		procSelectObject.Call(mem, bmp)
		d.memDC, d.bmp, d.bits, d.bw, d.bh = mem, bmp, bits, vw, vh
	}

	if r, _, _ := procBitBlt.Call(d.memDC, 0, 0, uintptr(vw), uintptr(vh), screen,
		uintptr(d.vx), uintptr(d.vy), srcCopy|captureBlt); r == 0 {
		return nil, errors.New("BitBlt fehlgeschlagen (Sperrbildschirm oder UAC-Dialog aktiv?)")
	}
	d.drawCursor()
	procGdiFlush.Call()

	src := unsafe.Slice((*byte)(d.bits), vw*vh*4)
	img := image.NewRGBA(image.Rect(0, 0, vw, vh))
	dst := img.Pix
	for i := 0; i < len(src); i += 4 { // BGRA → RGBA
		dst[i], dst[i+1], dst[i+2], dst[i+3] = src[i+2], src[i+1], src[i], 255
	}
	return img, nil
}

func (d *winDesktop) drawCursor() {
	ci := cursorInfo{Size: uint32(unsafe.Sizeof(cursorInfo{}))}
	if r, _, _ := procGetCursorInfo.Call(uintptr(unsafe.Pointer(&ci))); r == 0 || ci.Flags&1 == 0 || ci.Cursor == 0 {
		return
	}
	var hx, hy int
	var ii iconInfo
	if r, _, _ := procGetIconInfo.Call(ci.Cursor, uintptr(unsafe.Pointer(&ii))); r != 0 {
		hx, hy = int(ii.XHotspot), int(ii.YHotspot)
		if ii.Mask != 0 {
			procDeleteObject.Call(ii.Mask)
		}
		if ii.Color != 0 {
			procDeleteObject.Call(ii.Color)
		}
	}
	x := int(ci.Pos.X) - d.vx - hx
	y := int(ci.Pos.Y) - d.vy - hy
	procDrawIconEx.Call(d.memDC, uintptr(x), uintptr(y), ci.Cursor, 0, 0, 0, 0, diNormal)
}

func sendInputs(ins []input) {
	if len(ins) == 0 {
		return
	}
	procSendInput.Call(uintptr(len(ins)), uintptr(unsafe.Pointer(&ins[0])), unsafe.Sizeof(input{}))
}

func mouseIn(mi mouseInput) input {
	in := input{Type: inputMouse}
	*(*mouseInput)(unsafe.Pointer(&in.U)) = mi
	return in
}

func keyIn(ki keybdInput) input {
	in := input{Type: inputKeyboard}
	*(*keybdInput)(unsafe.Pointer(&in.U)) = ki
	return in
}

func (d *winDesktop) MouseMove(x, y int) {
	d.mu.Lock()
	vw, vh := d.vw, d.vh
	d.mu.Unlock()
	// Absolut auf dem virtuellen Desktop: 0..65535 deckt alle Monitore ab.
	nx := int32(x * 65535 / max(vw-1, 1))
	ny := int32(y * 65535 / max(vh-1, 1))
	sendInputs([]input{mouseIn(mouseInput{Dx: nx, Dy: ny, Flags: mouseMove | mouseAbsolute | mouseVirtual})})
}

func (d *winDesktop) Screens() (vw, vh, pw, ph int) {
	return metric(smCXVirtualScreen), metric(smCYVirtualScreen), metric(smCXScreen), metric(smCYScreen)
}

// MouseMovePrimary: ohne MOUSEEVENTF_VIRTUALDESK beziehen sich 0..65535 auf den Hauptbildschirm.
func (d *winDesktop) MouseMovePrimary(x, y int) {
	pw, ph := metric(smCXScreen), metric(smCYScreen)
	nx := int32(x * 65535 / max(pw-1, 1))
	ny := int32(y * 65535 / max(ph-1, 1))
	sendInputs([]input{mouseIn(mouseInput{Dx: nx, Dy: ny, Flags: mouseMove | mouseAbsolute})})
}

func (d *winDesktop) MouseButton(btn int, down bool) {
	var f uint32
	switch {
	case btn == 0 && down:
		f = mouseLeftDown
	case btn == 0:
		f = mouseLeftUp
	case btn == 1 && down:
		f = mouseMiddleDown
	case btn == 1:
		f = mouseMiddleUp
	case btn == 2 && down:
		f = mouseRightDown
	case btn == 2:
		f = mouseRightUp
	default:
		return
	}
	sendInputs([]input{mouseIn(mouseInput{Flags: f})})
}

func (d *winDesktop) Wheel(dx, dy int) {
	var ins []input
	if dy != 0 {
		ins = append(ins, mouseIn(mouseInput{MouseData: uint32(int32(dy)), Flags: mouseWheel}))
	}
	if dx != 0 {
		ins = append(ins, mouseIn(mouseInput{MouseData: uint32(int32(dx)), Flags: mouseHWheel}))
	}
	sendInputs(ins)
}

var extendedVK = map[uint16]bool{
	0x21: true, 0x22: true, 0x23: true, 0x24: true, 0x25: true, 0x26: true, 0x27: true, 0x28: true,
	0x2C: true, 0x2D: true, 0x2E: true, 0x5B: true, 0x5C: true, 0x5D: true, 0x6F: true, 0x90: true,
	0xA3: true, 0xA5: true,
}

func virtualKey(vk uint16, down bool) input {
	sc, _, _ := procMapVirtualKeyW.Call(uintptr(vk), 0) // MAPVK_VK_TO_VSC
	var f uint32
	if extendedVK[vk] {
		f |= keyExtended
	}
	if !down {
		f |= keyUp
	}
	return keyIn(keybdInput{Vk: vk, Scan: uint16(sc), Flags: f})
}

func (d *winDesktop) Key(vk uint16, down bool) {
	sendInputs([]input{virtualKey(vk, down)})
}

// Shortcut übergibt den gesamten Tastengriff ohne dazwischenliegende Eingaben an Windows.
func (d *winDesktop) Shortcut(actions []KeyAction) error {
	if len(actions) == 0 {
		return nil
	}
	if IsLock(actions) {
		if r, _, err := procLockWorkStation.Call(); r == 0 {
			return fmt.Errorf("Sperren fehlgeschlagen: %v", err)
		}
		return nil
	}
	events := make([]input, 0, len(actions))
	for _, a := range actions {
		if a.CAD || a.Rune != 0 {
			return RunKeys(d, actions)
		}
		events = append(events, virtualKey(a.VK, a.Down))
	}
	n, _, _ := procSendInput.Call(uintptr(len(events)), uintptr(unsafe.Pointer(&events[0])), unsafe.Sizeof(input{}))
	if int(n) != len(events) {
		for i := int(n) - 1; i >= 0; i-- {
			if actions[i].Down {
				d.Key(actions[i].VK, false)
			}
		}
		return errors.New("Windows hat die Tastenkombination abgelehnt. Bitte Desktop und Berechtigungen prüfen")
	}
	return nil
}

func (d *winDesktop) KeyScan(sc uint16, ext bool, down bool) {
	f := uint32(keyScancode)
	if ext {
		f |= keyExtended
	}
	if !down {
		f |= keyUp
	}
	sendInputs([]input{keyIn(keybdInput{Scan: sc, Flags: f})})
}

func (d *winDesktop) Unicode(r rune) {
	var ins []input
	for _, u := range utf16.Encode([]rune{r}) {
		ins = append(ins,
			keyIn(keybdInput{Scan: u, Flags: keyUnicode}),
			keyIn(keybdInput{Scan: u, Flags: keyUnicode | keyUp}))
	}
	sendInputs(ins)
}

// SecureAttention: SendSAS funktioniert nur, wenn die Richtlinie "Software-SAS generieren"
// (HKLM\...\Policies\System\SoftwareSASGeneration = 3) das für Anwendungen erlaubt.
func (d *winDesktop) SecureAttention() error {
	if SignIn {
		return winsession.RequestSAS()
	}
	if procSendSAS.Find() != nil {
		return errors.New("Strg+Alt+Entf wird auf diesem System nicht unterstützt (sas.dll fehlt)")
	}
	procSendSAS.Call(1) // AsUser = TRUE
	return nil
}

// SecureActive: Anmeldebildschirm und Broker arbeiten selbst auf dem gesicherten Desktop.
func (d *winDesktop) SecureActive() bool { return SignIn || d.InputDesktopSecure() }

// InputDesktopSecure: Auf Sperrbildschirm, Anmeldemaske und UAC-Dialog ist der Eingabe-Desktop
// "Winlogon" statt "Default". Aus der Benutzersitzung lässt er sich dann meist gar nicht öffnen.
func (d *winDesktop) InputDesktopSecure() bool {
	if SignIn { // wir laufen selbst auf diesem Desktop
		return false
	}
	return !strings.EqualFold(inputDesktop(), "Default")
}

// inputDesktop: Name des Desktops, der gerade Bildschirm und Tastatur hat; leer, wenn er sich nicht öffnen lässt.
func inputDesktop() string {
	h, _, _ := procOpenInputDesktop.Call(0, 0, 0x0001) // DESKTOP_READOBJECTS
	if h == 0 {
		return ""
	}
	defer procCloseDesktop.Call(h)
	var buf [64]uint16
	var need uint32
	r, _, _ := procGetUserObjectInformationW.Call(h, 2, // UOI_NAME
		uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)*2), uintptr(unsafe.Pointer(&need)))
	if r == 0 {
		return ""
	}
	return syscall.UTF16ToString(buf[:])
}
