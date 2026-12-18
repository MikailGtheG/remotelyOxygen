//go:build windows && (amd64 || arm64)

package desktop

import (
	"image"
	"syscall"
	"unsafe"
)

type monitorRect struct{ left, top, right, bottom int32 }

var enumDisplays = user32.NewProc("EnumDisplayMonitors")

// Windows ruft die Funktion synchron auf. Ein gemeinsamer Callback vermeidet
// pro Anfrage einen neuen, dauerhaft reservierten Callback-Slot.
var visitDisplay = syscall.NewCallback(func(_, _ uintptr, r *monitorRect, out *[]image.Rectangle) uintptr {
	if r == nil || len(*out) >= 128 {
		return 0
	}
	*out = append(*out, image.Rect(int(r.left), int(r.top), int(r.right), int(r.bottom)))
	return 1
})

func (d *winDesktop) Displays() []image.Rectangle {
	var out []image.Rectangle
	ok, _, _ := enumDisplays.Call(0, 0, visitDisplay, uintptr(unsafe.Pointer(&out)))
	if ok == 0 {
		return nil
	}
	return out
}
