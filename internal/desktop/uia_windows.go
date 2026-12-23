//go:build windows && (amd64 || arm64)

package desktop

// Kleiner Ausschnitt der Windows-UI-Automatisierung (COM, UIAutomationClient.h): Elemente des eigenen Desktops
// auflisten und Felder fokussieren. Damit erkennt der Agent, ob Windows gerade ein Kennwort verlangt.

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"
)

var (
	ole32                = syscall.NewLazyDLL("ole32.dll")
	oleaut32             = syscall.NewLazyDLL("oleaut32.dll")
	procCoInitializeEx   = ole32.NewProc("CoInitializeEx")
	procCoUninitialize   = ole32.NewProc("CoUninitialize")
	procCoCreateInstance = ole32.NewProc("CoCreateInstance")
	procSysFreeString    = oleaut32.NewProc("SysFreeString")
	procSysStringLen     = oleaut32.NewProc("SysStringLen")
	k32                  = syscall.NewLazyDLL("kernel32.dll")
	procQueryImageName   = k32.NewProc("QueryFullProcessImageNameW")

	clsidUIA = syscall.GUID{Data1: 0xff48dba4, Data2: 0x60ef, Data3: 0x4201, Data4: [8]byte{0xaa, 0x87, 0x54, 0x10, 0x3e, 0xef, 0x59, 0x4e}}
	iidUIA   = syscall.GUID{Data1: 0x30cbe57d, Data2: 0xd9d0, Data3: 0x452a, Data4: [8]byte{0xab, 0x13, 0x7a, 0xc5, 0xac, 0x48, 0x25, 0xee}}
)

// comObj: COM-Objekt, Aufruf über die Position in der Methodentabelle.
type comObj struct{ vt *[64]uintptr }

func (o *comObj) call(i int, args ...uintptr) error {
	r, _, _ := syscall.SyscallN(o.vt[i], append([]uintptr{uintptr(unsafe.Pointer(o))}, args...)...)
	runtime.KeepAlive(o)
	if int32(r) < 0 {
		return fmt.Errorf("UI-Automatisierung: 0x%08X", uint32(r))
	}
	return nil
}

// onHeap legt Ausgabewerte für Windows auf den Heap. Auf dem Stapel könnte Go sie während des Aufrufs verschieben,
// weil die Adresse als Zahl übergeben wird.
//
//go:noinline
func onHeap[T any]() *T { return new(T) }

func (o *comObj) release() {
	if o != nil {
		_, _, _ = syscall.SyscallN(o.vt[2], uintptr(unsafe.Pointer(o)))
	}
}

func (o *comObj) obj(i int, args ...uintptr) (*comObj, error) {
	out := onHeap[*comObj]()
	if err := o.call(i, append(args, uintptr(unsafe.Pointer(out)))...); err != nil {
		return nil, err
	}
	if *out == nil {
		return nil, errNoElement
	}
	return *out, nil
}

func (o *comObj) num(i int) int {
	v := onHeap[int32]()
	if o.call(i, uintptr(unsafe.Pointer(v))) != nil {
		return 0
	}
	return int(*v)
}

func (o *comObj) str(i int) string {
	out := onHeap[*uint16]()
	if o.call(i, uintptr(unsafe.Pointer(out))) != nil || *out == nil {
		return ""
	}
	p := *out
	defer procSysFreeString.Call(uintptr(unsafe.Pointer(p)))
	n, _, _ := procSysStringLen.Call(uintptr(unsafe.Pointer(p)))
	return syscall.UTF16ToString(unsafe.Slice(p, min(int(n), 512)))
}

// Positionen in den Methodentabellen
const (
	uiaRoot, uiaFocused, uiaControlView                               = 5, 8, 18
	elSetFocus, elFindAll, elValue, elPID, elType, elName             = 3, 6, 10, 20, 21, 23
	elFocus, elEnabled, elID, elPassword, elOffscreen, elRect         = 26, 28, 29, 35, 38, 43
	arrLen, arrGet                                                    = 3, 4
	treeDescendants                                           uintptr = 4
)

var errNoElement = errors.New("UI-Automatisierung: kein Element")

type uiSession struct {
	auto  *comObj
	items []*comObj
	list  []uiElement
}

var uiaBusy atomic.Bool

// withUI führt f auf einem eigenen COM-Thread aus. Antwortet ein fremdes Fenster nicht, kehrt withUI nach
// der Frist zurück; bis der hängende Aufruf endet, beginnt kein weiterer.
func withUI(limit time.Duration, f func(*uiSession) error) error {
	for end := time.Now().Add(limit); !uiaBusy.CompareAndSwap(false, true); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(end) {
			return errors.New("UI-Automatisierung ist beschäftigt")
		}
	}
	done := make(chan error, 1)
	go func() {
		defer uiaBusy.Store(false)
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		if r, _, _ := procCoInitializeEx.Call(0, 0); int32(r) < 0 { // COINIT_MULTITHREADED
			done <- fmt.Errorf("CoInitializeEx: 0x%08X", uint32(r))
			return
		}
		defer procCoUninitialize.Call()
		s := &uiSession{}
		if r, _, _ := procCoCreateInstance.Call(uintptr(unsafe.Pointer(&clsidUIA)), 0, 1, // CLSCTX_INPROC_SERVER
			uintptr(unsafe.Pointer(&iidUIA)), uintptr(unsafe.Pointer(&s.auto))); int32(r) < 0 || s.auto == nil {
			done <- fmt.Errorf("CUIAutomation: 0x%08X", uint32(r))
			return
		}
		defer s.auto.release()
		defer s.clear()
		done <- f(s)
	}()
	select {
	case err := <-done:
		return err
	case <-time.After(limit):
		return errors.New("UI-Automatisierung antwortet nicht")
	}
}

func (s *uiSession) clear() {
	for _, o := range s.items {
		o.release()
	}
	s.items, s.list = nil, nil
}

func (s *uiSession) read(o *comObj, names map[int]string) uiElement {
	pid := o.num(elPID)
	if _, ok := names[pid]; !ok {
		names[pid] = processName(pid)
	}
	r := onHeap[[4]int32]()
	_ = o.call(elRect, uintptr(unsafe.Pointer(r)))
	enabled, off, focus := o.num(elEnabled) != 0, o.num(elOffscreen) != 0, o.num(elFocus) != 0
	area := r[2] > r[0] && r[3] > r[1]
	return uiElement{name: o.str(elName), id: o.str(elID), kind: o.num(elType), password: o.num(elPassword) != 0,
		usable:  enabled && area && (!off || focus),
		state:   fmt.Sprintf("aktiv=%v verdeckt=%v fokus=%v %v", enabled, off, focus, *r),
		process: names[pid], x: int(r[0]+r[2]) / 2, y: int(r[1]+r[3]) / 2}
}

// load liest alle Bedienelemente des Desktops dieses Prozesses.
func (s *uiSession) load() error {
	s.clear()
	root, err := s.auto.obj(uiaRoot)
	if err != nil {
		return err
	}
	defer root.release()
	return s.loadFrom(root)
}

func (s *uiSession) loadFrom(root *comObj) error {
	cond, err := s.auto.obj(uiaControlView)
	if err != nil {
		return err
	}
	defer cond.release()
	arr, err := root.obj(elFindAll, treeDescendants, uintptr(unsafe.Pointer(cond)))
	if err == errNoElement { // nichts zu sehen, z. B. zwischen zwei Bildschirmen
		return nil
	}
	if err != nil {
		return err
	}
	defer arr.release()
	names := map[int]string{}
	for i := 0; i < min(arr.num(arrLen), 400); i++ {
		if o, err := arr.obj(arrGet, uintptr(i)); err == nil {
			s.items = append(s.items, o)
			s.list = append(s.list, s.read(o, names))
		}
	}
	return nil
}

// variant entspricht VARIANT auf 64-Bit-Windows.
type variant struct {
	vt  uint16
	_   [3]uint16
	ptr *uint16
	_   uintptr
}

// value liest den Inhalt eines Eingabefelds (UIA_ValueValuePropertyId).
func (o *comObj) value() string {
	v := onHeap[variant]()
	if o.call(elValue, 30045, uintptr(unsafe.Pointer(v))) != nil || v.vt != 8 || v.ptr == nil { // VT_BSTR
		return ""
	}
	defer procSysFreeString.Call(uintptr(unsafe.Pointer(v.ptr)))
	n, _, _ := procSysStringLen.Call(uintptr(unsafe.Pointer(v.ptr)))
	return syscall.UTF16ToString(unsafe.Slice(v.ptr, min(int(n), 512)))
}

// focusedPassword: Der Tastaturfokus liegt auf einem Kennwortfeld eines Windows-Anmeldedialogs.
func (s *uiSession) focusedPassword() bool {
	o, err := s.auto.obj(uiaFocused)
	if err != nil {
		return false
	}
	defer o.release()
	return analysePrompt([]uiElement{s.read(o, map[int]string{})}, nil).kind == "password"
}

// processName liefert den Dateinamen, aber nur für Programme aus System32.
func processName(pid int) string {
	h, err := syscall.OpenProcess(0x1000, false, uint32(pid)) // PROCESS_QUERY_LIMITED_INFORMATION
	if err != nil {
		return ""
	}
	defer syscall.CloseHandle(h)
	buf := make([]uint16, 1024)
	n := uint32(len(buf))
	if r, _, _ := procQueryImageName.Call(uintptr(h), 0, uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&n))); r == 0 {
		return ""
	}
	path := syscall.UTF16ToString(buf[:n])
	if !strings.EqualFold(filepath.Dir(path), filepath.Join(os.Getenv("SystemRoot"), "System32")) {
		return ""
	}
	return filepath.Base(path)
}
