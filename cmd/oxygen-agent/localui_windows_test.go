//go:build windows && !oxyfake && (amd64 || arm64)

package main

import (
	"image/png"
	"os"
	"runtime"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"github.com/MikailGtheG/remotelyOxygen/internal/chat"
	"github.com/MikailGtheG/remotelyOxygen/internal/desktop"
	"github.com/MikailGtheG/remotelyOxygen/internal/trayicon"
)

// Zeigt Chatfenster und Zugriffshinweis auf der Windows-Testmaschine und legt ein Bild davon ab.
func TestLocalWindows(t *testing.T) {
	out := os.Getenv("OXY_TEST_UI")
	if out == "" || os.Getenv("GITHUB_ACTIONS") != "true" {
		t.Skip("Benötigt eine interaktive Testsitzung")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	d, err := desktop.New()
	if err != nil {
		t.Fatal(err)
	}
	u := syscall.NewLazyDLL("user32.dll")
	icon, release := trayicon.Agent.Load()
	defer release()
	hub := chat.New()
	hwnd, _, _ := u.NewProc("CreateWindowExW").Call(0x080800a8, uintptr(unsafe.Pointer(wide("STATIC"))), 0, 0x80000000, 0, 0, 0, 0, 0, 0, 0, 0)
	area := workArea(u)
	c := newChatWin(hub, hwnd, icon, area.right, area.bottom)
	if c == nil {
		t.Fatal("Chatfenster fehlt")
	}
	hub.Note("admin · #a1b2c3 hat die Fernsteuerung gestartet.")
	_, _ = hub.SendPeer("#a1b2c3 · Anna · PC-ANNA", "Hallo, ich sehe mir kurz den Drucker an. Dauert etwa 5 Minuten.", "a1b2c3")
	_, _ = hub.SendLocal("Danke! Er zeigt seit heute Morgen ein rotes Licht und druckt nur noch halbe Seiten.")
	_, _ = hub.SendPeer("#d4e5f6 · Ben · PC-BEN", "Ich übernehme den Treiber.", "d4e5f6")
	c.open(true)
	b := accessBanner{user: u, gdi: syscall.NewLazyDLL("gdi32.dll"), hwnd: hwnd, icon: icon}
	b.init()
	defer b.close()
	b.update("Fernzugriff aktiv (2): admin · #a1b2c3, admin · #d4e5f6")
	b.paint() // im Betrieb zeichnet der Infobereich bei WM_PAINT
	var msg [64]byte
	for end := time.Now().Add(3 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		for {
			r, _, _ := u.NewProc("PeekMessageW").Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0, 1)
			if r == 0 {
				break
			}
			u.NewProc("TranslateMessage").Call(uintptr(unsafe.Pointer(&msg)))
			u.NewProc("DispatchMessageW").Call(uintptr(unsafe.Pointer(&msg)))
		}
	}
	img, err := d.Capture()
	if err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(out)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		t.Fatal(err)
	}
}
