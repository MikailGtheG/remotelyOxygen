//go:build windows && (amd64 || arm64)

package desktop

import (
	"errors"
	"fmt"
	"log"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/MikailGtheG/remotelyOxygen/internal/winsession"
)

// Beide Funktionen laufen nur im SYSTEM-Prozess auf dem gesicherten Desktop (Anmeldebildschirm oder Broker).

func promptNames(account string) []string {
	host, _ := os.Hostname()
	return accountNames(account, host, winsession.FullName(account))
}

// lockedForOther: Die Sitzung ist gesperrt und gehört einem anderen Konto. Ein Kennwort würde dort nur
// einen Fehlversuch auslösen.
func lockedForOther(v promptView, account string) bool {
	owner := winsession.ConsoleUser()
	return !v.uac && v.user < 0 && owner != "" && !strings.EqualFold(owner, account)
}

func (d *winDesktop) CredentialPrompt(account string) (CredentialPrompt, error) {
	var p CredentialPrompt
	if !SignIn {
		return p, ErrNoPrompt
	}
	err := withUI(8*time.Second, func(s *uiSession) error {
		if err := s.load(); err != nil {
			return err
		}
		notePrompt(s.list)
		v := analysePrompt(s.list, promptNames(account))
		p.Kind, p.UAC = v.kind, v.uac
		own := !v.uac && strings.EqualFold(winsession.ConsoleUser(), account)
		p.Ready = v.kind == "password" && !lockedForOther(v, account) && (v.user >= 0 || v.match || v.tile >= 0 || own)
		return nil
	})
	if err != nil {
		noteLine("Anmeldemaske: " + err.Error())
	}
	return p, err
}

var promptNote struct {
	sync.Mutex
	last string
}

// noteLine protokolliert nur Änderungen: Abgefragt wird jede Sekunde.
func noteLine(s string) {
	promptNote.Lock()
	defer promptNote.Unlock()
	if s != promptNote.last {
		promptNote.last = s
		log.Print(s)
	}
}

// notePrompt hält fest, was die UI-Automatisierung sieht: Programme, Arten und Zahl der Elemente, keine Namen.
func notePrompt(list []uiElement) {
	n, pw, state := map[string]int{}, 0, ""
	for _, e := range list {
		n[fmt.Sprintf("%s:%d", e.process, e.kind)]++
		if e.password {
			pw++
			state += " [" + e.state + "]"
		}
	}
	noteLine(fmt.Sprintf("Anmeldemaske: %d Elemente, %d Kennwortfelder%s, %v", len(list), pw, state, n))
}

func (d *winDesktop) CredentialFill(account, password string) error {
	if !SignIn {
		return ErrNoPrompt
	}
	names := promptNames(account)
	return withUI(15*time.Second, func(s *uiSession) error {
		view := func() (promptView, error) {
			if err := s.load(); err != nil {
				return promptView{}, err
			}
			v := analysePrompt(s.list, names)
			switch {
			case v.kind == "":
				return v, ErrNoPrompt
			case v.kind == "pin":
				return v, ErrPINPrompt
			case lockedForOther(v, account):
				return v, ErrOtherPrompt
			}
			return v, nil
		}
		v, err := view()
		if err != nil {
			return err
		}
		own := !v.uac && strings.EqualFold(winsession.ConsoleUser(), account)
		if v.user < 0 && !v.match && !own {
			if v.tile < 0 {
				return ErrOtherPrompt
			}
			// Kachel des Kontos auswählen, dann muss die Abfrage diesem Konto gelten
			d.geometry()
			d.MouseMove(s.list[v.tile].x-d.vx, s.list[v.tile].y-d.vy)
			d.MouseButton(0, true)
			d.MouseButton(0, false)
			time.Sleep(1500 * time.Millisecond)
			if v, err = view(); err != nil {
				return err
			}
			if !v.match && v.user < 0 {
				return ErrOtherPrompt
			}
		}
		write := func(text string) {
			d.Key(VKControl, true)
			d.Key('A', true)
			d.Key('A', false)
			d.Key(VKControl, false)
			for _, r := range text {
				d.Unicode(r)
			}
		}
		if v.user >= 0 {
			if err := s.items[v.user].call(elSetFocus); err != nil {
				return err
			}
			time.Sleep(150 * time.Millisecond)
			if s.focusedPassword() { // nie einen Kontonamen ins falsche Feld schreiben
				return errors.New("Das Feld für den Benutzernamen nimmt keine Eingabe an")
			}
			// Die Tastendrücke wirken verzögert. Erst weitergehen, wenn der Name vollständig im Feld steht, sonst
			// landet sein Ende im Kennwortfeld.
			for try := 0; ; try++ {
				write(account)
				end := time.Now().Add(2 * time.Second)
				for s.items[v.user].value() != account && time.Now().Before(end) {
					time.Sleep(30 * time.Millisecond)
				}
				if s.items[v.user].value() == account {
					break
				}
				if try == 1 {
					return errors.New("Windows hat den Benutzernamen nicht vollständig übernommen")
				}
			}
		}
		if err := s.items[v.password].call(elSetFocus); err != nil {
			return err
		}
		time.Sleep(150 * time.Millisecond)
		if !s.focusedPassword() { // letzte Prüfung unmittelbar vor dem Tippen
			return ErrNoPrompt
		}
		write(password)
		d.Key(0x0D, true)
		d.Key(0x0D, false)
		go noteResult() // nicht abwarten: Mit der Anmeldung endet dieser Prozess, die Antwort muss vorher hinaus
		return nil
	})
}

// noteResult hält fest, was Windows nach dem Bestätigen zeigt. Bei einer Ablehnung ist das der Grund.
func noteResult() {
	time.Sleep(1500 * time.Millisecond)
	_ = withUI(5*time.Second, func(s *uiSession) error {
		if err := s.load(); err != nil {
			return err
		}
		var said []string
		for _, e := range s.list {
			if e.usable && e.kind == uiText && e.name != "" && promptHosts[strings.ToLower(e.process)] {
				said = append(said, e.name)
			}
		}
		log.Printf("Nach der Anmeldung zeigt Windows: %q", said)
		return nil
	})
}
