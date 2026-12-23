//go:build windows && (amd64 || arm64)

package desktop

import (
	"errors"
	"image"
	"net"

	"github.com/MikailGtheG/remotelyOxygen/internal/winsession"
)

// ServeSecure bedient den Broker-Socket, bis er geschlossen wird. Läuft als SYSTEM auf dem gesicherten Desktop.
// yield (nur am Anmeldebildschirm) gibt den Port an den Agenten des Benutzers ab.
func ServeSecure(ln net.Listener, yield func() ([]byte, error)) error {
	SignIn = true
	d, err := New()
	if err != nil {
		return err
	}
	return serveSecure(ln, d.(*winDesktop), secureEnv{session: winsession.Current, sas: winsession.RequestSAS,
		current: winsession.OnConsole, secure: func() bool { return inputDesktop() != "Default" }, yield: yield})
}

// secureDesktop: Bild, Eingaben und Monitore über secureRoute, Auflösung und virtueller Monitor direkt am Desktop
// des Benutzers und nur, solange dessen Sitzung am Gerät ist.
type secureDesktop struct {
	*winDesktop
	r *secureRoute
}

// WithSecure ergänzt d um den gesicherten Desktop über den Socket des Brokers.
func WithSecure(d Desktop, socket string) Desktop {
	w, ok := d.(*winDesktop)
	if !ok || socket == "" {
		return d
	}
	return &secureDesktop{winDesktop: w, r: newSecureRoute(w, socket, winsession.Console, winsession.OnConsole)}
}

var errAway = errors.New("Erst möglich, wenn die Windows-Sitzung wieder am Rechner geöffnet ist")

func (d *secureDesktop) Away() bool                    { return d.r.Away() }
func (d *secureDesktop) Blocked() string               { return d.r.Blocked() }
func (d *secureDesktop) Screens() (int, int, int, int) { return d.r.Screens() }
func (d *secureDesktop) Monitors() []Monitor           { return d.r.Monitors() }
func (d *secureDesktop) SecureActive() bool            { return d.r.SecureActive() }
func (d *secureDesktop) InputDesktopSecure() bool      { return d.r.InputDesktopSecure() }
func (d *secureDesktop) Capture() (*image.RGBA, error) { return d.r.Capture() }
func (d *secureDesktop) SetGDI(only bool) {
	if s, ok := d.r.local.(CaptureSelector); ok {
		s.SetGDI(only)
	}
}
func (d *secureDesktop) CaptureMethod() string {
	if s, ok := d.r.local.(CaptureSelector); ok {
		return s.CaptureMethod()
	}
	return ""
}
func (d *secureDesktop) Cursor() (Cursor, error)            { return d.r.Cursor() }
func (d *secureDesktop) MouseMove(x, y int)                 { d.r.MouseMove(x, y) }
func (d *secureDesktop) MouseMovePrimary(x, y int)          { d.r.MouseMovePrimary(x, y) }
func (d *secureDesktop) MouseButton(btn int, down bool)     { d.r.MouseButton(btn, down) }
func (d *secureDesktop) Wheel(dx, dy int)                   { d.r.Wheel(dx, dy) }
func (d *secureDesktop) Key(vk uint16, down bool)           { d.r.Key(vk, down) }
func (d *secureDesktop) KeyScan(sc uint16, ext, down bool)  { d.r.KeyScan(sc, ext, down) }
func (d *secureDesktop) Unicode(r rune)                     { d.r.Unicode(r) }
func (d *secureDesktop) Shortcut(actions []KeyAction) error { return d.r.Shortcut(actions) }
func (d *secureDesktop) SecureAttention() error             { return d.r.SecureAttention() }
func (d *secureDesktop) CredentialPrompt(account string) (CredentialPrompt, error) {
	return d.r.CredentialPrompt(account)
}
func (d *secureDesktop) CredentialFill(account, password string) error {
	return d.r.CredentialFill(account, password)
}

func (d *secureDesktop) Modes() (Mode, []Mode, error) {
	if d.r.Away() {
		return Mode{}, nil, errAway
	}
	return d.winDesktop.Modes()
}

func (d *secureDesktop) SetMode(m Mode) error {
	if d.r.Away() {
		return errAway
	}
	return d.winDesktop.SetMode(m)
}

func (d *secureDesktop) Display(name string) Moder {
	if d.r.Away() {
		return awayModes{}
	}
	return d.winDesktop.Display(name)
}

func (d *secureDesktop) ExtendTopology() {
	if !d.r.Away() {
		d.winDesktop.ExtendTopology()
	}
}

func (d *secureDesktop) ExtendVirtual() {
	if !d.r.Away() {
		d.winDesktop.ExtendVirtual()
	}
}

type awayModes struct{}

func (awayModes) Modes() (Mode, []Mode, error) { return Mode{}, nil, errAway }
func (awayModes) SetMode(Mode) error           { return errAway }
func (awayModes) RestoreMode() error           { return nil } // mit dem Wechsel gilt ohnehin die Windows-Einstellung
