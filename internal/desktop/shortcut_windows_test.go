//go:build windows && !oxyfake && (amd64 || arm64)

package desktop

import (
	"os"
	"syscall"
	"testing"
	"time"
	"unsafe"
)

// Nur auf der Windows-Testmaschine: Tastengriffe müssen bei der Windows-Shell wirklich ankommen.
func TestShortcutsReachShell(t *testing.T) {
	if os.Getenv("OXY_TEST_KEYS") != "1" || os.Getenv("GITHUB_ACTIONS") != "true" {
		t.Skip("Benötigt eine interaktive Testsitzung")
	}
	d, err := New()
	if err != nil {
		t.Fatal(err)
	}
	w := d.(*winDesktop)
	find := user32.NewProc("FindWindowW")
	class := func(name string) uintptr {
		p, _ := syscall.UTF16PtrFromString(name)
		h, _, _ := find.Call(uintptr(unsafe.Pointer(p)), 0)
		return h
	}
	for _, c := range []struct{ keys, class, closeKeys string }{
		{"#e", "CabinetWClass", "%{F4}"}, // Explorer
		{"#r", "#32770", "{ESC}"},        // Ausführen
	} {
		if class(c.class) != 0 {
			t.Logf("%s: Fenster war schon offen", c.class)
			continue
		}
		acts, err := ParseKeys(c.keys, true)
		if err != nil {
			t.Fatal(err)
		}
		if err := w.Shortcut(acts); err != nil {
			t.Fatal(err)
		}
		ok := false
		for i := 0; i < 60 && !ok; i++ {
			time.Sleep(250 * time.Millisecond)
			ok = class(c.class) != 0
		}
		if !ok {
			t.Errorf("%s öffnet kein Fenster %s", c.keys, c.class)
			continue
		}
		t.Logf("%s öffnet %s", c.keys, c.class)
		time.Sleep(500 * time.Millisecond)
		acts, _ = ParseKeys(c.closeKeys, true)
		_ = w.Shortcut(acts)
	}
}
