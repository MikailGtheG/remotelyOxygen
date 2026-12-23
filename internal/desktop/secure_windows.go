//go:build windows && (amd64 || arm64)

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

	"github.com/MikailGtheG/remotelyOxygen/internal/winsession"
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

// ServeSecure bedient den Broker-Socket, bis er geschlossen wird.
func ServeSecure(ln net.Listener) error {
	SignIn = true
	dd, err := New()
	if err != nil {
		return err
	}
	d := dd.(*winDesktop)
	for {
		c, err := ln.Accept()
		if err != nil {
			return err
		}
		go serveSecureConn(d, c)
	}
}

func serveSecureConn(d *winDesktop, c net.Conn) {
	defer c.Close()
	dec, w := gob.NewDecoder(bufio.NewReader(c)), bufio.NewWriterSize(c, 1<<20)
	enc := gob.NewEncoder(w)
	for {
		var q secureReq
		if dec.Decode(&q) != nil {
			return
		}
		r, pix := handleSecure(d, &q)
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

func handleSecure(d *winDesktop, q *secureReq) (r secureResp, pix []byte) {
	var err error
	switch q.Op {
	case "hello":
		r.Session = winsession.Current()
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
		err = winsession.RequestSAS()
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
	path string
	mu   sync.Mutex
	c    net.Conn
	dec  *gob.Decoder
	enc  *gob.Encoder
	br   *bufio.Reader
	next time.Time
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
	if err == nil && r.Session != winsession.Current() { // Broker gehört zu einer anderen Sitzung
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

// secureDesktop leitet Bild und Eingaben an den Broker um, solange der gesicherte Desktop aktiv ist.
// Alles Übrige (Monitore, Auflösung) bleibt beim Desktop des Benutzers.
type secureDesktop struct {
	*winDesktop
	view, in, ask secureLink // getrennt, damit weder Bilder noch Abfragen die Eingaben aufhalten
}

// WithSecure ergänzt d um den gesicherten Desktop über den Socket des Brokers.
func WithSecure(d Desktop, socket string) Desktop {
	w, ok := d.(*winDesktop)
	if !ok || socket == "" {
		return d
	}
	return &secureDesktop{winDesktop: w, view: secureLink{path: socket}, in: secureLink{path: socket}, ask: secureLink{path: socket}}
}

func (d *secureDesktop) SecureActive() bool { return d.winDesktop.InputDesktopSecure() }

// InputDesktopSecure meldet nur noch, wenn der gesicherte Desktop nicht bedienbar ist.
func (d *secureDesktop) InputDesktopSecure() bool { return d.SecureActive() && !d.in.ready() }

func (d *secureDesktop) send(q secureReq) error {
	_, _, err := d.in.do(q, 5*time.Second)
	return err
}

func (d *secureDesktop) Capture() (*image.RGBA, error) {
	if !d.SecureActive() {
		return d.winDesktop.Capture()
	}
	r, pix, err := d.view.do(secureReq{Op: "capture"}, 10*time.Second)
	if err != nil {
		return nil, err
	}
	return &image.RGBA{Pix: pix, Stride: r.W * 4, Rect: image.Rect(0, 0, r.W, r.H)}, nil
}

func (d *secureDesktop) MouseMove(x, y int) {
	if d.SecureActive() {
		_ = d.send(secureReq{Op: "move", A: x, B: y})
		return
	}
	d.winDesktop.MouseMove(x, y)
}

func (d *secureDesktop) MouseMovePrimary(x, y int) {
	if d.SecureActive() {
		_ = d.send(secureReq{Op: "moveprimary", A: x, B: y})
		return
	}
	d.winDesktop.MouseMovePrimary(x, y)
}

func (d *secureDesktop) MouseButton(btn int, down bool) {
	if d.SecureActive() {
		_ = d.send(secureReq{Op: "button", A: btn, Down: down})
		return
	}
	d.winDesktop.MouseButton(btn, down)
}

func (d *secureDesktop) Wheel(dx, dy int) {
	if d.SecureActive() {
		_ = d.send(secureReq{Op: "wheel", A: dx, B: dy})
		return
	}
	d.winDesktop.Wheel(dx, dy)
}

func (d *secureDesktop) Key(vk uint16, down bool) {
	if d.SecureActive() {
		_ = d.send(secureReq{Op: "key", A: int(vk), Down: down})
		return
	}
	d.winDesktop.Key(vk, down)
}

func (d *secureDesktop) KeyScan(sc uint16, ext bool, down bool) {
	if d.SecureActive() {
		_ = d.send(secureReq{Op: "scan", A: int(sc), X: ext, Down: down})
		return
	}
	d.winDesktop.KeyScan(sc, ext, down)
}

func (d *secureDesktop) Unicode(r rune) {
	if d.SecureActive() {
		_ = d.send(secureReq{Op: "rune", A: int(r)})
		return
	}
	d.winDesktop.Unicode(r)
}

func (d *secureDesktop) Shortcut(actions []KeyAction) error {
	for _, a := range actions {
		if a.CAD {
			return d.SecureAttention()
		}
	}
	if d.SecureActive() {
		return d.send(secureReq{Op: "shortcut", Acts: actions})
	}
	return d.winDesktop.Shortcut(actions)
}

// SecureAttention: Der Dienst löst Strg+Alt+Entf aus, ohne dass dafür eine Richtlinie gesetzt sein muss.
func (d *secureDesktop) SecureAttention() error {
	if d.in.ready() {
		return d.send(secureReq{Op: "sas"})
	}
	return d.winDesktop.SecureAttention()
}

func (d *secureDesktop) CredentialPrompt(account string) (CredentialPrompt, error) {
	if !d.SecureActive() {
		return CredentialPrompt{}, nil
	}
	r, _, err := d.ask.do(secureReq{Op: "prompt", Account: account}, 5*time.Second)
	return r.Prompt, err
}

func (d *secureDesktop) CredentialFill(account, password string) error {
	if !d.SecureActive() {
		return ErrNoPrompt
	}
	_, _, err := d.ask.do(secureReq{Op: "fill", Account: account, Password: password}, 20*time.Second)
	return err
}
