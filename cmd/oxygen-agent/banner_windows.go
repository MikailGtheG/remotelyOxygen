//go:build windows && (amd64 || arm64)

package main

import (
	"syscall"
	"unsafe"
)

type bannerRect struct{ left, top, right, bottom int32 }

func workArea(u *syscall.LazyDLL) bannerRect {
	var r bannerRect
	if ok, _, _ := u.NewProc("SystemParametersInfoW").Call(0x30, 0, uintptr(unsafe.Pointer(&r)), 0); ok == 0 {
		w, _, _ := u.NewProc("GetSystemMetrics").Call(0)
		h, _, _ := u.NewProc("GetSystemMetrics").Call(1)
		r.right, r.bottom = int32(w), int32(h)
	}
	return r
}

type accessBanner struct {
	user, gdi  *syscall.LazyDLL
	hwnd, icon uintptr
	font       uintptr
	button     uintptr
	area       bannerRect
	label      string
}

func (b *accessBanner) init() {
	// LWA_ALPHA, darunterliegende Fenster bleiben durch WS_EX_TRANSPARENT bedienbar.
	b.user.NewProc("SetLayeredWindowAttributes").Call(b.hwnd, 0, 222, 2)
	// Nur das Schließen-Feld empfängt Klicks. Die übrige Fläche bleibt durchlässig.
	b.button, _, _ = b.user.NewProc("CreateWindowExW").Call(0x08080088, uintptr(unsafe.Pointer(wide("STATIC"))),
		uintptr(unsafe.Pointer(wide("×"))), 0x80000301, 0, 0, 0, 0, b.hwnd, 0, 0, 0)
	if b.button != 0 {
		b.user.NewProc("SetLayeredWindowAttributes").Call(b.button, 0, 235, 2)
	}
	height := int32(-15)
	b.font, _, _ = b.gdi.NewProc("CreateFontW").Call(uintptr(height), 0, 0, 0, 600, 0, 0, 0,
		1, 0, 0, 5, 0, uintptr(unsafe.Pointer(wide("Segoe UI"))))
}

// closeColors: helles × auf dem dunklen Hinweis (WM_CTLCOLORSTATIC des Schließen-Felds).
func (b *accessBanner) closeColors(dc uintptr) uintptr {
	b.gdi.NewProc("SetTextColor").Call(dc, 0xf3f3f3)
	b.gdi.NewProc("SetBkColor").Call(dc, 0x202020)
	b.gdi.NewProc("SetDCBrushColor").Call(dc, 0x202020)
	br, _, _ := b.gdi.NewProc("GetStockObject").Call(18) // DC_BRUSH
	return br
}

func (b *accessBanner) close() {
	if b.button != 0 {
		b.user.NewProc("DestroyWindow").Call(b.button)
	}
	if b.font != 0 {
		b.gdi.NewProc("DeleteObject").Call(b.font)
	}
}

func (b *accessBanner) update(label string) {
	if label == "" {
		if b.label != "" {
			b.user.NewProc("ShowWindow").Call(b.hwnd, 0)
			if b.button != 0 {
				b.user.NewProc("ShowWindow").Call(b.button, 0)
			}
			b.label = ""
		}
		return
	}
	area := workArea(b.user)
	if b.label == label && b.area == area {
		return
	}
	b.label, b.area = label, area
	b.user.NewProc("SetWindowTextW").Call(b.hwnd, uintptr(unsafe.Pointer(wide(label))))
	const height = 36
	span := area.right - area.left
	width := min(max(span-16, 1), int32(560))
	if dc, _, _ := b.user.NewProc("GetDC").Call(b.hwnd); dc != 0 {
		selectObject := b.gdi.NewProc("SelectObject")
		old, _, _ := selectObject.Call(dc, b.font)
		var bounds bannerRect
		b.user.NewProc("DrawTextW").Call(dc, uintptr(unsafe.Pointer(wide(label))), ^uintptr(0), uintptr(unsafe.Pointer(&bounds)), 0xc20)
		selectObject.Call(dc, old)
		b.user.NewProc("ReleaseDC").Call(b.hwnd, dc)
		if bounds.right > 0 {
			width = min(width, bounds.right+84)
		}
	}
	x := area.left + (span-width)/2
	// Die Region gehört nach erfolgreichem SetWindowRgn dem Fenster.
	region, _, _ := b.gdi.NewProc("CreateRoundRectRgn").Call(0, 0, uintptr(width+1), height+1, 16, 16)
	if region != 0 {
		if ok, _, _ := b.user.NewProc("SetWindowRgn").Call(b.hwnd, region, 0); ok == 0 {
			b.gdi.NewProc("DeleteObject").Call(region)
		}
	}
	// HWND_TOPMOST, SWP_NOACTIVATE | SWP_SHOWWINDOW
	b.user.NewProc("SetWindowPos").Call(b.hwnd, ^uintptr(0), uintptr(x), uintptr(area.top+8), uintptr(width), height, 0x50)
	if b.button != 0 {
		b.user.NewProc("SendMessageW").Call(b.button, 0x30, b.font, 1)
		b.user.NewProc("SetWindowPos").Call(b.button, ^uintptr(0), uintptr(x+width-32), uintptr(area.top+14), 24, 24, 0x50)
	}
	b.user.NewProc("InvalidateRect").Call(b.hwnd, 0, 0)
}

func (b *accessBanner) paint() {
	var ps struct {
		dc       uintptr
		erase    int32
		rect     bannerRect
		restore  int32
		update   int32
		reserved [32]byte
	}
	dc, _, _ := b.user.NewProc("BeginPaint").Call(b.hwnd, uintptr(unsafe.Pointer(&ps)))
	if dc == 0 {
		return
	}
	defer b.user.NewProc("EndPaint").Call(b.hwnd, uintptr(unsafe.Pointer(&ps)))
	var r bannerRect
	b.user.NewProc("GetClientRect").Call(b.hwnd, uintptr(unsafe.Pointer(&r)))
	brush, _, _ := b.gdi.NewProc("CreateSolidBrush").Call(0x202020)
	b.user.NewProc("FillRect").Call(dc, uintptr(unsafe.Pointer(&r)), brush)
	b.gdi.NewProc("DeleteObject").Call(brush)
	b.user.NewProc("DrawIconEx").Call(dc, 12, 8, b.icon, 20, 20, 0, 0, 3)
	if b.font != 0 {
		selectObject := b.gdi.NewProc("SelectObject")
		old, _, _ := selectObject.Call(dc, b.font)
		defer selectObject.Call(dc, old)
	}
	b.gdi.NewProc("SetBkMode").Call(dc, 1)
	b.gdi.NewProc("SetTextColor").Call(dc, 0xf3f3f3)
	r.left, r.right = 40, r.right-36
	// Vertikal zentriert, einzeilig, & wörtlich, lange Kontolisten mit Auslassung.
	b.user.NewProc("DrawTextW").Call(dc, uintptr(unsafe.Pointer(wide(b.label))), ^uintptr(0), uintptr(unsafe.Pointer(&r)), 0x8824)
}
