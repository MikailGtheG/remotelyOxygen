package desktop

import (
	"errors"
	"strings"
)

// CredentialPrompt beschreibt eine Kennwortabfrage auf dem gesicherten Desktop (Anmeldung, Sperrbildschirm,
// Benutzerkontensteuerung) aus Sicht eines bestimmten Kontos.
type CredentialPrompt struct {
	Kind  string `json:"kind"`          // "" = keine Abfrage, "password", "pin"
	UAC   bool   `json:"uac,omitempty"` // Benutzerkontensteuerung statt Anmeldung
	Ready bool   `json:"ready"`         // das Konto passt zur Abfrage und lässt sich eintragen
}

// Prompter ist optional: Desktops, die Kennwortabfragen erkennen und ausfüllen können.
type Prompter interface {
	CredentialPrompt(account string) (CredentialPrompt, error)
	// CredentialFill trägt Konto und Kennwort ein und bestätigt. Ohne erkanntes Kennwortfeld wird nichts getippt.
	CredentialFill(account, password string) error
}

// Securer ist optional: true, solange Windows den gesicherten Desktop zeigt – auch wenn er bedienbar ist.
// Gäste dürfen dort nichts eingeben (sie könnten sonst UAC-Abfragen bestätigen).
type Securer interface{ SecureActive() bool }

// Router ist optional: Desktops, die immer dem Bildschirm am Gerät folgen, auch wenn die Sitzung des Benutzers
// woanders läuft (Remotedesktop) oder Windows den gesicherten Desktop zeigt.
type Router interface {
	// Away: Die Sitzung des Benutzers ist gerade nicht am Gerät. Gezeigt wird dann, was am Gerät zu sehen ist.
	Away() bool
	// Blocked: warum gerade keine Eingaben möglich sind. "" = möglich, "gone" = Startdienst nicht erreichbar,
	// "other" = am Gerät arbeitet ein anderes Konto.
	Blocked() string
}

var (
	ErrNoPrompt    = errors.New("Windows zeigt gerade keine Kennwortabfrage")
	ErrPINPrompt   = errors.New("Windows fragt nach der PIN. Bitte unter „Anmeldeoptionen“ das Kennwort wählen")
	ErrOtherPrompt = errors.New("Die Abfrage gilt einem anderen Konto")
)

// UIA-Steuerelementtypen
const (
	uiButton   = 50000
	uiEdit     = 50004
	uiListItem = 50007
	uiText     = 50020
)

// uiElement: Ausschnitt eines Elements der Windows-UI-Automatisierung.
type uiElement struct {
	name, id string
	kind     int
	password bool
	usable   bool // eingeschaltet und sichtbar
	process  string
	x, y     int    // Mittelpunkt auf dem Bildschirm
	state    string // Einzelwerte zu usable, nur fürs Protokoll
}

// promptView: ausgewertete Kennwortabfrage. Felder sind Indizes in die Elementliste, -1 = nicht vorhanden.
type promptView struct {
	kind                 string
	uac                  bool
	password, user, tile int
	match                bool // angezeigtes Konto ist das gesuchte
}

// promptHosts: nur diese Windows-Programme zeigen echte Abfragen auf dem gesicherten Desktop.
var promptHosts = map[string]bool{"logonui.exe": true, "consent.exe": true, "credentialuibroker.exe": true}

// analysePrompt sucht die Kennwortabfrage. names: Schreibweisen des gewünschten Kontos (siehe accountNames).
func analysePrompt(list []uiElement, names []string) promptView {
	v := promptView{password: -1, user: -1, tile: -1}
	is := func(s string) bool {
		s = strings.TrimSpace(s)
		for _, n := range names {
			if n != "" && strings.EqualFold(s, n) {
				return true
			}
		}
		return false
	}
	for i, e := range list {
		if e.usable && e.password && promptHosts[strings.ToLower(e.process)] {
			v.password, v.kind = i, "password"
			v.uac = !strings.EqualFold(e.process, "LogonUI.exe")
			if strings.Contains(strings.ToUpper(e.name), "PIN") || strings.Contains(strings.ToUpper(e.id), "PIN") {
				v.kind = "pin"
			}
			break
		}
	}
	if v.password < 0 {
		return v
	}
	for i, e := range list {
		if !e.usable || !strings.EqualFold(e.process, list[v.password].process) {
			continue
		}
		switch e.kind {
		case uiEdit:
			if !e.password && v.user < 0 {
				v.user = i
			}
		case uiText:
			v.match = v.match || is(e.name)
		case uiListItem, uiButton:
			if v.tile < 0 && is(e.name) {
				v.tile = i
			}
		}
	}
	return v
}

// accountNames: So kann Windows das Konto PC\anna anzeigen.
func accountNames(account, host, fullName string) []string {
	out := []string{account, fullName}
	if dom, user, ok := strings.Cut(account, `\`); ok {
		out = append(out, user)
		if strings.EqualFold(dom, host) {
			out = append(out, `.\`+user)
		}
	}
	return out
}
