//go:build windows
// +build windows

package main

// Windows-XP-Schicht (32 Bit): Bildschirm per GDI, Eingaben per SendInput, Anmeldung per LogonUser
// (nur Mitglieder der Administratoren), Laufwerke, Lastwerte und der Hinweis „Fernzugriff aktiv“.
// Nur APIs, die es seit Windows XP gibt.

import (
	"errors"
	"fmt"
	"image"
	"os"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf16"
	"unsafe"
)

var (
	user32   = syscall.NewLazyDLL("user32.dll")
	gdi32    = syscall.NewLazyDLL("gdi32.dll")
	kernel32 = syscall.NewLazyDLL("kernel32.dll")
	advapi32 = syscall.NewLazyDLL("advapi32.dll")
	shell32  = syscall.NewLazyDLL("shell32.dll")

	pGetSystemMetrics    = user32.NewProc("GetSystemMetrics")
	pGetDC               = user32.NewProc("GetDC")
	pReleaseDC           = user32.NewProc("ReleaseDC")
	pGetCursorInfo       = user32.NewProc("GetCursorInfo")
	pGetIconInfo         = user32.NewProc("GetIconInfo")
	pDrawIconEx          = user32.NewProc("DrawIconEx")
	pSendInput           = user32.NewProc("SendInput")
	pOpenInputDesktop    = user32.NewProc("OpenInputDesktop")
	pGetUserObjectInfo   = user32.NewProc("GetUserObjectInformationW")
	pCloseDesktop        = user32.NewProc("CloseDesktop")
	pEnumDisplayMonitors = user32.NewProc("EnumDisplayMonitors")
	pGetMonitorInfoW     = user32.NewProc("GetMonitorInfoW")
	pLockWorkStation     = user32.NewProc("LockWorkStation")
	pMessageBoxW         = user32.NewProc("MessageBoxW")
	pCreateWindowExW     = user32.NewProc("CreateWindowExW")
	pShowWindow          = user32.NewProc("ShowWindow")
	pSetWindowTextW      = user32.NewProc("SetWindowTextW")
	pSetWindowPos        = user32.NewProc("SetWindowPos")
	pSendMessageW        = user32.NewProc("SendMessageW")
	pGetMessageW         = user32.NewProc("GetMessageW")
	pTranslateMessage    = user32.NewProc("TranslateMessage")
	pDispatchMessageW    = user32.NewProc("DispatchMessageW")
	pSetTimer            = user32.NewProc("SetTimer")
	pSystemParamsInfoW   = user32.NewProc("SystemParametersInfoW")
	pSetProcessDPIAware  = user32.NewProc("SetProcessDPIAware")

	pCreateCompatibleDC = gdi32.NewProc("CreateCompatibleDC")
	pCreateDIBSection   = gdi32.NewProc("CreateDIBSection")
	pSelectObject       = gdi32.NewProc("SelectObject")
	pBitBlt             = gdi32.NewProc("BitBlt")
	pDeleteObject       = gdi32.NewProc("DeleteObject")
	pDeleteDC           = gdi32.NewProc("DeleteDC")
	pGdiFlush           = gdi32.NewProc("GdiFlush")
	pGetStockObject     = gdi32.NewProc("GetStockObject")

	pGetSystemTimes        = kernel32.NewProc("GetSystemTimes")
	pGlobalMemoryStatusEx  = kernel32.NewProc("GlobalMemoryStatusEx")
	pGetLogicalDrives      = kernel32.NewProc("GetLogicalDrives")
	pGetDriveTypeW         = kernel32.NewProc("GetDriveTypeW")
	pGetDiskFreeSpaceExW   = kernel32.NewProc("GetDiskFreeSpaceExW")
	pGetVolumeInformationW = kernel32.NewProc("GetVolumeInformationW")
	pSetErrorMode          = kernel32.NewProc("SetErrorMode")
	pGetTickCount          = kernel32.NewProc("GetTickCount")
	pGetVersion            = kernel32.NewProc("GetVersion")
	pLocalFree             = kernel32.NewProc("LocalFree")

	pLogonUserW           = advapi32.NewProc("LogonUserW")
	pDuplicateToken       = advapi32.NewProc("DuplicateToken")
	pCheckTokenMembership = advapi32.NewProc("CheckTokenMembership")
	pAllocateAndInitSid   = advapi32.NewProc("AllocateAndInitializeSid")
	pFreeSid              = advapi32.NewProc("FreeSid")
	pConvertStringSDToSD  = advapi32.NewProc("ConvertStringSecurityDescriptorToSecurityDescriptorW")
	pSetFileSecurityW     = advapi32.NewProc("SetFileSecurityW")
	pSHGetFolderPathW     = shell32.NewProc("SHGetFolderPathW")
	pIsUserAnAdmin        = shell32.NewProc("IsUserAnAdmin")
)

const (
	smXVirtual, smYVirtual, smCXVirtual, smCYVirtual = 76, 77, 78, 79
	smCXScreen, smCYScreen                           = 0, 1
)

func u16(s string) *uint16 {
	p, _ := syscall.UTF16PtrFromString(s)
	return p
}

func metric(i int) int {
	r, _, _ := pGetSystemMetrics.Call(uintptr(i))
	return int(int32(r))
}

func init() {
	if pSetProcessDPIAware.Find() == nil { // ab Vista; unter XP nicht vorhanden
		pSetProcessDPIAware.Call()
	}
}

func screens() (vw, vh, pw, ph int) {
	return metric(smCXVirtual), metric(smCYVirtual), metric(smCXScreen), metric(smCYScreen)
}

func showError(msg string) {
	pMessageBoxW.Call(0, uintptr(unsafe.Pointer(u16(msg))), uintptr(unsafe.Pointer(u16("remotelyOxygen Legacy"))), 0x10)
}

// ------------------------------------------------------------------ Monitore

type rect32 struct{ L, T, R, B int32 }

type monitorInfo struct {
	Size      uint32
	Mon, Work rect32
	Flags     uint32
	Device    [32]uint16
}

var (
	monMu    sync.Mutex
	monFound []monitorInfo
	monCB    = syscall.NewCallback(func(h, hdc, rc, lp uintptr) uintptr {
		mi := monitorInfo{Size: uint32(unsafe.Sizeof(monitorInfo{}))}
		if r, _, _ := pGetMonitorInfoW.Call(h, uintptr(unsafe.Pointer(&mi))); r != 0 && len(monFound) < 32 {
			monFound = append(monFound, mi)
		}
		return 1
	})
)

func monitors() []monitor {
	monMu.Lock()
	monFound = monFound[:0]
	pEnumDisplayMonitors.Call(0, 0, monCB, 0)
	found := append([]monitorInfo(nil), monFound...)
	monMu.Unlock()
	vx, vy := metric(smXVirtual), metric(smYVirtual)
	var list []monitor
	for _, mi := range found {
		m := monitor{Name: strings.TrimPrefix(syscall.UTF16ToString(mi.Device[:]), `\\.\`),
			X: int(mi.Mon.L) - vx, Y: int(mi.Mon.T) - vy, W: int(mi.Mon.R - mi.Mon.L), H: int(mi.Mon.B - mi.Mon.T), Primary: mi.Flags&1 != 0}
		if m.Primary {
			list = append([]monitor{m}, list...)
		} else {
			list = append(list, m)
		}
	}
	return list
}

// ------------------------------------------------------------------ Bildschirm

type bitmapInfoHeader struct {
	Size                   uint32
	Width, Height          int32
	Planes, BitCount       uint16
	Compression, SizeImage uint32
	XPels, YPels           int32
	ClrUsed, ClrImportant  uint32
}

type cursorInfo struct {
	Size, Flags uint32
	Cursor      uintptr
	X, Y        int32
}

type iconInfo struct {
	Icon        int32
	XHot, YHot  uint32
	Mask, Color uintptr
}

var capState struct {
	sync.Mutex
	dc, bmp uintptr
	bits    unsafe.Pointer
	w, h    int
}

func capture() (*image.RGBA, error) {
	capState.Lock()
	defer capState.Unlock()
	vx, vy := metric(smXVirtual), metric(smYVirtual)
	vw, vh := metric(smCXVirtual), metric(smCYVirtual)
	if vw <= 0 || vh <= 0 {
		return nil, errors.New("keine Anzeige")
	}
	screen, _, _ := pGetDC.Call(0)
	if screen == 0 {
		return nil, errors.New("GetDC fehlgeschlagen")
	}
	defer pReleaseDC.Call(0, screen)
	if capState.dc == 0 || capState.w != vw || capState.h != vh {
		if capState.bmp != 0 {
			pDeleteObject.Call(capState.bmp)
		}
		if capState.dc != 0 {
			pDeleteDC.Call(capState.dc)
		}
		capState.dc, capState.bmp = 0, 0
		dc, _, _ := pCreateCompatibleDC.Call(screen)
		bi := bitmapInfoHeader{Size: 40, Width: int32(vw), Height: -int32(vh), Planes: 1, BitCount: 32}
		var bits unsafe.Pointer
		bmp, _, _ := pCreateDIBSection.Call(dc, uintptr(unsafe.Pointer(&bi)), 0, uintptr(unsafe.Pointer(&bits)), 0, 0)
		if dc == 0 || bmp == 0 || bits == nil {
			if dc != 0 {
				pDeleteDC.Call(dc)
			}
			return nil, errors.New("CreateDIBSection fehlgeschlagen")
		}
		pSelectObject.Call(dc, bmp)
		capState.dc, capState.bmp, capState.bits, capState.w, capState.h = dc, bmp, bits, vw, vh
	}
	if r, _, _ := pBitBlt.Call(capState.dc, 0, 0, uintptr(vw), uintptr(vh), screen, uintptr(vx), uintptr(vy), 0x00CC0020|0x40000000); r == 0 {
		return nil, errors.New("BitBlt fehlgeschlagen (Sperrbildschirm?)")
	}
	ci := cursorInfo{Size: uint32(unsafe.Sizeof(cursorInfo{}))}
	if r, _, _ := pGetCursorInfo.Call(uintptr(unsafe.Pointer(&ci))); r != 0 && ci.Flags&1 != 0 && ci.Cursor != 0 {
		var ii iconInfo
		hx, hy := 0, 0
		if r, _, _ := pGetIconInfo.Call(ci.Cursor, uintptr(unsafe.Pointer(&ii))); r != 0 {
			hx, hy = int(ii.XHot), int(ii.YHot)
			if ii.Mask != 0 {
				pDeleteObject.Call(ii.Mask)
			}
			if ii.Color != 0 {
				pDeleteObject.Call(ii.Color)
			}
		}
		pDrawIconEx.Call(capState.dc, uintptr(int(ci.X)-vx-hx), uintptr(int(ci.Y)-vy-hy), ci.Cursor, 0, 0, 0, 0, 3)
	}
	pGdiFlush.Call()
	n := vw * vh * 4
	src := (*[1 << 30]byte)(capState.bits)[:n:n]
	img := image.NewRGBA(image.Rect(0, 0, vw, vh))
	dst := img.Pix
	for i := 0; i < n; i += 4 {
		dst[i], dst[i+1], dst[i+2], dst[i+3] = src[i+2], src[i+1], src[i], 255
	}
	return img, nil
}

// ------------------------------------------------------------------ Eingaben (INPUT = 28 Byte auf 386)

type input struct {
	Type uint32
	U    [24]byte
}

type mouseInput struct {
	Dx, Dy            int32
	Data, Flags, Time uint32
	Extra             uintptr
}

type keybdInput struct {
	VK, Scan    uint16
	Flags, Time uint32
	Extra       uintptr
}

func init() {
	if runtime.GOARCH == "386" && (unsafe.Sizeof(input{}) != 28 || unsafe.Sizeof(cursorInfo{}) != 20 || unsafe.Sizeof(monitorInfo{}) != 104) {
		panic("unerwartete Strukturgrößen")
	}
}

func send(ins ...input) {
	if len(ins) > 0 {
		pSendInput.Call(uintptr(len(ins)), uintptr(unsafe.Pointer(&ins[0])), unsafe.Sizeof(input{}))
	}
}

func mouseIn(mi mouseInput) input {
	in := input{Type: 0}
	*(*mouseInput)(unsafe.Pointer(&in.U)) = mi
	return in
}

func keyIn(ki keybdInput) input {
	in := input{Type: 1}
	*(*keybdInput)(unsafe.Pointer(&in.U)) = ki
	return in
}

func mouseMove(x, y int) {
	vw, vh := metric(smCXVirtual), metric(smCYVirtual)
	if vw < 2 || vh < 2 {
		return
	}
	send(mouseIn(mouseInput{Dx: int32(x * 65535 / (vw - 1)), Dy: int32(y * 65535 / (vh - 1)), Flags: 0x0001 | 0x8000 | 0x4000}))
}

func mouseButton(b int, down bool) {
	flags := [3][2]uint32{{0x0004, 0x0002}, {0x0040, 0x0020}, {0x0010, 0x0008}}
	i := 0
	if down {
		i = 1
	}
	send(mouseIn(mouseInput{Flags: flags[b][i]}))
}

func wheel(dy int) {
	if dy != 0 {
		send(mouseIn(mouseInput{Data: uint32(int32(dy)), Flags: 0x0800}))
	}
}

func keyScan(sc uint16, ext, down bool) {
	f := uint32(0x0008) // KEYEVENTF_SCANCODE
	if ext {
		f |= 0x0001
	}
	if !down {
		f |= 0x0002
	}
	send(keyIn(keybdInput{Scan: sc, Flags: f}))
}

func key(vk uint16, down bool) {
	f := uint32(0)
	switch vk {
	case 0x21, 0x22, 0x23, 0x24, 0x25, 0x26, 0x27, 0x28, 0x2D, 0x2E, 0x5B, 0x5C, 0x5D, 0x6F, 0x90:
		f |= 0x0001
	}
	if !down {
		f |= 0x0002
	}
	send(keyIn(keybdInput{VK: vk, Flags: f}))
}

func typeRune(r rune) {
	units := utf16.Encode([]rune{r})
	var ins []input
	for _, u := range units {
		ins = append(ins, keyIn(keybdInput{Scan: u, Flags: 0x0004}), keyIn(keybdInput{Scan: u, Flags: 0x0004 | 0x0002}))
	}
	send(ins...)
}

// secureDesktop: Sperrbildschirm/Anmeldung (Winlogon) statt des normalen Desktops aktiv.
func secureDesktop() bool {
	h, _, _ := pOpenInputDesktop.Call(0, 0, 0x0001)
	if h == 0 {
		return true
	}
	defer pCloseDesktop.Call(h)
	var buf [64]uint16
	var need uint32
	if r, _, _ := pGetUserObjectInfo.Call(h, 2, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)*2), uintptr(unsafe.Pointer(&need))); r == 0 {
		return false
	}
	return !strings.EqualFold(syscall.UTF16ToString(buf[:]), "Default")
}

// ------------------------------------------------------------------ Anmeldung

var errNoAdmin = errors.New("no-role")

// logon prüft Konto und Passwort und verlangt die Mitgliedschaft in den Administratoren.
func logon(user, pw string) (string, error) {
	domain := "."
	name := strings.TrimSpace(user)
	if i := strings.IndexByte(name, '\\'); i > 0 {
		domain, name = name[:i], name[i+1:]
	} else if strings.Contains(name, "@") {
		domain = ""
	}
	if name == "" || pw == "" { // Konten ohne Passwort sind über das Netz nie erlaubt
		return "", errors.New("credentials")
	}
	var dp *uint16
	if domain != "" {
		dp = u16(domain)
	}
	var tok syscall.Handle
	if r, _, _ := pLogonUserW.Call(uintptr(unsafe.Pointer(u16(name))), uintptr(unsafe.Pointer(dp)), uintptr(unsafe.Pointer(u16(pw))),
		3, 0, uintptr(unsafe.Pointer(&tok))); r == 0 { // LOGON32_LOGON_NETWORK
		return "", errors.New("credentials")
	}
	defer syscall.CloseHandle(tok)
	var imp syscall.Handle
	if r, _, _ := pDuplicateToken.Call(uintptr(tok), 2, uintptr(unsafe.Pointer(&imp))); r == 0 {
		return "", errors.New("token")
	}
	defer syscall.CloseHandle(imp)
	nt := [6]byte{0, 0, 0, 0, 0, 5}
	var sid uintptr
	if r, _, _ := pAllocateAndInitSid.Call(uintptr(unsafe.Pointer(&nt[0])), 2, 32, 544, 0, 0, 0, 0, 0, 0, uintptr(unsafe.Pointer(&sid))); r == 0 {
		return "", errors.New("sid")
	}
	defer pFreeSid.Call(sid)
	var member int32
	if r, _, _ := pCheckTokenMembership.Call(uintptr(imp), sid, uintptr(unsafe.Pointer(&member))); r == 0 || member == 0 {
		return "", errNoAdmin
	}
	if domain == "." || domain == "" {
		host, _ := os.Hostname()
		if domain == "." {
			domain = strings.ToUpper(host)
		}
	}
	if domain == "" {
		return name, nil
	}
	return strings.ToUpper(domain) + `\` + name, nil
}

// ------------------------------------------------------------------ Dateien

var driveKinds = map[uintptr]string{2: "removable", 3: "fixed", 4: "remote", 5: "cdrom", 6: "ramdisk"}

func roots() []entry {
	old, _, _ := pSetErrorMode.Call(0x0001 | 0x8000)
	defer pSetErrorMode.Call(old)
	mask, _, _ := pGetLogicalDrives.Call()
	var out []entry
	for i := uint(0); i < 26; i++ {
		if mask&(1<<i) == 0 {
			continue
		}
		p := string(rune('A'+i)) + `:\`
		t, _, _ := pGetDriveTypeW.Call(uintptr(unsafe.Pointer(u16(p))))
		e := entry{Name: p, Path: p, Dir: true, Kind: driveKinds[t]}
		if e.Kind == "" {
			e.Kind = "fixed"
		}
		if t == 3 || t == 6 {
			e.Total, e.Free = volumeSpace(p)
			var label [261]uint16
			if r, _, _ := pGetVolumeInformationW.Call(uintptr(unsafe.Pointer(u16(p))), uintptr(unsafe.Pointer(&label[0])), 261, 0, 0, 0, 0, 0); r != 0 {
				e.Label = syscall.UTF16ToString(label[:])
			}
		}
		out = append(out, e)
	}
	return out
}

func volumeSpace(p string) (uint64, uint64) {
	var avail, tot, free uint64
	if r, _, _ := pGetDiskFreeSpaceExW.Call(uintptr(unsafe.Pointer(u16(p))), uintptr(unsafe.Pointer(&avail)), uintptr(unsafe.Pointer(&tot)), uintptr(unsafe.Pointer(&free))); r == 0 {
		return 0, 0
	}
	return tot, avail
}

func folder(csidl int) string {
	var buf [260]uint16
	if r, _, _ := pSHGetFolderPathW.Call(0, uintptr(csidl), 0, 0, uintptr(unsafe.Pointer(&buf[0]))); r != 0 {
		return ""
	}
	return syscall.UTF16ToString(buf[:])
}

func places() []entry {
	out := []entry{}
	for _, f := range []struct {
		csidl      int
		name, kind string
	}{{0x10, "Desktop", "desktop"}, {0x05, "Eigene Dateien", "documents"}, {0x28, "Benutzerordner", "home"}} {
		if p := folder(f.csidl); p != "" {
			out = append(out, entry{Name: f.name, Path: p, Dir: true, Kind: f.kind})
		}
	}
	return out
}

func fileAttrs(e *entry, fi os.FileInfo) {
	if d, ok := fi.Sys().(*syscall.Win32FileAttributeData); ok {
		a := d.FileAttributes
		e.ReadOnly, e.Hidden, e.System, e.Archive = a&1 != 0, a&2 != 0, a&4 != 0, a&0x20 != 0
	}
}

func fileTimes(fi os.FileInfo) (*time.Time, *time.Time) {
	if d, ok := fi.Sys().(*syscall.Win32FileAttributeData); ok {
		c := time.Unix(0, d.CreationTime.Nanoseconds())
		a := time.Unix(0, d.LastAccessTime.Nanoseconds())
		return &c, &a
	}
	return nil, nil
}

func setAttrs(p string, req attrReq) error {
	pp := u16(p)
	a, err := syscall.GetFileAttributes(pp)
	if err != nil {
		return err
	}
	set := func(b *bool, bit uint32) {
		if b != nil {
			if *b {
				a |= bit
			} else {
				a &^= bit
			}
		}
	}
	set(req.ReadOnly, 1)
	set(req.Hidden, 2)
	set(req.System, 4)
	set(req.Archive, 0x20)
	return syscall.SetFileAttributes(pp, a)
}

// ------------------------------------------------------------------ System

type memStatus struct {
	Length, Load                      uint32
	TotalPhys, AvailPhys              uint64
	TotalPage, AvailPage              uint64
	TotalVirtual, AvailVirtual, Extra uint64
}

func memory() (memStatus, bool) {
	m := memStatus{Length: uint32(unsafe.Sizeof(memStatus{}))}
	r, _, _ := pGlobalMemoryStatusEx.Call(uintptr(unsafe.Pointer(&m)))
	return m, r != 0
}

func osName() string {
	v, _, _ := pGetVersion.Call()
	major, minor, build := byte(v), byte(v>>8), uint16(v>>16)
	name := "Windows " + strconv.Itoa(int(major)) + "." + strconv.Itoa(int(minor))
	switch {
	case major == 5 && minor == 1:
		name = "Windows XP"
	case major == 5 && minor == 2:
		name = "Windows Server 2003 / XP x64"
	case major == 6 && minor == 0:
		name = "Windows Vista / Server 2008"
	case major == 6 && minor == 1:
		name = "Windows 7 / Server 2008 R2"
	}
	return name + " (Build " + strconv.Itoa(int(build)) + ")"
}

func platformInfo() map[string]interface{} {
	tick, _, _ := pGetTickCount.Call()
	info := map[string]interface{}{"os": osName(), "uptime_ns": int64(uint32(tick)) * int64(time.Millisecond)}
	if m, ok := memory(); ok {
		info["mem_total"], info["mem_free"] = m.TotalPhys, m.AvailPhys
		info["commit_total"], info["commit_free"] = m.TotalPage, m.AvailPage
	}
	if u := os.Getenv("USERNAME"); u != "" {
		info["interactive_user"] = os.Getenv("USERDOMAIN") + `\` + u
	}
	return info
}

var cpuPrev struct{ idle, total uint64 }

func cpuMem() (float64, float64) {
	var idle, kern, usr syscall.Filetime
	cpu := 0.0
	if r, _, _ := pGetSystemTimes.Call(uintptr(unsafe.Pointer(&idle)), uintptr(unsafe.Pointer(&kern)), uintptr(unsafe.Pointer(&usr))); r != 0 {
		ft := func(f syscall.Filetime) uint64 { return uint64(f.HighDateTime)<<32 | uint64(f.LowDateTime) }
		i, t := ft(idle), ft(kern)+ft(usr) // Kernelzeit enthält die Leerlaufzeit
		if cpuPrev.total != 0 && t > cpuPrev.total {
			cpu = 100 * (1 - float64(i-cpuPrev.idle)/float64(t-cpuPrev.total))
			if cpu < 0 {
				cpu = 0
			}
		}
		cpuPrev.idle, cpuPrev.total = i, t
	}
	mem := 0.0
	if m, ok := memory(); ok {
		mem = float64(m.Load)
	}
	return cpu, mem
}

// ------------------------------------------------------------------ Hinweis am Bildschirm

var notice struct {
	sync.Mutex
	text string
}

func updateNotice(rm *remote) {
	notice.Lock()
	notice.text = rm.noticeText()
	notice.Unlock()
}

type msg struct {
	Hwnd           uintptr
	Message        uint32
	WParam, LParam uintptr
	Time           uint32
	X, Y           int32
}

// startNotice: kleines Fenster unten rechts, immer im Vordergrund, solange jemand verbunden ist.
func startNotice() {
	go func() {
		runtime.LockOSThread()
		const w, h = 380, 30
		var work rect32
		pSystemParamsInfoW.Call(0x0030, 0, uintptr(unsafe.Pointer(&work)), 0) // SPI_GETWORKAREA
		hwnd, _, _ := pCreateWindowExW.Call(0x00000008|0x00000080|0x08000000, uintptr(unsafe.Pointer(u16("STATIC"))), 0,
			0x80000000|0x00800000|0x00000001|0x00000200, // WS_POPUP|WS_BORDER|SS_CENTER|SS_CENTERIMAGE
			uintptr(work.R-w-12), uintptr(work.B-h-12), w, h, 0, 0, 0, 0)
		if hwnd == 0 {
			return
		}
		font, _, _ := pGetStockObject.Call(17) // DEFAULT_GUI_FONT
		pSendMessageW.Call(hwnd, 0x0030, font, 1)
		pSetTimer.Call(0, 0, 500, 0)
		shown := ""
		var m msg
		for {
			r, _, _ := pGetMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
			if int32(r) <= 0 {
				return
			}
			if m.Message == 0x0113 { // WM_TIMER
				notice.Lock()
				t := notice.text
				notice.Unlock()
				if t != shown {
					shown = t
					if t == "" {
						pShowWindow.Call(hwnd, 0)
					} else {
						pSetWindowTextW.Call(hwnd, uintptr(unsafe.Pointer(u16(t))))
						pShowWindow.Call(hwnd, 4)                                               // SW_SHOWNOACTIVATE
						pSetWindowPos.Call(hwnd, ^uintptr(0), 0, 0, 0, 0, 0x0001|0x0002|0x0010) // HWND_TOPMOST
					}
				}
				continue
			}
			pTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
			pDispatchMessageW.Call(uintptr(unsafe.Pointer(&m)))
		}
	}()
}

// ------------------------------------------------------------------ Datenordner absichern

// protectDir: nur SYSTEM und Administratoren (Schlüssel und Protokoll sind nie für alle lesbar).
func protectDir(dir string) {
	var sd uintptr
	if r, _, _ := pConvertStringSDToSD.Call(uintptr(unsafe.Pointer(u16("D:P(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)"))), 1, uintptr(unsafe.Pointer(&sd)), 0); r == 0 {
		return
	}
	defer pLocalFree.Call(sd)
	pSetFileSecurityW.Call(uintptr(unsafe.Pointer(u16(dir))), 4, sd) // DACL_SECURITY_INFORMATION
}

func defaultDataDir() string {
	if p := folder(0x23); p != "" { // CSIDL_COMMON_APPDATA
		return p + `\remotelyOxygen Legacy`
	}
	return `C:\remotelyOxygen Legacy`
}

func isAdmin() bool {
	r, _, _ := pIsUserAnAdmin.Call()
	return r != 0
}

// lockStation sperrt die Sitzung (Windows+L lässt sich nicht als Tastendruck einspeisen).
func lockStation() error {
	if r, _, err := pLockWorkStation.Call(); r == 0 {
		return fmt.Errorf("Sperren fehlgeschlagen: %v", err)
	}
	return nil
}
