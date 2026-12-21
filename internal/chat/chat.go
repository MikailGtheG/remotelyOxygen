// Package chat: Unterhaltung zwischen Fernbedienern (Browser) und dem Benutzer am Rechner, wie der Chat
// von RemotelyAnywhere. Plattformneutral; das Chatfenster vor Ort hängt sich über OnRemote an.
package chat

import (
	"errors"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	MaxText    = 2000 // Zeichen je Nachricht
	maxHistory = 500  // ältere Nachrichten fallen weg
)

// Seite einer Nachricht.
const (
	Remote = "remote" // Fernbediener im Browser
	Local  = "local"  // Benutzer am Rechner
	System = "system" // Hinweis (z. B. Fernsteuerung gestartet)
)

type Msg struct {
	ID   int64     `json:"id"`
	Time time.Time `json:"time"`
	Side string    `json:"side"`
	From string    `json:"from"`
	Text string    `json:"text"`
	Peer string    `json:"peer,omitempty"`
}

// State: was ein Client zum Anzeigen braucht.
type State struct {
	Msgs []Msg `json:"msgs"`
	// ReadLocal: bis zu dieser ID hat der Benutzer am Rechner gelesen (Chatfenster war im Vordergrund)
	ReadLocal int64 `json:"readLocal"`
	// LocalUser: Windows-Benutzer am Rechner, sofern bekannt
	LocalUser string `json:"localUser,omitempty"`
	// Window: ob es vor Ort ein Chatfenster gibt (sonst nur Hinweis)
	Window bool `json:"window"`
}

type Hub struct {
	mu        sync.Mutex
	msgs      []Msg
	next      int64
	readLocal int64
	localUser string
	window    bool
	subs      map[chan struct{}]struct{}

	onRemote func() // nach jeder Nachricht aus dem Browser (öffnet das Chatfenster vor Ort)
	now      func() time.Time
}

func New() *Hub { return &Hub{next: 1, subs: map[chan struct{}]struct{}{}, now: time.Now} }

var ErrText = errors.New("Nachricht leer oder zu lang (höchstens 2000 Zeichen)")

// Clean: Steuerzeichen entfernen (außer Zeilenumbruch und Tab), Zeilenenden vereinheitlichen, Länge prüfen.
func Clean(s string) (string, error) {
	if !utf8.ValidString(s) {
		return "", ErrText
	}
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.Map(func(r rune) rune {
		if r == '\n' || r == '\t' {
			return r
		}
		if unicode.IsControl(r) || r == '\u2028' || r == '\u2029' || (r >= '\u202a' && r <= '\u202e') || (r >= '\u2066' && r <= '\u2069') {
			return -1 // auch Richtungs-Steuerzeichen, damit kein Text optisch vertauscht wird
		}
		return r
	}, s)
	s = strings.TrimSpace(s)
	if s == "" || utf8.RuneCountInString(s) > MaxText {
		return "", ErrText
	}
	return s, nil
}

func cleanName(s string) string {
	s, _ = Clean(s)
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > 80 {
		s = string(r[:80])
	}
	return s
}

func (h *Hub) add(side, from, text, peer string) (Msg, error) {
	text, err := Clean(text)
	if err != nil {
		return Msg{}, err
	}
	from = cleanName(from)
	h.mu.Lock()
	m := Msg{ID: h.next, Time: h.now().UTC(), Side: side, From: from, Text: text, Peer: peer}
	h.next++
	h.msgs = append(h.msgs, m)
	if len(h.msgs) > maxHistory {
		h.msgs = append([]Msg(nil), h.msgs[len(h.msgs)-maxHistory:]...)
	}
	h.notifyLocked()
	cb := h.onRemote
	h.mu.Unlock()
	if side == Remote && cb != nil {
		cb()
	}
	return m, nil
}

// OnRemote legt fest, was nach jeder Nachricht aus dem Browser passiert (Chatfenster vor Ort öffnen).
func (h *Hub) OnRemote(f func()) {
	h.mu.Lock()
	h.onRemote = f
	h.mu.Unlock()
}

// SendRemote: Nachricht eines Fernbedieners.
func (h *Hub) SendRemote(from, text string) (Msg, error) { return h.add(Remote, from, text, "") }

// SendPeer ordnet die Nachricht einer öffentlichen Sitzungskennung zu.
func (h *Hub) SendPeer(from, text, peer string) (Msg, error) {
	return h.add(Remote, from, text, peer)
}

// SendLocal: Antwort des Benutzers am Rechner. Wer antwortet, hat alles davor gelesen.
func (h *Hub) SendLocal(text string) (Msg, error) {
	h.mu.Lock()
	user := h.localUser
	h.mu.Unlock()
	if user == "" {
		user = "Benutzer am Rechner"
	}
	m, err := h.add(Local, user, text, "")
	if err == nil {
		h.MarkReadLocal(m.ID)
	}
	return m, err
}

// Note: Hinweis ohne Absender (öffnet kein Fenster).
func (h *Hub) Note(text string) { _, _ = h.add(System, "", text, "") }

// MarkReadLocal: Das Chatfenster vor Ort war bis zu dieser Nachricht sichtbar.
func (h *Hub) MarkReadLocal(id int64) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if id >= h.next {
		id = h.next - 1
	}
	if id > h.readLocal {
		h.readLocal = id
		h.notifyLocked()
	}
}

// SetLocal: angemeldeter Benutzer und ob es ein Chatfenster gibt (setzt das Fenster vor Ort).
func (h *Hub) SetLocal(user string, window bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.localUser, h.window = cleanName(user), window
	h.notifyLocked()
}

// Since liefert alle Nachrichten nach der ID (0 = ganzer Verlauf).
func (h *Hub) Since(id int64) State {
	h.mu.Lock()
	defer h.mu.Unlock()
	var out []Msg
	for _, m := range h.msgs {
		if m.ID > id {
			out = append(out, m)
		}
	}
	return State{Msgs: out, ReadLocal: h.readLocal, LocalUser: h.localUser, Window: h.window}
}

// Last: höchste vergebene ID.
func (h *Hub) Last() int64 {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.next - 1
}

// Subscribe: Kanal meldet „es gibt Neues“ (nicht blockierend, zusammengefasst).
func (h *Hub) Subscribe() (<-chan struct{}, func()) {
	c := make(chan struct{}, 1)
	h.mu.Lock()
	h.subs[c] = struct{}{}
	h.mu.Unlock()
	return c, func() {
		h.mu.Lock()
		delete(h.subs, c)
		h.mu.Unlock()
	}
}

func (h *Hub) notifyLocked() {
	for c := range h.subs {
		select {
		case c <- struct{}{}:
		default:
		}
	}
}
