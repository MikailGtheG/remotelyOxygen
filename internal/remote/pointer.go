package remote

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/draw"
	"image/png"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/MikailGtheG/remotelyOxygen/internal/desktop"
	"github.com/MikailGtheG/remotelyOxygen/internal/wsock"
)

// Mauszeiger ohne Umweg über den Bildstrom (wie RDP): Der Agent schickt nur Form und Position, den Zeiger des
// Bedieners zeichnet dessen eigener Browser. Fremde Bewegungen (Benutzer vor Ort, anderer Fernbediener, ein
// Programm setzt den Zeiger um) erscheinen als zusätzlicher Zeiger an der echten Stelle.

// HasPointer: Der Desktop liefert den Zeiger getrennt vom Bild.
func (rm *Remote) HasPointer() bool {
	_, ok := rm.d.(desktop.Pointer)
	return ok
}

const (
	pointerPoll   = 20 * time.Millisecond
	pointerSettle = 150 * time.Millisecond // so lange nach eigener Bewegung zählt eine Abweichung noch nicht
	pointerSlack  = 3                      // Bildpunkte
)

// ownMove: letzte Position, die dieser Bediener gesetzt hat.
type ownMove struct {
	x, y int
	at   time.Time
}

type cursorMsg struct {
	T    string `json:"t"` // "cur"
	ID   string `json:"id"`
	PNG  string `json:"png,omitempty"` // nur, wenn sich die Form geändert hat
	HotX int    `json:"hx,omitempty"`
	HotY int    `json:"hy,omitempty"`
	Hide bool   `json:"hide,omitempty"` // vom Programm ausgeblendet
	At   bool   `json:"at,omitempty"`   // Zeiger steht nicht dort, wo dieser Bediener ihn hat
	X    int    `json:"x,omitempty"`    // Bildpunkte im ganzen Desktop, nur mit At
	Y    int    `json:"y,omitempty"`
}

// elsewhere: Der Zeiger wurde nicht von diesem Bediener dorthin bewegt.
func elsewhere(c desktop.Cursor, own *ownMove, now time.Time) bool {
	if own == nil {
		return true
	}
	dx, dy := c.X-own.x, c.Y-own.y
	return max(dx, -dx, dy, -dy) > pointerSlack && now.Sub(own.at) > pointerSettle
}

func (rm *Remote) watchPointer(ws *wsock.Conn, own *atomic.Pointer[ownMove], done <-chan struct{}) {
	p, ok := rm.d.(desktop.Pointer)
	if !ok {
		return
	}
	t := time.NewTicker(pointerPoll)
	defer t.Stop()
	var last cursorMsg
	sent := ""
	for {
		if c, err := p.Cursor(); err == nil {
			m := cursorMsg{T: "cur", Hide: c.Hidden}
			if c.Shape != nil {
				m.ID = strconv.FormatUint(c.Shape.ID, 36)
			}
			if !c.Hidden && elsewhere(c, own.Load(), time.Now()) {
				m.At, m.X, m.Y = true, c.X, c.Y
			}
			if m != last {
				last = m
				if c.Shape != nil && m.ID != sent {
					m.PNG, m.HotX, m.HotY = shapePNG(c.Shape), c.Shape.HotX, c.Shape.HotY
					sent = m.ID
				}
				b, _ := json.Marshal(m)
				if ws.WriteText(string(b)) != nil {
					return
				}
			}
		}
		select {
		case <-done:
			return
		case <-t.C:
		}
	}
}

func shapePNG(s *desktop.CursorShape) string {
	var buf bytes.Buffer
	if png.Encode(&buf, s.Img) != nil {
		return ""
	}
	return base64.StdEncoding.EncodeToString(buf.Bytes())
}

// withPointer zeichnet den Zeiger ins Bild, für Betrachter, die ihn nicht selbst anzeigen (ohne cursor=0).
func withPointer(img *image.RGBA, c desktop.Cursor) *image.RGBA {
	if c.Hidden || c.Shape == nil || c.Shape.Img == nil {
		return img
	}
	b := img.Bounds()
	out := image.NewRGBA(b)
	draw.Draw(out, b, img, b.Min, draw.Src)
	at := b.Min.Add(image.Pt(c.X-c.Shape.HotX, c.Y-c.Shape.HotY))
	draw.Draw(out, c.Shape.Img.Rect.Add(at), c.Shape.Img, image.Point{}, draw.Over)
	return out
}

// activity beschleunigt den Bildstrom kurz nach Eingaben: Die Reaktion des Rechners soll nicht auf den nächsten
// regulären Takt warten.
type activity struct {
	mu    sync.Mutex
	wake  chan struct{}
	click time.Time // Klick, Taste, Rad, Ziehen
	hover time.Time // Bewegung ohne Taste
}

const (
	activeFor = 300 * time.Millisecond
	clickGap  = 16 * time.Millisecond
	hoverGap  = 33 * time.Millisecond
)

func (a *activity) note(strong bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	now := time.Now()
	if strong {
		a.click = now
	} else {
		a.hover = now
	}
	if a.wake != nil {
		close(a.wake)
		a.wake = nil
	}
}

// next liefert den Bildabstand (höchstens interval) und einen Kanal, der bei der nächsten Eingabe schließt.
func (a *activity) next(interval time.Duration) (time.Duration, <-chan struct{}) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.wake == nil {
		a.wake = make(chan struct{})
	}
	switch {
	case time.Since(a.click) < activeFor:
		interval = min(interval, clickGap)
	case time.Since(a.hover) < activeFor:
		interval = min(interval, hoverGap)
	}
	return interval, a.wake
}
