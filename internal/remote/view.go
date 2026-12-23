package remote

import (
	"image"
	"sync"
	"time"

	"github.com/MikailGtheG/remotelyOxygen/internal/desktop"
)

// view ist der Ausschnitt eines Betrachters: ein einzelner Monitor oder der ganze Desktop.
// Die Aufnahme bleibt für alle gemeinsam; jeder Betrachter schneidet sich seinen Monitor aus.
// Markierungen (Whiteboard, Laser, Zeiger) bleiben auf den ganzen Desktop bezogen (0…10000), damit
// alle Teilnehmer sie an derselben Stelle sehen – egal, welchen Monitor sie gerade betrachten.
type view struct {
	r      image.Rectangle // Ausschnitt im virtuellen Desktop; leer = alles
	vw, vh int             // Größe des virtuellen Desktops
}

// viewOf: mon < 0 oder unbekannt = ganzer Desktop.
func (rm *Remote) viewOf(mon int) view {
	vw, vh, _, _ := rm.d.Screens()
	v := view{vw: vw, vh: vh}
	if mon < 0 || vw <= 0 || vh <= 0 {
		return v
	}
	list := rm.monitorsCached()
	if mon >= len(list) || len(list) < 2 {
		return v
	}
	m := list[mon]
	r := image.Rect(m.X, m.Y, m.X+m.W, m.Y+m.H).Intersect(image.Rect(0, 0, vw, vh))
	if r.Empty() {
		return v
	}
	v.r = r
	return v
}

func (v view) whole() bool { return v.r.Empty() }

// crop schneidet den Ausschnitt aus der Aufnahme (ohne Kopie).
func (v view) crop(img *image.RGBA) *image.RGBA {
	if v.whole() {
		return img
	}
	b := img.Bounds()
	r := v.r.Add(b.Min).Intersect(b)
	if r.Empty() {
		return img
	}
	return img.SubImage(r).(*image.RGBA)
}

// toFull rechnet 0…10000 im Ausschnitt in 0…10000 des ganzen Desktops um.
func (v view) toFull(x, y int) (int, int) {
	if v.whole() || v.vw <= 1 || v.vh <= 1 {
		return x, y
	}
	fx := (v.r.Min.X + x*(v.r.Dx()-1)/10000) * 10000 / (v.vw - 1)
	fy := (v.r.Min.Y + y*(v.r.Dy()-1)/10000) * 10000 / (v.vh - 1)
	return fx, fy
}

// toView rechnet 0…10000 des ganzen Desktops in den Ausschnitt um (Werte außerhalb bleiben außerhalb).
func (v view) toView(x, y int) (int, int) {
	if v.whole() || v.r.Dx() <= 1 || v.r.Dy() <= 1 {
		return x, y
	}
	px := x * (v.vw - 1) / 10000
	py := y * (v.vh - 1) / 10000
	return (px - v.r.Min.X) * 10000 / (v.r.Dx() - 1), (py - v.r.Min.Y) * 10000 / (v.r.Dy() - 1)
}

// annotation bringt eine Markierung aus dem Ausschnitt auf den ganzen Desktop.
func (v view) annotation(a Annotation) Annotation {
	if v.whole() {
		return a
	}
	a.X, a.Y = v.toFull(a.X, a.Y)
	a.ToX, a.ToY = v.toFull(a.ToX, a.ToY)
	if len(a.Pts) > 0 {
		pts := make([][2]int, len(a.Pts))
		for i, p := range a.Pts {
			pts[i][0], pts[i][1] = v.toFull(p[0], p[1])
		}
		a.Pts = pts
	}
	return a
}

// marks bringt die gemeinsamen Markierungen in den Ausschnitt (Kopien, das Original bleibt unverändert).
func (v view) marks(ms []mark) []mark {
	if v.whole() || len(ms) == 0 {
		return ms
	}
	out := make([]mark, len(ms))
	for i, m := range ms {
		m.X, m.Y = v.toView(m.X, m.Y)
		m.ToX, m.ToY = v.toView(m.ToX, m.ToY)
		if len(m.Pts) > 0 {
			pts := make([][2]int, len(m.Pts))
			for j, p := range m.Pts {
				pts[j][0], pts[j][1] = v.toView(p[0], p[1])
			}
			m.Pts = pts
		}
		out[i] = m
	}
	return out
}

// Monitors für den Viewer (Reihenfolge = Nummer für "mon"), immer frisch gelesen.
func (rm *Remote) Monitors() []desktop.Monitor {
	list := desktop.Monitors(rm.d)
	vw, vh, _, _ := rm.d.Screens()
	rm.mons.mu.Lock()
	rm.mons.list, rm.mons.vw, rm.mons.vh, rm.mons.at = list, vw, vh, time.Now()
	rm.mons.mu.Unlock()
	return list
}

// monitorCache: Windows braucht für die Monitorliste mehrere Millisekunden. Bei jeder Mausbewegung und jedem Bild
// neu zu fragen, wäre spürbar.
type monitorCache struct {
	mu     sync.Mutex
	list   []desktop.Monitor
	vw, vh int
	at     time.Time
}

const monitorLife = 500 * time.Millisecond

func (rm *Remote) monitorsCached() []desktop.Monitor {
	vw, vh, _, _ := rm.d.Screens()
	rm.mons.mu.Lock()
	list, ok := rm.mons.list, rm.mons.vw == vw && rm.mons.vh == vh && time.Since(rm.mons.at) < monitorLife
	rm.mons.mu.Unlock()
	if ok {
		return list
	}
	return rm.Monitors()
}

func (rm *Remote) monitorInfo() []desktop.Monitor { return rm.Monitors() }
