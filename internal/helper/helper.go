// Package helper: der Oxygen-Helfer auf dem PC des Fernbedieners. Er ersetzt das ActiveX-Steuerelement von
// RemotelyAnywhere: Die Weboberfläche eines Agenten bekommt über ihn Zugriff auf alle Laufwerke dieses PCs
// (linke Seite des Dateitransfers) – mit den Rechten des angemeldeten Benutzers und erst nach Bestätigung.
//
// Sicherheit:
//   - lauscht nur auf 127.0.0.1; Host-Kopf muss 127.0.0.1/localhost sein (Schutz vor DNS-Rebinding)
//   - jede Seite (Origin) muss einmal gekoppelt werden; der Benutzer bestätigt das in einem Fenster auf diesem PC
//   - danach nur mit Schlüssel und nur von genau dieser Origin; gespeichert wird nur der SHA-256 des Schlüssels
//   - Origins nur https:// (Agenten laufen immer mit TLS)
package helper

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/MikailGtheG/remotelyOxygen/internal/files"
)

const Port = 16501

type pairing struct {
	Origin  string    `json:"origin"`
	Hash    string    `json:"hash"` // SHA-256 des Schlüssels (hex)
	Created time.Time `json:"created"`
	Used    time.Time `json:"used"`
}

type Server struct {
	Version string
	// Approve fragt den Benutzer dieses PCs, ob die Seite zugreifen darf (Fenster mit Ja/Nein).
	Approve func(origin string) bool
	// Who liefert Rechnername und angemeldeten Benutzer (für die Teilnehmer-Legende des Agenten).
	Who func() (computer, user string)

	path  string // Datei mit den Kopplungen
	mu    sync.Mutex
	pairs map[string]pairing // nach Origin
	files *files.Handler

	askMu    sync.Mutex // höchstens eine Rückfrage gleichzeitig
	declined map[string]time.Time
}

// New lädt die gespeicherten Kopplungen aus dir (wird angelegt, nur für den Benutzer lesbar).
func New(dir, version string) (*Server, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	s := &Server{Version: version, path: filepath.Join(dir, "helper.json"), pairs: map[string]pairing{},
		// Kein Audit-Log: Der Helfer arbeitet mit den eigenen Dateien des Benutzers an seinem PC.
		files: &files.Handler{Audit: func(*http.Request, string, map[string]string) {}}, declined: map[string]time.Time{}}
	if b, err := os.ReadFile(s.path); err == nil {
		var list []pairing
		if json.Unmarshal(b, &list) == nil {
			for _, p := range list {
				if validOrigin(p.Origin) && len(p.Hash) == 64 {
					s.pairs[p.Origin] = p
				}
			}
		}
	}
	return s, nil
}

func (s *Server) saveLocked() error {
	list := make([]pairing, 0, len(s.pairs))
	for _, p := range s.pairs {
		list = append(list, p)
	}
	sort.Slice(list, func(i, j int) bool { return list[i].Origin < list[j].Origin })
	b, _ := json.MarshalIndent(list, "", "  ")
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, s.path)
}

// Pairings: gekoppelte Seiten (für das Menü im Infobereich).
func (s *Server) Pairings() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []string
	for o := range s.pairs {
		out = append(out, o)
	}
	sort.Strings(out)
	return out
}

// Forget hebt alle Kopplungen auf.
func (s *Server) Forget() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pairs = map[string]pairing{}
	return s.saveLocked()
}

// validOrigin: nur https mit Host (und optional Port), ohne Pfad.
func validOrigin(o string) bool {
	u, err := url.Parse(o)
	return err == nil && u.Scheme == "https" && u.Host != "" && u.Path == "" && u.RawQuery == "" && u.User == nil && len(o) <= 255
}

func hashToken(t string) string {
	h := sha256.Sum256([]byte(t))
	return hex.EncodeToString(h[:])
}

// authorized: Schlüssel passt zur Origin der Anfrage.
func (s *Server) authorized(r *http.Request) bool {
	origin := r.Header.Get("Origin")
	tok, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok || tok == "" {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	p, found := s.pairs[origin]
	if !found || subtle.ConstantTimeCompare([]byte(p.Hash), []byte(hashToken(tok))) != 1 {
		return false
	}
	if time.Since(p.Used) > time.Hour { // „zuletzt benutzt“ grob festhalten, ohne bei jeder Anfrage zu schreiben
		p.Used = time.Now().UTC()
		s.pairs[origin] = p
		_ = s.saveLocked()
	}
	return true
}

// Handler: alle Anfragen laufen durch Host-, Origin- und CORS-Prüfung.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/hello", s.hello)
	mux.HandleFunc("POST /v1/pair", s.pair)
	mux.HandleFunc("POST /v1/unpair", s.unpair)
	f := s.files
	for path, h := range map[string]http.HandlerFunc{
		"GET /api/files/list": f.ListHandler, "GET /api/files/stat": f.StatHandler, "GET /api/files/tree": f.TreeHandler,
		"GET /api/files/find": f.FindHandler, "GET /api/files/zip": f.ZipHandler, "GET /api/files/download": f.DownloadHandler,
		"POST /api/files/upload": f.UploadHandler, "POST /api/files/mkdir": f.MkdirHandler, "POST /api/files/rename": f.RenameHandler,
		"POST /api/files/delete": f.DeleteHandler, "POST /api/files/attr": f.AttrHandler,
	} {
		h := h
		mux.HandleFunc(path, func(w http.ResponseWriter, r *http.Request) {
			if !s.authorized(r) {
				http.Error(w, "Diese Seite ist nicht mit dem Oxygen-Helfer gekoppelt", http.StatusUnauthorized)
				return
			}
			h(w, r)
		})
	}
	return s.guard(mux)
}

func (s *Server) guard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host, _, err := net.SplitHostPort(r.Host)
		if err != nil || (host != "127.0.0.1" && host != "localhost") {
			http.Error(w, "falscher Host", http.StatusMisdirectedRequest)
			return
		}
		origin := r.Header.Get("Origin")
		if !validOrigin(origin) {
			http.Error(w, "Nur Weboberflächen von remotelyOxygen (https) dürfen den Helfer verwenden", http.StatusForbidden)
			return
		}
		hd := w.Header()
		hd.Set("Access-Control-Allow-Origin", origin)
		hd.Set("Vary", "Origin")
		hd.Set("Access-Control-Expose-Headers", "Content-Range, Content-Length, Accept-Ranges")
		hd.Set("X-Content-Type-Options", "nosniff")
		hd.Set("Cache-Control", "no-store")
		if r.Method == http.MethodOptions { // Vorabanfrage, auch für Zugriffe aus dem Netzwerk auf localhost
			hd.Set("Access-Control-Allow-Methods", "GET, POST")
			hd.Set("Access-Control-Allow-Headers", "Authorization, Content-Type, Range")
			hd.Set("Access-Control-Allow-Private-Network", "true")
			hd.Set("Access-Control-Max-Age", "600")
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

// GET /v1/hello: Helfer vorhanden? Rechnername und Benutzer nur für gekoppelte Seiten.
func (s *Server) hello(w http.ResponseWriter, r *http.Request) {
	out := map[string]any{"app": "remotelyOxygen-Helfer", "version": s.Version, "paired": false}
	if s.authorized(r) {
		out["paired"] = true
		if s.Who != nil {
			out["computer"], out["user"] = s.Who()
		}
	}
	writeJSON(w, out)
}

var errBusy = errors.New("Auf diesem PC wartet bereits eine Rückfrage des Oxygen-Helfers")

// POST /v1/pair: Benutzer dieses PCs bestätigt; danach gibt es einen Schlüssel für genau diese Origin.
func (s *Server) pair(w http.ResponseWriter, r *http.Request) {
	origin := r.Header.Get("Origin")
	if !s.askMu.TryLock() {
		http.Error(w, errBusy.Error(), http.StatusConflict)
		return
	}
	defer s.askMu.Unlock()
	s.mu.Lock()
	if t, ok := s.declined[origin]; ok && time.Since(t) < time.Minute {
		s.mu.Unlock()
		http.Error(w, "Zugriff wurde gerade abgelehnt – bitte in einer Minute erneut versuchen", http.StatusTooManyRequests)
		return
	}
	s.mu.Unlock()
	if s.Approve == nil || !s.Approve(origin) {
		s.mu.Lock()
		s.declined[origin] = time.Now()
		s.mu.Unlock()
		http.Error(w, "Zugriff auf diesem PC abgelehnt", http.StatusForbidden)
		return
	}
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		http.Error(w, "Zufallszahlen nicht verfügbar", http.StatusInternalServerError)
		return
	}
	tok := base64.RawURLEncoding.EncodeToString(raw)
	s.mu.Lock()
	now := time.Now().UTC()
	s.pairs[origin] = pairing{Origin: origin, Hash: hashToken(tok), Created: now, Used: now}
	err := s.saveLocked()
	s.mu.Unlock()
	if err != nil {
		http.Error(w, "Kopplung nicht gespeichert: "+err.Error(), http.StatusInternalServerError)
		return
	}
	out := map[string]any{"token": tok}
	if s.Who != nil {
		out["computer"], out["user"] = s.Who()
	}
	writeJSON(w, out)
}

// POST /v1/unpair: Seite gibt ihre Kopplung zurück.
func (s *Server) unpair(w http.ResponseWriter, r *http.Request) {
	if !s.authorized(r) {
		http.Error(w, "nicht gekoppelt", http.StatusUnauthorized)
		return
	}
	s.mu.Lock()
	delete(s.pairs, r.Header.Get("Origin"))
	_ = s.saveLocked()
	s.mu.Unlock()
	writeJSON(w, map[string]string{"ok": "1"})
}
