package remote

import (
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/MikailGtheG/remotelyOxygen/internal/desktop"
	"github.com/MikailGtheG/remotelyOxygen/internal/vdisplay"
)

type fakeVD struct {
	mu       sync.Mutex
	on       bool
	switches int
}

func (f *fakeVD) Query() vdisplay.State {
	f.mu.Lock()
	defer f.mu.Unlock()
	return vdisplay.State{Installed: true, Enabled: f.on}
}
func (f *fakeVD) SetEnabled(on bool) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.on = on
	f.switches++
	return nil
}

// Desktop, dessen echter Monitor sich ab- und anstecken lässt
type plugDesk struct {
	modeDesk
	mu       sync.Mutex
	physical bool
	vd       *fakeVD
}

func (d *plugDesk) Screens() (int, int, int, int) {
	if len(d.Monitors()) == 0 {
		return 0, 0, 0, 0
	}
	return 1920, 1080, 1920, 1080
}
func (d *plugDesk) Monitors() []desktop.Monitor {
	d.mu.Lock()
	defer d.mu.Unlock()
	var l []desktop.Monitor
	if d.physical {
		l = append(l, desktop.Monitor{Name: "echt", W: 1920, H: 1080, Primary: true})
	}
	if d.vd.Query().Enabled {
		l = append(l, desktop.Monitor{Name: "virtuell", X: 1920, W: 1920, H: 1080, Virtual: true})
	}
	return l
}

func TestVirtualHeadlessAndSession(t *testing.T) {
	vd := &fakeVD{}
	d := &plugDesk{vd: vd}
	rm := New(d)
	file := filepath.Join(t.TempDir(), "vd.json")
	rm.SetVirtualCtl(vd, file)

	// kein Monitor → automatisch an
	rm.checkHeadless()
	if st := rm.VirtualState(); !st.Enabled || st.Reason != "auto" {
		t.Fatalf("headless: %+v", st)
	}
	if err := rm.SetVirtual("off"); err == nil {
		t.Fatal("ohne Monitor darf er nicht abgeschaltet werden")
	}
	// Monitor angesteckt → wieder aus
	d.mu.Lock()
	d.physical = true
	d.mu.Unlock()
	rm.checkHeadless()
	if st := rm.VirtualState(); st.Enabled {
		t.Fatalf("mit Monitor: %+v", st)
	}

	// Sitzung: an, nach Ende der Fernsteuerung (Gnadenfrist) wieder aus
	rm.inputStart()
	rm.virtualSessionStart()
	if err := rm.SetVirtual("session"); err != nil {
		t.Fatal(err)
	}
	if st := rm.VirtualState(); st.Reason != "session" {
		t.Fatalf("Sitzung: %+v", st)
	}
	rm.inputEnd()
	rm.virt.mu.Lock()
	armed := rm.virt.timer != nil
	rm.virt.mu.Unlock()
	if armed {
		t.Fatal("Timer vor virtualSessionEnd")
	}
	rm.virtualSessionEnd()
	rm.virt.mu.Lock()
	tm := rm.virt.timer
	rm.virt.mu.Unlock()
	if tm == nil || !tm.Reset(time.Millisecond) {
		t.Fatal("Abschalten nicht geplant")
	}
	deadline := time.Now().Add(2 * time.Second)
	for vd.Query().Enabled && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if st := rm.VirtualState(); st.Enabled {
		t.Fatalf("nach Sitzung noch an: %+v", st)
	}

	// dauerhaft: bleibt über einen Neustart und wird nicht eigenmächtig abgeschaltet
	if err := rm.SetVirtual("always"); err != nil {
		t.Fatal(err)
	}
	rm2 := New(d)
	rm2.SetVirtualCtl(vd, file)
	rm2.checkHeadless()
	if st := rm2.VirtualState(); !st.Enabled || st.Reason != "always" {
		t.Fatalf("dauerhaft: %+v", st)
	}
}

func TestVirtualReady(t *testing.T) {
	real := desktop.Monitor{W: 1280, H: 720}
	v := desktop.Monitor{Virtual: true, W: 1280, H: 720}
	if virtualReady(nil) || virtualReady([]desktop.Monitor{real}) || virtualReady([]desktop.Monitor{real, v}) {
		t.Fatal("Fehlende oder gespiegelte Anzeige als Erweiterung erkannt")
	}
	v.X = 1280
	if !virtualReady([]desktop.Monitor{real, v}) || !virtualReady([]desktop.Monitor{v}) {
		t.Fatal("Erweiterung oder Betrieb ohne physischen Bildschirm fehlt")
	}
	v.H = 0
	if virtualReady([]desktop.Monitor{v}) {
		t.Fatal("Leere Anzeige erkannt")
	}
}

// Treiber lässt sich einschalten, startet aber nicht (Gerätefehler).
type brokenVD struct{ fakeVD }

func (f *brokenVD) Query() vdisplay.State {
	st := f.fakeVD.Query()
	if st.Enabled {
		st.Enabled, st.Problem = false, 10
	}
	return st
}

func TestVirtualBrokenDriver(t *testing.T) {
	vd := &brokenVD{}
	d := &plugDesk{physical: false, vd: &fakeVD{}}
	rm := New(d)
	rm.SetVirtualCtl(vd, "")
	for i := 0; i < 5; i++ {
		rm.checkHeadless()
	}
	if vd.switches != 1 {
		t.Fatalf("%d Einschaltversuche statt 1", vd.switches)
	}
	if err := rm.SetVirtual("session"); err == nil || !strings.Contains(err.Error(), "Code 10") {
		t.Fatalf("Gerätefehler nicht gemeldet: %v", err)
	}
}
