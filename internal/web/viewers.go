package web

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/MikailGtheG/remotelyOxygen/internal/auth"
	"github.com/MikailGtheG/remotelyOxygen/internal/config"
	"github.com/MikailGtheG/remotelyOxygen/internal/remote"
)

// Legende „wer greift von wo zu“: Konto, IP, Rechnername (Reverse-DNS), Browser und – wenn auf dem
// zugreifenden PC der Oxygen-Helfer läuft – dessen Rechnername und angemeldeter Windows-Benutzer.

type clientInfo struct{ computer, user string }

type viewerInfo struct {
	mu      sync.Mutex
	clients map[string]clientInfo // je Sitzung, vom Helfer gemeldet
	dns     map[string]dnsEntry
}

type dnsEntry struct {
	name string
	at   time.Time
}

func (s *Server) viewerFor(sess *auth.Session, r *http.Request) remote.Viewer {
	ip := clientIP(r)
	v := remote.Viewer{ChatPeer: chatPeer(sess), Name: sess.Name, IP: ip, Agent: sess.Agent}
	if sess.Role == config.RoleAdmin && sess.Source == "windows" && !sess.Guest {
		v.Account = sess.Name
	}
	s.viewers.mu.Lock()
	if c, ok := s.viewers.clients[sess.ID]; ok {
		v.ClientComputer, v.ClientUser = c.computer, c.user
	}
	if e, ok := s.viewers.dns[ip]; ok && time.Since(e.at) < 10*time.Minute {
		v.Host = e.name
	}
	s.viewers.mu.Unlock()
	return v
}

// lookupHost trägt den Rechnernamen nach, ohne die Verbindung aufzuhalten (höchstens 1 s je Adresse).
func (s *Server) lookupHost(sessID, ip string) {
	if s.remote == nil || ip == "" {
		return
	}
	s.viewers.mu.Lock()
	if e, ok := s.viewers.dns[ip]; ok && time.Since(e.at) < 10*time.Minute {
		s.viewers.mu.Unlock()
		return
	}
	if s.viewers.dns == nil {
		s.viewers.dns = map[string]dnsEntry{}
	}
	s.viewers.dns[ip] = dnsEntry{at: time.Now()} // läuft schon; nicht doppelt fragen
	s.viewers.mu.Unlock()
	go func() {
		name := ""
		if a := net.ParseIP(ip); a != nil && a.IsLoopback() {
			name = "dieser Rechner"
		} else {
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			names, err := net.DefaultResolver.LookupAddr(ctx, ip)
			cancel()
			if err == nil && len(names) > 0 {
				name = cleanLabel(strings.TrimSuffix(names[0], "."))
			}
		}
		s.viewers.mu.Lock()
		s.viewers.dns[ip] = dnsEntry{name: name, at: time.Now()}
		s.viewers.mu.Unlock()
		if name != "" {
			s.remote.UpdateViewer(sessID, func(v *remote.Viewer) {
				if v.IP == ip {
					v.Host = name
				}
			})
		}
	}()
}

// cleanLabel: nur druckbare Zeichen, höchstens 64 – fremde Angaben landen in der Oberfläche anderer Nutzer.
func cleanLabel(s string) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || r == '\u202e' || r == '\u202d' || (r >= '\u2066' && r <= '\u2069') {
			return -1
		}
		return r
	}, s)
	s = strings.TrimSpace(s)
	if r := []rune(s); len(r) > 64 {
		s = string(r[:64])
	}
	return s
}

// POST /api/remote/client {"computer":"PC-07","user":"FIRMA\\max"} – Selbstauskunft des Oxygen-Helfers.
func (s *Server) handleClientInfo(w http.ResponseWriter, r *http.Request, sess *auth.Session) {
	var req struct{ Computer, User string }
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024))
	if dec.Decode(&req) != nil || dec.Decode(new(any)) != io.EOF {
		http.Error(w, "Ungültige Anfrage", http.StatusBadRequest)
		return
	}
	c := clientInfo{computer: cleanLabel(req.Computer), user: cleanLabel(req.User)}
	s.viewers.mu.Lock()
	if s.viewers.clients == nil {
		s.viewers.clients = map[string]clientInfo{}
	}
	_, known := s.viewers.clients[sess.ID]
	s.viewers.clients[sess.ID] = c
	s.viewers.mu.Unlock()
	if !known { // Angaben verschwinden mit der Sitzung
		id := sess.ID
		context.AfterFunc(sess.Context(), func() {
			s.viewers.mu.Lock()
			delete(s.viewers.clients, id)
			s.viewers.mu.Unlock()
		})
	}
	if s.remote != nil {
		s.remote.UpdateViewer(sess.ID, func(v *remote.Viewer) { v.ClientComputer, v.ClientUser = c.computer, c.user })
	}
	ok(w)
}

// RemotePeers: Zeilen für die Statusanzeige vor Ort („wer greift von wo zu“).
func (s *Server) RemotePeers() []string {
	if s.remote == nil {
		return nil
	}
	var out []string
	for _, p := range s.remote.Peers("", true) {
		from := p.IP
		if p.ClientComputer != "" {
			from = p.ClientComputer + " (" + p.IP + ")"
		} else if p.Host != "" {
			from = p.Host + " (" + p.IP + ")"
		}
		mode := "sieht zu"
		if p.Control {
			mode = "steuert"
		}
		line := fmt.Sprintf("%s – %s, von %s seit %s", p.Name, mode, from, p.Since.Local().Format("15:04"))
		if p.ClientUser != "" {
			line += ", dort angemeldet: " + p.ClientUser
		}
		out = append(out, line)
	}
	return out
}

// GET /api/helper/download: Oxygen-Helfer, den das Setup neben den Agenten legt (nur Admins).
func (s *Server) handleHelperDownload(w http.ResponseWriter, r *http.Request, sess *auth.Session) {
	name := "oxygen-helper"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	exe, err := os.Executable()
	if err != nil {
		http.Error(w, "Pfad des Agenten unbekannt", http.StatusInternalServerError)
		return
	}
	f, err := os.Open(filepath.Join(filepath.Dir(exe), name))
	if err != nil {
		http.Error(w, "Der Oxygen-Helfer liegt diesem Agenten nicht bei. Bitte das Setup ausführen oder den Helfer aus den Releases laden.", http.StatusNotFound)
		return
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil || fi.IsDir() {
		http.Error(w, "Helfer nicht lesbar", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
	s.o.Audit.Write("helper.download", sess.Name, clientIP(r), nil)
	http.ServeContent(w, r, name, fi.ModTime(), f)
}
