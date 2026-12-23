package remote

import (
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"sort"
	"sync"
	"time"
)

// Gemeinsame Markierungen im Bildstrom: Mauszeiger anderer Fernbediener, Laserpointer und Whiteboard.
// Alle Koordinaten liegen im Bereich 0 bis 10000 (unabhängig von Auflösung und Skalierung).

const (
	maxStrokes   = 256 // Whiteboard-Striche insgesamt
	maxPoints    = 512 // Punkte je Strich
	strokeLife   = 10 * time.Minute
	pointerLife  = 3 * time.Second
	boardMaxMark = maxStrokes + 64 // Striche + Zeiger/Laser aller Teilnehmer
)

// Annotation ist eine Markierung. Ein Strich kommt entweder als Linie (x,y → toX,toY) oder als Punktliste (pts).
type Annotation struct {
	Tool string   `json:"tool"`
	X    int      `json:"x"`
	Y    int      `json:"y"`
	ToX  int      `json:"toX"`
	ToY  int      `json:"toY"`
	Pts  [][2]int `json:"pts,omitempty"`
}

// Viewer beschreibt, wer von wo zugreift (für die Legende). Client* meldet der Oxygen-Helfer auf dem
// zugreifenden PC; das ist eine Selbstauskunft und wird im Browser auch so gekennzeichnet.
type Viewer struct {
	ChatPeer       string    `json:"chatPeer,omitempty"`
	Name           string    `json:"name"`
	IP             string    `json:"ip,omitempty"`
	Host           string    `json:"host,omitempty"`
	Agent          string    `json:"agent,omitempty"`
	ClientComputer string    `json:"clientComputer,omitempty"`
	ClientUser     string    `json:"clientUser,omitempty"`
	Since          time.Time `json:"since"`
	Account        string    `json:"-"` // Windows-Konto für das Anmeldeangebot, leer = keines
}

// Peer: Teilnehmer der Fernsteuerung mit seiner Farbe. Details nur für Admins (siehe Peers).
type Peer struct {
	ID      string `json:"-"`
	Name    string `json:"name"`
	Color   string `json:"color"`
	Me      bool   `json:"me,omitempty"`
	Control bool   `json:"control"`
	Viewer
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
	colors  map[string]color.RGBA // Farbe je Sitzung, solange sie verbunden ist
	info    map[string]Viewer
	refs    map[string]int
	ctrl    map[string]int // offene Verbindungen mit Eingabe
}

// Gut unterscheidbar auf hellem und dunklem Desktop.
var palette = [...]color.RGBA{{255, 75, 75, 255}, {30, 200, 255, 255}, {255, 213, 30, 255}, {178, 95, 255, 255}, {48, 235, 122, 255}, {255, 135, 32, 255}}

func hexColor(c color.RGBA) string { return fmt.Sprintf("#%02x%02x%02x", c.R, c.G, c.B) }

// inkLocked vergibt jeder Sitzung eine feste Farbe, möglichst eine noch freie.
func (b *board) inkLocked(owner string) color.RGBA {
	if c, ok := b.colors[owner]; ok {
		return c
	}
	if b.colors == nil {
		b.colors = map[string]color.RGBA{}
	}
	used := map[color.RGBA]bool{}
	for _, c := range b.colors {
		used[c] = true
	}
	c := palette[len(b.colors)%len(palette)]
	for _, p := range palette {
		if !used[p] {
			c = p
			break
		}
	}
	b.colors[owner] = c
	return c
}

// join meldet eine Verbindung an (Bild oder Eingabe). Die Farbe bleibt, bis die letzte Verbindung der Sitzung endet.
func (b *board) join(owner string, v Viewer, control bool) func() {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.refs == nil {
		b.refs, b.info, b.ctrl = map[string]int{}, map[string]Viewer{}, map[string]int{}
	}
	if b.refs[owner] == 0 {
		v.Since = time.Now().UTC()
	} else {
		v.Since = b.info[owner].Since
		if v.ClientComputer == "" { // Angaben des Helfers bleiben, auch wenn eine weitere Verbindung ohne sie kommt
			v.ClientComputer, v.ClientUser = b.info[owner].ClientComputer, b.info[owner].ClientUser
		}
	}
	b.refs[owner]++
	b.info[owner] = v
	if control {
		b.ctrl[owner]++
	}
	b.inkLocked(owner)
	b.version++
	return func() {
		b.mu.Lock()
		defer b.mu.Unlock()
		if control {
			if b.ctrl[owner]--; b.ctrl[owner] <= 0 {
				delete(b.ctrl, owner)
			}
		}
		if b.refs[owner]--; b.refs[owner] > 0 {
			return
		}
		delete(b.refs, owner)
		delete(b.info, owner)
		delete(b.colors, owner)
		// Zeiger und Laser der Sitzung sofort entfernen, Whiteboard-Striche bleiben bis zum Ablauf
		out := b.items[:0]
		for _, m := range b.items {
			if m.owner != owner || m.Tool == "pen" {
				out = append(out, m)
			}
		}
		clear(b.items[len(out):])
		b.items = out
		b.version++
	}
}

// update ergänzt Angaben eines verbundenen Teilnehmers (Rechnername per DNS, Helfer-Auskunft).
func (b *board) update(owner string, f func(*Viewer)) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if v, ok := b.info[owner]; ok {
		f(&v)
		b.info[owner] = v
		b.version++
	}
}

// peers: Liste mit Farben, der eigene Eintrag zuerst. Ohne details nur Name, Farbe und Modus.
func (b *board) peers(viewer string, details bool) []Peer {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := make([]Peer, 0, len(b.refs))
	for id := range b.refs {
		p := Peer{ID: id, Name: b.info[id].Name, Color: hexColor(b.colors[id]), Me: id == viewer, Control: b.ctrl[id] > 0}
		if details {
			p.Viewer = b.info[id]
		} else {
			p.Viewer = Viewer{Name: p.Name, ChatPeer: b.info[id].ChatPeer}
		}
		out = append(out, p)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Me != out[j].Me {
			return out[i].Me
		}
		if out[i].Name != out[j].Name {
			return out[i].Name < out[j].Name
		}
		return out[i].ID < out[j].ID
	})
	return out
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

func inRange(v ...int) bool {
	for _, x := range v {
		if x < 0 || x > 10000 {
			return false
		}
	}
	return true
}

func (b *board) put(owner string, a Annotation, now time.Time) bool {
	if owner == "" || !inRange(a.X, a.Y, a.ToX, a.ToY) || len(a.Pts) > maxPoints {
		return false
	}
	for _, p := range a.Pts {
		if !inRange(p[0], p[1]) {
			return false
		}
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.prune(now)
	life := strokeLife
	switch a.Tool {
	case "clear":
		clear(b.items)
		b.items = nil
		b.version++
		return true
	case "undo": // letzten eigenen Strich entfernen
		for i := len(b.items) - 1; i >= 0; i-- {
			if b.items[i].owner == owner && b.items[i].Tool == "pen" {
				b.items = append(b.items[:i], b.items[i+1:]...)
				b.version++
				return true
			}
		}
		return true
	case "pen":
		if len(a.Pts) == 0 {
			a.Pts = [][2]int{{a.X, a.Y}, {a.ToX, a.ToY}}
		}
		strokes := 0
		for _, m := range b.items {
			if m.Tool == "pen" {
				strokes++
			}
		}
		if strokes >= maxStrokes {
			return false
		}
	case "cursor", "laser":
		life = pointerLife
		a.Pts = nil
	default:
		return false
	}
	ink := b.inkLocked(owner)
	if a.Tool != "pen" { // Zeiger und Laser: je Sitzung nur eine Position
		for i, m := range b.items {
			if m.owner == owner && m.Tool == a.Tool {
				b.items[i] = mark{a, owner, ink, now.Add(life)}
				b.version++
				return true
			}
		}
	}
	if len(b.items) >= boardMaxMark {
		return false
	}
	b.items = append(b.items, mark{a, owner, ink, now.Add(life)})
	b.version++
	return true
}

// Annotate: Whiteboard, Laser, Rückgängig und Löschen. Mauszeiger setzt nur die Eingabe selbst.
func (rm *Remote) Annotate(owner string, a Annotation) bool {
	return a.Tool != "cursor" && rm.board.put(owner, a, time.Now())
}

// Join meldet einen Teilnehmer an; der Rückgabewert meldet ihn wieder ab.
func (rm *Remote) Join(owner string, v Viewer, control bool) func() {
	return rm.board.join(owner, v, control)
}

// UpdateViewer ergänzt Angaben eines verbundenen Teilnehmers.
func (rm *Remote) UpdateViewer(owner string, f func(*Viewer)) { rm.board.update(owner, f) }

// Peers liefert alle verbundenen Teilnehmer mit Farbe, der eigene zuerst; details nur für Admins.
func (rm *Remote) Peers(viewer string, details bool) []Peer { return rm.board.peers(viewer, details) }

// sameMark: Striche werden nach dem Anlegen nie verändert, deshalb genügt derselbe Speicherplatz.
func sameMark(a, b mark) bool {
	return a.Tool == b.Tool && a.X == b.X && a.Y == b.Y && a.ToX == b.ToX && a.ToY == b.ToY && a.owner == b.owner &&
		a.ink == b.ink && len(a.Pts) == len(b.Pts) && (len(a.Pts) == 0 || &a.Pts[0] == &b.Pts[0])
}

func (b *board) snapshot(viewer string, now time.Time) ([]mark, uint64) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.prune(now)
	var result []mark
	for _, m := range b.items {
		if m.Tool != "cursor" || m.owner != viewer { // den eigenen Zeiger zeigt der Browser selbst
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
	px := func(v int) int { return r.Min.X + v*(r.Dx()-1)/10000 }
	py := func(v int) int { return r.Min.Y + v*(r.Dy()-1)/10000 }
	set := func(x, y int, c color.RGBA) {
		if (image.Point{x, y}).In(r) {
			dst.SetRGBA(x, y, c)
		}
	}
	// Linienstärke wächst mit dem Bild, damit Striche auch in kleinen Vorschauen sichtbar bleiben
	w := max(2, r.Dx()/800)
	for _, m := range marks {
		x, y := px(m.X), py(m.Y)
		switch m.Tool {
		case "cursor": // Pfeil in der Farbe des Teilnehmers mit schwarzem Rand
			for i := 0; i < 19; i++ {
				for j := 0; j <= min(i, 12); j++ {
					c := m.ink
					if i == j || j == 0 || i == 18 {
						c = color.RGBA{0, 0, 0, 255}
					}
					set(x+j, y+i, c)
				}
			}
		case "laser": // Punkt mit Ring
			for i := -9; i <= 9; i++ {
				for j := -9; j <= 9; j++ {
					if d := i*i + j*j; d <= 9 || (d >= 49 && d <= 81) {
						set(x+i, y+j, m.ink)
					}
				}
			}
		case "pen":
			for k := 1; k < len(m.Pts); k++ {
				x0, y0 := px(m.Pts[k-1][0]), py(m.Pts[k-1][1])
				dx, dy := px(m.Pts[k][0])-x0, py(m.Pts[k][1])-y0
				n := max(1, dx, -dx, dy, -dy)
				for i := 0; i <= n; i++ {
					cx, cy := x0+i*dx/n, y0+i*dy/n
					for a := 0; a < w; a++ {
						for b := 0; b < w; b++ {
							set(cx+a, cy+b, m.ink)
						}
					}
				}
			}
		}
	}
	return dst
}
