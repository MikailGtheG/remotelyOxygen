//go:build windows

package admin

import (
	"bytes"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"image/png"
	"net"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf16"
	"unsafe"

	"github.com/MikailGtheG/remotelyOxygen/internal/sys"
)

var (
	kernel32                    = syscall.NewLazyDLL("kernel32.dll")
	iphlpapi                    = syscall.NewLazyDLL("iphlpapi.dll")
	shell32                     = syscall.NewLazyDLL("shell32.dll")
	gdi32                       = syscall.NewLazyDLL("gdi32.dll")
	netapi32                    = syscall.NewLazyDLL("netapi32.dll")
	procGetExtendedTcpTable     = iphlpapi.NewProc("GetExtendedTcpTable")
	procGetExtendedUdpTable     = iphlpapi.NewProc("GetExtendedUdpTable")
	procModule32FirstW          = kernel32.NewProc("Module32FirstW")
	procModule32NextW           = kernel32.NewProc("Module32NextW")
	procK32EnumDeviceDrivers    = kernel32.NewProc("K32EnumDeviceDrivers")
	procK32GetDeviceDriverFileN = kernel32.NewProc("K32GetDeviceDriverFileNameW")
	procK32GetDeviceDriverBaseN = kernel32.NewProc("K32GetDeviceDriverBaseNameW")
	procQueryFullProcessImageN  = kernel32.NewProc("QueryFullProcessImageNameW")
	procSetPriorityClass        = kernel32.NewProc("SetPriorityClass")
	procGlobalAlloc             = kernel32.NewProc("GlobalAlloc")
	procGlobalFree              = kernel32.NewProc("GlobalFree")
	procGlobalLock              = kernel32.NewProc("GlobalLock")
	procGlobalUnlock            = kernel32.NewProc("GlobalUnlock")
	procGlobalSize              = kernel32.NewProc("GlobalSize")
	procRtlMoveMemory           = kernel32.NewProc("RtlMoveMemory")
	procOpenClipboard           = user32.NewProc("OpenClipboard")
	procCloseClipboard          = user32.NewProc("CloseClipboard")
	procEmptyClipboard          = user32.NewProc("EmptyClipboard")
	procGetClipboardData        = user32.NewProc("GetClipboardData")
	procSetClipboardData        = user32.NewProc("SetClipboardData")
	procMessageBoxTimeoutW      = user32.NewProc("MessageBoxTimeoutW")
	procLockWorkStation         = user32.NewProc("LockWorkStation")
	procGetIconInfo             = user32.NewProc("GetIconInfo")
	procDestroyIcon             = user32.NewProc("DestroyIcon")
	procGetDC                   = user32.NewProc("GetDC")
	procReleaseDC               = user32.NewProc("ReleaseDC")
	procExtractIconExW          = shell32.NewProc("ExtractIconExW")
	procGetObjectW              = gdi32.NewProc("GetObjectW")
	procGetDIBits               = gdi32.NewProc("GetDIBits")
	procDeleteObject            = gdi32.NewProc("DeleteObject")
	procNetUserChangePassword   = netapi32.NewProc("NetUserChangePassword")
)

// ------------------------------------------------------------------ Ports

var tcpStateNames = map[uint32]string{1: "CLOSED", 2: "LISTEN", 3: "SYN_SENT", 4: "SYN_RECV", 5: "ESTABLISHED", 6: "FIN_WAIT1",
	7: "FIN_WAIT2", 8: "CLOSE_WAIT", 9: "CLOSING", 10: "LAST_ACK", 11: "TIME_WAIT", 12: "DELETE_TCB"}

func netPort(p uint32) int { return int(p&0xff)<<8 | int(p>>8&0xff) }

func ip4(a uint32) net.IP { return net.IPv4(byte(a), byte(a>>8), byte(a>>16), byte(a>>24)) }

func table(proc *syscall.LazyProc, af, class uintptr) ([]byte, error) {
	var size uint32
	for i := 0; i < 5; i++ {
		buf := make([]byte, size+4096)
		size = uint32(len(buf))
		r, _, _ := proc.Call(uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&size)), 0, af, class, 0)
		if r == 0 {
			return buf[:size], nil
		}
		if r != errInsufficientBuffer {
			return nil, syscall.Errno(r)
		}
	}
	return nil, errors.New("Verbindungstabelle ändert sich zu schnell")
}

func (winSys) Ports() ([]Port, error) {
	names := map[int]string{}
	if ps, err := sys.List(); err == nil {
		for _, p := range ps {
			names[p.PID] = p.Name
		}
	}
	var out []Port
	add := func(p Port) { p.Process = names[p.PID]; out = append(out, p) }
	le := binary.LittleEndian
	if b, err := table(procGetExtendedTcpTable, 2, 5); err == nil && len(b) >= 4 { // AF_INET, TCP_TABLE_OWNER_PID_ALL
		n := int(le.Uint32(b))
		for i := 0; i < n && 4+(i+1)*24 <= len(b); i++ {
			r := b[4+i*24:]
			p := Port{Proto: "tcp", State: tcpStateNames[le.Uint32(r)], PID: int(le.Uint32(r[20:])),
				Local: net.JoinHostPort(ip4(le.Uint32(r[4:])).String(), strconv.Itoa(netPort(le.Uint32(r[8:]))))}
			if p.State != "LISTEN" {
				p.Remote = net.JoinHostPort(ip4(le.Uint32(r[12:])).String(), strconv.Itoa(netPort(le.Uint32(r[16:]))))
			}
			add(p)
		}
	}
	if b, err := table(procGetExtendedTcpTable, 23, 5); err == nil && len(b) >= 4 { // AF_INET6
		n := int(le.Uint32(b))
		for i := 0; i < n && 4+(i+1)*56 <= len(b); i++ {
			r := b[4+i*56:]
			p := Port{Proto: "tcp6", State: tcpStateNames[le.Uint32(r[48:])], PID: int(le.Uint32(r[52:])),
				Local: net.JoinHostPort(net.IP(r[0:16]).String(), strconv.Itoa(netPort(le.Uint32(r[20:]))))}
			if p.State != "LISTEN" {
				p.Remote = net.JoinHostPort(net.IP(r[24:40]).String(), strconv.Itoa(netPort(le.Uint32(r[44:]))))
			}
			add(p)
		}
	}
	if b, err := table(procGetExtendedUdpTable, 2, 1); err == nil && len(b) >= 4 { // UDP_TABLE_OWNER_PID
		n := int(le.Uint32(b))
		for i := 0; i < n && 4+(i+1)*12 <= len(b); i++ {
			r := b[4+i*12:]
			add(Port{Proto: "udp", PID: int(le.Uint32(r[8:])), Local: net.JoinHostPort(ip4(le.Uint32(r)).String(), strconv.Itoa(netPort(le.Uint32(r[4:]))))})
		}
	}
	if b, err := table(procGetExtendedUdpTable, 23, 1); err == nil && len(b) >= 4 {
		n := int(le.Uint32(b))
		for i := 0; i < n && 4+(i+1)*28 <= len(b); i++ {
			r := b[4+i*28:]
			add(Port{Proto: "udp6", PID: int(le.Uint32(r[24:])), Local: net.JoinHostPort(net.IP(r[0:16]).String(), strconv.Itoa(netPort(le.Uint32(r[20:]))))})
		}
	}
	return out, nil
}

// ------------------------------------------------------------------ Module, Treiber

type moduleEntry32 struct {
	Size, ModuleID, ProcessID, GlblcntUsage, ProccntUsage uint32
	ModBaseAddr                                           uintptr
	ModBaseSize                                           uint32
	HModule                                               uintptr
	Module                                                [256]uint16
	ExePath                                               [260]uint16
}

func (winSys) Modules(pid int) ([]Module, error) {
	snap, err := syscall.CreateToolhelp32Snapshot(0x8|0x10, uint32(pid)) // TH32CS_SNAPMODULE | SNAPMODULE32
	if err != nil {
		return nil, err
	}
	defer syscall.CloseHandle(snap)
	var e moduleEntry32
	e.Size = uint32(unsafe.Sizeof(e))
	var out []Module
	r, _, _ := procModule32FirstW.Call(uintptr(snap), uintptr(unsafe.Pointer(&e)))
	for r != 0 && len(out) < 5000 {
		out = append(out, Module{Name: syscall.UTF16ToString(e.Module[:]), Path: syscall.UTF16ToString(e.ExePath[:]), Size: int64(e.ModBaseSize)})
		r, _, _ = procModule32NextW.Call(uintptr(snap), uintptr(unsafe.Pointer(&e)))
	}
	return out, nil
}

func (winSys) DeviceDrivers() ([]Module, error) {
	var needed uint32
	addrs := make([]uintptr, 2048)
	if r, _, e := procK32EnumDeviceDrivers.Call(uintptr(unsafe.Pointer(&addrs[0])), uintptr(len(addrs))*unsafe.Sizeof(addrs[0]), uintptr(unsafe.Pointer(&needed))); r == 0 {
		return nil, e
	}
	n := int(needed / uint32(unsafe.Sizeof(addrs[0])))
	if n > len(addrs) {
		n = len(addrs)
	}
	var out []Module
	buf := make([]uint16, 1024)
	for _, a := range addrs[:n] {
		m := Module{}
		if r, _, _ := procK32GetDeviceDriverBaseN.Call(a, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf))); r > 0 {
			m.Name = syscall.UTF16ToString(buf[:r])
		}
		if r, _, _ := procK32GetDeviceDriverFileN.Call(a, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf))); r > 0 {
			m.Path = strings.Replace(syscall.UTF16ToString(buf[:r]), `\SystemRoot\`, `C:\Windows\`, 1)
		}
		if m.Name != "" {
			out = append(out, m)
		}
	}
	return out, nil
}

// ------------------------------------------------------------------ Neustart, Sperren, Nachricht

func (winSys) Power(action string, delay int, msg string, force bool) error {
	msg = strings.NewReplacer("\r", " ", "\n", " ", "\"", "'").Replace(msg)
	if len(msg) > 500 {
		msg = msg[:500]
	}
	exe := `C:\Windows\System32\shutdown.exe`
	args := []string{}
	switch action {
	case "restart":
		args = []string{"/r", "/t", strconv.Itoa(delay), "/d", "p:0:0"}
	case "shutdown":
		args = []string{"/s", "/t", strconv.Itoa(delay), "/d", "p:0:0"}
	case "logoff":
		args = []string{"/l"}
	case "abort":
		args = []string{"/a"}
	case "lock":
		if r, _, e := procLockWorkStation.Call(); r == 0 {
			return e
		}
		return nil
	default:
		return errors.New("unbekannte Aktion")
	}
	if (action == "restart" || action == "shutdown") && msg != "" {
		args = append(args, "/c", msg)
	}
	if force && action != "abort" {
		args = append(args, "/f")
	}
	_, err := run(30*time.Second, nil, exe, args...)
	return err
}

func (winSys) Message(title, text string) error {
	t, _ := syscall.UTF16PtrFromString(title)
	m, _ := syscall.UTF16PtrFromString(text)
	// MB_OK | MB_ICONINFORMATION | MB_SYSTEMMODAL | MB_SETFOREGROUND | MB_TOPMOST, schließt nach 5 Minuten
	go procMessageBoxTimeoutW.Call(0, uintptr(unsafe.Pointer(m)), uintptr(unsafe.Pointer(t)), 0x0|0x40|0x1000|0x10000|0x40000, 0, 5*60*1000)
	return nil
}

// ------------------------------------------------------------------ Zwischenablage

func openClipboard() error {
	for i := 0; i < 20; i++ { // ein anderes Programm kann sie kurz belegen
		if r, _, _ := procOpenClipboard.Call(0); r != 0 {
			return nil
		}
		time.Sleep(25 * time.Millisecond)
	}
	return errors.New("Zwischenablage ist belegt")
}

func (winSys) ClipboardGet() (string, error) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := openClipboard(); err != nil {
		return "", err
	}
	defer procCloseClipboard.Call()
	h, _, _ := procGetClipboardData.Call(13) // CF_UNICODETEXT
	if h == 0 {
		return "", nil
	}
	p, _, _ := procGlobalLock.Call(h)
	if p == 0 {
		return "", errors.New("Zwischenablage nicht lesbar")
	}
	defer procGlobalUnlock.Call(h)
	size, _, _ := procGlobalSize.Call(h)
	n := int(size / 2)
	if n > 1<<20 {
		n = 1 << 20
	}
	u := make([]uint16, n)
	if n > 0 {
		procRtlMoveMemory.Call(uintptr(unsafe.Pointer(&u[0])), p, uintptr(n*2)) // kopieren statt Zeiger umwandeln
	}
	for i, c := range u {
		if c == 0 {
			u = u[:i]
			break
		}
	}
	return string(utf16.Decode(u)), nil
}

func (winSys) ClipboardSet(s string) error {
	if len(s) > 1<<20 {
		return errors.New("Text zu lang (höchstens 1 MB)")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	u := append(utf16.Encode([]rune(s)), 0)
	h, _, e := procGlobalAlloc.Call(0x0002, uintptr(len(u)*2)) // GMEM_MOVEABLE
	if h == 0 {
		return e
	}
	p, _, _ := procGlobalLock.Call(h)
	if p == 0 {
		procGlobalFree.Call(h)
		return errors.New("Speicher nicht verfügbar")
	}
	procRtlMoveMemory.Call(p, uintptr(unsafe.Pointer(&u[0])), uintptr(len(u)*2))
	procGlobalUnlock.Call(h)
	if err := openClipboard(); err != nil {
		procGlobalFree.Call(h)
		return err
	}
	defer procCloseClipboard.Call()
	procEmptyClipboard.Call()
	if r, _, e := procSetClipboardData.Call(13, h); r == 0 {
		procGlobalFree.Call(h) // gehört nur bei Erfolg dem System
		return e
	}
	return nil
}

// ------------------------------------------------------------------ Priorität, Kennwort

var priorityClasses = map[string]uintptr{"idle": 0x40, "below": 0x4000, "normal": 0x20, "above": 0x8000, "high": 0x80}

func (winSys) SetPriority(pid int, class string) error {
	c, ok := priorityClasses[class]
	if !ok {
		return errors.New("unbekannte Priorität (Echtzeit wird bewusst nicht angeboten)")
	}
	h, err := syscall.OpenProcess(0x0200, false, uint32(pid)) // PROCESS_SET_INFORMATION
	if err != nil {
		return err
	}
	defer syscall.CloseHandle(h)
	if r, _, e := procSetPriorityClass.Call(uintptr(h), c); r == 0 {
		return e
	}
	return nil
}

func (winSys) ChangePassword(account, oldPw, newPw string) error {
	dom, user, ok := strings.Cut(account, `\`)
	if !ok {
		dom, user = "", account
	}
	if user == "" || newPw == "" || len(newPw) > 256 {
		return errors.New("ungültige Eingabe")
	}
	var d *uint16
	if dom != "" && !strings.EqualFold(dom, ".") {
		d, _ = syscall.UTF16PtrFromString(dom)
	}
	u, _ := syscall.UTF16PtrFromString(user)
	o, _ := syscall.UTF16PtrFromString(oldPw)
	n, _ := syscall.UTF16PtrFromString(newPw)
	if r, _, _ := procNetUserChangePassword.Call(uintptr(unsafe.Pointer(d)), uintptr(unsafe.Pointer(u)), uintptr(unsafe.Pointer(o)), uintptr(unsafe.Pointer(n))); r != 0 {
		switch r {
		case 86:
			return errors.New("altes Kennwort ist falsch")
		case 2245:
			return errors.New("neues Kennwort erfüllt die Kennwortrichtlinie nicht")
		}
		return syscall.Errno(r)
	}
	return nil
}

// ------------------------------------------------------------------ Programmsymbole (wie bei RA in der Prozessliste)

type iconInfo struct {
	FIcon    int32
	XHotspot uint32
	YHotspot uint32
	HbmMask  uintptr
	HbmColor uintptr
}

type bitmap struct {
	Type, Width, Height, WidthBytes int32
	Planes, BitsPixel               uint16
	Bits                            uintptr
}

type bitmapInfoHeader struct {
	Size                         uint32
	Width, Height                int32
	Planes, BitCount             uint16
	Compression, SizeImage       uint32
	XPelsPerMeter, YPelsPerMeter int32
	ClrUsed, ClrImportant        uint32
	_                            [4]uint32 // Platz für die Farbtabelle (bei 32 Bit ungenutzt)
}

var iconCache = struct {
	sync.Mutex
	m map[string][]byte
}{m: map[string][]byte{}}

func exePath(pid int) string {
	h, err := syscall.OpenProcess(0x1000, false, uint32(pid)) // PROCESS_QUERY_LIMITED_INFORMATION
	if err != nil {
		return ""
	}
	defer syscall.CloseHandle(h)
	buf := make([]uint16, 32768)
	n := uint32(len(buf))
	if r, _, _ := procQueryFullProcessImageN.Call(uintptr(h), 0, uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&n))); r == 0 {
		return ""
	}
	return syscall.UTF16ToString(buf[:n])
}

func (winSys) ProcessIcon(pid int) ([]byte, error) {
	path := exePath(pid)
	if path == "" {
		return nil, errors.New("kein Programmpfad")
	}
	key := strings.ToLower(path)
	iconCache.Lock()
	if b, ok := iconCache.m[key]; ok {
		iconCache.Unlock()
		if b == nil {
			return nil, errors.New("kein Symbol")
		}
		return b, nil
	}
	iconCache.Unlock()
	b, err := iconPNG(path)
	iconCache.Lock()
	if len(iconCache.m) > 1000 {
		iconCache.m = map[string][]byte{}
	}
	iconCache.m[key] = b // auch „kein Symbol“ merken
	iconCache.Unlock()
	return b, err
}

func iconPNG(path string) ([]byte, error) {
	p, _ := syscall.UTF16PtrFromString(path)
	var small uintptr
	if n, _, _ := procExtractIconExW.Call(uintptr(unsafe.Pointer(p)), 0, 0, uintptr(unsafe.Pointer(&small)), 1); n == 0 || small == 0 {
		return nil, errors.New("kein Symbol")
	}
	defer procDestroyIcon.Call(small)
	var ii iconInfo
	if r, _, _ := procGetIconInfo.Call(small, uintptr(unsafe.Pointer(&ii))); r == 0 {
		return nil, errors.New("Symbol nicht lesbar")
	}
	if ii.HbmMask != 0 {
		defer procDeleteObject.Call(ii.HbmMask)
	}
	if ii.HbmColor == 0 {
		return nil, errors.New("einfarbiges Symbol")
	}
	defer procDeleteObject.Call(ii.HbmColor)
	var bm bitmap
	if r, _, _ := procGetObjectW.Call(ii.HbmColor, unsafe.Sizeof(bm), uintptr(unsafe.Pointer(&bm))); r == 0 || bm.Width <= 0 || bm.Height <= 0 || bm.Width > 256 || bm.Height > 256 {
		return nil, errors.New("Symbolgröße unbekannt")
	}
	w, hgt := int(bm.Width), int(bm.Height)
	dc, _, _ := procGetDC.Call(0)
	defer procReleaseDC.Call(0, dc)
	bits := func(hbm uintptr) []byte {
		bi := bitmapInfoHeader{Size: 40, Width: int32(w), Height: -int32(hgt), Planes: 1, BitCount: 32}
		buf := make([]byte, w*hgt*4)
		if r, _, _ := procGetDIBits.Call(dc, hbm, 0, uintptr(hgt), uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&bi)), 0); r == 0 {
			return nil
		}
		return buf
	}
	col := bits(ii.HbmColor)
	if col == nil {
		return nil, errors.New("Symbol nicht lesbar")
	}
	hasAlpha := false
	for i := 3; i < len(col); i += 4 {
		if col[i] != 0 {
			hasAlpha = true
			break
		}
	}
	var mask []byte
	if !hasAlpha && ii.HbmMask != 0 {
		mask = bits(ii.HbmMask)
	}
	img := image.NewNRGBA(image.Rect(0, 0, w, hgt))
	for i := 0; i < w*hgt; i++ {
		b, g, r, a := col[i*4], col[i*4+1], col[i*4+2], col[i*4+3]
		if !hasAlpha {
			a = 255
			if mask != nil && mask[i*4] != 0 { // weiß in der Maske = durchsichtig
				a = 0
			}
		}
		img.SetNRGBA(i%w, i/w, color.NRGBA{R: r, G: g, B: b, A: a})
	}
	var out bytes.Buffer
	if err := png.Encode(&out, img); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

// setPassword setzt das Kennwort eines lokalen Kontos (NetUserSetInfo, Ebene 1003).
func setPassword(name, password string) error {
	if password == "" || len(password) > 256 {
		return errors.New("ungültiges Kennwort")
	}
	u, _ := syscall.UTF16PtrFromString(name)
	p, _ := syscall.UTF16PtrFromString(password)
	info := struct{ Password *uint16 }{p}
	var parmErr uint32
	if r, _, _ := procNetUserSetInfo.Call(0, uintptr(unsafe.Pointer(u)), 1003, uintptr(unsafe.Pointer(&info)), uintptr(unsafe.Pointer(&parmErr))); r != 0 {
		if r == 2245 {
			return errors.New("Kennwort erfüllt die Kennwortrichtlinie nicht")
		}
		return syscall.Errno(r)
	}
	return nil
}
