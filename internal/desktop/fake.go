//go:build oxyfake && !windows

package desktop

// Nachgebildeter Desktop für Entwicklung und Tests auf Linux/macOS: zeichnet ein Testbild und
// gedrückte Tasten, liefert den Mauszeiger getrennt und protokolliert alle Eingaben.

import (
	"fmt"
	"image"
	"image/color"
	"net"
	"os"
	"strings"
	"sync"
	"sync/atomic"
)

type FakeDesktop struct {
	gdi     atomic.Bool
	mu      sync.Mutex
	W, H    int // virtueller Desktop
	PW, PH  int // Hauptbildschirm (links oben im virtuellen Desktop)
	x, y    int
	buttons [3]bool
	Events  []string
	typed   strings.Builder
	secure  atomic.Bool
	away    atomic.Bool
	prompt  CredentialPrompt
	orig    Mode // Auflösung vor der ersten Änderung
}

func (f *FakeDesktop) InputDesktopSecure() bool { return f.secure.Load() }

func New() (Desktop, error) {
	// zwei Monitore nebeneinander: Hauptbildschirm 1280×800 + zweiter 640×800 rechts daneben
	if os.Getenv("OXY_FAKE_DUAL") == "1" {
		return &FakeDesktop{W: 1920, H: 800, PW: 1280, PH: 800}, nil
	}
	return &FakeDesktop{W: 1280, H: 800, PW: 1280, PH: 800}, nil
}

// SetVirtualMonitor steckt den nachgebildeten virtuellen Monitor (640 breit) an oder ab.
func (f *FakeDesktop) SetVirtualMonitor(on bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if on {
		f.W = f.PW + 640
	} else {
		f.W = f.PW
	}
}

// Monitors: Hauptbildschirm links oben, ein zweiter (OXY_FAKE_DUAL) rechts daneben als virtueller Monitor.
func (f *FakeDesktop) Monitors() []Monitor {
	f.mu.Lock()
	defer f.mu.Unlock()
	list := []Monitor{{Name: "Testbildschirm", W: f.PW, H: f.PH, Primary: true}}
	if f.W > f.PW {
		list = append(list, Monitor{Name: "Virtueller Monitor", X: f.PW, W: f.W - f.PW, H: f.H, Virtual: true})
	}
	return list
}

func (f *FakeDesktop) Screens() (int, int, int, int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.W, f.H, f.PW, f.PH
}

// Auflösungen des nachgebildeten Hauptbildschirms (für Browser-Tests der Auflösungswahl).
var fakeModes = []Mode{{1920, 1080, 60}, {1600, 900, 60}, {1280, 800, 60}, {1280, 720, 60}, {1024, 768, 60}, {800, 600, 60}}

func (f *FakeDesktop) Modes() (Mode, []Mode, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return Mode{f.PW, f.PH, 60}, fakeModes, nil
}

func (f *FakeDesktop) SetMode(m Mode) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.orig == (Mode{}) {
		f.orig = Mode{f.PW, f.PH, 60}
	}
	f.setLocked(m)
	return nil
}

func (f *FakeDesktop) RestoreMode() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.orig != (Mode{}) {
		f.setLocked(f.orig)
		f.orig = Mode{}
	}
	return nil
}

// setLocked ändert den Hauptbildschirm; ein zweiter Monitor bleibt rechts daneben.
func (f *FakeDesktop) setLocked(m Mode) {
	extra := f.W - f.PW
	f.PW, f.PH, f.W, f.H = m.W, m.H, m.W+extra, m.H
	f.x, f.y = min(f.x, f.W-1), min(f.y, f.H-1)
	f.log("mode %dx%d", m.W, m.H)
}

func (f *FakeDesktop) MouseMovePrimary(x, y int) { f.MouseMove(x, y) }

func (f *FakeDesktop) log(format string, a ...any) {
	f.Events = append(f.Events, fmt.Sprintf(format, a...))
	if len(f.Events) > 10000 {
		f.Events = f.Events[5000:]
	}
}

func (f *FakeDesktop) Capture() (*image.RGBA, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	img := image.NewRGBA(image.Rect(0, 0, f.W, f.H))
	bg := color.RGBA{30, 60, 110, 255}
	for i := 0; i < len(img.Pix); i += 4 {
		img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = bg.R, bg.G, bg.B, 255
	}
	// Taskleiste
	fill(img, 0, f.H-40, f.W, f.H, color.RGBA{20, 20, 20, 255})
	// gedrückte Maustasten als Felder oben links
	for i, down := range f.buttons {
		c := color.RGBA{60, 60, 60, 255}
		if down {
			c = color.RGBA{250, 200, 60, 255}
		}
		fill(img, 10+i*30, 10, 34+i*30, 34, c)
	}
	return img, nil
}

// fakeArrow: weißes Dreieck mit schwarzem Rand.
var fakeArrow = func() *CursorShape {
	img := image.NewNRGBA(image.Rect(0, 0, 32, 32))
	for y := range 18 {
		for x := 0; x <= y/2+1; x++ {
			c := color.NRGBA{255, 255, 255, 255}
			if x == 0 || x == y/2+1 || y == 17 {
				c = color.NRGBA{0, 0, 0, 255}
			}
			img.SetNRGBA(x, y, c)
		}
	}
	return newShape(img, 0, 0)
}()

func (f *FakeDesktop) Cursor() (Cursor, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return Cursor{X: f.x, Y: f.y, Shape: fakeArrow}, nil
}

func fill(img *image.RGBA, x0, y0, x1, y1 int, c color.RGBA) {
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			img.SetRGBA(x, y, c)
		}
	}
}

func (f *FakeDesktop) MouseMove(x, y int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.x, f.y = x, y
	f.log("move %d,%d", x, y)
}

func (f *FakeDesktop) MouseButton(b int, down bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if b >= 0 && b < 3 {
		f.buttons[b] = down
	}
	f.log("btn %d %v", b, down)
}

func (f *FakeDesktop) Wheel(dx, dy int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.log("wheel %d,%d", dx, dy)
}

func (f *FakeDesktop) Key(vk uint16, down bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.log("vk %02X %v", vk, down)
}

func (f *FakeDesktop) KeyScan(sc uint16, ext bool, down bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.log("sc %02X ext=%v %v", sc, ext, down)
}

func (f *FakeDesktop) Unicode(r rune) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.typed.WriteRune(r)
	f.log("char %q", r)
}

func (f *FakeDesktop) SecureAttention() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.log("CAD")
	return nil
}

// Snapshot liefert eine Kopie des Ereignisprotokolls (für Tests und /re/_events im Testmodus).
func (f *FakeDesktop) Snapshot() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string{}, f.Events...)
}

// SetSecure simuliert Sperrbildschirm/UAC (Tests).
func (f *FakeDesktop) SetSecure(on bool) { f.secure.Store(on) }

// SetAway simuliert eine Sitzung, die per Remotedesktop belegt ist (Tests). Am Gerät ist der Bildschirm dann kleiner.
func (f *FakeDesktop) SetAway(on bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.away.Store(on)
	f.W, f.H, f.PW, f.PH = 1280, 800, 1280, 800
	if on {
		f.W, f.H, f.PW, f.PH = 1024, 768, 1024, 768
	}
}

func (f *FakeDesktop) Away() bool { return f.away.Load() }
func (f *FakeDesktop) Blocked() string {
	if f.secure.Load() {
		return "gone"
	}
	return ""
}

// ServeFake bedient den Broker-Socket mit dem nachgebildeten Desktop.
func ServeFake(ln net.Listener, d Desktop, yield func() ([]byte, error)) error {
	return serveSecure(ln, fakeShortcut{d.(*FakeDesktop)}, secureEnv{session: func() uint32 { return 1 }, sas: d.SecureAttention, yield: yield})
}

type fakeShortcut struct{ *FakeDesktop }

func (f fakeShortcut) Shortcut(a []KeyAction) error { return RunKeys(f.FakeDesktop, a) }

// SetPrompt simuliert eine Kennwortabfrage auf dem gesicherten Desktop (Tests).
func (f *FakeDesktop) SetPrompt(p CredentialPrompt) {
	f.mu.Lock()
	f.prompt = p
	f.mu.Unlock()
}

func (f *FakeDesktop) SecureActive() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.secure.Load() || f.prompt.Kind != ""
}

func (f *FakeDesktop) CredentialPrompt(string) (CredentialPrompt, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.prompt, nil
}

func (f *FakeDesktop) CredentialFill(account, password string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.prompt.Kind != "password" {
		return ErrNoPrompt
	}
	f.log("signin %s", account)
	f.prompt = CredentialPrompt{}
	return nil
}

func (f *FakeDesktop) SetGDI(only bool) { f.gdi.Store(only) }

func (f *FakeDesktop) CaptureMethod() string {
	if f.gdi.Load() {
		return "GDI"
	}
	return "DXGI"
}
