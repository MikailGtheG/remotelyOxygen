// Package audit schreibt sicherheitsrelevante Ereignisse als JSON Lines.
// Passwörter, Tokens und Dateiinhalte werden nie protokolliert.
package audit

import (
	"bytes"
	"encoding/json"
	"io"
	"log"
	"os"
	"strings"
	"sync"
	"time"
)

type Event struct {
	Time   time.Time         `json:"time"`
	Action string            `json:"action"`           // z. B. login.ok, login.fail, files.delete
	User   string            `json:"user,omitempty"`   // Anzeigename der Identität
	IP     string            `json:"ip,omitempty"`     // Client-Adresse
	Detail map[string]string `json:"detail,omitempty"` // Pfad, PID, Grund …
}

const ringSize = 500

type Log struct {
	mu   sync.Mutex
	w    io.Writer
	sink io.Writer
	ring []Event // die letzten Ereignisse für Dashboard und Journal
}

// Open hängt an die Datei an (0600) und lädt die letzten Einträge für die Anzeige.
func Open(path string) (*Log, error) {
	l := &Log{}
	if f, err := os.Open(path); err == nil {
		if st, err := f.Stat(); err == nil && st.Size() > 0 {
			off := max(0, st.Size()-256<<10)
			buf := make([]byte, st.Size()-off)
			if _, err := f.ReadAt(buf, off); err == nil {
				lines := bytes.Split(buf, []byte("\n"))
				if off > 0 && len(lines) > 0 {
					lines = lines[1:] // erste Zeile ist angeschnitten
				}
				for _, ln := range lines {
					var e Event
					if json.Unmarshal(ln, &e) == nil && e.Action != "" {
						l.push(e)
					}
				}
			}
		}
		f.Close()
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, err
	}
	l.w = f
	return l, nil
}

func (l *Log) push(e Event) {
	l.ring = append(l.ring, e)
	if len(l.ring) > ringSize {
		l.ring = l.ring[len(l.ring)-ringSize:]
	}
}

// Recent liefert die letzten n Ereignisse, neuestes zuerst; prefix filtert nach Aktion (z. B. "login.").
func (l *Log) Recent(n int, prefix string) []Event {
	if l == nil {
		return nil
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	out := []Event{}
	for i := len(l.ring) - 1; i >= 0 && len(out) < n; i-- {
		if prefix == "" || strings.HasPrefix(l.ring[i].Action, prefix) {
			out = append(out, l.ring[i])
		}
	}
	return out
}

// New schreibt in einen beliebigen Writer (Tests).
func New(w io.Writer) *Log { return &Log{w: w} }

// Mirror kopiert neue Ereignisse an einen lokalen Log-Collector.
func (l *Log) Mirror(w io.Writer) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.sink = w
}

func (l *Log) Write(action, user, ip string, detail map[string]string) {
	if l == nil {
		return
	}
	e := Event{Time: time.Now().UTC(), Action: action, User: user, IP: ip, Detail: detail}
	b, err := json.Marshal(e)
	if err != nil {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.push(e)
	line := append(b, '\n')
	if l.sink != nil {
		if _, err := l.sink.Write(line); err != nil {
			log.Printf("Audit-Kopie fehlgeschlagen: %v", err)
		}
	}
	if _, err := l.w.Write(line); err != nil {
		log.Printf("Audit-Log nicht schreibbar: %v", err)
	}
}
