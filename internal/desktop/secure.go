package desktop

// Gesicherter Desktop (Sperrbildschirm, UAC): Der Agent des Benutzers kommt dort nicht heran. Der Dienst hält
// deshalb in derselben Sitzung einen SYSTEM-Prozess auf diesem Desktop bereit (oxygen-agent.exe -secure), den
// Broker. Er nimmt Bild- und Eingabeaufträge über einen Unix-Socket entgegen. Der Socket liegt in einem Ordner,
// den nur SYSTEM und Administratoren öffnen dürfen: Ein Programm ohne erhöhte Rechte kann darüber also keine
// UAC-Abfrage bestätigen. Netzwerkzugang hat der Broker nicht.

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
	A, B     int
	Down, X  bool
	Acts     []KeyAction
	Account  string
	Password string
}

type secureResp struct {
	Err     string
	Session uint32
	W, H    int // Bildgröße, danach folgen W*H*4 Byte RGBA
	Prompt  CredentialPrompt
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

// secureRoute leitet Bild und Eingaben an den Broker um, solange der gesicherte Desktop aktiv ist.
type secureRoute struct {
	local         localDesktop
	view, in, ask secureLink // getrennt, damit weder Bilder noch Abfragen die Eingaben aufhalten
}

func newSecureRoute(d localDesktop, socket string, session func() uint32) *secureRoute {
	link := func() secureLink { return secureLink{path: socket, session: session} }
	return &secureRoute{local: d, view: link(), in: link(), ask: link()}
}

func (d *secureRoute) SecureActive() bool { return d.local.InputDesktopSecure() }

// InputDesktopSecure meldet nur noch, wenn der gesicherte Desktop nicht bedienbar ist.
func (d *secureRoute) InputDesktopSecure() bool { return d.SecureActive() && !d.in.ready() }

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

// Screens: Beide Desktops einer Sitzung haben dieselbe Größe.
func (d *secureRoute) Screens() (int, int, int, int) { return d.local.Screens() }
