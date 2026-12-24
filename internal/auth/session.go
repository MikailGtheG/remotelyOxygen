// Package auth: Sitzungen, Rollen, Drosselung, Windows-Anmeldung und OIDC.
package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"net/http"
	"sync"
	"time"

	"github.com/MikailGtheG/remotelyOxygen/internal/config"
)

// CookieName: Das Präfix __Host- erzwingt im Browser Secure, Path=/ und keine Domain.
const CookieName = "__Host-oxy_sid"

type Identity struct {
	Name   string `json:"name"`   // Anzeigename, z. B. PC01\mikail oder mikail@authentik
	Source string `json:"source"` // windows | oidc | ad | invite
	Role   string `json:"role"`   // view | admin
}

type Session struct {
	Identity
	ID       string
	CSRF     string
	Created  time.Time
	lastSeen time.Time
	ctx      context.Context
	cancel   context.CancelFunc
	timer    *time.Timer
	IP       string
	Agent    string   // Browser (gekürzt), für „Aktive Sitzungen“
	Groups   []string // SIDs bzw. OIDC-Gruppen der Anmeldung (Schutz vor Selbstaussperrung)
	// Gast über Einladungslink (Desktopfreigabe): nur Fernsteuerung, optional mit Eingabe.
	Guest        bool
	GuestControl bool
	GuestUntil   time.Time
}

// Info: Sicht auf eine Sitzung für die Oberfläche (ohne Geheimnisse).
type Info struct {
	Key      string    `json:"key"` // nicht die Sitzungs-ID, sondern ein daraus abgeleiteter Schlüssel
	Name     string    `json:"name"`
	Source   string    `json:"source"`
	Role     string    `json:"role"`
	IP       string    `json:"ip"`
	Agent    string    `json:"agent"`
	Created  time.Time `json:"created"`
	LastSeen time.Time `json:"last_seen"`
	Guest    bool      `json:"guest,omitempty"`
}

// PublicKey leitet aus der Sitzungs-ID einen Schlüssel ab, der die Sitzung benennt, aber nicht übernimmt.
func PublicKey(id string) string {
	sum := sha256.Sum256([]byte("oxy-session|" + id))
	return base64.RawURLEncoding.EncodeToString(sum[:12])
}

// List: alle gültigen Sitzungen.
func (s *Store) List() []Info {
	now := s.now()
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []Info{}
	for k, v := range s.m {
		if s.expired(v, now) {
			s.revokeLocked(k)
			continue
		}
		out = append(out, Info{Key: PublicKey(v.ID), Name: v.Name, Source: v.Source, Role: v.Role, IP: v.IP, Agent: v.Agent,
			Created: v.Created, LastSeen: v.lastSeen, Guest: v.Guest})
	}
	return out
}

// Kill beendet die Sitzung mit diesem öffentlichen Schlüssel.
func (s *Store) Kill(key string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for k, v := range s.m {
		if PublicKey(v.ID) == key {
			s.revokeLocked(k)
			return true
		}
	}
	return false
}

type Store struct {
	mu       sync.Mutex
	m        map[string]*Session
	Idle     time.Duration
	Absolute time.Duration
	now      func() time.Time
}

func NewStore() *Store {
	return &Store{m: map[string]*Session{}, Idle: 30 * time.Minute, Absolute: 12 * time.Hour, now: time.Now}
}

func Token(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err) // ohne Zufall keine sicheren Sitzungen
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

func (s *Store) Create(id Identity, opts ...func(*Session)) *Session {
	now := s.now()
	sess := &Session{Identity: id, ID: Token(32), CSRF: Token(32), Created: now, lastSeen: now}
	for _, o := range opts {
		o(sess)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for k, v := range s.m {
		if s.expired(v, now) {
			s.revokeLocked(k)
		}
	}
	s.addLocked(sess, now)
	return sess
}

func (s *Store) addLocked(sess *Session, now time.Time) {
	sess.ctx, sess.cancel = context.WithCancel(context.Background())
	s.m[sess.ID] = sess
	sess.timer = time.AfterFunc(s.remaining(sess, now), func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.m[sess.ID] != sess {
			return
		}
		now := s.now()
		left := s.remaining(sess, now)
		if left <= 0 {
			s.revokeLocked(sess.ID)
			return
		}
		sess.timer.Reset(left)
	})
}

func (s *Store) expired(v *Session, now time.Time) bool {
	return s.remaining(v, now) < 0
}

func (s *Store) remaining(v *Session, now time.Time) time.Duration {
	left := min(s.Idle-now.Sub(v.lastSeen), s.Absolute-now.Sub(v.Created))
	if v.Guest {
		return min(left, v.GuestUntil.Sub(now))
	}
	return left
}

// Get liefert die Sitzung und verlängert den Leerlauf-Ablauf; abgelaufene werden entfernt.
func (s *Store) Get(id string) *Session { return s.lookup(id, true) }

// Context endet auch ohne weitere HTTP-Aufrufe bei Ablauf oder Widerruf.
func (v *Session) Context() context.Context { return v.ctx }

func (s *Store) revokeLocked(id string) {
	if v := s.m[id]; v != nil {
		delete(s.m, id)
		v.timer.Stop()
		v.cancel()
	}
}

func (s *Store) lookup(id string, touch bool) *Session {
	if id == "" {
		return nil
	}
	now := s.now()
	s.mu.Lock()
	defer s.mu.Unlock()
	v := s.m[id]
	if v == nil {
		return nil
	}
	if s.expired(v, now) {
		s.revokeLocked(id)
		return nil
	}
	if touch {
		v.lastSeen = now
	}
	return v
}

func (s *Store) Delete(id string) {
	s.mu.Lock()
	s.revokeLocked(id)
	s.mu.Unlock()
}

func (s *Store) FromRequest(r *http.Request) *Session {
	c, err := r.Cookie(CookieName)
	if err != nil {
		return nil
	}
	return s.lookup(c.Value, false)
}

func SetCookie(w http.ResponseWriter, sess *Session) {
	http.SetCookie(w, &http.Cookie{Name: CookieName, Value: sess.ID, Path: "/", Secure: true, HttpOnly: true,
		SameSite: http.SameSiteStrictMode})
}

func ClearCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{Name: CookieName, Value: "", Path: "/", Secure: true, HttpOnly: true,
		SameSite: http.SameSiteStrictMode, MaxAge: -1})
}

// CheckCSRF vergleicht in konstanter Zeit.
func (sess *Session) CheckCSRF(tok string) bool {
	return tok != "" && subtle.ConstantTimeCompare([]byte(tok), []byte(sess.CSRF)) == 1
}

// ------------------------------------------------------------------ Rollen

func rank(role string) int {
	switch role {
	case config.RoleAdmin:
		return 2
	case config.RoleView:
		return 1
	}
	return 0
}

// AtLeast: hat die Rolle mindestens die Rechte von need?
func AtLeast(have, need string) bool { return rank(have) >= rank(need) && rank(need) > 0 }

// RoleForSIDs: höchste Rolle aus den Windows-Regeln, "" = kein Zugang.
func RoleForSIDs(rules []config.AccessRule, sids []string) string {
	best := ""
	for _, r := range rules {
		if r.SID == "" {
			continue
		}
		for _, s := range sids {
			if equalFoldASCII(s, r.SID) && rank(r.Role) > rank(best) {
				best = r.Role
			}
		}
	}
	return best
}

// RoleForGroups: höchste Rolle aus den OIDC-Regeln, "" = kein Zugang.
func RoleForGroups(rules []config.AccessRule, groups []string) string {
	best := ""
	for _, r := range rules {
		if r.Group == "" {
			continue
		}
		for _, g := range groups {
			if g == r.Group && rank(r.Role) > rank(best) {
				best = r.Role
			}
		}
	}
	return best
}

func equalFoldASCII(a, b string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := 0; i < len(a); i++ {
		x, y := a[i], b[i]
		if 'a' <= x && x <= 'z' {
			x -= 32
		}
		if 'a' <= y && y <= 'z' {
			y -= 32
		}
		if x != y {
			return false
		}
	}
	return true
}

// ------------------------------------------------------------------ Drosselung

// Limiter zählt Fehlversuche pro Schlüssel (IP und Benutzername getrennt).
type Limiter struct {
	mu     sync.Mutex
	fails  map[string][]time.Time
	Max    int
	Window time.Duration
	now    func() time.Time
}

func NewLimiter(max int, window time.Duration) *Limiter {
	return &Limiter{fails: map[string][]time.Time{}, Max: max, Window: window, now: time.Now}
}

func (l *Limiter) recent(key string, now time.Time) []time.Time {
	var out []time.Time
	for _, t := range l.fails[key] {
		if now.Sub(t) < l.Window {
			out = append(out, t)
		}
	}
	if len(out) == 0 {
		delete(l.fails, key)
	} else {
		l.fails[key] = out
	}
	return out
}

// Blocked: true, wenn irgendein Schlüssel das Limit erreicht hat.
func (l *Limiter) Blocked(keys ...string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	for _, k := range keys {
		if len(l.recent(k, now)) >= l.Max {
			return true
		}
	}
	return false
}

func (l *Limiter) Fail(keys ...string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	if len(l.fails) > 100000 { // Speicher begrenzen
		for k := range l.fails {
			l.recent(k, now)
		}
	}
	for _, k := range keys {
		l.fails[k] = append(l.recent(k, now), now)
	}
}

// Block: ein gesperrter Schlüssel (IP oder Benutzername) für „IP-Adressen sperren“.
type Block struct {
	Key   string    `json:"key"`
	Fails int       `json:"fails"`
	Until time.Time `json:"until"`
}

// Blocks listet alle Schlüssel mit Fehlversuchen.
func (l *Limiter) Blocks() []Block {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	out := []Block{}
	for k := range l.fails {
		r := l.recent(k, now)
		if len(r) == 0 {
			continue
		}
		out = append(out, Block{Key: k, Fails: len(r), Until: r[0].Add(l.Window)})
	}
	return out
}

// Unblock löscht die Fehlversuche eines Schlüssels.
func (l *Limiter) Unblock(key string) {
	l.mu.Lock()
	delete(l.fails, key)
	l.mu.Unlock()
}

// SetLimits ändert Grenze und Zeitfenster zur Laufzeit.
func (l *Limiter) SetLimits(max int, window time.Duration) {
	l.mu.Lock()
	if max > 0 {
		l.Max = max
	}
	if window > 0 {
		l.Window = window
	}
	l.mu.Unlock()
}

// Limits liefert die aktuellen Werte.
func (l *Limiter) Limits() (int, time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.Max, l.Window
}
