package remote

import (
	"image"
	"image/color"
	"image/draw"
	"sync"
	"time"
)

// Alle Koordinaten beziehen sich auf den Bereich 0 bis 10000.
type Annotation struct {
	Tool string `json:"tool"`
	X    int    `json:"x"`
	Y    int    `json:"y"`
	ToX  int    `json:"toX"`
	ToY  int    `json:"toY"`
}

type mark struct {
	Annotation
	owner string
	ink   color.RGBA
	until time.Time
}

type board struct {
	mu      sync.Mutex
	items   []mark
	version uint64
}

func (b *board) prune(now time.Time) {
	out := b.items[:0]
	for _, m := range b.items {
		if now.Before(m.until) {
			out = append(out, m)
		}
	}
	if len(out) != len(b.items) {
		b.version++
	}
	clear(b.items[len(out):])
	b.items = out
}

func (b *board) put(owner string, a Annotation, now time.Time) bool {
	if owner == "" || min(a.X, a.Y, a.ToX, a.ToY) < 0 || max(a.X, a.Y, a.ToX, a.ToY) > 10000 {
		return false
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.prune(now)
	duration := 10 * time.Minute
	switch a.Tool {
	case "clear":
		clear(b.items)
		b.items = nil
		b.version++
		return true
	case "pen":
		if len(b.items) >= 512 {
			return false
		}
	case "cursor", "laser":
		duration = 3 * time.Second
	default:
		return false
	}
	palette := [...]color.RGBA{{255, 75, 75, 255}, {30, 200, 255, 255}, {255, 213, 30, 255}, {178, 95, 255, 255}, {48, 235, 122, 255}, {255, 135, 32, 255}}
	used := make(map[color.RGBA]bool)
	var ink color.RGBA
	for i, m := range b.items {
		used[m.ink] = true
		if m.owner == owner {
			ink = m.ink
			if a.Tool != "pen" && m.Tool == a.Tool {
				b.items[i] = mark{a, owner, ink, now.Add(duration)}
				b.version++
				return true
			}
		}
	}
	if len(b.items) >= 544 {
		return false
	}
	if ink.A == 0 {
		for _, c := range palette {
			if !used[c] {
				ink = c
				break
			}
		}
		if ink.A == 0 {
			ink = palette[len(used)%len(palette)]
		}
	}
	b.items = append(b.items, mark{a, owner, ink, now.Add(duration)})
	b.version++
	return true
}

func (rm *Remote) Annotate(owner string, a Annotation) bool {
	return a.Tool != "cursor" && rm.board.put(owner, a, time.Now())
}

func (b *board) snapshot(viewer string, now time.Time) ([]mark, uint64) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.prune(now)
	var result []mark
	for _, m := range b.items {
		if m.Tool != "cursor" || m.owner != viewer {
			result = append(result, m)
		}
	}
	return result, b.version
}

func overlay(src *image.RGBA, marks []mark) *image.RGBA {
	if len(marks) == 0 {
		return src
	}
	r := src.Bounds()
	dst := image.NewRGBA(r)
	draw.Draw(dst, r, src, r.Min, draw.Src)
	for _, m := range marks {
		x, y := r.Min.X+m.X*(r.Dx()-1)/10000, r.Min.Y+m.Y*(r.Dy()-1)/10000
		switch m.Tool {
		case "cursor":
			for i := 0; i < 19; i++ {
				for j := 0; j <= min(i, 12); j++ {
					c := m.ink
					if i == j || j == 0 || i == 18 {
						c = color.RGBA{0, 0, 0, 255}
					}
					dst.SetRGBA(x+j, y+i, c)
				}
			}
		case "laser":
			for i := -9; i <= 9; i++ {
				for j := -9; j <= 9; j++ {
					if d := i*i + j*j; d <= 9 || (d >= 49 && d <= 81) {
						dst.SetRGBA(x+i, y+j, m.ink)
					}
				}
			}
		case "pen":
			dx, dy := r.Min.X+m.ToX*(r.Dx()-1)/10000-x, r.Min.Y+m.ToY*(r.Dy()-1)/10000-y
			n := max(1, dx, -dx, dy, -dy)
			for i := 0; i <= n; i++ {
				px, py := x+i*dx/n, y+i*dy/n
				dst.SetRGBA(px, py, m.ink)
				dst.SetRGBA(px+1, py, m.ink)
				dst.SetRGBA(px, py+1, m.ink)
			}
		}
	}
	return dst
}
