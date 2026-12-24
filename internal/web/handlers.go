package web

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/MikailGtheG/remotelyOxygen/internal/auth"
	"github.com/MikailGtheG/remotelyOxygen/internal/config"
	"github.com/MikailGtheG/remotelyOxygen/internal/remote"
	"github.com/MikailGtheG/remotelyOxygen/internal/term"
	"github.com/MikailGtheG/remotelyOxygen/internal/wsock"
)

// ------------------------------------------------------------------ Anmeldung

func (s *Server) handleMethods(w http.ResponseWriter, r *http.Request) {
	m := map[string]any{"password": s.o.Password != nil, "signin": s.o.SignIn}
	if ad, ok := s.ad(); ok {
		m["password"] = true
		m["ad"] = map[string]any{"domain": ad.Domain, "local": s.o.Password != nil}
	}
	if s.o.OIDC != nil {
		m["oidc"] = map[string]string{"name": s.o.OIDC.DisplayName()}
	}
	writeJSON(w, m)
}

func (s *Server) startSession(w http.ResponseWriter, r *http.Request, id auth.Identity, opts ...func(*auth.Session)) {
	if old := s.sessions.FromRequest(r); old != nil { // Sitzungs-Fixierung verhindern
		s.sessions.Delete(old.ID)
	}
	ip, agent := clientIP(r), shortAgent(r.UserAgent())
	opts = append(opts, func(x *auth.Session) { x.IP, x.Agent = ip, agent })
	auth.SetCookie(w, s.sessions.Create(id, opts...))
	s.o.Audit.Write("login.ok", id.Name, ip, map[string]string{"source": id.Source, "role": id.Role})
}

// shortAgent: Browser und System aus dem User-Agent, z. B. „Edge · Windows“.
func shortAgent(ua string) string {
	b, o := "Browser", ""
	switch {
	case strings.Contains(ua, "Edg/"):
		b = "Edge"
	case strings.Contains(ua, "OPR/"):
		b = "Opera"
	case strings.Contains(ua, "Firefox/"):
		b = "Firefox"
	case strings.Contains(ua, "Chrome/"):
		b = "Chromium"
	case strings.Contains(ua, "Safari/"):
		b = "Safari"
	}
	switch {
	case strings.Contains(ua, "Windows"):
		o = "Windows"
	case strings.Contains(ua, "Android"):
		o = "Android"
	case strings.Contains(ua, "iPhone"), strings.Contains(ua, "iPad"):
		o = "iOS"
	case strings.Contains(ua, "Mac OS"):
		o = "macOS"
	case strings.Contains(ua, "Linux"):
		o = "Linux"
	}
	if o == "" {
		return b
	}
	return b + " · " + o
}

// handleLogin: POST {"user": "...", "password": "..."} – Windows-Konto.
func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	if !sameOrigin(r) {
		http.Error(w, "falscher Origin", http.StatusForbidden)
		return
	}
	ad, hasAD := s.ad()
	if s.o.Password == nil && !hasAD {
		http.Error(w, "Anmeldung mit Passwort ist nicht aktiviert", http.StatusNotFound)
		return
	}
	var req struct {
		User     string `json:"user"`
		Password string `json:"password"`
		AD       bool   `json:"ad"` // am Active Directory anmelden statt an diesem Computer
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
	if hasAD && !req.AD {
		// „name@firma.local“ und „FIRMA\name“ meinen das Verzeichnis, auch ohne Auswahl
		_, explicit, err := auth.ADAccount(ad, req.User)
		req.AD = err == nil && explicit
	}
	if req.AD || s.o.Password == nil {
		if !hasAD {
			http.Error(w, "Anmeldung am Active Directory ist nicht aktiviert", http.StatusNotFound)
			return
		}
		s.loginAD(w, r, ad, req.User, req.Password, ip, userKey)
		return
	}
	name, sids, err := s.o.Password(req.User, req.Password)
	role := ""
	if err == nil {
		s.o.Cfg.Read(func(c *config.Config) { role = auth.RoleForSIDs(c.Access, sids) })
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
	s.startSession(w, r, auth.Identity{Name: name, Source: "windows", Role: role}, func(x *auth.Session) { x.Groups = sids })
	writeJSON(w, map[string]string{"ok": "1"})
}

// ad liefert die Einstellungen, wenn die Anmeldung am Active Directory eingeschaltet ist.
func (s *Server) ad() (ad config.AD, ok bool) {
	s.o.Cfg.Read(func(c *config.Config) {
		if c.AD != nil && c.AD.Enabled {
			ad, ok = *c.AD, true
		}
	})
	return ad, ok
}

func (s *Server) loginAD(w http.ResponseWriter, r *http.Request, ad config.AD, account, password, ip, userKey string) {
	name, role, err := auth.ADLogin(r.Context(), ad, account, password)
	if err == nil && role != "" {
		s.startSession(w, r, auth.Identity{Name: name, Source: "ad", Role: role})
		writeJSON(w, map[string]string{"ok": "1"})
		return
	}
	reason := "no-role"
	if errors.Is(err, auth.ErrCredentials) {
		reason = "credentials"
	} else if err != nil {
		// Störung statt falscher Angaben: nicht als Fehlversuch zählen, Ursache nur ins Protokoll
		log.Printf("Active Directory: %v", err)
		s.o.Audit.Write("login.fail", account, ip, map[string]string{"source": "ad", "reason": "server"})
		http.Error(w, "Anmeldedienst nicht erreichbar", http.StatusBadGateway)
		return
	}
	s.lim.Fail("ip:"+ip, userKey)
	s.o.Audit.Write("login.fail", account, ip, map[string]string{"source": "ad", "reason": reason})
	time.Sleep(failDelay)
	http.Error(w, "Anmeldung fehlgeschlagen", http.StatusUnauthorized)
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
	role := ""
	s.o.Cfg.Read(func(c *config.Config) { role = auth.RoleForGroups(c.Access, cl.Groups) })
	if role == "" {
		s.o.Audit.Write("login.fail", cl.Name, ip, map[string]string{"source": "oidc", "reason": "no-role"})
		http.Redirect(w, r, "/?fehler=rolle", http.StatusSeeOther)
		return
	}
	s.startSession(w, r, auth.Identity{Name: cl.Name, Source: "oidc", Role: role}, func(x *auth.Session) { x.Groups = cl.Groups })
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
	if sess.Guest {
		feat["guest"] = true
		feat["control"] = sess.GuestControl
	}
	if s.o.SignIn {
		feat["signin"] = true
	} else if sess.Role == config.RoleAdmin {
		feat["files"] = true
		feat["procs"] = true
		feat["shells"] = term.Shells()
	}
	if s.remote != nil {
		feat["screens"] = s.remote.Info()
		feat["displayAvailable"] = s.remote.Available()
		feat["modes"] = s.remote.CanChangeMode()
		feat["cursor"] = s.remote.HasPointer()
		feat["tiles"] = true // Bildstrom nur mit geänderten Bereichen
		if method, ok := s.remote.CaptureMethod(); ok && sess.Role == config.RoleAdmin {
			feat["capture"] = method
		}
	}
	writeJSON(w, map[string]any{"name": sess.Name, "source": sess.Source, "role": sess.Role, "csrf": sess.CSRF, "chatPeer": chatPeer(sess),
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
	if !s.remote.Available() {
		http.Error(w, "Keine aktive Windows-Anzeige", http.StatusServiceUnavailable)
		return
	}
	defer s.trackRemote(sess.Name + " · #" + chatPeer(sess)[:6])()
	s.notifyRemote(sess)
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	stop := context.AfterFunc(sess.Context(), cancel)
	defer stop()
	s.lookupHost(sess.ID, clientIP(r))
	if sess.Role == config.RoleAdmin {
		s.remote.SelectCapture(r.URL.Query().Get("capture"))
	}
	s.remote.Stream(w, r.WithContext(ctx), sess.ID, s.viewerFor(sess, r))
}

// notifyRemote: Hinweis auf dem Bildschirm des Rechners (Einstellung „Benutzer benachrichtigen“),
// je Sitzung höchstens alle 10 Minuten.
func (s *Server) notifyRemote(sess *auth.Session) {
	on := false
	s.o.Cfg.Read(func(c *config.Config) { on = c.Remote != nil && c.Remote.NotifyUser })
	if !on || s.admin == nil || s.o.SignIn { // am Anmeldebildschirm ist niemand, dem eine Meldung gälte
		return
	}
	s.notifyMu.Lock()
	last := s.notified[sess.ID]
	if time.Since(last) < 10*time.Minute {
		s.notifyMu.Unlock()
		return
	}
	s.notified[sess.ID] = time.Now()
	s.notifyMu.Unlock()
	// Mit Chatfenster vor Ort reicht der Hinweis im Chat (und die Anzeige oben) – keine Meldungsbox.
	s.chat.Note(sess.Name + " · #" + chatPeer(sess)[:6] + " hat die Fernsteuerung gestartet.")
	if !s.chat.Since(s.chat.Last()).Window {
		_ = s.admin.Sys.Message("remotelyOxygen", sess.Name+" ist per Fernsteuerung mit diesem Rechner verbunden.")
	}
}

func (s *Server) handleInput(w http.ResponseWriter, r *http.Request, sess *auth.Session) {
	if !s.remote.Available() {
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
	viewOnly := (sess.Role != config.RoleAdmin && !(sess.Guest && sess.GuestControl)) || r.URL.Query().Get("view") == "1"
	defer s.trackRemote(sess.Name + " · #" + chatPeer(sess)[:6])()
	ip := clientIP(r)
	s.o.Audit.Write("remote.start", sess.Name, ip, map[string]string{"viewOnly": strconv.FormatBool(viewOnly)})
	start := time.Now()
	s.lookupHost(sess.ID, ip)
	s.remote.Input(ws, viewOnly, sess.ID, s.viewerFor(sess, r), sess.Role == config.RoleAdmin)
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

// Bild und Eingaben derselben Sitzung werden im lokalen Status zusammengefasst.
func (s *Server) trackRemote(name string) func() {
	s.notifyMu.Lock()
	if s.watchers == nil {
		s.watchers = make(map[string]int)
	}
	s.watchers[name]++
	s.notifyMu.Unlock()
	return func() {
		s.notifyMu.Lock()
		defer s.notifyMu.Unlock()
		if s.watchers[name]--; s.watchers[name] <= 0 {
			delete(s.watchers, name)
		}
	}
}

func (s *Server) RemoteUsers() []string {
	s.notifyMu.Lock()
	defer s.notifyMu.Unlock()
	names := make([]string, 0, len(s.watchers))
	for name := range s.watchers {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

func (s *Server) handleAnnotation(w http.ResponseWriter, r *http.Request, sess *auth.Session) {
	if s.remote == nil {
		http.Error(w, "Fernsteuerung nicht verfügbar", http.StatusNotFound)
		return
	}
	var a remote.Annotation
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024))
	dec.DisallowUnknownFields()
	if dec.Decode(&a) != nil || dec.Decode(new(any)) != io.EOF || !s.remote.Annotate(sess.ID, a) {
		http.Error(w, "Ungültige Markierung oder Zeichenfläche voll", http.StatusBadRequest)
		return
	}
	if a.Tool == "clear" { // Zeichnen selbst ist keine Systemänderung; nur das Löschen für alle wird festgehalten
		s.o.Audit.Write("remote.annotation", sess.Name, clientIP(r), map[string]string{"tool": a.Tool})
	}
	ok(w)
}

// GET /api/remote/modes: aktuelle und wählbare Auflösungen des Hauptbildschirms.
func (s *Server) handleModes(w http.ResponseWriter, r *http.Request, sess *auth.Session) {
	if s.remote == nil {
		http.Error(w, "Fernsteuerung nicht verfügbar", http.StatusNotFound)
		return
	}
	cur, all, changed, err := s.remote.DisplayModes(r.URL.Query().Get("device"))
	if err != nil {
		http.Error(w, err.Error(), http.StatusNotImplemented)
		return
	}
	writeJSON(w, map[string]any{"current": cur, "modes": all, "changed": changed})
}

// POST /api/remote/mode {"w":1280,"h":720}, {"fit":true,"w":…,"h":…} (beste angebotene Auflösung für ein Fenster dieser
// Größe, Antwort {"w","h","changed"}) oder {"restore":true}. Gilt bis zum Ende der letzten
// Fernsteuerung, danach stellt der Agent die Windows-Einstellung wieder her.
func (s *Server) handleSetMode(w http.ResponseWriter, r *http.Request, sess *auth.Session) {
	if s.remote == nil {
		http.Error(w, "Fernsteuerung nicht verfügbar", http.StatusNotFound)
		return
	}
	var req struct {
		W, H    int
		Fit     bool
		Restore bool
		Device  string
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 256))
	if dec.Decode(&req) != nil {
		http.Error(w, "Ungültige Anfrage", http.StatusBadRequest)
		return
	}
	if req.Fit {
		m, changed, err := s.remote.FitDisplayMode(req.Device, req.W, req.H)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		if changed {
			s.o.Audit.Write("remote.mode", sess.Name, clientIP(r), map[string]string{
				"mode": strconv.Itoa(m.W) + "x" + strconv.Itoa(m.H), "device": req.Device, "fit": "true"})
		}
		writeJSON(w, map[string]any{"w": m.W, "h": m.H, "changed": changed})
		return
	}
	var err error
	detail := map[string]string{"restore": "true"}
	if req.Restore {
		err = s.remote.RestoreDisplay(req.Device)
	} else {
		err = s.remote.SetDisplayMode(req.Device, req.W, req.H)
		detail = map[string]string{"mode": strconv.Itoa(req.W) + "x" + strconv.Itoa(req.H)}
	}
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	detail["device"] = req.Device
	s.o.Audit.Write("remote.mode", sess.Name, clientIP(r), detail)
	ok(w)
}

// POST /api/remote/signin {"password":"…"}: mit dem eigenen Windows-Konto am Rechner anmelden, entsperren oder
// eine UAC-Abfrage bestätigen. Der Browser schickt das Kennwort nur für diesen Aufruf. Es wird geprüft, bevor
// es getippt wird, damit am Rechner kein Fehlversuch entsteht, und weder gespeichert noch protokolliert.
func (s *Server) handleRemoteSignIn(w http.ResponseWriter, r *http.Request, sess *auth.Session) {
	if s.remote == nil || s.o.Password == nil || sess.Guest || sess.Source != "windows" {
		http.Error(w, "Nur mit einem Windows-Konto möglich", http.StatusForbidden)
		return
	}
	var req struct {
		Password string `json:"password"`
	}
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, maxLoginBody)).Decode(&req) != nil || req.Password == "" {
		http.Error(w, "Ungültige Anfrage", http.StatusBadRequest)
		return
	}
	ip := clientIP(r)
	userKey := "user:" + strings.ToLower(sess.Name)
	if s.lim.Blocked("ip:"+ip, userKey) {
		http.Error(w, "Zu viele Fehlversuche. Bitte später erneut versuchen.", http.StatusTooManyRequests)
		return
	}
	if name, _, err := s.o.Password(sess.Name, req.Password); err != nil || !strings.EqualFold(name, sess.Name) {
		s.lim.Fail("ip:"+ip, userKey)
		s.o.Audit.Write("remote.signin.fail", sess.Name, ip, map[string]string{"reason": "credentials"})
		time.Sleep(failDelay)
		http.Error(w, "Das Kennwort ist falsch", http.StatusForbidden)
		return
	}
	if err := s.remote.SignIn(sess.Name, req.Password); err != nil {
		s.o.Audit.Write("remote.signin.fail", sess.Name, ip, map[string]string{"reason": err.Error()})
		http.Error(w, err.Error(), http.StatusConflict)
		return
	}
	s.o.Audit.Write("remote.signin", sess.Name, ip, nil)
	ok(w)
}

// GET /api/remote/virtual: Zustand des virtuellen Monitors und alle Monitore.
func (s *Server) handleVirtual(w http.ResponseWriter, r *http.Request, sess *auth.Session) {
	if s.remote == nil {
		http.Error(w, "Fernsteuerung nicht verfügbar", http.StatusNotFound)
		return
	}
	writeJSON(w, map[string]any{"virtual": s.remote.VirtualState(), "monitors": s.remote.Monitors()})
}

// POST /api/remote/virtual {"mode":"session"|"always"|"off"}: nur Admins.
func (s *Server) handleSetVirtual(w http.ResponseWriter, r *http.Request, sess *auth.Session) {
	if s.remote == nil {
		http.Error(w, "Fernsteuerung nicht verfügbar", http.StatusNotFound)
		return
	}
	var req struct{ Mode string }
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 256)).Decode(&req) != nil {
		http.Error(w, "Ungültige Anfrage", http.StatusBadRequest)
		return
	}
	if err := s.remote.SetVirtual(req.Mode); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	s.o.Audit.Write("remote.virtual", sess.Name, clientIP(r), map[string]string{"mode": req.Mode})
	writeJSON(w, map[string]any{"virtual": s.remote.VirtualState(), "monitors": s.remote.Monitors()})
}
