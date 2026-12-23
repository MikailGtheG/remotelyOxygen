package desktop

import (
	"image"
	"sync"
	"time"
)

// Desktop ist die Plattform-Schnittstelle. Koordinaten sind Pixel relativ zur linken oberen Ecke
// des aufgenommenen (virtuellen) Bildschirms.
// Mode ist eine Bildschirmauflösung des Hauptbildschirms.
type Mode struct {
	W  int `json:"w"`
	H  int `json:"h"`
	Hz int `json:"hz,omitempty"`
}

// Moder ist optional: Desktops, die die Auflösung des Hauptbildschirms vorübergehend ändern können
// (Windows: ChangeDisplaySettingsEx ohne Registry-Eintrag, wie RA). RestoreMode stellt die in Windows
// eingestellte Auflösung wieder her.
type Moder interface {
	Modes() (current Mode, all []Mode, err error)
	SetMode(m Mode) error
	RestoreMode() error
}

// SignIn: Prozess läuft als SYSTEM auf dem gesicherten Desktop, also Anmeldebildschirm oder Broker (vor dem ersten Zugriff setzen).
var SignIn bool

// Monitor: ein Bildschirm innerhalb des aufgenommenen virtuellen Desktops (X/Y relativ zu dessen linker oberer Ecke).
type Monitor struct {
	Name    string `json:"name"`
	Device  string `json:"device,omitempty"`
	X       int    `json:"x"`
	Y       int    `json:"y"`
	W       int    `json:"w"`
	H       int    `json:"h"`
	Primary bool   `json:"primary,omitempty"`
	Virtual bool   `json:"virtual,omitempty"` // virtueller Monitor (Treiber), am Ort nicht sichtbar
}

// Monitorer ist optional: Desktops, die ihre einzelnen Monitore kennen.
type Monitorer interface {
	Monitors() []Monitor
}

// Monitors liefert die Monitore; ohne Unterstützung einen einzigen über den ganzen Desktop.
func Monitors(d Desktop) []Monitor {
	if m, ok := d.(Monitorer); ok {
		if list := m.Monitors(); len(list) > 0 {
			return list
		}
	}
	vw, vh, _, _ := d.Screens()
	if vw <= 0 || vh <= 0 {
		return nil
	}
	return []Monitor{{Name: "Bildschirm", W: vw, H: vh, Primary: true}}
}

type Desktop interface {
	// Capture liefert ein Bild des gesamten Bildschirms, ohne Mauszeiger, wenn der Desktop Pointer umsetzt.
	Capture() (*image.RGBA, error)
	MouseMove(x, y int)
	// MouseMovePrimary: Koordinaten relativ zum Hauptbildschirm (so wie RA ihn zeigt, falls nur dieser).
	MouseMovePrimary(x, y int)
	// Screens liefert Größe des virtuellen Desktops (alle Monitore) und des Hauptbildschirms.
	Screens() (vw, vh, pw, ph int)
	// MouseButton: 0 links, 1 Mitte, 2 rechts (wie MouseEvent.button im Browser).
	MouseButton(btn int, down bool)
	// Wheel in WHEEL_DELTA-Einheiten (120 = eine Raste). dy > 0 = nach oben.
	Wheel(dx, dy int)
	// Key drückt/löst eine virtuelle Taste (VK_*), genutzt für die RA-SendKeys-Syntax.
	Key(vk uint16, down bool)
	// KeyScan drückt/löst eine physische Taste per Scancode (Set 1), ext = E0-Präfix.
	KeyScan(sc uint16, ext bool, down bool)
	Unicode(r rune)
	// SecureAttention löst Strg+Alt+Entf aus, falls die Plattform das kann.
	SecureAttention() error
	// InputDesktopSecure: true, wenn gerade Sperrbildschirm, Anmeldung oder ein UAC-Dialog aktiv ist
	// (Winlogon-Desktop) – dann kommt SendInput aus der Benutzersitzung nicht an.
	InputDesktopSecure() bool
}

// CaptureSelector ist optional: Desktops mit mehreren Aufnahmeverfahren (Windows: DXGI oder GDI).
type CaptureSelector interface {
	SetGDI(only bool)      // true: immer GDI, false: DXGI, wo es geht
	CaptureMethod() string // zuletzt benutztes Verfahren: "DXGI", "GDI" oder leer
}

// Capturer teilt sich Aufnahmen zwischen allen Clients, damit mehrere Viewer nicht
// mehrfach pro Frame den Bildschirm abgreifen.
type Capturer struct {
	d    Desktop
	mu   sync.Mutex
	last *image.RGBA
	at   time.Time
	err  error
}

func NewCapturer(d Desktop) *Capturer { return &Capturer{d: d} }

// Get liefert ein Bild, das höchstens maxAge alt ist.
func (c *Capturer) Get(maxAge time.Duration) (*image.RGBA, time.Time, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.last != nil && time.Since(c.at) < maxAge {
		return c.last, c.at, nil
	}
	img, err := c.d.Capture()
	if err != nil {
		c.err = err
		return c.last, c.at, err
	}
	c.last, c.at, c.err = img, time.Now(), nil
	return img, c.at, nil
}

// Size liefert die aktuelle Bildschirmgröße (aus der letzten Aufnahme, notfalls neu aufgenommen).
// Reset verwirft das zwischengespeicherte Bild (nach einer Auflösungsänderung).
func (c *Capturer) Reset() {
	c.mu.Lock()
	c.last = nil
	c.mu.Unlock()
}

func (c *Capturer) Size() (int, int) {
	img, _, err := c.Get(2 * time.Second)
	if err != nil || img == nil {
		return 0, 0
	}
	b := img.Bounds()
	return b.Dx(), b.Dy()
}

// Scale verkleinert/vergrößert ein Bild auf pct Prozent (Box-Filter beim Verkleinern).
func Scale(src *image.RGBA, pct int) *image.RGBA {
	if pct == 100 || pct <= 0 {
		return src
	}
	sb := src.Bounds()
	w := sb.Dx() * pct / 100
	h := sb.Dy() * pct / 100
	return Resize(src, w, h)
}

// Resize ändert ausschließlich die übertragene Bildgröße.
func Resize(src *image.RGBA, w, h int) *image.RGBA {
	sb := src.Bounds()
	if sb.Dx() == w && sb.Dy() == h {
		return src
	}
	if w < 1 || h < 1 {
		w, h = 1, 1
	}
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	cols := make([][2]int, w) // Byte-Abstände der beiden Stichproben je Spalte
	for x := range cols {
		sx0 := x * sb.Dx() / w
		sx1 := max((x+1)*sb.Dx()/w, sx0+1)
		cols[x] = [2]int{sx0 * 4, (sx0 + sx1 - 1) / 2 * 4}
	}
	Rows(h, func(from, to int) {
		for y := from; y < to; y++ {
			sy0 := y * sb.Dy() / h
			sy1 := max((y+1)*sb.Dy()/h, sy0+1)
			// höchstens 2x2 Stichproben – reicht für lesbare Verkleinerung und bleibt schnell
			a := src.Pix[src.PixOffset(sb.Min.X, sb.Min.Y+sy0):]
			b := src.Pix[src.PixOffset(sb.Min.X, sb.Min.Y+(sy0+sy1-1)/2):]
			out := dst.Pix[y*dst.Stride : y*dst.Stride+w*4]
			for x, c := range cols {
				p, q, r, s, d := a[c[0]:c[0]+3], a[c[1]:c[1]+3], b[c[0]:c[0]+3], b[c[1]:c[1]+3], out[x*4:x*4+4]
				d[0] = uint8((uint32(p[0]) + uint32(q[0]) + uint32(r[0]) + uint32(s[0])) / 4)
				d[1] = uint8((uint32(p[1]) + uint32(q[1]) + uint32(r[1]) + uint32(s[1])) / 4)
				d[2] = uint8((uint32(p[2]) + uint32(q[2]) + uint32(r[2]) + uint32(s[2])) / 4)
				d[3] = 255
			}
		}
	})
	return dst
}
