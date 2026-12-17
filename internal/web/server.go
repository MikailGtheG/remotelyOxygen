// Package web: Router, Anmeldung, Rollenprüfung, Sicherheits-Header und Auslieferung der Oberfläche.
package web

import (
	"encoding/json"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/MikailGtheG/remotelyOxygen/internal/audit"
	"github.com/MikailGtheG/remotelyOxygen/internal/auth"
	"github.com/MikailGtheG/remotelyOxygen/internal/config"
	"github.com/MikailGtheG/remotelyOxygen/internal/desktop"
	"github.com/MikailGtheG/remotelyOxygen/internal/files"
	"github.com/MikailGtheG/remotelyOxygen/internal/remote"
	"github.com/MikailGtheG/remotelyOxygen/internal/sys"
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
	Cfg      *config.Config
	Version  string
	Desktop  desktop.Desktop // nil = Fernsteuerung nicht verfügbar
	Audit    *audit.Log
	Password PasswordLogin // nil = keine Passwort-Anmeldung
	OIDC     *auth.OIDC    // nil = kein SSO
	UI       fs.FS         // Inhalt von web/
}

type Server struct {
	o        Options
	sessions *auth.Store
	lim      *auth.Limiter
	allow    []*net.IPNet
	remote   *remote.Remote
	files    *files.Handler
	sampler  *sys.Sampler
	streams  chan struct{}
	bulk     chan struct{}
}

func New(o Options) *Server {
	s := &Server{o: o, sessions: auth.NewStore(), lim: auth.NewLimiter(loginFailMax, loginFailWin)}
	s.streams = make(chan struct{}, 16)
	s.bulk = make(chan struct{}, 8)
	for _, a := range o.Cfg.Allow {
		if n, err := config.ParseCIDR(a); err == nil {
			s.allow = append(s.allow, n)
		}
	}
	if o.Desktop != nil {
		s.remote = remote.New(o.Desktop)
	}
	s.files = &files.Handler{MaxUpload: int64(max(o.Cfg.UploadMaxMB, 1)) << 20, Audit: s.auditReq}
	s.sampler = sys.StartSampler(2*time.Second, 120)
	return s
}

// Sessions gibt den Sitzungsspeicher frei (Tests).
func (s *Server) Sessions() *auth.Store { return s.sessions }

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
	"connect-src 'self'; font-src 'self'; media-src 'self'; frame-ancestors 'none'; form-action 'self'; base-uri 'none'"

func (s *Server) secure(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if len(s.allow) > 0 {
			ip := net.ParseIP(clientIP(r))
			ok := false
			for _, n := range s.allow {
				ok = ok || (ip != nil && n.Contains(ip))
			}
			if !ok {
				http.Error(w, "Zugriff verweigert", http.StatusForbidden)
				return
			}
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
		var pool chan struct{}
		switch r.URL.Path {
		case "/api/term", "/api/remote/input", "/api/remote/stream":
			pool = s.streams
		case "/api/files/upload", "/api/files/download", "/api/files/tree", "/api/files/find", "/api/files/zip", "/api/files/attr":
			pool = s.bulk
		}
		if pool != nil {
			select {
			case pool <- struct{}{}:
				defer func() { <-pool }()
			default:
				w.Header().Set("Retry-After", "5")
				http.Error(w, "Zu viele gleichzeitige Vorgänge", http.StatusTooManyRequests)
				return
			}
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
	mux.HandleFunc("GET /api/remote/stream", s.require(view, s.handleStream))
	mux.HandleFunc("GET /api/remote/input", s.require(view, s.handleInput))
	// alles andere unter /api/ ist unbekannt (nicht an den Dateiserver weiterreichen)
	mux.HandleFunc("GET /api/", func(w http.ResponseWriter, r *http.Request) { http.NotFound(w, r) })
	return s.secure(mux)
}
