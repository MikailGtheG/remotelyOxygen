// Übernommen aus internal/desktop/keys.go (Go-1.10-kompatibel); Änderungen dort hier nachziehen.
package xp

import (
	"fmt"
	"strconv"
	"strings"
	"unicode"
)

// ------------------------------------------------------------------ Browser-Tastencode → Scancode
//
// Der Viewer schickt KeyboardEvent.code (physische Taste). Wir senden daraus PS/2-Scancodes
// (Set 1), damit Windows die Taste mit dem Tastaturlayout des entfernten Rechners übersetzt –
// genau wie bei einer echten Tastatur. So funktionieren ß, ü, AltGr-Zeichen usw. korrekt.

type ScanKey struct {
	SC  uint16
	Ext bool
}

var CodeToScan = func() map[string]ScanKey {
	m := map[string]ScanKey{
		"Escape": {0x01, false}, "Minus": {0x0C, false}, "Equal": {0x0D, false}, "Backspace": {0x0E, false},
		"Tab": {0x0F, false}, "BracketLeft": {0x1A, false}, "BracketRight": {0x1B, false}, "Enter": {0x1C, false},
		"ControlLeft": {0x1D, false}, "Semicolon": {0x27, false}, "Quote": {0x28, false}, "Backquote": {0x29, false},
		"ShiftLeft": {0x2A, false}, "Backslash": {0x2B, false}, "Comma": {0x33, false}, "Period": {0x34, false},
		"Slash": {0x35, false}, "ShiftRight": {0x36, false}, "NumpadMultiply": {0x37, false}, "AltLeft": {0x38, false},
		"Space": {0x39, false}, "CapsLock": {0x3A, false}, "NumLock": {0x45, false}, "ScrollLock": {0x46, false},
		"Numpad7": {0x47, false}, "Numpad8": {0x48, false}, "Numpad9": {0x49, false}, "NumpadSubtract": {0x4A, false},
		"Numpad4": {0x4B, false}, "Numpad5": {0x4C, false}, "Numpad6": {0x4D, false}, "NumpadAdd": {0x4E, false},
		"Numpad1": {0x4F, false}, "Numpad2": {0x50, false}, "Numpad3": {0x51, false}, "Numpad0": {0x52, false},
		"NumpadDecimal": {0x53, false}, "IntlBackslash": {0x56, false}, "F11": {0x57, false}, "F12": {0x58, false},
		"IntlRo": {0x73, false}, "IntlYen": {0x7D, false},
		// E0-präfixierte (erweiterte) Tasten
		"NumpadEnter": {0x1C, true}, "ControlRight": {0x1D, true}, "NumpadDivide": {0x35, true},
		"PrintScreen": {0x37, true}, "AltRight": {0x38, true}, "Home": {0x47, true}, "ArrowUp": {0x48, true},
		"PageUp": {0x49, true}, "ArrowLeft": {0x4B, true}, "ArrowRight": {0x4D, true}, "End": {0x4F, true},
		"ArrowDown": {0x50, true}, "PageDown": {0x51, true}, "Insert": {0x52, true}, "Delete": {0x53, true},
		"MetaLeft": {0x5B, true}, "MetaRight": {0x5C, true}, "ContextMenu": {0x5D, true},
	}
	digits := "1234567890"
	for i, d := range digits {
		m["Digit"+string(d)] = ScanKey{uint16(0x02 + i), false}
	}
	rows := []struct {
		keys  string
		start uint16
	}{{"QWERTYUIOP", 0x10}, {"ASDFGHJKL", 0x1E}, {"ZXCVBNM", 0x2C}}
	for _, r := range rows {
		for i, k := range r.keys {
			m["Key"+string(k)] = ScanKey{r.start + uint16(i), false}
		}
	}
	for i := 0; i < 10; i++ { // F1–F10
		m["F"+strconv.Itoa(i+1)] = ScanKey{uint16(0x3B + i), false}
	}
	return m
}()

// ------------------------------------------------------------------ SendKeys (RA-Syntax)
//
// RA nimmt im Feld "keys" Text entgegen. Mit keysesc=1 gilt eine SendKeys-ähnliche Syntax:
//   + Shift, ^ Strg, % Alt, # Win, ~ Enter, {ENTER}, {F5}, {TAB 3}, {+} für ein wörtliches +,
//   (…) gruppiert, z. B. +(abc). {CAD} = Strg+Alt+Entf.

const (
	VKShift   = 0x10
	VKControl = 0x11
	VKMenu    = 0x12
	vkLWin    = 0x5B
)

var namedVK = map[string]uint16{
	"BACKSPACE": 0x08, "BS": 0x08, "BKSP": 0x08, "BREAK": 0x03, "CAPSLOCK": 0x14, "DEL": 0x2E, "DELETE": 0x2E,
	"DOWN": 0x28, "END": 0x23, "ENTER": 0x0D, "ESC": 0x1B, "HELP": 0x2F, "HOME": 0x24, "INS": 0x2D,
	"INSERT": 0x2D, "LEFT": 0x25, "NUMLOCK": 0x90, "PGDN": 0x22, "PGUP": 0x21, "PRTSC": 0x2C, "RIGHT": 0x27,
	"SCROLLLOCK": 0x91, "TAB": 0x09, "UP": 0x26, "SPACE": 0x20, "ADD": 0x6B, "SUBTRACT": 0x6D,
	"MULTIPLY": 0x6A, "DIVIDE": 0x6F, "APPS": 0x5D, "WIN": vkLWin, "LWIN": vkLWin, "RWIN": 0x5C,
}

func init() {
	for i := 1; i <= 24; i++ {
		namedVK["F"+strconv.Itoa(i)] = uint16(0x6F + i)
	}
}

// keyAction ist ein einzelner Eingabeschritt.
type KeyAction struct {
	VK   uint16 // != 0: virtuelle Taste
	Down bool
	Rune rune // != 0: Zeichen per Unicode eintippen
	CAD  bool // Strg+Alt+Entf
}

func (a KeyAction) String() string {
	switch {
	case a.CAD:
		return "CAD"
	case a.Rune != 0:
		return fmt.Sprintf("%q", a.Rune)
	case a.Down:
		return fmt.Sprintf("v%02X↓", a.VK)
	default:
		return fmt.Sprintf("v%02X↑", a.VK)
	}
}

// ParseKeys übersetzt den Inhalt des RA-Felds "keys" in Eingabeschritte.
func ParseKeys(s string, esc bool) ([]KeyAction, error) {
	var out []KeyAction
	if !esc {
		for _, r := range s {
			if r == '\n' || r == '\r' {
				out = append(out, KeyAction{VK: 0x0D, Down: true}, KeyAction{VK: 0x0D})
				continue
			}
			out = append(out, KeyAction{Rune: r})
		}
		return out, nil
	}
	p := &skParser{in: []rune(s)}
	if err := p.seq(&out, false); err != nil {
		return nil, err
	}
	return out, nil
}

type skParser struct {
	in  []rune
	pos int
}

func (p *skParser) seq(out *[]KeyAction, inGroup bool) error {
	for p.pos < len(p.in) {
		if inGroup && p.in[p.pos] == ')' {
			p.pos++
			return nil
		}
		if err := p.item(out); err != nil {
			return err
		}
	}
	if inGroup {
		return fmt.Errorf("SendKeys: fehlende ')'")
	}
	return nil
}

func (p *skParser) item(out *[]KeyAction) error {
	var mods []uint16
	for p.pos < len(p.in) {
		switch p.in[p.pos] {
		case '+':
			mods = append(mods, VKShift)
		case '^':
			mods = append(mods, VKControl)
		case '%':
			mods = append(mods, VKMenu)
		case '#':
			mods = append(mods, vkLWin)
		default:
			goto body
		}
		p.pos++
	}
	return fmt.Errorf("SendKeys: Modifier ohne Taste")
body:
	for _, m := range mods {
		*out = append(*out, KeyAction{VK: m, Down: true})
	}
	r := p.in[p.pos]
	p.pos++
	switch {
	case r == '(':
		if err := p.seq(out, true); err != nil {
			return err
		}
	case r == '{':
		end := -1
		// "{}}" und "{{}" sind erlaubt: erstes Zeichen gehört immer zum Namen
		for i := p.pos + 1; i < len(p.in); i++ {
			if p.in[i] == '}' {
				end = i
				break
			}
		}
		if end < 0 {
			return fmt.Errorf("SendKeys: fehlende '}'")
		}
		body := string(p.in[p.pos:end])
		p.pos = end + 1
		if err := braced(body, len(mods) > 0, out); err != nil {
			return err
		}
	case r == '~':
		*out = append(*out, KeyAction{VK: 0x0D, Down: true}, KeyAction{VK: 0x0D})
	default:
		emitChar(r, len(mods) > 0, out)
	}
	for i := len(mods) - 1; i >= 0; i-- {
		*out = append(*out, KeyAction{VK: mods[i]})
	}
	return nil
}

func braced(body string, withMods bool, out *[]KeyAction) error {
	name, count := body, 1
	if i := strings.LastIndexByte(body, ' '); i > 0 {
		if n, err := strconv.Atoi(body[i+1:]); err == nil && n > 0 && n <= 100 {
			name, count = body[:i], n
		}
	}
	for c := 0; c < count; c++ {
		up := strings.ToUpper(name)
		switch {
		case up == "CAD":
			*out = append(*out, KeyAction{CAD: true})
		case namedVK[up] != 0:
			vk := namedVK[up]
			*out = append(*out, KeyAction{VK: vk, Down: true}, KeyAction{VK: vk})
		case len([]rune(name)) == 1:
			emitChar([]rune(name)[0], withMods, out)
		default:
			return fmt.Errorf("SendKeys: unbekannte Taste {%s}", name)
		}
	}
	return nil
}

// emitChar: mit Modifiern (z. B. ^c) brauchen wir eine echte virtuelle Taste, sonst tippen wir
// das Zeichen layoutunabhängig per Unicode.
func emitChar(r rune, withMods bool, out *[]KeyAction) {
	if withMods && r < 128 && (unicode.IsLetter(r) || unicode.IsDigit(r)) {
		vk := uint16(unicode.ToUpper(r))
		*out = append(*out, KeyAction{VK: vk, Down: true}, KeyAction{VK: vk})
		return
	}
	*out = append(*out, KeyAction{Rune: r})
}

// IsLock erkennt Windows+L. Windows nimmt diesen Tastengriff nur von einer echten Tastatur an,
// eingespeist bleibt er wirkungslos. Der Agent sperrt deshalb direkt (LockWorkStation).
func IsLock(acts []KeyAction) bool {
	return len(acts) == 4 && acts[0].VK == vkLWin && acts[0].Down && acts[1].VK == 'L' && acts[1].Down &&
		acts[2].VK == 'L' && !acts[2].Down && acts[3].VK == vkLWin && !acts[3].Down
}

// ScanToCode: Scancode (Set 1) + E0 → KeyboardEvent.code, für den XP-Viewer.
var ScanToCode = func() map[ScanKey]string {
	m := make(map[ScanKey]string, len(CodeToScan))
	for c, k := range CodeToScan {
		if old, ok := m[k]; !ok || c < old { // eindeutig, unabhängig von der Map-Reihenfolge
			m[k] = c
		}
	}
	return m
}()
