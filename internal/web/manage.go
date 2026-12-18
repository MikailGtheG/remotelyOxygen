package web

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/MikailGtheG/remotelyOxygen/internal/alerts"
	"github.com/MikailGtheG/remotelyOxygen/internal/auth"
	"github.com/MikailGtheG/remotelyOxygen/internal/config"
	"github.com/MikailGtheG/remotelyOxygen/internal/sys"
	"github.com/MikailGtheG/remotelyOxygen/internal/update"
)

func (s *Server) manageRoutes(mux *http.ServeMux) {
	admin := config.RoleAdmin
	a := func(method, path string, h handlerFunc) { mux.HandleFunc(method+" "+path, s.require(admin, h)) }

	// Updates
	a("GET", "/api/update/status", s.updStatus)
	a("POST", "/api/update/check", s.updCheck)
	a("POST", "/api/update/install", s.updInstall)
	a("POST", "/api/update/settings", s.updSettings)
	mux.HandleFunc("GET /updates/", func(w http.ResponseWriter, r *http.Request) {
		if s.o.Updater == nil {
			http.NotFound(w, r)
			return
		}
		s.o.Updater.MirrorHandler(w, r) // öffentlich: signierte Dateien, nur wenn Spiegel eingeschaltet
	})

	// Sicherheit
	a("GET", "/api/security/sessions", s.secSessions)
	a("POST", "/api/security/sessions/kill", s.secKill)
	a("GET", "/api/security/lockout", s.secLockout)
	a("POST", "/api/security/lockout", s.secLockoutSet)
	a("POST", "/api/security/unblock", s.secUnblock)
	a("GET", "/api/security/ipfilter", s.secIPFilter)
	a("POST", "/api/security/ipfilter", s.secIPFilterSet)
	a("GET", "/api/security/access", s.secAccess)
	a("POST", "/api/security/access", s.secAccessSet)
	a("GET", "/api/security/tls", s.secTLS)
	a("POST", "/api/security/tls", s.secTLSUpload)
	a("POST", "/api/security/tls/regenerate", s.secTLSRegen)
	mux.HandleFunc("POST /api/account/password", s.require(config.RoleView, s.accountPassword))

	// Einstellungen und Serverfunktionen
	a("GET", "/api/settings", s.settings)
	a("POST", "/api/settings", s.settingsSet)
	a("GET", "/api/portfwd", s.portfwd)
	a("POST", "/api/portfwd", s.portfwdSet)
	a("GET", "/api/autoprio", s.autoprio)
	a("POST", "/api/autoprio", s.autoprioSet)
	a("GET", "/api/alerts", s.alertsGet)
	a("POST", "/api/alerts", s.alertsSet)
	a("POST", "/api/alerts/test", s.alertsTest)

	// Desktopfreigabe (Einladungen)
	a("GET", "/api/invites", s.invList)
	a("POST", "/api/invites", s.invCreate)
	a("POST", "/api/invites/revoke", s.invRevoke)
	mux.HandleFunc("POST /auth/invite", s.invRedeem)
}

func readJSON(r *http.Request, v any) error {
	dec := json.NewDecoder(io.LimitReader(r.Body, 1<<20))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return errors.New("ungültige Anfrage: " + err.Error())
	}
	return nil
}

func bad(w http.ResponseWriter, err error) { http.Error(w, err.Error(), http.StatusBadRequest) }

func ok(w http.ResponseWriter) { writeJSON(w, map[string]string{"ok": "1"}) }

func (s *Server) change(r *http.Request, action string, fn func(n *config.Config) error, detail map[string]string) error {
	if err := s.o.Cfg.Change(fn); err != nil {
		return err
	}
	s.applyConfig()
	s.auditReq(r, action, detail)
	return nil
}

// ------------------------------------------------------------------ Updates

func (s *Server) updStatus(w http.ResponseWriter, r *http.Request, _ *auth.Session) {
	if s.o.Updater == nil {
		http.Error(w, "Updates nicht verfügbar", http.StatusNotFound)
		return
	}
	writeJSON(w, s.o.Updater.Status())
}

func (s *Server) updCheck(w http.ResponseWriter, r *http.Request, _ *auth.Session) {
	if s.o.Updater == nil {
		http.Error(w, "Updates nicht verfügbar", http.StatusNotFound)
		return
	}
	if _, err := s.o.Updater.Check(r.Context()); err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	writeJSON(w, s.o.Updater.Status())
}

func (s *Server) updInstall(w http.ResponseWriter, r *http.Request, _ *auth.Session) {
	if s.o.Updater == nil {
		http.Error(w, "Updates nicht verfügbar", http.StatusNotFound)
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()
	if err := s.o.Updater.Install(ctx); err != nil {
		bad(w, err)
		return
	}
	s.auditReq(r, "update.manual", nil)
	ok(w)
}

func (s *Server) updSettings(w http.ResponseWriter, r *http.Request, _ *auth.Session) {
	var req update.Settings
	if err := readJSON(r, &req); err != nil {
		bad(w, err)
		return
	}
	err := s.change(r, "settings.update", func(n *config.Config) error {
		req.PublicKey, req.TaskName = n.Update.PublicKey, n.Update.TaskName // nicht über die Oberfläche änderbar
		n.Update = req
		return nil
	}, map[string]string{"mode": req.Mode, "channel": req.Channel, "url": req.ManifestURL, "mirror": strconv.FormatBool(req.Mirror)})
	if err != nil {
		bad(w, err)
		return
	}
	writeJSON(w, s.o.Updater.Status())
}

// ------------------------------------------------------------------ Sitzungen, Sperren, Filter, Zugriff

func (s *Server) secSessions(w http.ResponseWriter, r *http.Request, sess *auth.Session) {
	writeJSON(w, map[string]any{"sessions": s.sessions.List(), "self": auth.PublicKey(sess.ID)})
}

func (s *Server) secKill(w http.ResponseWriter, r *http.Request, sess *auth.Session) {
	var req struct{ Key string }
	if err := readJSON(r, &req); err != nil {
		bad(w, err)
		return
	}
	if req.Key == auth.PublicKey(sess.ID) {
		bad(w, errors.New("die eigene Sitzung bitte über „Abmelden“ beenden"))
		return
	}
	if !s.sessions.Kill(req.Key) {
		http.Error(w, "Sitzung nicht gefunden", http.StatusNotFound)
		return
	}
	s.auditReq(r, "security.session.kill", map[string]string{"key": req.Key})
	ok(w)
}

func (s *Server) secLockout(w http.ResponseWriter, r *http.Request, _ *auth.Session) {
	max, win := s.lim.Limits()
	writeJSON(w, map[string]any{"max_failures": max, "window_minutes": int(win.Minutes()), "blocks": s.lim.Blocks()})
}

func (s *Server) secLockoutSet(w http.ResponseWriter, r *http.Request, _ *auth.Session) {
	var req config.Lockout
	if err := readJSON(r, &req); err != nil {
		bad(w, err)
		return
	}
	if err := s.change(r, "security.lockout", func(n *config.Config) error { n.Lockout = &req; return nil },
		map[string]string{"max": strconv.Itoa(req.MaxFailures), "minutes": strconv.Itoa(req.WindowMinutes)}); err != nil {
		bad(w, err)
		return
	}
	ok(w)
}

func (s *Server) secUnblock(w http.ResponseWriter, r *http.Request, _ *auth.Session) {
	var req struct{ Key string }
	if err := readJSON(r, &req); err != nil {
		bad(w, err)
		return
	}
	s.lim.Unblock(req.Key)
	s.auditReq(r, "security.unblock", map[string]string{"key": req.Key})
	ok(w)
}

func (s *Server) secIPFilter(w http.ResponseWriter, r *http.Request, _ *auth.Session) {
	var allow []string
	s.o.Cfg.Read(func(c *config.Config) { allow = append([]string{}, c.Allow...) })
	writeJSON(w, map[string]any{"allow": allow, "you": clientIP(r)})
}

func (s *Server) secIPFilterSet(w http.ResponseWriter, r *http.Request, _ *auth.Session) {
	var req struct{ Allow []string }
	if err := readJSON(r, &req); err != nil {
		bad(w, err)
		return
	}
	// Schutz vor Selbstaussperrung: die eigene Adresse muss erlaubt bleiben
	if len(req.Allow) > 0 {
		ip := net.ParseIP(clientIP(r))
		inside := false
		for _, a := range req.Allow {
			if n, err := config.ParseCIDR(a); err == nil && ip != nil && n.Contains(ip) {
				inside = true
			}
		}
		if !inside {
			http.Error(w, "Ihre eigene Adresse "+clientIP(r)+" wäre danach gesperrt – bitte mit aufnehmen.", http.StatusConflict)
			return
		}
	}
	if err := s.change(r, "security.ipfilter", func(n *config.Config) error { n.Allow = req.Allow; return nil },
		map[string]string{"allow": strings.Join(req.Allow, ",")}); err != nil {
		bad(w, err)
		return
	}
	ok(w)
}

func (s *Server) secAccess(w http.ResponseWriter, r *http.Request, _ *auth.Session) {
	var rules []config.AccessRule
	s.o.Cfg.Read(func(c *config.Config) { rules = append([]config.AccessRule{}, c.Access...) })
	writeJSON(w, map[string]any{"rules": rules})
}

func (s *Server) secAccessSet(w http.ResponseWriter, r *http.Request, sess *auth.Session) {
	var req struct{ Rules []config.AccessRule }
	if err := readJSON(r, &req); err != nil {
		bad(w, err)
		return
	}
	// Nach der Änderung muss der Ändernde selbst noch Admin sein
	role := auth.RoleForSIDs(req.Rules, sess.Groups)
	if sess.Source == "oidc" {
		role = auth.RoleForGroups(req.Rules, sess.Groups)
	}
	if role != config.RoleAdmin {
		http.Error(w, "Mit diesen Regeln hätten Sie selbst keinen Admin-Zugriff mehr.", http.StatusConflict)
		return
	}
	if err := s.change(r, "security.access", func(n *config.Config) error { n.Access = req.Rules; return nil },
		map[string]string{"rules": strconv.Itoa(len(req.Rules))}); err != nil {
		bad(w, err)
		return
	}
	ok(w)
}

type certInfo struct {
	Subject     string    `json:"subject"`
	Issuer      string    `json:"issuer"`
	NotBefore   time.Time `json:"not_before"`
	NotAfter    time.Time `json:"not_after"`
	DNS         []string  `json:"dns"`
	IPs         []string  `json:"ips"`
	Fingerprint string    `json:"fingerprint"`
	SelfSigned  bool      `json:"self_signed"`
}

func describeCert(c *tls.Certificate) (certInfo, error) {
	if c == nil || len(c.Certificate) == 0 {
		return certInfo{}, errors.New("kein Zertifikat")
	}
	x, err := x509.ParseCertificate(c.Certificate[0])
	if err != nil {
		return certInfo{}, err
	}
	sum := sha256.Sum256(x.Raw)
	h := strings.ToUpper(hex.EncodeToString(sum[:]))
	var parts []string
	for i := 0; i < len(h); i += 2 {
		parts = append(parts, h[i:i+2])
	}
	ci := certInfo{Subject: x.Subject.String(), Issuer: x.Issuer.String(), NotBefore: x.NotBefore, NotAfter: x.NotAfter,
		DNS: x.DNSNames, Fingerprint: strings.Join(parts, ":"), SelfSigned: x.Subject.String() == x.Issuer.String()}
	for _, ip := range x.IPAddresses {
		ci.IPs = append(ci.IPs, ip.String())
	}
	return ci, nil
}

func (s *Server) secTLS(w http.ResponseWriter, r *http.Request, _ *auth.Session) {
	ci, err := describeCert(s.cert.Load())
	if err != nil {
		bad(w, err)
		return
	}
	writeJSON(w, ci)
}

// secTLSUpload: eigenes Zertifikat (PEM, mit Kette) und Schlüssel. Wird geprüft, gespeichert und sofort benutzt.
func (s *Server) secTLSUpload(w http.ResponseWriter, r *http.Request, _ *auth.Session) {
	var req struct{ Cert, Key string }
	if err := readJSON(r, &req); err != nil {
		bad(w, err)
		return
	}
	pair, err := tls.X509KeyPair([]byte(req.Cert), []byte(req.Key))
	if err != nil {
		bad(w, fmt.Errorf("Zertifikat und Schlüssel passen nicht zusammen: %w", err))
		return
	}
	leaf, err := x509.ParseCertificate(pair.Certificate[0])
	if err != nil || time.Now().After(leaf.NotAfter) || time.Now().Before(leaf.NotBefore) {
		bad(w, errors.New("Zertifikat ist abgelaufen oder noch nicht gültig"))
		return
	}
	if blk, _ := pem.Decode([]byte(req.Key)); blk == nil || !strings.Contains(blk.Type, "PRIVATE KEY") {
		bad(w, errors.New("Schlüssel nicht im PEM-Format"))
		return
	}
	dir := s.o.Cfg.Dir
	if err := writeAtomic(filepath.Join(dir, "key.pem"), []byte(req.Key), 0o600); err != nil {
		bad(w, err)
		return
	}
	if err := writeAtomic(filepath.Join(dir, "cert.pem"), []byte(req.Cert), 0o644); err != nil {
		bad(w, err)
		return
	}
	_ = s.o.Cfg.Change(func(n *config.Config) error { n.CertFile, n.KeyFile = "", ""; return nil })
	s.cert.Store(&pair)
	ci, _ := describeCert(&pair)
	s.auditReq(r, "security.tls.upload", map[string]string{"subject": ci.Subject, "fingerprint": ci.Fingerprint})
	writeJSON(w, ci)
}

func (s *Server) secTLSRegen(w http.ResponseWriter, r *http.Request, _ *auth.Session) {
	certFile, keyFile := filepath.Join(s.o.Cfg.Dir, "cert.pem"), filepath.Join(s.o.Cfg.Dir, "key.pem")
	if err := config.GenCert(certFile, keyFile); err != nil {
		bad(w, err)
		return
	}
	_ = s.o.Cfg.Change(func(n *config.Config) error { n.CertFile, n.KeyFile = "", ""; return nil })
	if err := s.LoadCert(certFile, keyFile); err != nil {
		bad(w, err)
		return
	}
	ci, _ := describeCert(s.cert.Load())
	s.auditReq(r, "security.tls.regenerate", map[string]string{"fingerprint": ci.Fingerprint})
	writeJSON(w, ci)
}

func writeAtomic(path string, b []byte, mode os.FileMode) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, mode); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// accountPassword: eigenes Windows-Kennwort ändern (RA „Windows-Kennwort“).
func (s *Server) accountPassword(w http.ResponseWriter, r *http.Request, sess *auth.Session) {
	var req struct{ Old, New string }
	if err := readJSON(r, &req); err != nil {
		bad(w, err)
		return
	}
	if sess.Source != "windows" || sess.Guest {
		bad(w, errors.New("nur für Anmeldungen mit Windows-Konto"))
		return
	}
	if len(req.New) < 8 {
		bad(w, errors.New("neues Kennwort: mindestens 8 Zeichen"))
		return
	}
	if err := s.o.Admin.ChangePassword(sess.Name, req.Old, req.New); err != nil {
		s.auditReq(r, "account.password.fail", nil)
		time.Sleep(failDelay)
		bad(w, err)
		return
	}
	s.auditReq(r, "account.password", nil)
	ok(w)
}

// ------------------------------------------------------------------ Einstellungen

type settingsView struct {
	NotifyUser    bool   `json:"notify_user"`
	AuditKeepDays int    `json:"audit_keep_days"`
	UploadMaxMB   int    `json:"upload_max_mb"`
	Unlimited     bool   `json:"upload_unlimited"`
	WindowsAuth   bool   `json:"windows_auth"`
	Listen        string `json:"listen"`
}

func (s *Server) settings(w http.ResponseWriter, r *http.Request, _ *auth.Session) {
	var v settingsView
	s.o.Cfg.Read(func(c *config.Config) {
		v = settingsView{NotifyUser: c.Remote != nil && c.Remote.NotifyUser, AuditKeepDays: c.AuditKeepDays,
			UploadMaxMB: c.UploadMaxMB, Unlimited: c.UploadMaxMB == 0, WindowsAuth: c.WindowsAuthEnabled(), Listen: c.Listen}
	})
	writeJSON(w, v)
}

func (s *Server) settingsSet(w http.ResponseWriter, r *http.Request, _ *auth.Session) {
	var v settingsView
	if err := readJSON(r, &v); err != nil {
		bad(w, err)
		return
	}
	if _, _, err := net.SplitHostPort(v.Listen); err != nil {
		bad(w, errors.New("Adresse im Format :2000 oder 0.0.0.0:2000"))
		return
	}
	restart := false
	err := s.change(r, "settings.general", func(n *config.Config) error {
		restart = n.Listen != v.Listen || n.WindowsAuthEnabled() != v.WindowsAuth
		n.Remote = &config.Remote{NotifyUser: v.NotifyUser}
		// Ältere Weboberflächen ersetzen 0 durch 4096 und senden beim
		// Speichern das vollständige Objekt zurück.
		if v.Unlimited && v.UploadMaxMB == 4096 {
			v.UploadMaxMB = 0
		}
		n.AuditKeepDays, n.UploadMaxMB, n.Listen = v.AuditKeepDays, v.UploadMaxMB, v.Listen
		wa := v.WindowsAuth
		n.WindowsAuth = &wa
		return nil
	}, map[string]string{"listen": v.Listen, "notify": strconv.FormatBool(v.NotifyUser)})
	if err != nil {
		bad(w, err)
		return
	}
	writeJSON(w, map[string]bool{"restart": restart})
}

// ------------------------------------------------------------------ Portweiterleitung, Prioritäten, Meldungen

func (s *Server) portfwd(w http.ResponseWriter, r *http.Request, _ *auth.Session) {
	var rules []config.PortForward
	s.o.Cfg.Read(func(c *config.Config) { rules = append([]config.PortForward{}, c.PortForward...) })
	writeJSON(w, map[string]any{"rules": rules, "status": s.pf.Status()})
}

func (s *Server) portfwdSet(w http.ResponseWriter, r *http.Request, _ *auth.Session) {
	var req struct{ Rules []config.PortForward }
	if err := readJSON(r, &req); err != nil {
		bad(w, err)
		return
	}
	if err := s.change(r, "settings.portfwd", func(n *config.Config) error { n.PortForward = req.Rules; return nil },
		map[string]string{"rules": strconv.Itoa(len(req.Rules))}); err != nil {
		bad(w, err)
		return
	}
	time.Sleep(100 * time.Millisecond) // Listener starten lassen, damit der Status stimmt
	writeJSON(w, map[string]any{"status": s.pf.Status()})
}

func (s *Server) autoprio(w http.ResponseWriter, r *http.Request, _ *auth.Session) {
	var rules []config.AutoPriority
	s.o.Cfg.Read(func(c *config.Config) { rules = append([]config.AutoPriority{}, c.AutoPriority...) })
	writeJSON(w, map[string]any{"rules": rules})
}

func (s *Server) autoprioSet(w http.ResponseWriter, r *http.Request, _ *auth.Session) {
	var req struct{ Rules []config.AutoPriority }
	if err := readJSON(r, &req); err != nil {
		bad(w, err)
		return
	}
	if err := s.change(r, "settings.autoprio", func(n *config.Config) error { n.AutoPriority = req.Rules; return nil },
		map[string]string{"rules": strconv.Itoa(len(req.Rules))}); err != nil {
		bad(w, err)
		return
	}
	ok(w)
}

// autoPriority setzt alle 30 Sekunden die Priorität passender Prozesse (je Prozess einmal).
func (s *Server) autoPriority() {
	done := map[int]string{}
	for range time.Tick(30 * time.Second) {
		var rules []config.AutoPriority
		s.o.Cfg.Read(func(c *config.Config) { rules = c.AutoPriority })
		if len(rules) == 0 {
			continue
		}
		ps, err := sys.List()
		if err != nil {
			continue
		}
		alive := map[int]bool{}
		for _, p := range ps {
			alive[p.PID] = true
			for _, rl := range rules {
				if strings.EqualFold(p.Name, rl.Name) && done[p.PID] != rl.Priority {
					if s.o.Admin.SetPriority(p.PID, rl.Priority) == nil {
						done[p.PID] = rl.Priority
					}
				}
			}
		}
		for pid := range done {
			if !alive[pid] {
				delete(done, pid)
			}
		}
	}
}

func (s *Server) alertProbe() alerts.Probe {
	return alerts.Probe{
		Load: func() (float64, float64, bool) {
			h := s.sampler.History()
			if len(h) == 0 {
				return 0, 0, false
			}
			n := min(len(h), 30) // letzte Minute (2-s-Takt)
			var c, m float64
			for _, x := range h[len(h)-n:] {
				c, m = c+x.CPU, m+x.Mem
			}
			return c / float64(n), m / float64(n), true
		},
		Disks: func() map[string]float64 {
			out := map[string]float64{}
			if ds, err := sys.Drives(); err == nil {
				for _, d := range ds {
					if d.Total > 0 {
						out[d.Name] = float64(d.Free) / float64(d.Total) * 100
					}
				}
			}
			return out
		},
		ServiceState: func(name string) (string, error) {
			ss, err := s.o.Admin.Services(false)
			if err != nil {
				return "", err
			}
			for _, x := range ss {
				if strings.EqualFold(x.Name, name) {
					return x.State, nil
				}
			}
			return "nicht installiert", nil
		},
		LoginFails: func(since time.Time) int {
			n := 0
			for _, e := range s.o.Audit.Recent(500, "login.fail") {
				if e.Time.After(since) {
					n++
				}
			}
			return n
		},
	}
}

func (s *Server) alertsGet(w http.ResponseWriter, r *http.Request, _ *auth.Session) {
	var a config.Alerts
	s.o.Cfg.Read(func(c *config.Config) {
		if c.Alerts != nil {
			a = *c.Alerts
		}
	})
	hasPw := a.Password != ""
	a.Password = "" // nie zurück an den Browser
	if a.Rules == nil {
		a.Rules = []config.AlertRule{}
	}
	writeJSON(w, map[string]any{"config": a, "has_password": hasPw, "history": s.alerts.Recent()})
}

func (s *Server) alertsSet(w http.ResponseWriter, r *http.Request, _ *auth.Session) {
	var req struct {
		Config       config.Alerts
		KeepPassword bool
	}
	if err := readJSON(r, &req); err != nil {
		bad(w, err)
		return
	}
	if err := s.change(r, "settings.alerts", func(n *config.Config) error {
		if req.KeepPassword && n.Alerts != nil {
			req.Config.Password = n.Alerts.Password
		}
		c := req.Config
		n.Alerts = &c
		return nil
	}, map[string]string{"enabled": strconv.FormatBool(req.Config.Enabled), "rules": strconv.Itoa(len(req.Config.Rules))}); err != nil {
		bad(w, err)
		return
	}
	ok(w)
}

func (s *Server) alertsTest(w http.ResponseWriter, r *http.Request, _ *auth.Session) {
	var a *config.Alerts
	s.o.Cfg.Read(func(c *config.Config) {
		if c.Alerts != nil {
			x := *c.Alerts
			a = &x
		}
	})
	if a == nil || a.SMTPHost == "" {
		bad(w, errors.New("zuerst Mailserver eintragen und speichern"))
		return
	}
	if err := s.alerts.Test(a); err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	s.auditReq(r, "settings.alerts.test", nil)
	ok(w)
}

// ------------------------------------------------------------------ Desktopfreigabe: Einladungen für Gäste

type invite struct {
	ID      string    `json:"id"`
	Note    string    `json:"note"`
	Control bool      `json:"control"`
	Created time.Time `json:"created"`
	Expires time.Time `json:"expires"`
	By      string    `json:"by"`
	Used    bool      `json:"used"`
	hash    [32]byte
}

type inviteStore struct {
	mu sync.Mutex
	m  map[string]*invite
}

func newInviteStore() *inviteStore { return &inviteStore{m: map[string]*invite{}} }

func (st *inviteStore) list() []invite {
	st.mu.Lock()
	defer st.mu.Unlock()
	out := []invite{}
	for k, v := range st.m {
		if time.Now().After(v.Expires.Add(time.Hour)) {
			delete(st.m, k)
			continue
		}
		out = append(out, *v)
	}
	return out
}

func (s *Server) invList(w http.ResponseWriter, r *http.Request, _ *auth.Session) {
	writeJSON(w, s.invites.list())
}

func (s *Server) invCreate(w http.ResponseWriter, r *http.Request, sess *auth.Session) {
	var req struct {
		Minutes int
		Control bool
		Note    string
	}
	if err := readJSON(r, &req); err != nil {
		bad(w, err)
		return
	}
	if req.Minutes < 5 || req.Minutes > 24*60 {
		bad(w, errors.New("Gültigkeit 5 Minuten bis 24 Stunden"))
		return
	}
	if s.remote == nil {
		bad(w, errors.New("Fernsteuerung ist auf diesem Rechner nicht verfügbar"))
		return
	}
	if len(req.Note) > 200 {
		req.Note = req.Note[:200]
	}
	token := auth.Token(32)
	inv := &invite{ID: auth.Token(9), Note: req.Note, Control: req.Control, Created: time.Now().UTC(),
		Expires: time.Now().Add(time.Duration(req.Minutes) * time.Minute).UTC(), By: sess.Name, hash: sha256.Sum256([]byte(token))}
	s.invites.mu.Lock()
	s.invites.m[inv.ID] = inv
	s.invites.mu.Unlock()
	s.auditReq(r, "invite.create", map[string]string{"id": inv.ID, "minutes": strconv.Itoa(req.Minutes), "control": strconv.FormatBool(req.Control), "note": req.Note})
	// Der Token steht nur im Fragment (#…) – er gelangt nie in Server-Logs oder Referrer.
	writeJSON(w, map[string]any{"invite": inv, "link": "https://" + r.Host + "/#/einladung/" + inv.ID + "." + token})
}

func (s *Server) invRevoke(w http.ResponseWriter, r *http.Request, _ *auth.Session) {
	var req struct{ ID string }
	if err := readJSON(r, &req); err != nil {
		bad(w, err)
		return
	}
	s.invites.mu.Lock()
	_, found := s.invites.m[req.ID]
	delete(s.invites.m, req.ID)
	s.invites.mu.Unlock()
	if !found {
		http.Error(w, "Einladung nicht gefunden", http.StatusNotFound)
		return
	}
	// Gast-Sitzungen dieser Einladung beenden
	for _, si := range s.sessions.List() {
		if si.Guest && strings.HasSuffix(si.Name, "("+req.ID+")") {
			s.sessions.Kill(si.Key)
		}
	}
	s.auditReq(r, "invite.revoke", map[string]string{"id": req.ID})
	ok(w)
}

// invRedeem: POST {"token": "<id>.<geheimnis>"} – einmalig, solange gültig. Ergibt eine Gast-Sitzung,
// die nur die Fernsteuerung sieht (optional mit Eingabe) und mit der Einladung abläuft.
func (s *Server) invRedeem(w http.ResponseWriter, r *http.Request) {
	if !sameOrigin(r) {
		http.Error(w, "falscher Origin", http.StatusForbidden)
		return
	}
	var req struct{ Token string }
	if err := json.NewDecoder(io.LimitReader(r.Body, 1024)).Decode(&req); err != nil {
		http.Error(w, "ungültige Anfrage", http.StatusBadRequest)
		return
	}
	ip := clientIP(r)
	if s.lim.Blocked("ip:" + ip) {
		http.Error(w, "Zu viele Fehlversuche. Bitte später erneut versuchen.", http.StatusTooManyRequests)
		return
	}
	id, secret, _ := strings.Cut(req.Token, ".")
	sum := sha256.Sum256([]byte(secret))
	s.invites.mu.Lock()
	inv := s.invites.m[id]
	valid := inv != nil && !inv.Used && time.Now().Before(inv.Expires) && subtle.ConstantTimeCompare(sum[:], inv.hash[:]) == 1
	if valid {
		inv.Used = true // nur einmal einlösbar
	}
	var copyInv invite
	if inv != nil {
		copyInv = *inv
	}
	s.invites.mu.Unlock()
	if !valid {
		s.lim.Fail("ip:" + ip)
		s.o.Audit.Write("invite.fail", "", ip, map[string]string{"id": id})
		time.Sleep(failDelay)
		http.Error(w, "Einladung ungültig, abgelaufen oder bereits benutzt", http.StatusUnauthorized)
		return
	}
	name := "Gast (" + copyInv.ID + ")"
	s.startSession(w, r, auth.Identity{Name: name, Source: "invite", Role: config.RoleView}, func(x *auth.Session) {
		x.Guest, x.GuestControl, x.GuestUntil = true, copyInv.Control, copyInv.Expires
	})
	writeJSON(w, map[string]string{"ok": "1"})
}
