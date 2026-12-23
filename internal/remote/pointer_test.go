package remote

import (
	"testing"
	"time"

	"github.com/MikailGtheG/remotelyOxygen/internal/desktop"
)

func TestElsewhere(t *testing.T) {
	now := time.Now()
	old, fresh := now.Add(-time.Second), now.Add(-20*time.Millisecond)
	for _, c := range []struct {
		own  *ownMove
		want bool
	}{
		{nil, true},                      // noch nie bewegt: Zeiger des Rechners zeigen
		{&ownMove{100, 100, old}, false}, // steht, wo der Bediener ihn hat
		{&ownMove{102, 99, old}, false},  // Rundung
		{&ownMove{300, 100, old}, true},  // jemand anders hat ihn bewegt
		{&ownMove{300, 100, fresh}, false},
	} {
		if got := elsewhere(desktop.Cursor{X: 100, Y: 100}, c.own, now); got != c.want {
			t.Errorf("%+v: %v", c.own, got)
		}
	}
}

func TestActivity(t *testing.T) {
	var a activity
	gap, wake := a.next(time.Second)
	if gap != time.Second {
		t.Fatal("ohne Eingabe gilt der eingestellte Takt", gap)
	}
	a.note(false)
	select {
	case <-wake:
	default:
		t.Fatal("Eingabe weckt den Bildstrom nicht")
	}
	if gap, _ = a.next(time.Second); gap != hoverGap {
		t.Fatal("Bewegung", gap)
	}
	a.note(true)
	if gap, _ = a.next(time.Second); gap != clickGap {
		t.Fatal("Klick", gap)
	}
	if gap, _ = a.next(5 * time.Millisecond); gap != 5*time.Millisecond {
		t.Fatal("nie langsamer als eingestellt", gap)
	}
}

func TestBestMode(t *testing.T) {
	var all []Mode
	for _, s := range [][2]int{{3840, 2160}, {2560, 1440}, {1920, 1200}, {1920, 1080}, {1680, 1050}, {1600, 900}, {1366, 768}, {1280, 1024}, {1280, 720}, {1024, 768}, {800, 600}} {
		all = append(all, Mode{W: s[0], H: s[1], Hz: 60})
	}
	for _, c := range [][4]int{
		{1920, 1080, 1920, 1080}, // Vollbild genau
		{1930, 1085, 1920, 1080}, // schmaler Rand statt Vergrößern
		{1920, 1040, 1920, 1080}, // Leiste im Weg: minimal verkleinern
		{1300, 1010, 1280, 1024},
		{810, 610, 800, 600},
		{1660, 940, 1600, 900}, // lieber scharf mit Rand als 1366×768 vergrößert
		{1672, 1156, 1680, 1050},
		{3840, 2100, 3840, 2160},
	} {
		m, ok := bestMode(all, c[0], c[1])
		if !ok || m.W != c[2] || m.H != c[3] {
			t.Errorf("Fenster %dx%d: %dx%d, erwartet %dx%d", c[0], c[1], m.W, m.H, c[2], c[3])
		}
	}
	if _, ok := bestMode(nil, 800, 600); ok {
		t.Error("ohne Auswahl")
	}
}

func TestFitDisplayMode(t *testing.T) {
	start := desktop.Mode{W: 1920, H: 1080, Hz: 60}
	d := &modeDesk{cur: start, orig: start}
	rm := New(d)
	rm.inputStart()
	if _, changed, err := rm.FitDisplayMode("", 1920, 1080); err != nil || changed || d.sets != 0 {
		t.Fatal("passt schon, darf nicht umschalten", changed, err)
	}
	if m, changed, err := rm.FitDisplayMode("", 1300, 740); err != nil || !changed || m.W != 1280 || d.cur.W != 1280 {
		t.Fatal(m, changed, err)
	}
	if _, _, err := rm.FitDisplayMode("", 5, 5); err == nil {
		t.Fatal("unsinnige Fenstergröße akzeptiert")
	}
	rm.inputEnd()
	if d.cur != start {
		t.Fatal("nach der Fernsteuerung nicht zurückgesetzt")
	}
}

type countDesk struct {
	modeDesk
	asked int
}

func (d *countDesk) Monitors() []desktop.Monitor {
	d.asked++
	return []desktop.Monitor{{W: 960, H: 1080, Primary: true}, {X: 960, W: 960, H: 1080}}
}

// Mausbewegungen fragen Windows nicht jedes Mal nach der Monitorliste.
func TestMonitorCache(t *testing.T) {
	d := &countDesk{modeDesk: modeDesk{cur: desktop.Mode{W: 1920, H: 1080}}}
	rm := New(d)
	for range 100 {
		if v := rm.viewOf(1); v.r.Min.X != 960 {
			t.Fatal(v)
		}
	}
	if d.asked != 1 {
		t.Fatalf("%d Abfragen", d.asked)
	}
	d.cur.W = 1600 // andere Gesamtgröße: sofort neu lesen
	rm.viewOf(1)
	if d.asked != 2 {
		t.Fatal("nach einer Größenänderung veraltete Monitore")
	}
}
