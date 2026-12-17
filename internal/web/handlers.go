package web

import (
	"context"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/MikailGtheG/remotelyOxygen/internal/auth"
	"github.com/MikailGtheG/remotelyOxygen/internal/config"
	"github.com/MikailGtheG/remotelyOxygen/internal/term"
	"github.com/MikailGtheG/remotelyOxygen/internal/wsock"
)

// ------------------------------------------------------------------ Anmeldung

func (s *Server) handleMethods(w http.ResponseWriter, r *http.Request) {
	m := map[string]any{"password": s.o.Password != nil}
	if s.o.OIDC != nil {
		m["oidc"] = map[string]string{"name": s.o.OIDC.DisplayName()}
	}
	writeJSON(w, m)
}

func (s *Server) startSession(w http.ResponseWriter, r *http.Request, id auth.Identity) {
	if old := s.sessions.FromRequest(r); old != nil { // Sitzungs-Fixierung verhindern
		s.sessions.Delete(old.ID)
	}
	auth.SetCookie(w, s.sessions.Create(id))
	s.o.Audit.Write("login.ok", id.Name, clientIP(r), map[string]string{"source": id.Source, "role": id.Role})
}

// handleLogin: POST {"user": "...", "password": "..."} – Windows-Konto.
func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	if !sameOrigin(r) {
		http.Error(w, "falscher Origin", http.StatusForbidden)
		return
	}
	if s.o.Password == nil {
		http.Error(w, "Anmeldung mit Passwort ist nicht aktiviert", http.StatusNotFound)
		return
	}
	var req struct {
		User     string `json:"user"`
		Password string `json:"password"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, maxLoginBody)).Decode(&req); err != nil || req.User == "" {
		http.Error(w, "ungültige Anfrage", http.StatusBadRequest)
		return
	}
	ip := clientIP(r)
	userKey := "user:" + strings.ToLower(strings.TrimSpace(req.User))
	if s.lim.Blocked("ip:"+ip, userKey) {
		s.o.Audit.Write("login.blocked", req.User, ip, nil)
		http.Error(w, "Zu viele Fehlversuche. Bitte später erneut versuchen.", http.StatusTooManyRequests)
		return
	}
	name, sids, err := s.o.Password(req.User, req.Password)
	role := ""
	if err == nil {
		role = auth.RoleForSIDs(s.o.Cfg.Access, sids)
	}
	if err != nil || role == "" {
		// Ohne Rolle gilt das wie ein Fehlversuch – von außen nicht unterscheidbar.
		s.lim.Fail("ip:"+ip, userKey)
		reason := "credentials"
		if err == nil {
			reason = "no-role"
		}
		s.o.Audit.Write("login.fail", req.User, ip, map[string]string{"reason": reason})
		time.Sleep(failDelay)
		http.Error(w, "Anmeldung fehlgeschlagen", http.StatusUnauthorized)
		return
	}
	s.startSession(w, r, auth.Identity{Name: name, Source: "windows", Role: role})
	writeJSON(w, map[string]string{"ok": "1"})
}

func (s *Server) handleOIDCStart(w http.ResponseWriter, r *http.Request) {
	if s.o.OIDC == nil {
		http.NotFound(w, r)
		return
	}
	redirect, state, err := s.o.OIDC.Start(r.Context())
	if err != nil {
		log.Printf("OIDC: %v", err)
		http.Error(w, "Anmeldedienst nicht erreichbar", http.StatusBadGateway)
		return
	}
	// state zusätzlich im Browser binden: Schutz vor Login-CSRF. Lax, weil der Rücksprung eine
	// seitenübergreifende Navigation ist.
	http.SetCookie(w, &http.Cookie{Name: oidcCookie, Value: state, Path: "/", Secure: true, HttpOnly: true,
		SameSite: http.SameSiteLaxMode, MaxAge: 600})
	http.Redirect(w, r, redirect, http.StatusFound)
}

func (s *Server) handleOIDCCallback(w http.ResponseWriter, r *http.Request) {
	if s.o.OIDC == nil {
		http.NotFound(w, r)
		return
	}
	q := r.URL.Query()
	c, err := r.Cookie(oidcCookie)
	http.SetCookie(w, &http.Cookie{Name: oidcCookie, Value: "", Path: "/", Secure: true, HttpOnly: true, MaxAge: -1})
	ip := clientIP(r)
	if err != nil || c.Value == "" || c.Value != q.Get("state") || q.Get("code") == "" {
		s.o.Audit.Write("login.fail", "", ip, map[string]string{"source": "oidc", "reason": "state"})
		http.Redirect(w, r, "/?fehler=sso", http.StatusSeeOther)
		return
	}
	cl, err := s.o.OIDC.Finish(r.Context(), q.Get("state"), q.Get("code"))
	if err != nil {
		log.Printf("OIDC: %v", err)
		s.o.Audit.Write("login.fail", "", ip, map[string]string{"source": "oidc", "reason": "token"})
		http.Redirect(w, r, "/?fehler=sso", http.StatusSeeOther)
		return
	}
	role := auth.RoleForGroups(s.o.Cfg.Access, cl.Groups)
	if role == "" {
		s.o.Audit.Write("login.fail", cl.Name, ip, map[string]string{"source": "oidc", "reason": "no-role"})
		http.Redirect(w, r, "/?fehler=rolle", http.StatusSeeOther)
		return
	}
	s.startSession(w, r, auth.Identity{Name: cl.Name, Source: "oidc", Role: role})
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request, sess *auth.Session) {
	s.sessions.Delete(sess.ID)
	auth.ClearCookie(w)
	s.o.Audit.Write("logout", sess.Name, clientIP(r), nil)
	writeJSON(w, map[string]string{"ok": "1"})
}

func (s *Server) handleMe(w http.ResponseWriter, r *http.Request, sess *auth.Session) {
	feat := map[string]any{"remote": s.remote != nil}
	if sess.Role == config.RoleAdmin {
		feat["files"] = true
		feat["procs"] = true
		feat["shells"] = term.Shells()
	}
	if s.remote != nil {
		feat["screens"] = s.remote.Info()
	}
	writeJSON(w, map[string]any{"name": sess.Name, "source": sess.Source, "role": sess.Role, "csrf": sess.CSRF,
		"version": s.o.Version, "features": feat})
}

// ------------------------------------------------------------------ Terminal / Fernsteuerung

func (s *Server) handleTerm(w http.ResponseWriter, r *http.Request, sess *auth.Session) {
	q := r.URL.Query()
	shell := q.Get("shell")
	cols, _ := strconv.Atoi(q.Get("c"))
	rows, _ := strconv.Atoi(q.Get("r"))
	ws, err := wsock.Upgrade(w, r.WithContext(sess.Context()))
	if err != nil {
		return
	}
	defer ws.Close()
	stop := context.AfterFunc(sess.Context(), func() { ws.Close() })
	defer stop()
	if sess.Context().Err() != nil {
		return
	}
	ip := clientIP(r)
	s.o.Audit.Write("term.start", sess.Name, ip, map[string]string{"shell": shell})
	start := time.Now()
	if err := term.Serve(ws, shell, cols, rows); err != nil {
		_ = ws.WriteText(`{"t":"error","s":"Shell konnte nicht gestartet werden"}`)
		log.Printf("Terminal: %v", err)
	}
	s.o.Audit.Write("term.end", sess.Name, ip, map[string]string{"shell": shell,
		"seconds": strconv.Itoa(int(time.Since(start).Seconds()))})
}

func (s *Server) handleStream(w http.ResponseWriter, r *http.Request, sess *auth.Session) {
	if s.remote == nil || r.Method != http.MethodGet {
		http.Error(w, "Fernsteuerung nicht verfügbar", http.StatusNotFound)
		return
	}
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	stop := context.AfterFunc(sess.Context(), cancel)
	defer stop()
	s.remote.Stream(w, r.WithContext(ctx))
}

func (s *Server) handleInput(w http.ResponseWriter, r *http.Request, sess *auth.Session) {
	if s.remote == nil {
		http.Error(w, "Fernsteuerung nicht verfügbar", http.StatusNotFound)
		return
	}
	ws, err := wsock.Upgrade(w, r.WithContext(sess.Context()))
	if err != nil {
		return
	}
	defer ws.Close()
	stop := context.AfterFunc(sess.Context(), func() { ws.Close() })
	defer stop()
	if sess.Context().Err() != nil {
		return
	}
	// Host-Bildschirmüberwachung: auch Admins können bewusst nur zusehen (?view=1)
	viewOnly := sess.Role != config.RoleAdmin || r.URL.Query().Get("view") == "1"
	ip := clientIP(r)
	s.o.Audit.Write("remote.start", sess.Name, ip, map[string]string{"viewOnly": strconv.FormatBool(viewOnly)})
	start := time.Now()
	s.remote.Input(ws, viewOnly)
	s.o.Audit.Write("remote.end", sess.Name, ip, map[string]string{"seconds": strconv.Itoa(int(time.Since(start).Seconds()))})
}

// handleAudit: GET ?n=20&prefix=login. – die letzten Ereignisse aus dem Audit-Log.
func (s *Server) handleAudit(w http.ResponseWriter, r *http.Request) {
	n, _ := strconv.Atoi(r.URL.Query().Get("n"))
	if n <= 0 || n > 500 {
		n = 50
	}
	writeJSON(w, s.o.Audit.Recent(n, r.URL.Query().Get("prefix")))
}
