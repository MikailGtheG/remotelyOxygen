// Package audit schreibt sicherheitsrelevante Ereignisse als JSON Lines.
// Passwörter, Tokens und Dateiinhalte werden nie protokolliert.
package audit

import (
	"encoding/json"
	"io"
	"log"
	"os"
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

type Log struct {
	mu sync.Mutex
	w  io.Writer
}

// Open hängt an die Datei an (0600).
func Open(path string) (*Log, error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, err
	}
	return &Log{w: f}, nil
}

// New schreibt in einen beliebigen Writer (Tests).
func New(w io.Writer) *Log { return &Log{w: w} }

func (l *Log) Write(action, user, ip string, detail map[string]string) {
	if l == nil {
		return
	}
	b, err := json.Marshal(Event{Time: time.Now().UTC(), Action: action, User: user, IP: ip, Detail: detail})
	if err != nil {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if _, err := l.w.Write(append(b, '\n')); err != nil {
		log.Printf("Audit-Log nicht schreibbar: %v", err)
	}
}
