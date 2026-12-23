// Package audit schreibt sicherheitsrelevante Ereignisse als JSON Lines.
// Passwörter, Tokens und Dateiinhalte werden nie protokolliert.
package audit

import (
	"bytes"
	"encoding/json"
	"io"
	"log"
	"os"
	"sort"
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
	ring []Event // die letzten Ereignisse für Dashboard und Journal
	path string
}

// Open hängt an die Datei an (0600) und lädt die letzten Einträge für die Anzeige.
func Open(path string) (*Log, error) {
	l := &Log{ring: tail(path)}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, err
	}
	l.w, l.path = f, path
	return l, nil
}

// Include nimmt die letzten Einträge einer weiteren Protokolldatei in die Anzeige auf (nur lesend).
// So erscheinen Zugriffe am Anmeldebildschirm im selben Journal.
func (l *Log) Include(path string) {
	more := tail(path)
	if l == nil || len(more) == 0 {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.ring = append(l.ring, more...)
	sort.SliceStable(l.ring, func(i, j int) bool { return l.ring[i].Time.Before(l.ring[j].Time) })
	if len(l.ring) > ringSize {
		l.ring = l.ring[len(l.ring)-ringSize:]
	}
}

// tail liest die letzten Einträge einer Protokolldatei.
func tail(path string) []Event {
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
	return l.ring
}

// Prune entfernt Einträge, die älter als days Tage sind (Einstellung „Protokollierung“).
// Die Datei wird neu geschrieben und atomar ersetzt; Schreiben ist währenddessen gesperrt.
func (l *Log) Prune(days int) (removed int, err error) {
	if l == nil || l.path == "" || days <= 0 {
		return 0, nil
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	b, err := os.ReadFile(l.path)
	if err != nil {
		return 0, err
	}
	cut := time.Now().AddDate(0, 0, -days)
	var keep bytes.Buffer
	for _, ln := range bytes.Split(b, []byte("\n")) {
		if len(bytes.TrimSpace(ln)) == 0 {
			continue
		}
		var e Event
		if json.Unmarshal(ln, &e) == nil && e.Time.Before(cut) {
			removed++
			continue
		}
		keep.Write(ln)
		keep.WriteByte('\n')
	}
	if removed == 0 {
		return 0, nil
	}
	tmp := l.path + ".tmp"
	if err := os.WriteFile(tmp, keep.Bytes(), 0o600); err != nil {
		return 0, err
	}
	if c, ok := l.w.(io.Closer); ok {
		c.Close()
	}
	if err := os.Rename(tmp, l.path); err != nil {
		return 0, err
	}
	f, err := os.OpenFile(l.path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return removed, err
	}
	l.w = f
	return removed, nil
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
	if _, err := l.w.Write(append(b, '\n')); err != nil {
		log.Printf("Audit-Log nicht schreibbar: %v", err)
	}
}
