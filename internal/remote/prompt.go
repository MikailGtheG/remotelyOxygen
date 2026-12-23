package remote

import (
	"encoding/json"
	"errors"
	"time"

	"github.com/MikailGtheG/remotelyOxygen/internal/desktop"
	"github.com/MikailGtheG/remotelyOxygen/internal/wsock"
)

// secureActive: Windows zeigt Anmeldung, Sperrbildschirm oder UAC-Abfrage, bedienbar oder nicht.
func (rm *Remote) secureActive() bool {
	if s, ok := rm.d.(desktop.Securer); ok {
		return s.SecureActive()
	}
	return rm.d.InputDesktopSecure()
}

// watchPrompt meldet dem Viewer Kennwortabfragen, damit er die Anmeldung mit dem eigenen Konto anbieten kann.
func (rm *Remote) watchPrompt(ws *wsock.Conn, account string, done <-chan struct{}) {
	p, ok := rm.d.(desktop.Prompter)
	if !ok {
		return
	}
	t := time.NewTicker(time.Second)
	defer t.Stop()
	var last desktop.CredentialPrompt
	for {
		select {
		case <-done:
			return
		case <-t.C:
		}
		var now desktop.CredentialPrompt
		if rm.secureActive() {
			var err error
			if now, err = p.CredentialPrompt(account); err != nil {
				continue // Anzeige im Wechsel: beim nächsten Takt erneut
			}
		}
		if now == last {
			continue
		}
		last = now
		b, _ := json.Marshal(map[string]any{"t": "cred", "prompt": now})
		if ws.WriteText(string(b)) != nil {
			return
		}
	}
}

// SignIn trägt Konto und Kennwort in die Windows-Abfrage ein. Das Kennwort wird nirgends gespeichert.
func (rm *Remote) SignIn(account, password string) error {
	p, ok := rm.d.(desktop.Prompter)
	if !ok {
		return errors.New("Anmelden wird auf diesem System nicht unterstützt")
	}
	if !rm.secureActive() {
		return desktop.ErrNoPrompt
	}
	rm.inMu.Lock() // keine Eingaben anderer Teilnehmer dazwischen
	defer rm.inMu.Unlock()
	return p.CredentialFill(account, password)
}
