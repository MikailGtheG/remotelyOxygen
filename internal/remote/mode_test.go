package remote

import (
	"image"
	"sync"
	"testing"
	"time"

	"github.com/MikailGtheG/remotelyOxygen/internal/desktop"
)

type modeDesk struct {
	mu        sync.Mutex
	cur, orig desktop.Mode
	sets      int
}

func (d *modeDesk) Capture() (*image.RGBA, error) {
	return image.NewRGBA(image.Rect(0, 0, d.cur.W, d.cur.H)), nil
}
func (d *modeDesk) MouseMove(x, y int)        {}
func (d *modeDesk) MouseMovePrimary(x, y int) {}
func (d *modeDesk) Screens() (int, int, int, int) {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.cur.W, d.cur.H, d.cur.W, d.cur.H
}
func (d *modeDesk) MouseButton(int, bool)      {}
func (d *modeDesk) Wheel(int, int)             {}
func (d *modeDesk) Key(uint16, bool)           {}
func (d *modeDesk) KeyScan(uint16, bool, bool) {}
func (d *modeDesk) InputDesktopSecure() bool   { return false }
func (d *modeDesk) SecureAttention() error     { return nil }
func (d *modeDesk) Modes() (desktop.Mode, []desktop.Mode, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.cur, []desktop.Mode{{W: 1920, H: 1080, Hz: 60}, {W: 1920, H: 1080, Hz: 144}, {W: 1280, H: 720, Hz: 60}, {W: 640, H: 400, Hz: 60}}, nil
}
func (d *modeDesk) SetMode(m desktop.Mode) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.cur = m
	d.sets++
	return nil
}
func (d *modeDesk) RestoreMode() error {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.cur = d.orig
	return nil
}

func TestModesSetAndAutoRestore(t *testing.T) {
	d := &modeDesk{cur: desktop.Mode{W: 1920, H: 1080, Hz: 60}, orig: desktop.Mode{W: 1920, H: 1080, Hz: 60}}
	rm := New(d)
	if !rm.CanChangeMode() {
		t.Fatal("Moder nicht erkannt")
	}
	_, all, changed, err := rm.Modes()
	if err != nil || changed || len(all) != 2 || all[0] != (desktop.Mode{W: 1920, H: 1080, Hz: 144}) {
		t.Fatalf("Liste: %v %v %v (doppelte Größen zusammenfassen, zu kleine weglassen)", all, changed, err)
	}
	if rm.SetMode(1024, 768) == nil || rm.SetMode(640, 400) == nil {
		t.Fatal("nicht angebotene oder zu kleine Auflösung akzeptiert")
	}
	rm.inputStart()
	rm.inputStart()
	if err := rm.SetMode(1280, 720); err != nil || d.cur.W != 1280 {
		t.Fatal("Auflösung nicht gesetzt", err)
	}
	rm.inputEnd()
	if d.cur.W != 1280 {
		t.Fatal("zurückgesetzt, obwohl noch eine Fernsteuerung läuft")
	}
	rm.inputEnd()
	if d.cur.W != 1920 {
		t.Fatal("nach der letzten Fernsteuerung nicht zurückgesetzt")
	}
	if _, _, changed, _ := rm.Modes(); changed {
		t.Fatal("Änderungsmarke nicht gelöscht")
	}
}

func TestStrokesPeersUndo(t *testing.T) {
	now := time.Now()
	b := new(board)
	leaveA := b.join("a", Viewer{Name: "anna"}, true)
	leaveB := b.join("b", Viewer{Name: "ben", IP: "10.0.0.2"}, false)
	p := b.peers("b", false)
	if len(p) != 2 || !p[0].Me || p[0].Name != "ben" || p[0].Color == p[1].Color || p[0].IP != "" || !p[1].Control || p[0].Control {
		t.Fatalf("Teilnehmer (ohne Details): %+v", p)
	}
	if d := b.peers("a", true); d[1].IP != "10.0.0.2" || d[1].Since.IsZero() {
		t.Fatalf("Details für Admins fehlen: %+v", d)
	}
	pts := make([][2]int, maxPoints+1)
	if b.put("a", Annotation{Tool: "pen", Pts: pts}, now) || b.put("a", Annotation{Tool: "pen", Pts: [][2]int{{0, 0}, {10001, 5}}}, now) {
		t.Fatal("zu langer Strich oder Punkt außerhalb akzeptiert")
	}
	for i := 0; i < maxStrokes; i++ {
		if !b.put("a", Annotation{Tool: "pen", Pts: [][2]int{{0, 0}, {i, i}}}, now) {
			t.Fatal("Strich abgelehnt", i)
		}
	}
	if b.put("b", Annotation{Tool: "pen", Pts: [][2]int{{1, 1}, {2, 2}}}, now) {
		t.Fatal("mehr als maxStrokes Striche")
	}
	if !b.put("b", Annotation{Tool: "laser", X: 5000, Y: 5000}, now) {
		t.Fatal("Laser trotz voller Zeichenfläche abgelehnt")
	}
	b.put("a", Annotation{Tool: "undo"}, now)
	m, _ := b.snapshot("a", now)
	if len(m) != maxStrokes { // 255 Striche + Laser von b
		t.Fatalf("Rückgängig: %d", len(m))
	}
	leaveB()
	if m, _ := b.snapshot("a", now); len(m) != maxStrokes-1 {
		t.Fatal("Laser nach dem Verlassen nicht entfernt")
	}
	if len(b.peers("a", true)) != 1 {
		t.Fatal("Teilnehmer nicht abgemeldet")
	}
	leaveA()
	if len(b.colors) != 0 {
		t.Fatal("Farben bleiben nach dem Verlassen belegt")
	}
}
func (d *modeDesk) Unicode(rune) {}

type independentModeDesk struct {
	modeDesk
	second modeDesk
}

func (d *independentModeDesk) Display(name string) desktop.Moder {
	if name == "zweiter" {
		return &d.second
	}
	return nil
}

func TestIndependentDisplays(t *testing.T) {
	d := &independentModeDesk{}
	rm := New(d)
	rm.inputStart()
	if err := rm.SetDisplayMode("unbekannt", 1280, 720); err == nil {
		t.Fatal("Unbekannte Anzeige akzeptiert")
	}
	if err := rm.SetDisplayMode("zweiter", 1280, 720); err != nil || d.sets != 0 || d.second.cur.W != 1280 {
		t.Fatalf("Zweiter Bildschirm: %v", err)
	}
	rm.inputEnd()
	if d.second.cur != d.second.orig {
		t.Fatal("Zweiter Bildschirm nicht zurückgesetzt")
	}
}

// Eine umgestellte Anzeige verschwindet (virtueller Monitor aus): kein Fehler, kein Rest für später.
func TestRestoreVanishedDisplay(t *testing.T) {
	d := &independentModeDesk{}
	rm := New(d)
	rm.changed = map[string]bool{"weg": true}
	if err := rm.RestoreDisplay("weg"); err != nil || len(rm.changed) != 0 {
		t.Fatalf("%v, %v", err, rm.changed)
	}
	if err := rm.RestoreDisplay("weg"); err == nil {
		t.Fatal("Unbekannte Anzeige akzeptiert")
	}
}
