//go:build windows && (amd64 || arm64)

package desktop

import (
	"image"
	"net"

	"github.com/MikailGtheG/remotelyOxygen/internal/winsession"
)

// ServeSecure bedient den Broker-Socket, bis er geschlossen wird. Läuft als SYSTEM auf dem gesicherten Desktop.
func ServeSecure(ln net.Listener) error {
	SignIn = true
	d, err := New()
	if err != nil {
		return err
	}
	return serveSecure(ln, d.(*winDesktop), secureEnv{session: winsession.Current, sas: winsession.RequestSAS})
}

// secureDesktop: Bild und Eingaben über secureRoute, alles Übrige (Monitore, Auflösung) direkt am Desktop
// des Benutzers.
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
	return &secureDesktop{winDesktop: w, r: newSecureRoute(w, socket, winsession.Current)}
}

func (d *secureDesktop) SecureActive() bool                 { return d.r.SecureActive() }
func (d *secureDesktop) InputDesktopSecure() bool           { return d.r.InputDesktopSecure() }
func (d *secureDesktop) Capture() (*image.RGBA, error)      { return d.r.Capture() }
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
