package desktop

import (
	"errors"
	"image"
	"net"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// recDesktop zeichnet Eingaben auf.
type recDesktop struct {
	mu     sync.Mutex
	name   string
	ev     []string
	secure bool
	w, h   int
	prompt CredentialPrompt
}

func (d *recDesktop) add(s string) { d.mu.Lock(); d.ev = append(d.ev, s); d.mu.Unlock() }
func (d *recDesktop) take() string {
	d.mu.Lock()
	defer d.mu.Unlock()
	s := strings.Join(d.ev, " ")
	d.ev = nil
	return s
}
func (d *recDesktop) Capture() (*image.RGBA, error) {
	img := image.NewRGBA(image.Rect(0, 0, 640, 360))
	for i := range img.Pix {
		img.Pix[i] = byte(i * len(d.name))
	}
	return img, nil
}
func (d *recDesktop) Cursor() (Cursor, error) {
	img := image.NewNRGBA(image.Rect(0, 0, 4, 4))
	img.Pix[0] = byte(len(d.name))
	return Cursor{X: d.w, Y: d.h, Shape: newShape(img, 1, 2)}, nil
}
func (d *recDesktop) MouseMove(x, y int)                { d.add("move") }
func (d *recDesktop) MouseMovePrimary(x, y int)         { d.add("primary") }
func (d *recDesktop) Screens() (int, int, int, int)     { return d.w, d.h, d.w, d.h }
func (d *recDesktop) MouseButton(b int, down bool)      { d.add("button") }
func (d *recDesktop) Wheel(dx, dy int)                  { d.add("wheel") }
func (d *recDesktop) Key(vk uint16, down bool)          { d.add("key") }
func (d *recDesktop) KeyScan(sc uint16, ext, down bool) { d.add("scan") }
func (d *recDesktop) Unicode(r rune)                    { d.add(string(r)) }
func (d *recDesktop) SecureAttention() error            { d.add("sas"); return nil }
func (d *recDesktop) InputDesktopSecure() bool          { d.mu.Lock(); defer d.mu.Unlock(); return d.secure }
func (d *recDesktop) Shortcut(a []KeyAction) error {
	d.add("shortcut")
	if len(a) == 2 {
		return errors.New("abgelehnt")
	}
	return nil
}
func (d *recDesktop) CredentialPrompt(a string) (CredentialPrompt, error) {
	d.add(a)
	return d.prompt, nil
}
func (d *recDesktop) CredentialFill(a, p string) error { d.add(a + "|" + p); return nil }

func use(d interface {
	Desktop
	Shortcut([]KeyAction) error
}) {
	d.MouseMove(1, 2)
	d.MouseMovePrimary(1, 2)
	d.MouseButton(0, true)
	d.Wheel(0, 120)
	d.Key(65, true)
	d.KeyScan(30, false, true)
	d.Unicode('ß')
	_ = d.Shortcut(make([]KeyAction, 4))
}

func TestSecureRoute(t *testing.T) {
	var away, valid, screenSecure atomic.Bool
	valid.Store(true)
	screenSecure.Store(true)
	const all = "move primary button wheel key scan ß shortcut"
	sock := filepath.Join(t.TempDir(), "s")
	user := &recDesktop{name: "u", w: 640, h: 360}
	system := &recDesktop{name: "system", w: 800, h: 600, prompt: CredentialPrompt{Kind: "password", Ready: true}}
	r := newSecureRoute(user, sock, func() uint32 { return 7 }, func() bool { return !away.Load() })

	use(r)
	if user.take() != all {
		t.Fatal("normaler Desktop nicht direkt bedient")
	}
	user.secure = true
	if !r.InputDesktopSecure() || !r.SecureActive() {
		t.Fatal("ohne Broker muss der gesicherte Desktop als gesperrt gelten")
	}
	if _, err := r.Capture(); err == nil {
		t.Fatal("Bild ohne Broker")
	}

	start := func(session uint32) net.Listener {
		ln, err := net.Listen("unix", sock)
		if err != nil {
			t.Fatal(err)
		}
		go func() {
			_ = serveSecure(ln, system, secureEnv{session: func() uint32 { return session }, sas: func() error { system.add("SAS"); return nil },
				current: valid.Load, secure: screenSecure.Load})
		}()
		return ln
	}
	wait := func(want bool) {
		t.Helper()
		for i := 0; i < 60; i++ {
			if r.InputDesktopSecure() == !want {
				return
			}
			time.Sleep(50 * time.Millisecond)
		}
		t.Fatalf("Broker bereit = %v nicht erreicht", want)
	}
	other := start(8) // Broker einer fremden Sitzung wird nicht benutzt
	time.Sleep(1200 * time.Millisecond)
	if !r.InputDesktopSecure() {
		t.Fatal("Broker einer anderen Sitzung akzeptiert")
	}
	other.Close()
	ln := start(7)
	defer ln.Close()
	wait(true)

	use(r)
	if got := system.take(); got != all || user.take() != "" {
		t.Fatalf("gesicherter Desktop: %q", got)
	}
	if err := r.Shortcut(make([]KeyAction, 2)); err == nil || err.Error() != "abgelehnt" {
		t.Fatalf("Fehler des Brokers verloren: %v", err)
	}
	wantCur, _ := system.Cursor()
	for range 3 { // ab dem zweiten Mal kommt nur noch die ID über den Socket
		c, err := r.Cursor()
		if err != nil || c.X != 800 || c.Shape == nil || c.Shape.Img == nil || c.Shape.ID != wantCur.Shape.ID || c.Shape.HotY != 2 {
			t.Fatalf("Zeiger des Brokers: %+v, %v", c, err)
		}
	}
	want, _ := system.Capture()
	for i := 0; i < 3; i++ {
		time.Sleep(10 * time.Millisecond)
		img, err := r.Capture()
		if i == 0 && err != nil { // Verbindung für Bilder wird erst nach der Wartezeit neu aufgebaut
			time.Sleep(1100 * time.Millisecond)
			img, err = r.Capture()
		}
		if err != nil || img.Rect != want.Rect || string(img.Pix) != string(want.Pix) {
			t.Fatalf("Bild %d verfälscht: %v", i, err)
		}
	}
	system.take()
	if err := r.SecureAttention(); err != nil || system.take() != "SAS" {
		t.Fatal("Strg+Alt+Entf nicht über den Dienst")
	}
	if p, err := r.CredentialPrompt(`PC\a`); err != nil || p.Kind != "password" || !p.Ready {
		t.Fatalf("Abfrage: %+v %v", p, err)
	}
	if err := r.CredentialFill(`PC\a`, "geheim"); err != nil || system.take() != `PC\a PC\a|geheim` {
		t.Fatal("Kennwort nicht beim Broker angekommen")
	}
	user.mu.Lock()
	user.secure = false
	user.mu.Unlock()
	if p, _ := r.CredentialPrompt(`PC\a`); p.Kind != "" {
		t.Fatal("Abfrage ohne gesicherten Desktop")
	}
	if err := r.CredentialFill(`PC\a`, "geheim"); err == nil || user.take()+system.take() != "" {
		t.Fatal("Kennwort ohne gesicherten Desktop weitergegeben")
	}

	// Sitzung per Remotedesktop belegt: Gezeigt und bedient wird der Bildschirm am Gerät
	away.Store(true)
	if !r.Away() || !r.SecureActive() || r.InputDesktopSecure() || r.Blocked() != "" {
		t.Fatalf("Remotedesktop: %q", r.Blocked())
	}
	if w, h, _, _ := r.Screens(); w != 800 || h != 600 {
		t.Fatalf("Maße der falschen Sitzung: %dx%d", w, h)
	}
	if m := r.Monitors(); len(m) != 1 || m[0].W != 800 {
		t.Fatalf("Monitore der falschen Sitzung: %+v", m)
	}
	use(r)
	if got := system.take(); got != all || user.take() != "" {
		t.Fatalf("Eingaben in der falschen Sitzung: %q", got)
	}
	screenSecure.Store(false) // anderes Konto arbeitet am Gerät
	time.Sleep(550 * time.Millisecond)
	if r.Blocked() != "other" || !r.InputDesktopSecure() {
		t.Fatalf("fremder Desktop: %q", r.Blocked())
	}
	valid.Store(false) // Bildschirm wechselt: Der alte Broker nimmt nichts mehr an
	r.MouseMove(1, 1)
	if system.take() != "" || r.Blocked() != "gone" {
		t.Fatal("alter Broker bedient weiter")
	}
	if w, _, _, _ := r.Screens(); w != 800 {
		t.Fatal("Maße gehen beim Wechsel verloren")
	}
	away.Store(false)
	if w, _, _, _ := r.Screens(); w != 640 || r.Blocked() != "" {
		t.Fatal("Rückkehr an das Gerät")
	}
}

func TestRequestYield(t *testing.T) {
	sock := filepath.Join(t.TempDir(), "s")
	if _, err := RequestYield(sock); err == nil {
		t.Fatal("Übergabe ohne Gegenstelle")
	}
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	env := secureEnv{session: func() uint32 { return 1 }}
	go func() { _ = serveSecure(ln, &recDesktop{}, env) }()
	if _, err := RequestYield(sock); err == nil || err.Error() != errNoYield.Error() {
		t.Fatalf("Broker ohne Port: %v", err)
	}
	ln2, err := net.Listen("unix", sock+"2")
	if err != nil {
		t.Fatal(err)
	}
	defer ln2.Close()
	env.yield = func() ([]byte, error) { return []byte("sitzungen"), nil }
	go func() { _ = serveSecure(ln2, &recDesktop{}, env) }()
	if b, err := RequestYield(sock + "2"); err != nil || string(b) != "sitzungen" {
		t.Fatalf("%q %v", b, err)
	}
}
