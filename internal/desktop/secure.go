package desktop

// Gesicherter Desktop (Sperrbildschirm, UAC): Der Agent des Benutzers kommt dort nicht heran. Der Dienst hält
// deshalb in derselben Sitzung einen SYSTEM-Prozess auf diesem Desktop bereit (oxygen-agent.exe -secure), den
// Broker. Er nimmt Bild- und Eingabeaufträge über einen Unix-Socket entgegen. Der Socket liegt in einem Ordner,
// den nur SYSTEM und Administratoren öffnen dürfen: Ein Programm ohne erhöhte Rechte kann darüber also keine
// UAC-Abfrage bestätigen. Netzwerkzugang hat der Broker nicht.
//
// Der Broker läuft immer in der Konsolensitzung, also auf dem Bildschirm am Gerät. Verlässt die Sitzung des Benutzers
// das Gerät (Remotedesktop), zeigt Windows dort die Anmeldung. Der Agent bleibt erreichbar und leitet Bild und
// Eingaben so lange zum Broker, bis die Sitzung zurück ist.

import (
	"bufio"
	"encoding/gob"
	"errors"
	"fmt"
	"image"
	"io"
	"net"
	"sync"
	"time"
)

type secureReq struct {
	Op       string
	Known    uint64 // Zeigerform, die der Agent schon hat
	A, B     int
	Down, X  bool
	Acts     []KeyAction
	Account  string
	Password string
}

// screenInfo: Bildschirm am Gerät aus Sicht des Brokers.
type screenInfo struct {
	VW, VH, PW, PH int
	Monitors       []Monitor
	Secure         bool // Windows zeigt Anmeldung, Sperrbildschirm oder UAC, nicht den Desktop eines Benutzers
}

type secureResp struct {
	Err     string
	Session uint32
	W, H    int // Bildgröße, danach folgen W*H*4 Byte RGBA
	Prompt  CredentialPrompt
	Screen  screenInfo
	Cursor  Cursor
	Data    []byte
}

// localDesktop: was Broker und Umleitung vom eigentlichen Desktop brauchen.
type localDesktop interface {
	Desktop
	Prompter
	Shortcut([]KeyAction) error
}

// secureEnv: Sitzung und Strg+Alt+Entf der Plattform.
type secureEnv struct {
	session func() uint32
	sas     func() error
	current func() bool            // der Broker gehört noch zum Bildschirm am Gerät
	secure  func() bool            // siehe screenInfo.Secure
	yield   func() ([]byte, error) // Port an den Agenten des Benutzers abgeben (nur am Anmeldebildschirm)
}

func serveSecure(ln net.Listener, d localDesktop, env secureEnv) error {
	for {
		c, err := ln.Accept()
		if err != nil {
			return err
		}
		go serveSecureConn(d, env, c)
	}
}

func serveSecureConn(d localDesktop, env secureEnv, c net.Conn) {
	defer c.Close()
	dec, w := gob.NewDecoder(bufio.NewReader(c)), bufio.NewWriterSize(c, 1<<20)
	enc := gob.NewEncoder(w)
	for {
		var q secureReq
		if dec.Decode(&q) != nil {
			return
		}
		if env.current != nil && !env.current() { // Bildschirm hat gewechselt, der nächste Broker übernimmt
			return
		}
		r, pix := handleSecure(d, env, &q)
		if enc.Encode(r) != nil {
			return
		}
		if len(pix) > 0 {
			if _, err := w.Write(pix); err != nil {
				return
			}
		}
		if w.Flush() != nil {
			return
		}
	}
}

func handleSecure(d localDesktop, env secureEnv, q *secureReq) (r secureResp, pix []byte) {
	var err error
	switch q.Op {
	case "hello":
		r.Session = env.session()
	case "capture":
		var img *image.RGBA
		if img, err = d.Capture(); err == nil {
			r.W, r.H, pix = img.Rect.Dx(), img.Rect.Dy(), img.Pix
		}
	case "cursor":
		p, ok := d.(Pointer)
		if !ok {
			err = errNoPointer
			break
		}
		if r.Cursor, err = p.Cursor(); err == nil && r.Cursor.Shape != nil && r.Cursor.Shape.ID == q.Known {
			r.Cursor.Shape = &CursorShape{ID: q.Known} // Bild nicht noch einmal übertragen
		}
	case "move":
		d.MouseMove(q.A, q.B)
	case "moveprimary":
		d.MouseMovePrimary(q.A, q.B)
	case "button":
		d.MouseButton(q.A, q.Down)
	case "wheel":
		d.Wheel(q.A, q.B)
	case "key":
		d.Key(uint16(q.A), q.Down)
	case "scan":
		d.KeyScan(uint16(q.A), q.X, q.Down)
	case "rune":
		d.Unicode(rune(q.A))
	case "shortcut":
		err = d.Shortcut(q.Acts)
	case "sas":
		err = env.sas()
	case "screen":
		s := &r.Screen
		s.VW, s.VH, s.PW, s.PH = d.Screens()
		s.Monitors, s.Secure = Monitors(d), env.secure == nil || env.secure()
	case "yield":
		if env.yield == nil {
			err = errNoYield
		} else {
			r.Data, err = env.yield()
		}
	case "prompt":
		r.Prompt, err = d.CredentialPrompt(q.Account)
	case "fill":
		err = d.CredentialFill(q.Account, q.Password)
	default:
		err = errors.New("unbekannter Auftrag")
	}
	if err != nil {
		r.Err = err.Error()
	}
	return r, pix
}

// secureLink: eine Verbindung zum Broker mit Wiederaufbau.
type secureLink struct {
	path    string
	session func() uint32
	mu      sync.Mutex
	c       net.Conn
	dec     *gob.Decoder
	enc     *gob.Encoder
	br      *bufio.Reader
	next    time.Time
}

func (l *secureLink) drop() {
	if l.c != nil {
		l.c.Close()
		l.c = nil
	}
	l.next = time.Now().Add(time.Second)
}

func (l *secureLink) connectLocked() error {
	if l.c != nil {
		return nil
	}
	if time.Now().Before(l.next) {
		return errSecureGone
	}
	c, err := net.DialTimeout("unix", l.path, 2*time.Second)
	if err != nil {
		l.next = time.Now().Add(time.Second)
		return errSecureGone
	}
	l.c, l.br = c, bufio.NewReaderSize(c, 1<<20)
	l.dec, l.enc = gob.NewDecoder(l.br), gob.NewEncoder(c)
	r, _, err := l.roundLocked(secureReq{Op: "hello"}, 3*time.Second)
	if err == nil && r.Session != l.session() { // Broker gehört zu einer anderen Sitzung
		err = errSecureGone
	}
	if err != nil {
		l.drop()
	}
	return err
}

var errNoYield = errors.New("Dieser Prozess bedient den Port nicht")

// RequestYield bittet den Agenten am Anmeldebildschirm um Port und Sitzungen.
func RequestYield(socket string) ([]byte, error) {
	c, err := net.DialTimeout("unix", socket, 2*time.Second)
	if err != nil {
		return nil, err
	}
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(10 * time.Second))
	if err := gob.NewEncoder(c).Encode(secureReq{Op: "yield"}); err != nil {
		return nil, err
	}
	var r secureResp
	if err := gob.NewDecoder(c).Decode(&r); err != nil {
		return nil, err
	}
	if r.Err != "" {
		return nil, errors.New(r.Err)
	}
	return r.Data, nil
}

var errSecureGone = errors.New("Der Startdienst stellt den gesicherten Desktop nicht bereit")

func (l *secureLink) roundLocked(q secureReq, limit time.Duration) (secureResp, []byte, error) {
	_ = l.c.SetDeadline(time.Now().Add(limit))
	var r secureResp
	if err := l.enc.Encode(q); err != nil {
		return r, nil, err
	}
	if err := l.dec.Decode(&r); err != nil {
		return r, nil, err
	}
	if r.W <= 0 || r.H <= 0 {
		return r, nil, nil
	}
	if r.W > 1<<15 || r.H > 1<<15 {
		return r, nil, errors.New("ungültige Bildgröße")
	}
	pix := make([]byte, r.W*r.H*4)
	_, err := io.ReadFull(l.br, pix)
	return r, pix, err
}

func (l *secureLink) do(q secureReq, limit time.Duration) (secureResp, []byte, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if err := l.connectLocked(); err != nil {
		return secureResp{}, nil, err
	}
	r, pix, err := l.roundLocked(q, limit)
	if err != nil {
		l.drop()
		return r, nil, fmt.Errorf("gesicherter Desktop: %w", err)
	}
	if r.Err != "" {
		return r, nil, errors.New(r.Err)
	}
	return r, pix, nil
}

func (l *secureLink) ready() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.connectLocked() == nil
}

// secureRoute leitet Bild und Eingaben an den Broker um, solange der gesicherte Desktop aktiv ist oder die Sitzung
// des Benutzers nicht am Gerät läuft.
type secureRoute struct {
	local         localDesktop
	home          func() bool // die Sitzung dieses Agenten ist am Gerät
	view, in, ask secureLink  // getrennt, damit weder Bilder noch Abfragen die Eingaben aufhalten
	cur           secureLink  // Mauszeiger

	mu     sync.Mutex
	screen screenInfo
	at     time.Time
	shape  *CursorShape // letzte Zeigerform des Brokers
}

// session: Sitzung, die gerade am Gerät ist. Nur deren Broker wird benutzt.
func newSecureRoute(d localDesktop, socket string, session func() uint32, home func() bool) *secureRoute {
	link := func() secureLink { return secureLink{path: socket, session: session} }
	return &secureRoute{local: d, home: home, view: link(), in: link(), ask: link(), cur: link()}
}

func (d *secureRoute) Away() bool { return !d.home() }

func (d *secureRoute) SecureActive() bool { return d.Away() || d.local.InputDesktopSecure() }

func (d *secureRoute) Blocked() string {
	if !d.SecureActive() {
		return ""
	}
	if !d.in.ready() {
		return "gone"
	}
	if s, ok := d.remoteScreen(); d.Away() && ok && !s.Secure {
		return "other"
	}
	return ""
}

// InputDesktopSecure meldet nur noch, wenn der Bildschirm am Gerät nicht bedienbar ist.
func (d *secureRoute) InputDesktopSecure() bool { return d.Blocked() != "" }

// remoteScreen: Maße beim Broker, höchstens eine halbe Sekunde alt. Beim Wechsel zwischen zwei Brokern
// gelten die letzten bekannten weiter.
func (d *secureRoute) remoteScreen() (screenInfo, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if time.Since(d.at) > 500*time.Millisecond {
		if r, _, err := d.in.do(secureReq{Op: "screen"}, 3*time.Second); err == nil {
			d.screen, d.at = r.Screen, time.Now()
		}
	}
	return d.screen, d.screen.VW > 0
}

func (d *secureRoute) Monitors() []Monitor {
	if d.Away() {
		if s, ok := d.remoteScreen(); ok {
			return s.Monitors
		}
	}
	return Monitors(d.local)
}

func (d *secureRoute) send(q secureReq) error {
	_, _, err := d.in.do(q, 5*time.Second)
	return err
}

func (d *secureRoute) Capture() (*image.RGBA, error) {
	if !d.SecureActive() {
		return d.local.Capture()
	}
	r, pix, err := d.view.do(secureReq{Op: "capture"}, 10*time.Second)
	if err != nil {
		return nil, err
	}
	return &image.RGBA{Pix: pix, Stride: r.W * 4, Rect: image.Rect(0, 0, r.W, r.H)}, nil
}

var errNoPointer = errors.New("Mauszeiger nicht getrennt lesbar")

func (d *secureRoute) Cursor() (Cursor, error) {
	if !d.SecureActive() {
		if p, ok := d.local.(Pointer); ok {
			return p.Cursor()
		}
		return Cursor{}, errNoPointer
	}
	d.mu.Lock()
	known := d.shape
	d.mu.Unlock()
	q := secureReq{Op: "cursor"}
	if known != nil {
		q.Known = known.ID
	}
	r, _, err := d.cur.do(q, 2*time.Second)
	if err != nil {
		return Cursor{}, err
	}
	c := r.Cursor
	switch {
	case c.Shape == nil:
	case c.Shape.Img != nil:
		d.mu.Lock()
		d.shape = c.Shape
		d.mu.Unlock()
	case known != nil && c.Shape.ID == known.ID:
		c.Shape = known
	default:
		c.Shape = nil
	}
	return c, nil
}

func (d *secureRoute) MouseMove(x, y int) {
	if d.SecureActive() {
		_ = d.send(secureReq{Op: "move", A: x, B: y})
		return
	}
	d.local.MouseMove(x, y)
}

func (d *secureRoute) MouseMovePrimary(x, y int) {
	if d.SecureActive() {
		_ = d.send(secureReq{Op: "moveprimary", A: x, B: y})
		return
	}
	d.local.MouseMovePrimary(x, y)
}

func (d *secureRoute) MouseButton(btn int, down bool) {
	if d.SecureActive() {
		_ = d.send(secureReq{Op: "button", A: btn, Down: down})
		return
	}
	d.local.MouseButton(btn, down)
}

func (d *secureRoute) Wheel(dx, dy int) {
	if d.SecureActive() {
		_ = d.send(secureReq{Op: "wheel", A: dx, B: dy})
		return
	}
	d.local.Wheel(dx, dy)
}

func (d *secureRoute) Key(vk uint16, down bool) {
	if d.SecureActive() {
		_ = d.send(secureReq{Op: "key", A: int(vk), Down: down})
		return
	}
	d.local.Key(vk, down)
}

func (d *secureRoute) KeyScan(sc uint16, ext bool, down bool) {
	if d.SecureActive() {
		_ = d.send(secureReq{Op: "scan", A: int(sc), X: ext, Down: down})
		return
	}
	d.local.KeyScan(sc, ext, down)
}

func (d *secureRoute) Unicode(r rune) {
	if d.SecureActive() {
		_ = d.send(secureReq{Op: "rune", A: int(r)})
		return
	}
	d.local.Unicode(r)
}

func (d *secureRoute) Shortcut(actions []KeyAction) error {
	for _, a := range actions {
		if a.CAD {
			return d.SecureAttention()
		}
	}
	if d.SecureActive() {
		return d.send(secureReq{Op: "shortcut", Acts: actions})
	}
	return d.local.Shortcut(actions)
}

// SecureAttention: Der Dienst löst Strg+Alt+Entf aus, ohne dass dafür eine Richtlinie gesetzt sein muss.
func (d *secureRoute) SecureAttention() error {
	if d.in.ready() {
		return d.send(secureReq{Op: "sas"})
	}
	return d.local.SecureAttention()
}

func (d *secureRoute) CredentialPrompt(account string) (CredentialPrompt, error) {
	if !d.SecureActive() {
		return CredentialPrompt{}, nil
	}
	r, _, err := d.ask.do(secureReq{Op: "prompt", Account: account}, 5*time.Second)
	return r.Prompt, err
}

func (d *secureRoute) CredentialFill(account, password string) error {
	if !d.SecureActive() {
		return ErrNoPrompt
	}
	_, _, err := d.ask.do(secureReq{Op: "fill", Account: account, Password: password}, 20*time.Second)
	return err
}

// Screens: Beide Desktops einer Sitzung haben dieselbe Größe, zwei Sitzungen nicht.
func (d *secureRoute) Screens() (int, int, int, int) {
	if d.Away() {
		if s, ok := d.remoteScreen(); ok {
			return s.VW, s.VH, s.PW, s.PH
		}
	}
	return d.local.Screens()
}
