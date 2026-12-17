// Package term: Terminal im Browser. Unter Linux ein echtes PTY, unter Windows ConPTY.
// Welche Shell startet, bestimmt nur der Server (feste Liste) – nie ein Befehl aus dem Browser.
package term

import (
	"encoding/json"
	"errors"
	"io"
	"sync"

	"github.com/MikailGtheG/remotelyOxygen/internal/wsock"
)

// PTY ist ein laufender Shell-Prozess mit Pseudo-Terminal.
type PTY interface {
	io.ReadWriter
	Resize(cols, rows int) error
	Close() error // beendet den Prozess und gibt alles frei
	Wait() error
}

// Shell beschreibt eine erlaubte Shell.
type Shell struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	path string
	args []string
}

var ErrUnknownShell = errors.New("unbekannte Shell")

func find(id string) (Shell, error) {
	for _, s := range Shells() {
		if s.ID == id {
			return s, nil
		}
	}
	return Shell{}, ErrUnknownShell
}

type clientMsg struct {
	T string `json:"t"` // i = Eingabe, r = Größe
	D string `json:"d"`
	C int    `json:"c"`
	R int    `json:"r"`
}

// Serve verbindet eine (bereits geprüfte) WebSocket-Verbindung mit einer neuen Shell.
// Ausgabe → Binärnachrichten, Eingabe ← {"t":"i","d":"..."}, Größe ← {"t":"r","c":80,"r":24}.
func Serve(ws *wsock.Conn, shellID string, cols, rows int) error {
	sh, err := find(shellID)
	if err != nil {
		return err
	}
	cols, rows = clamp(cols, 80), clamp(rows, 24)
	p, err := Start(sh, cols, rows)
	if err != nil {
		return err
	}
	var once sync.Once
	stop := func() { once.Do(func() { p.Close() }) }
	defer stop()
	// Prozessende überwachen: Bei ConPTY endet die Ausgabe-Pipe nicht von selbst.
	go func() {
		_ = p.Wait()
		stop()
	}()

	go func() {
		buf := make([]byte, 32<<10)
		for {
			n, err := p.Read(buf)
			if n > 0 {
				if ws.WriteBinary(buf[:n]) != nil {
					break
				}
			}
			if err != nil {
				break
			}
		}
		_ = ws.WriteText(`{"t":"exit"}`)
		_ = ws.WriteClose(1000)
		stop()
		ws.Close()
	}()

	for {
		_, raw, err := ws.ReadMessage()
		if err != nil {
			return nil
		}
		var m clientMsg
		if json.Unmarshal(raw, &m) != nil {
			continue
		}
		switch m.T {
		case "i":
			if _, err := io.WriteString(p, m.D); err != nil {
				return nil
			}
		case "r":
			_ = p.Resize(clamp(m.C, cols), clamp(m.R, rows))
		}
	}
}

func clamp(v, def int) int {
	if v < 2 || v > 1000 {
		return def
	}
	return v
}
