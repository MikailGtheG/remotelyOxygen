// Package web: Router, Anmeldung, Rollenprüfung, Sicherheits-Header und Auslieferung der Oberfläche.
package web

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"io/fs"
	"log"
	"net"
	"net/http"
	"net/url"
	"path/filepath"
	"runtime/debug"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/MikailGtheG/remotelyOxygen/internal/admin"
	"github.com/MikailGtheG/remotelyOxygen/internal/alerts"
	"github.com/MikailGtheG/remotelyOxygen/internal/audit"
	"github.com/MikailGtheG/remotelyOxygen/internal/auth"
	"github.com/MikailGtheG/remotelyOxygen/internal/chat"
	"github.com/MikailGtheG/remotelyOxygen/internal/config"
	"github.com/MikailGtheG/remotelyOxygen/internal/desktop"
	"github.com/MikailGtheG/remotelyOxygen/internal/files"
	"github.com/MikailGtheG/remotelyOxygen/internal/portfwd"
	"github.com/MikailGtheG/remotelyOxygen/internal/remote"
	"github.com/MikailGtheG/remotelyOxygen/internal/sys"
	"github.com/MikailGtheG/remotelyOxygen/internal/update"
	"github.com/MikailGtheG/remotelyOxygen/internal/wsock"
)

const (
	csrfHeader   = "X-Oxygen-CSRF"
	oidcCookie   = "__Host-oxy_oidc"
	loginFailMax = 5
	loginFailWin = 15 * time.Minute
	maxLoginBody = 4096
	failDelay    = 400 * time.Millisecond
)

// PasswordLogin prüft ein Konto und liefert Anzeigename und SIDs (Windows) – in Tests austauschbar.
type PasswordLogin func(account, password string) (name string, sids []string, err error)

type Options struct {
	// SignIn: Agent läuft als SYSTEM am Anmeldebildschirm und bietet nur die Fernsteuerung (signInPaths)
	SignIn   bool
	Cfg      *config.Config
	Version  string
	Desktop  desktop.Desktop // nil = Fernsteuerung nicht verfügbar
	Audit    *audit.Log
	Password PasswordLogin // nil = keine Passwort-Anmeldung
	OIDC     *auth.OIDC    // nil = kein SSO
	UI       fs.FS         // Inhalt von web/
	Admin    admin.System  // nil = admin.New()
	Updater  *update.Updater
	Virtual  remote.VirtualCtl // nil = kein virtueller Monitor
	DataDir  string            // für den Zustand des virtuellen Monitors
}

type Server struct {
	o        Options
	sessions *auth.Store
	lim      *auth.Limiter
	allowMu  sync.RWMutex
	allow    []*net.IPNet
	remote   *remote.Remote
	files    *files.Handler
	sampler  *sys.Sampler
	streams  chan struct{}
	bulk     chan struct{}
	slotMu   sync.Mutex
	slots    map[string]int // belegte Verbindungsplätze je Sitzung
	lowSlots int            // belegte Plätze von Nicht-Admins (view, Gast)
	admin    *admin.Handler
	pf       *portfwd.Manager
	alerts   *alerts.Engine
	cert     atomic.Pointer[tls.Certificate]
	invites  *inviteStore
	notifyMu sync.Mutex
	notified map[string]time.Time
	watchers map[string]int
	chat     *chat.Hub
	viewers  viewerInfo
}

func New(o Options) *Server {
	s := &Server{o: o, sessions: auth.NewStore(), lim: auth.NewLimiter(loginFailMax, loginFailWin),
		invites: newInviteStore(), notified: map[string]time.Time{}}
	s.streams = make(chan struct{}, 16)
	s.bulk = make(chan struct{}, 8)
	s.slots = map[string]int{}
	if o.Desktop != nil {
		s.remote = remote.New(o.Desktop)
		if o.Virtual != nil {
			file := ""
			if o.DataDir != "" {
				file = filepath.Join(o.DataDir, "vdisplay.json")
			}
			s.remote.SetVirtualCtl(o.Virtual, file)
			go s.remote.WatchHeadless(context.Background(), 15*time.Second)
		}
	}
	if o.Admin == nil {
		o.Admin = admin.New()
		s.o.Admin = o.Admin
	}
	s.admin = admin.NewHandler(o.Admin, s.auditReq)
	s.chat = chat.New()
	// Alte Schnittstelle „Nachricht an den Benutzer“ landet ebenfalls im Chat
	s.admin.SendMessage = func(r *http.Request, text string) error {
		if sess := s.sessions.FromRequest(r); sess != nil {
			_, err := s.sendPeer(sess, r, text)
			return err
		}
		_, err := s.chat.SendRemote("", text)
		return err
	}
	s.files = &files.Handler{MaxUpload: int64(o.Cfg.UploadMaxMB) << 20, Audit: s.auditReq}
	s.sampler = sys.StartSampler(2*time.Second, 120)
	s.pf = portfwd.New()
	s.pf.Audit = func(a string, d map[string]string) { s.o.Audit.Write(a, "", "", d) }
	s.alerts = alerts.New(s.alertProbe())
	s.applyConfig()
	if !o.SignIn {
		go s.alerts.Run(make(chan struct{}))
		go s.autoPriority()
	}
	return s
}

// applyConfig übernimmt Werte, die zur Laufzeit geändert werden können.
func (s *Server) applyConfig() {
	var allow []*net.IPNet
	var pf []config.PortForward
	var al *config.Alerts
	var lo *config.Lockout
	var upMB int
	var us update.Settings
	s.o.Cfg.Read(func(c *config.Config) {
		for _, a := range c.Allow {
			if n, err := config.ParseCIDR(a); err == nil {
				allow = append(allow, n)
			}
		}
		pf, al, lo, upMB, us = c.PortForward, c.Alerts, c.Lockout, c.UploadMaxMB, c.Update
	})
	s.allowMu.Lock()
	s.allow = allow
	s.allowMu.Unlock()
	if !s.o.SignIn { // keine Weiterleitungen mit SYSTEM-Rechten
		s.pf.Apply(pf)
	}
	s.alerts.Apply(al)
	if lo != nil {
		s.lim.SetLimits(lo.MaxFailures, time.Duration(lo.WindowMinutes)*time.Minute)
	} else {
		s.lim.SetLimits(loginFailMax, loginFailWin)
	}
	s.files.SetMaxUpload(int64(upMB) << 20)
	if s.o.Updater != nil {
		s.o.Updater.Apply(us)
	}
}

// LoadCert lädt Zertifikat und Schlüssel (beim Start und nach einem Austausch über die Oberfläche).
func (s *Server) LoadCert(certFile, keyFile string) error {
	c, err := tls.LoadX509KeyPair(certFile, keyFile)
	if err != nil {
		return err
	}
	s.cert.Store(&c)
	return nil
}

// GetCertificate für tls.Config – erlaubt den Zertifikatswechsel ohne Neustart.
func (s *Server) GetCertificate(*tls.ClientHelloInfo) (*tls.Certificate, error) {
	if c := s.cert.Load(); c != nil {
		return c, nil
	}
	return nil, errors.New("kein Zertifikat geladen")
}

// Sessions gibt den Sitzungsspeicher frei (Tests).
func (s *Server) Sessions() *auth.Store { return s.sessions }

// SetPhase zeigt den Zuschauern den Stand der Windows-Anmeldung ("logon" = Desktop wird geladen, "" = keine).
func (s *Server) SetPhase(phase string) {
	if s.remote != nil {
		s.remote.SetPhase(phase)
	}
}

// Handover liefert die Sitzungen für den Agenten, der diesen ablöst. Danach darf dieser Server keine
// Anfragen mehr annehmen: stop schließt ihn, erst dann enden die Sitzungen und mit ihnen die Verbindungen.
func (s *Server) Handover(stop func()) ([]byte, error) {
	data, err := s.sessions.Export()
	if err != nil {
		return nil, err
	}
	s.SetPhase("logon")
	time.Sleep(150 * time.Millisecond) // Meldung noch zustellen
	stop()
	s.sessions.RevokeAll()
	return data, nil
}

func clientIP(r *http.Request) string {
	h, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return h
}

// sameOrigin: Origin muss exakt https://<eigener Host> sein.
func sameOrigin(r *http.Request) bool {
	o := r.Header.Get("Origin")
	if o == "" {
		return false
	}
	u, err := url.Parse(o)
	return err == nil && u.Scheme == "https" && strings.EqualFold(u.Host, r.Host) && u.Path == ""
}

func (s *Server) auditReq(r *http.Request, action string, detail map[string]string) {
	user := ""
	if sess := s.sessions.FromRequest(r); sess != nil {
		user = sess.Name
	}
	s.o.Audit.Write(action, user, clientIP(r), detail)
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

// ------------------------------------------------------------------ Middleware

// style-src-elem erlaubt <style>-Elemente, die xterm.js zur Laufzeit anlegt; style=""-Attribute im Markup
// bleiben verboten. Für Skripte gilt ausschließlich 'self' – kein inline, kein eval.
const csp = "default-src 'none'; script-src 'self'; style-src 'self'; style-src-elem 'self' 'unsafe-inline'; " +
	"style-src-attr 'none'; img-src 'self' blob: data:; " +
	"connect-src 'self' http://127.0.0.1:16501; font-src 'self'; media-src 'self'; frame-ancestors 'none'; form-action 'self'; base-uri 'none'"

func (s *Server) allowed(ipStr string) bool {
	s.allowMu.RLock()
	defer s.allowMu.RUnlock()
	if len(s.allow) == 0 {
		return true
	}
	ip := net.ParseIP(ipStr)
	for _, n := range s.allow {
		if ip != nil && n.Contains(ip) {
			return true
		}
	}
	return false
}

// recoverer: Ein Fehler in einem Handler darf nie den Agenten beenden.
func recoverer(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if v := recover(); v != nil {
				if v == http.ErrAbortHandler {
					panic(v)
				}
				log.Printf("Fehler in %s %s: %v\n%s", r.Method, r.URL.Path, v, debug.Stack())
				http.Error(w, "interner Fehler", http.StatusInternalServerError)
			}
		}()
		h.ServeHTTP(w, r)
	})
}

func (s *Server) secure(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !s.allowed(clientIP(r)) {
			http.Error(w, "Zugriff verweigert", http.StatusForbidden)
			return
		}
		hd := w.Header()
		hd.Set("Content-Security-Policy", csp)
		hd.Set("X-Content-Type-Options", "nosniff")
		hd.Set("X-Frame-Options", "DENY")
		hd.Set("Referrer-Policy", "same-origin") // "no-referrer" ließe Chromium bei Formularen Origin: null senden
		hd.Set("Strict-Transport-Security", "max-age=31536000")
		hd.Set("Cross-Origin-Opener-Policy", "same-origin")
		hd.Set("Cross-Origin-Resource-Policy", "same-origin")
		hd.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=(), payment=()")
		if strings.HasPrefix(r.URL.Path, "/api/") || strings.HasPrefix(r.URL.Path, "/auth/") {
			hd.Set("Cache-Control", "no-store")
		}
		h.ServeHTTP(w, r)
	})
}

// signInPaths: Am Anmeldebildschirm läuft der Agent als SYSTEM. Er bietet dort nur, was auch Tastatur und
// Bildschirm vor Ort bieten. Dateien, Terminal, Verwaltung und Einstellungen gibt es erst im Agenten des
// angemeldeten Benutzers. Alles, was hier nicht steht, ist gesperrt – auch künftige Routen.
var signInPaths = map[string]bool{
	"/auth/logout": true, "/api/activity": true, "/api/me": true, "/api/sys/info": true, "/api/sys/load": true,
	"/api/remote/stream": true, "/api/remote/input": true, "/api/remote/modes": true, "/api/remote/mode": true,
	"/api/remote/virtual": true, "/api/remote/annotation": true, "/api/remote/client": true,
	"/api/remote/signin": true,
}

// signInPublic: Routen ohne Sitzung, die am Anmeldebildschirm erreichbar bleiben.
var signInPublic = map[string]bool{
	"/auth/methods": true, "/auth/login": true, "/auth/oidc/start": true, "/auth/oidc/callback": true,
}

func (s *Server) signInGate(h http.Handler) http.Handler {
	if !s.o.SignIn {
		return h
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := r.URL.Path
		dynamic := strings.HasPrefix(p, "/api") || strings.HasPrefix(p, "/auth") || strings.HasPrefix(p, "/updates")
		if dynamic && !signInPaths[p] && !signInPublic[p] {
			http.Error(w, "Erst nach der Windows-Anmeldung verfügbar", http.StatusServiceUnavailable)
			return
		}
		h.ServeHTTP(w, r)
	})
}

type handlerFunc func(w http.ResponseWriter, r *http.Request, sess *auth.Session)

// require ist der einzige Weg, einen /api/-Handler zu registrieren: Sitzung, Rolle und – für alles
// außer GET – Origin und CSRF-Token werden geprüft. WebSockets brauchen immer den eigenen Origin.
func (s *Server) require(role string, h handlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		sess := s.sessions.FromRequest(r)
		if sess == nil {
			http.Error(w, "nicht angemeldet", http.StatusUnauthorized)
			return
		}
		if !auth.AtLeast(sess.Role, role) {
			http.Error(w, "keine Berechtigung", http.StatusForbidden)
			return
		}
		// Gäste (Einladungslink) dürfen ausschließlich die Fernsteuerung benutzen
		if sess.Guest && !guestPaths[r.URL.Path] {
			http.Error(w, "keine Berechtigung", http.StatusForbidden)
			return
		}
		switch {
		case wsock.IsUpgrade(r):
			if !sameOrigin(r) {
				http.Error(w, "falscher Origin", http.StatusForbidden)
				return
			}
		case r.Method == http.MethodGet || r.Method == http.MethodHead:
		case r.Method == http.MethodPost:
			if !sameOrigin(r) || !sess.CheckCSRF(r.Header.Get(csrfHeader)) {
				http.Error(w, "CSRF-Prüfung fehlgeschlagen", http.StatusForbidden)
				return
			}
		default:
			http.Error(w, "Methode nicht erlaubt", http.StatusMethodNotAllowed)
			return
		}
		if r.Method == http.MethodPost && r.URL.Path != "/api/activity" {
			if s.sessions.Get(sess.ID) == nil {
				http.Error(w, "Sitzung abgelaufen", http.StatusUnauthorized)
				return
			}
		}
		var pool chan struct{}
		switch r.URL.Path {
		case "/api/term", "/api/remote/input", "/api/remote/stream":
			pool = s.streams
		case "/api/files/upload", "/api/files/download", "/api/files/tree", "/api/files/find", "/api/files/zip", "/api/files/attr":
			pool = s.bulk
		}
		if pool != nil {
			release, ok := s.acquire(pool, sess, pool == s.streams)
			if !ok {
				w.Header().Set("Retry-After", "5")
				http.Error(w, "Zu viele gleichzeitige Vorgänge", http.StatusTooManyRequests)
				return
			}
			defer release()
		}
		h(w, r, sess)
	}
}

func plain(h http.HandlerFunc) handlerFunc {
	return func(w http.ResponseWriter, r *http.Request, _ *auth.Session) { h(w, r) }
}

// ------------------------------------------------------------------ Routen

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	admin, view := config.RoleAdmin, config.RoleView

	// öffentlich: Oberfläche (enthält keine Daten) und Anmeldung
	mux.Handle("GET /", http.FileServer(http.FS(s.o.UI)))
	mux.HandleFunc("GET /auth/methods", s.handleMethods)
	mux.HandleFunc("POST /auth/login", s.handleLogin)
	mux.HandleFunc("GET /auth/oidc/start", s.handleOIDCStart)
	mux.HandleFunc("GET /auth/oidc/callback", s.handleOIDCCallback)
	mux.HandleFunc("POST /auth/logout", s.require(view, s.handleLogout))

	mux.HandleFunc("POST /api/activity", s.require(view, func(w http.ResponseWriter, r *http.Request, sess *auth.Session) {
		if s.sessions.Get(sess.ID) == nil {
			http.Error(w, "Sitzung abgelaufen", http.StatusUnauthorized)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	mux.HandleFunc("GET /api/me", s.require(view, s.handleMe))
	mux.HandleFunc("GET /api/sys/info", s.require(view, plain(sys.InfoHandler(s.o.Version))))
	mux.HandleFunc("GET /api/sys/procs", s.require(admin, plain(sys.ProcsHandler)))
	mux.HandleFunc("GET /api/sys/load", s.require(view, plain(s.sampler.LoadHandler)))
	mux.HandleFunc("GET /api/sys/drives", s.require(view, plain(sys.DrivesHandler)))
	mux.HandleFunc("GET /api/audit/recent", s.require(admin, plain(s.handleAudit)))
	mux.HandleFunc("POST /api/sys/kill", s.require(admin, plain(sys.KillHandler(s.auditReq))))

	mux.HandleFunc("GET /api/files/list", s.require(admin, plain(s.files.ListHandler)))
	mux.HandleFunc("GET /api/files/download", s.require(admin, plain(s.files.DownloadHandler)))
	mux.HandleFunc("POST /api/files/upload", s.require(admin, plain(s.files.UploadHandler)))
	mux.HandleFunc("POST /api/files/mkdir", s.require(admin, plain(s.files.MkdirHandler)))
	mux.HandleFunc("POST /api/files/rename", s.require(admin, plain(s.files.RenameHandler)))
	mux.HandleFunc("POST /api/files/delete", s.require(admin, plain(s.files.DeleteHandler)))
	mux.HandleFunc("GET /api/files/stat", s.require(admin, plain(s.files.StatHandler)))
	mux.HandleFunc("GET /api/files/tree", s.require(admin, plain(s.files.TreeHandler)))
	mux.HandleFunc("GET /api/files/find", s.require(admin, plain(s.files.FindHandler)))
	mux.HandleFunc("GET /api/files/zip", s.require(admin, plain(s.files.ZipHandler)))
	mux.HandleFunc("POST /api/files/attr", s.require(admin, plain(s.files.AttrHandler)))

	mux.HandleFunc("GET /api/term", s.require(admin, s.handleTerm))
	for _, rt := range s.admin.Routes() {
		mux.HandleFunc(rt.Method+" "+rt.Path, s.require(admin, plain(rt.Fn)))
	}
	s.manageRoutes(mux)
	mux.HandleFunc("GET /api/chat", s.require(view, s.handleChatGet))
	mux.HandleFunc("POST /api/chat", s.require(view, s.handleChatSend))
	mux.HandleFunc("GET /api/chat/ws", s.require(view, s.handleChatWS))
	mux.HandleFunc("POST /api/remote/annotation", s.require(admin, s.handleAnnotation))
	mux.HandleFunc("GET /api/remote/modes", s.require(admin, s.handleModes))
	mux.HandleFunc("POST /api/remote/client", s.require(view, s.handleClientInfo))
	mux.HandleFunc("GET /api/helper/download", s.require(admin, s.handleHelperDownload))
	mux.HandleFunc("POST /api/remote/signin", s.require(admin, s.handleRemoteSignIn))
	mux.HandleFunc("POST /api/remote/mode", s.require(admin, s.handleSetMode))
	mux.HandleFunc("GET /api/remote/virtual", s.require(view, s.handleVirtual))
	mux.HandleFunc("POST /api/remote/virtual", s.require(admin, s.handleSetVirtual))
	mux.HandleFunc("GET /api/remote/stream", s.require(view, s.handleStream))
	mux.HandleFunc("GET /api/remote/input", s.require(view, s.handleInput))
	// alles andere unter /api/ ist unbekannt (nicht an den Dateiserver weiterreichen)
	mux.HandleFunc("GET /api/", func(w http.ResponseWriter, r *http.Request) { http.NotFound(w, r) })
	return recoverer(s.secure(s.signInGate(mux)))
}

// Grenzen für dauerhafte Verbindungen: höchstens slotsPerSession je Sitzung, und Nicht-Admins
// zusammen höchstens lowSlotsMax. So kann kein Gast oder Nur-Ansehen-Benutzer Admins aussperren.
const (
	slotsPerSession = 4
	lowSlotsMax     = 8
)

func (s *Server) acquire(pool chan struct{}, sess *auth.Session, stream bool) (func(), bool) {
	low := sess.Role != config.RoleAdmin
	if stream {
		s.slotMu.Lock()
		if s.slots[sess.ID] >= slotsPerSession || (low && s.lowSlots >= lowSlotsMax) {
			s.slotMu.Unlock()
			return nil, false
		}
		s.slots[sess.ID]++
		if low {
			s.lowSlots++
		}
		s.slotMu.Unlock()
	}
	unslot := func() {
		if !stream {
			return
		}
		s.slotMu.Lock()
		if s.slots[sess.ID]--; s.slots[sess.ID] <= 0 {
			delete(s.slots, sess.ID)
		}
		if low {
			s.lowSlots--
		}
		s.slotMu.Unlock()
	}
	select {
	case pool <- struct{}{}:
		return func() { <-pool; unslot() }, true
	default:
		unslot()
		return nil, false
	}
}

var guestPaths = map[string]bool{"/api/activity": true, "/api/me": true, "/api/chat": true, "/api/chat/ws": true, "/api/remote/client": true, "/api/remote/stream": true, "/api/remote/input": true, "/auth/logout": true, "/api/sys/info": true}
