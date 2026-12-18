package remote

import (
	"crypto/sha256"
	"fmt"
	"image"
	"image/draw"
	"sort"

	"github.com/MikailGtheG/remotelyOxygen/internal/desktop"
)

// X und Y sind relativ zum virtuellen Desktop, auch bei Monitoren links vom Hauptbildschirm.
type Monitor struct {
	ID      string `json:"id"`
	X       int    `json:"x"`
	Y       int    `json:"y"`
	Width   int    `json:"width"`
	Height  int    `json:"height"`
	Primary bool   `json:"primary"`
}

type displaySource interface {
	Displays() []image.Rectangle
}

func (rm *Remote) Monitors() []Monitor { return layout(rm.d) }

func layout(d desktop.Desktop) []Monitor {
	vw, vh, pw, ph := d.Screens()
	var rects []image.Rectangle
	if src, ok := d.(displaySource); ok {
		rects = src.Displays()
	} else if vw == pw && vh == ph {
		rects = []image.Rectangle{image.Rect(0, 0, vw, vh)}
	}
	var whole image.Rectangle
	for _, r := range rects {
		whole = whole.Union(r)
	}
	out := []Monitor{}
	if whole.Dx() != vw || whole.Dy() != vh {
		return out
	}
	seen := map[image.Rectangle]bool{}
	for _, r := range rects {
		if r.Empty() || seen[r] {
			continue
		}
		seen[r] = true
		p := r.Min.Sub(whole.Min)
		id := fmt.Sprintf("%d-%d-%dx%d", p.X, p.Y, r.Dx(), r.Dy())
		out = append(out, Monitor{id, p.X, p.Y, r.Dx(), r.Dy(), r.Min == image.ZP})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Primary != out[j].Primary {
			return out[i].Primary
		}
		return out[i].ID < out[j].ID
	})
	// Bei einer Änderung kann ein anderer Bildschirm die alte Position einnehmen.
	// Die sortierte Liste macht die ID unabhängig von der Reihenfolge der Abfrage.
	digest := sha256.Sum256([]byte(fmt.Sprint(out)))
	for i := range out {
		out[i].ID += fmt.Sprintf("-%x", digest[:12])
	}
	return out
}

func (rm *Remote) Select(id string) (Monitor, bool) {
	if id == "" {
		return Monitor{}, true
	}
	for _, m := range rm.Monitors() {
		if m.ID == id {
			return m, true
		}
	}
	return Monitor{}, false
}

func (m Monitor) crop(src *image.RGBA) *image.RGBA {
	if m.ID == "" {
		return src
	}
	r := image.Rect(m.X, m.Y, m.X+m.Width, m.Y+m.Height)
	if r.Empty() || !r.In(src.Bounds()) {
		return nil
	}
	// Eigener, zusammenhängender Puffer für Prüfsumme und JPEG.
	dst := image.NewRGBA(r.Sub(r.Min))
	draw.Draw(dst, dst.Bounds(), src, r.Min, draw.Src)
	return dst
}

func (m Monitor) point(x, y, w, h int) (int, int) {
	if w <= 0 || h <= 0 || w > 1<<20 || h > 1<<20 {
		w, h = m.Width, m.Height
	}
	x = min(max(x, 0), w-1)
	y = min(max(y, 0), h-1)
	return m.X + x*(m.Width-1)/max(1, w-1), m.Y + y*(m.Height-1)/max(1, h-1)
}
