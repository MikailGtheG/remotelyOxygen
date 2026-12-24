package web

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/MikailGtheG/remotelyOxygen/internal/auth"
	"github.com/MikailGtheG/remotelyOxygen/internal/config"
)

// Einstellungsseite „AD-Anmeldung“.

func (s *Server) secAD(w http.ResponseWriter, _ *http.Request, _ *auth.Session) {
	var ad config.AD
	s.o.Cfg.Read(func(c *config.Config) {
		if c.AD != nil {
			ad = *c.AD
		}
	})
	writeJSON(w, ad)
}

func trimAD(a *config.AD) {
	for _, f := range []*string{&a.Server, &a.Domain, &a.BaseDN, &a.AdminGroup, &a.ViewGroup, &a.CACert} {
		*f = strings.TrimSpace(*f)
	}
}

func (s *Server) secADSet(w http.ResponseWriter, r *http.Request, sess *auth.Session) {
	var req config.AD
	if err := readJSON(r, &req); err != nil {
		bad(w, err)
		return
	}
	trimAD(&req)
	if sess.Source == "ad" && !req.Enabled {
		http.Error(w, "Sie sind selbst über das Active Directory angemeldet. Zum Ausschalten bitte mit einem Konto dieses Computers anmelden.", http.StatusConflict)
		return
	}
	if err := s.change(r, "security.ad", func(n *config.Config) error { n.AD = &req; return nil },
		map[string]string{"enabled": map[bool]string{true: "ja", false: "nein"}[req.Enabled], "server": req.Server,
			"admins": req.AdminGroup, "view": req.ViewGroup}); err != nil {
		bad(w, err)
		return
	}
	// Alte Rechte gelten nicht weiter: andere AD-Sitzungen müssen sich neu anmelden
	for _, x := range s.sessions.List() {
		if x.Source == "ad" && x.Key != auth.PublicKey(sess.ID) {
			s.sessions.Kill(x.Key)
		}
	}
	ok(w)
}

// secADTest meldet ein Konto probeweise mit den noch nicht gespeicherten Angaben an.
func (s *Server) secADTest(w http.ResponseWriter, r *http.Request, sess *auth.Session) {
	var req struct {
		Settings config.AD `json:"settings"`
		User     string    `json:"user"`
		Password string    `json:"password"`
	}
	if err := readJSON(r, &req); err != nil {
		bad(w, err)
		return
	}
	trimAD(&req.Settings)
	if err := req.Settings.Check(); err != nil {
		bad(w, err)
		return
	}
	key := "user:" + strings.ToLower(strings.TrimSpace(req.User))
	if s.lim.Blocked(key) {
		http.Error(w, "Zu viele Fehlversuche. Bitte später erneut versuchen.", http.StatusTooManyRequests)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	name, role, err := auth.ADLogin(ctx, req.Settings, req.User, req.Password)
	s.auditReq(r, "security.ad.test", map[string]string{"server": req.Settings.Server, "user": req.User})
	if err != nil {
		if errors.Is(err, auth.ErrCredentials) {
			s.lim.Fail(key)
		}
		bad(w, err)
		return
	}
	writeJSON(w, map[string]string{"name": name, "role": role})
}
