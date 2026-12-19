package main

// HTTPS-Server des Legacy-Agenten: dieselbe API (Ausschnitt) und dieselbe Weboberfläche wie der Agent,
// mit denselben Schutzmaßnahmen: nur Administratoren, Sitzungs-Cookie (__Host-, HttpOnly, SameSite=Strict),
// Origin- und CSRF-Prüfung für alles außer GET, Sperre nach Fehlversuchen, Protokoll ohne Passwörter.

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"path"
	"runtime"
	"strings"
	"sync"
	"time"
)

const (
	cookieName  = "__Host-oxy_sid"
	csrfHeader  = "X-Oxygen-CSRF"
	idleTimeout = 30 * time.Minute
	maxSession  = 12 * time.Hour
	csp         = "default-src 'none'; script-src 'self'; style-src 'self'; style-src-elem 'self' 'unsafe-inline'; " +
		"style-src-attr 'none'; img-src 'self' blob: data:; connect-src 'self' http://127.0.0.1:16501; font-src 'self'; " +
		"media-src 'self'; frame-ancestors 'none'; form-action 'self'; base-uri 'none'"
)

type asset struct {
	etag string
	data string
}

var assets map[string]asset // assets_gen.go (legacy/build.sh)

type session struct {
	id, name, csrf string
	created, last  time.Time
}

type server struct {
	mu       sync.Mutex
	sessions map[string]*session
	fails    map[string][]time.Time
	audit    *auditLog
	remote   *remote
}

func newServer(a *auditLog) *server {
	s := &server{sessions: map[string]*session{}, fails: map[string][]time.Time{}, audit: a}
	s.remote = newRemote()
	go s.reap()
	return s
}

func randToken(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

func clientIP(r *http.Request) string {
	h, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return h
}

func sameOrigin(r *http.Request) bool {
	o := r.Header.Get("Origin")
	if o == "" {
		return false
	}
	u, err := url.Parse(o)
	return err == nil && u.Scheme == "https" && strings.EqualFold(u.Host, r.Host) && u.Path == ""
}

func writeJSON(w http.ResponseWriter, v interface{}) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(v)
}

func (s *server) reap() {
	for range time.Tick(time.Minute) {
		now := time.Now()
		s.mu.Lock()
		for id, x := range s.sessions {
			if now.Sub(x.last) > idleTimeout || now.Sub(x.created) > maxSession {
				delete(s.sessions, id)
			}
		}
		for k, l := range s.fails {
			if len(l) == 0 || now.Sub(l[len(l)-1]) > 15*time.Minute {
				delete(s.fails, k)
			}
		}
		s.mu.Unlock()
	}
}

func (s *server) fromRequest(r *http.Request) *session {
	c, err := r.Cookie(cookieName)
	if err != nil || len(c.Value) < 20 {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	x := s.sessions[c.Value]
	if x == nil || time.Since(x.last) > idleTimeout || time.Since(x.created) > maxSession {
		return nil
	}
	return x
}

// blocked: 5 Fehlversuche je Adresse oder Konto in 15 Minuten.
func (s *server) blocked(keys ...string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, k := range keys {
		n := 0
		for _, t := range s.fails[k] {
			if time.Since(t) < 15*time.Minute {
				n++
			}
		}
		if n >= 5 {
			return true
		}
	}
	return false
}

func (s *server) fail(keys ...string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, k := range keys {
		l := append(s.fails[k], time.Now())
		if len(l) > 20 {
			l = l[len(l)-20:]
		}
		s.fails[k] = l
	}
}

func setCookie(w http.ResponseWriter, v string, maxAge int) {
	// SameSite gibt es in Go 1.10 noch nicht als Feld: Kopfzeile selbst schreiben
	c := cookieName + "=" + v + "; Path=/; Secure; HttpOnly; SameSite=Strict"
	if maxAge < 0 {
		c += "; Max-Age=0"
	}
	w.Header().Add("Set-Cookie", c)
}

func (s *server) handleLogin(w http.ResponseWriter, r *http.Request) {
	if r.Method != "POST" || !sameOrigin(r) {
		http.Error(w, "falscher Origin", http.StatusForbidden)
		return
	}
	var req struct {
		User     string `json:"user"`
		Password string `json:"password"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&req); err != nil || req.User == "" || len(req.User) > 256 {
		http.Error(w, "ungültige Anfrage", http.StatusBadRequest)
		return
	}
	ip := clientIP(r)
	userKey := "user:" + strings.ToLower(strings.TrimSpace(req.User))
	if s.blocked("ip:"+ip, userKey) {
		s.audit.write("login.blocked", req.User, ip, nil)
		http.Error(w, "Zu viele Fehlversuche. Bitte später erneut versuchen.", http.StatusTooManyRequests)
		return
	}
	name, err := logon(req.User, req.Password)
	if err != nil {
		s.fail("ip:"+ip, userKey)
		s.audit.write("login.fail", req.User, ip, map[string]string{"reason": err.Error()})
		time.Sleep(time.Second)
		http.Error(w, "Anmeldung fehlgeschlagen", http.StatusUnauthorized)
		return
	}
	x := &session{id: randToken(32), name: name, csrf: randToken(24), created: time.Now(), last: time.Now()}
	s.mu.Lock()
	s.sessions[x.id] = x
	s.mu.Unlock()
	setCookie(w, x.id, 0)
	s.audit.write("login", name, ip, nil)
	writeJSON(w, map[string]string{"ok": "1"})
}

type handlerFunc func(w http.ResponseWriter, r *http.Request, x *session)

// require: Sitzung, und für alles außer GET Origin + CSRF; WebSockets immer mit eigenem Origin.
func (s *server) require(h handlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		x := s.fromRequest(r)
		if x == nil {
			http.Error(w, "nicht angemeldet", http.StatusUnauthorized)
			return
		}
		switch {
		case isUpgrade(r):
			if !sameOrigin(r) {
				http.Error(w, "falscher Origin", http.StatusForbidden)
				return
			}
		case r.Method == "GET" || r.Method == "HEAD":
		case r.Method == "POST":
			tok := r.Header.Get(csrfHeader)
			if !sameOrigin(r) || subtle.ConstantTimeCompare([]byte(tok), []byte(x.csrf)) != 1 {
				http.Error(w, "CSRF-Prüfung fehlgeschlagen", http.StatusForbidden)
				return
			}
		default:
			http.Error(w, "Methode nicht erlaubt", http.StatusMethodNotAllowed)
			return
		}
		h(w, r, x)
	}
}

func (s *server) routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/auth/login", s.handleLogin)
	mux.HandleFunc("/auth/methods", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, map[string]bool{"password": true}) // Legacy: nur Windows-Anmeldung, kein SSO
	})
	mux.HandleFunc("/auth/logout", s.require(func(w http.ResponseWriter, r *http.Request, x *session) {
		s.mu.Lock()
		delete(s.sessions, x.id)
		s.mu.Unlock()
		setCookie(w, "", -1)
		s.audit.write("logout", x.name, clientIP(r), nil)
		writeJSON(w, map[string]string{"ok": "1"})
	}))
	mux.HandleFunc("/api/me", s.require(s.handleMe))
	mux.HandleFunc("/api/activity", s.require(func(w http.ResponseWriter, r *http.Request, x *session) {
		if r.Method != "POST" {
			http.Error(w, "Methode nicht erlaubt", http.StatusMethodNotAllowed)
			return
		}
		s.mu.Lock()
		x.last = time.Now()
		s.mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
	}))
	mux.HandleFunc("/api/sys/info", s.require(func(w http.ResponseWriter, r *http.Request, x *session) { writeJSON(w, sysInfo()) }))
	mux.HandleFunc("/api/sys/load", s.require(func(w http.ResponseWriter, r *http.Request, x *session) {
		writeJSON(w, map[string]interface{}{"interval_ms": 2000, "samples": sampler.history()})
	}))
	mux.HandleFunc("/api/remote/stream", s.require(func(w http.ResponseWriter, r *http.Request, x *session) {
		s.audit.write("remote.start", x.name, clientIP(r), nil)
		s.remote.stream(w, r, x)
	}))
	mux.HandleFunc("/api/remote/input", s.require(func(w http.ResponseWriter, r *http.Request, x *session) {
		s.remote.input(w, r, x)
	}))
	fh := &filesHandler{audit: func(r *http.Request, action string, d map[string]string) {
		if x := s.fromRequest(r); x != nil {
			s.audit.write(action, x.name, clientIP(r), d)
		}
	}}
	for p, f := range map[string]http.HandlerFunc{
		"list": fh.list, "stat": fh.stat, "tree": fh.tree, "find": fh.find, "zip": fh.zip, "download": fh.download,
		"attr": fh.attr, "upload": fh.upload, "mkdir": fh.mkdir, "rename": fh.rename, "delete": fh.del,
	} {
		f := f
		mux.HandleFunc("/api/files/"+p, s.require(func(w http.ResponseWriter, r *http.Request, x *session) { f(w, r) }))
	}
	mux.HandleFunc("/api/", s.require(func(w http.ResponseWriter, r *http.Request, x *session) {
		http.Error(w, "Auf diesem Rechner läuft remotelyOxygen Legacy (Windows XP): Funktion nicht verfügbar", http.StatusNotFound)
	}))
	mux.HandleFunc("/", s.static)
	return headers(mux)
}

func headers(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hd := w.Header()
		hd.Set("Content-Security-Policy", csp)
		hd.Set("X-Content-Type-Options", "nosniff")
		hd.Set("X-Frame-Options", "DENY")
		hd.Set("Referrer-Policy", "same-origin")
		hd.Set("Strict-Transport-Security", "max-age=31536000")
		if strings.HasPrefix(r.URL.Path, "/api/") || strings.HasPrefix(r.URL.Path, "/auth/") {
			hd.Set("Cache-Control", "no-store")
		}
		h.ServeHTTP(w, r)
	})
}

var contentTypes = map[string]string{
	".html": "text/html; charset=utf-8", ".js": "text/javascript; charset=utf-8", ".mjs": "text/javascript; charset=utf-8", ".css": "text/css; charset=utf-8",
	".svg": "image/svg+xml", ".png": "image/png", ".ico": "image/x-icon", ".json": "application/json",
	".woff2": "font/woff2", ".woff": "font/woff", ".txt": "text/plain; charset=utf-8",
}

func (s *server) static(w http.ResponseWriter, r *http.Request) {
	if r.Method != "GET" && r.Method != "HEAD" {
		http.Error(w, "Methode nicht erlaubt", http.StatusMethodNotAllowed)
		return
	}
	p := path.Clean("/" + r.URL.Path)
	if p == "/" {
		p = "/index.html"
	}
	a, ok := assets[p]
	if !ok {
		if len(assets) == 0 {
			http.Error(w, "Weboberfläche fehlt in diesem Build", http.StatusNotFound)
			return
		}
		http.NotFound(w, r)
		return
	}
	ct := contentTypes[path.Ext(p)]
	if ct == "" {
		ct = "application/octet-stream"
	}
	w.Header().Set("Content-Type", ct)
	w.Header().Set("ETag", `"`+a.etag+`"`)
	w.Header().Set("Cache-Control", "no-cache")
	if r.Header.Get("If-None-Match") == `"`+a.etag+`"` {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	io.WriteString(w, a.data)
}

func (s *server) handleMe(w http.ResponseWriter, r *http.Request, x *session) {
	vw, vh, pw, ph := screens()
	feat := map[string]interface{}{
		"remote": true, "files": true, "legacy": true, "modes": false,
		"screens": map[string]int{"w": vw, "h": vh, "pw": pw, "ph": ph}, "displayAvailable": vw > 0 && vh > 0,
	}
	writeJSON(w, map[string]interface{}{"name": x.name, "source": "windows", "role": "admin", "csrf": x.csrf,
		"version": version, "features": feat})
}

func sysInfo() map[string]interface{} {
	host, _ := os.Hostname()
	info := map[string]interface{}{"hostname": host, "os": "windows", "arch": runtime.GOARCH, "cpus": runtime.NumCPU(),
		"version": version + " (Legacy)"}
	for k, v := range platformInfo() {
		info[k] = v
	}
	return info
}

// ------------------------------------------------------------------ Protokoll

type auditLog struct {
	mu   sync.Mutex
	file string
}

func (a *auditLog) write(action, user, ip string, detail map[string]string) {
	if a == nil {
		return
	}
	b, _ := json.Marshal(map[string]interface{}{"t": time.Now().UTC().Format(time.RFC3339), "action": action, "user": user, "ip": ip, "detail": detail})
	a.mu.Lock()
	defer a.mu.Unlock()
	if fi, err := os.Stat(a.file); err == nil && fi.Size() > 10<<20 {
		os.Remove(a.file + ".1")
		os.Rename(a.file, a.file+".1")
	}
	f, err := os.OpenFile(a.file, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		log.Printf("Protokoll: %v", err)
		return
	}
	f.Write(append(b, '\n'))
	f.Close()
}
