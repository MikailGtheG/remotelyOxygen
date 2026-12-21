package main

// Oxygen-Helfer für XP-Arbeitsplätze (oxygen-legacy-agent.exe -helper): gibt der Weboberfläche im Browser
// (z. B. Supermium) alle Laufwerke dieses PCs für den Dateitransfer – wie internal/helper des Agenten:
//   - nur 127.0.0.1:16501, Host-Kopf 127.0.0.1/localhost (kein DNS-Rebinding)
//   - jede https-Origin einmal koppeln, der Benutzer bestätigt am PC (Standard: Nein)
//   - danach nur mit Schlüssel von genau dieser Origin; gespeichert wird nur der SHA-256 des Schlüssels

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"io/ioutil"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

const helperPort = 16501

type pairing struct {
	Origin  string    `json:"origin"`
	Hash    string    `json:"hash"`
	Created time.Time `json:"created"`
	Used    time.Time `json:"used"`
}

type helperServer struct {
	path     string
	mu       sync.Mutex
	pairs    map[string]pairing
	declined map[string]time.Time
	asking   chan struct{} // höchstens eine Rückfrage gleichzeitig
	files    *filesHandler
}

func helperDir() string {
	if d := os.Getenv("APPDATA"); d != "" {
		return filepath.Join(d, "remotelyOxygen-Helfer")
	}
	return filepath.Join(os.TempDir(), "remotelyOxygen-Helfer")
}

func runHelper(dir string) {
	if err := os.MkdirAll(dir, 0700); err != nil {
		log.Printf("Helfer: %v", err)
		return
	}
	ln, err := net.Listen("tcp", "127.0.0.1:16501")
	if err != nil {
		return // läuft schon
	}
	s := &helperServer{path: filepath.Join(dir, "helper.json"), pairs: map[string]pairing{}, declined: map[string]time.Time{},
		asking: make(chan struct{}, 1), files: &filesHandler{audit: func(*http.Request, string, map[string]string) {}}}
	if b, err := ioutil.ReadFile(s.path); err == nil {
		var list []pairing
		if json.Unmarshal(b, &list) == nil {
			for _, p := range list {
				if validOrigin(p.Origin) && len(p.Hash) == 64 {
					s.pairs[p.Origin] = p
				}
			}
		}
	}
	srv := &http.Server{Handler: s.handler(), ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 2 * time.Minute}
	if err := srv.Serve(ln); err != nil {
		log.Printf("Helfer beendet: %v", err)
	}
}

func validOrigin(o string) bool {
	u, err := url.Parse(o)
	return err == nil && u.Scheme == "https" && u.Host != "" && u.Path == "" && u.RawQuery == "" && u.User == nil && len(o) <= 255
}

func hashToken(t string) string {
	h := sha256.Sum256([]byte(t))
	return hex.EncodeToString(h[:])
}

func (s *helperServer) saveLocked() error {
	list := make([]pairing, 0, len(s.pairs))
	for _, p := range s.pairs {
		list = append(list, p)
	}
	sort.Slice(list, func(i, j int) bool { return list[i].Origin < list[j].Origin })
	b, _ := json.MarshalIndent(list, "", "  ")
	tmp := s.path + ".tmp"
	if err := ioutil.WriteFile(tmp, b, 0600); err != nil {
		return err
	}
	os.Remove(s.path) // XP: Rename ersetzt nicht
	return os.Rename(tmp, s.path)
}

func (s *helperServer) authorized(r *http.Request) bool {
	auth := r.Header.Get("Authorization")
	if !strings.HasPrefix(auth, "Bearer ") || len(auth) < 8 {
		return false
	}
	tok := auth[7:]
	origin := r.Header.Get("Origin")
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.pairs[origin]
	if !ok || subtle.ConstantTimeCompare([]byte(p.Hash), []byte(hashToken(tok))) != 1 {
		return false
	}
	if time.Since(p.Used) > time.Hour {
		p.Used = time.Now().UTC()
		s.pairs[origin] = p
		s.saveLocked()
	}
	return true
}

func who() (string, string) {
	host, _ := os.Hostname()
	user := os.Getenv("USERNAME")
	if d := os.Getenv("USERDOMAIN"); d != "" && user != "" {
		user = d + `\` + user
	}
	return host, user
}

func (s *helperServer) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/v1/hello", func(w http.ResponseWriter, r *http.Request) {
		out := map[string]interface{}{"app": "remotelyOxygen-Helfer", "version": version + " (XP)", "paired": false}
		if s.authorized(r) {
			out["paired"] = true
			out["computer"], out["user"] = who()
		}
		writeJSON(w, out)
	})
	mux.HandleFunc("/v1/pair", s.pair)
	mux.HandleFunc("/v1/unpair", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" || !s.authorized(r) {
			http.Error(w, "nicht gekoppelt", http.StatusUnauthorized)
			return
		}
		s.mu.Lock()
		delete(s.pairs, r.Header.Get("Origin"))
		s.saveLocked()
		s.mu.Unlock()
		writeJSON(w, map[string]string{"ok": "1"})
	})
	f := s.files
	for p, h := range map[string]http.HandlerFunc{
		"list": f.list, "stat": f.stat, "tree": f.tree, "find": f.find, "zip": f.zip, "download": f.download,
		"upload": f.upload, "mkdir": f.mkdir, "rename": f.rename, "delete": f.del, "attr": f.attr,
	} {
		h := h
		mux.HandleFunc("/api/files/"+p, func(w http.ResponseWriter, r *http.Request) {
			if !s.authorized(r) {
				http.Error(w, "Diese Seite ist nicht mit dem Oxygen-Helfer gekoppelt", http.StatusUnauthorized)
				return
			}
			h(w, r)
		})
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host, _, err := net.SplitHostPort(r.Host)
		if err != nil || (host != "127.0.0.1" && host != "localhost") {
			http.Error(w, "falscher Host", 421)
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
		if r.Method == "OPTIONS" {
			hd.Set("Access-Control-Allow-Methods", "GET, POST")
			hd.Set("Access-Control-Allow-Headers", "Authorization, Content-Type, Range")
			hd.Set("Access-Control-Allow-Private-Network", "true")
			hd.Set("Access-Control-Max-Age", "600")
			w.WriteHeader(http.StatusNoContent)
			return
		}
		mux.ServeHTTP(w, r)
	})
}

func (s *helperServer) pair(w http.ResponseWriter, r *http.Request) {
	if r.Method != "POST" {
		http.Error(w, "Methode nicht erlaubt", http.StatusMethodNotAllowed)
		return
	}
	origin := r.Header.Get("Origin")
	select {
	case s.asking <- struct{}{}:
		defer func() { <-s.asking }()
	default:
		http.Error(w, "Auf diesem PC wartet bereits eine Rückfrage des Oxygen-Helfers", http.StatusConflict)
		return
	}
	s.mu.Lock()
	if t, ok := s.declined[origin]; ok && time.Since(t) < time.Minute {
		s.mu.Unlock()
		http.Error(w, "Zugriff wurde gerade abgelehnt – bitte in einer Minute erneut versuchen", http.StatusTooManyRequests)
		return
	}
	s.mu.Unlock()
	if !approve(origin) {
		s.mu.Lock()
		s.declined[origin] = time.Now()
		s.mu.Unlock()
		http.Error(w, "Zugriff auf diesem PC abgelehnt", http.StatusForbidden)
		return
	}
	tok := randToken(32)
	s.mu.Lock()
	now := time.Now().UTC()
	s.pairs[origin] = pairing{Origin: origin, Hash: hashToken(tok), Created: now, Used: now}
	err := s.saveLocked()
	s.mu.Unlock()
	if err != nil {
		http.Error(w, "Kopplung nicht gespeichert: "+err.Error(), http.StatusInternalServerError)
		return
	}
	c, u := who()
	writeJSON(w, map[string]string{"token": tok, "computer": c, "user": u})
}
