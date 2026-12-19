package trayicon

import (
	"bytes"
	"image/png"
	"syscall"
	"unsafe"
)

// Load gibt ein HICON und die zugehörige Freigabe zurück. Windows versteht
// PNG als Symbolressource und übernimmt dabei den transparenten Hintergrund.
func (s Symbol) Load() (uintptr, func()) {
	u := syscall.NewLazyDLL("user32.dll")
	size, _, _ := u.NewProc("GetSystemMetrics").Call(49) // SM_CXSMICON
	if size < 16 || size > 128 {
		size = 16
	}
	var buf bytes.Buffer
	if png.Encode(&buf, s.raster(int(size))) == nil {
		icon, _, _ := u.NewProc("CreateIconFromResourceEx").Call(
			uintptr(unsafe.Pointer(&buf.Bytes()[0])), uintptr(buf.Len()), 1, 0x30000, size, size, 0)
		if icon != 0 {
			return icon, func() { u.NewProc("DestroyIcon").Call(icon) }
		}
	}
	// Geteilte Systemsymbole dürfen nicht mit DestroyIcon freigegeben werden.
	fallback, _, _ := u.NewProc("LoadIconW").Call(0, 32512)
	return fallback, func() {}
}
