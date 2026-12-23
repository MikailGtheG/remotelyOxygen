package auth

import (
	"encoding/json"
	"time"
)

// Übergabe der Sitzungen vom Agenten am Anmeldebildschirm an den Agenten des Benutzers: Der Browser bleibt
// angemeldet. Die Daten enthalten Sitzungsgeheimnisse und laufen nur über den Socket des Dienstes, den
// ausschließlich SYSTEM und Administratoren öffnen dürfen. Sie werden nie auf die Platte geschrieben.
type handed struct {
	Identity
	ID, CSRF     string
	Created      time.Time
	LastSeen     time.Time
	IP, Agent    string
	Groups       []string
	Guest        bool
	GuestControl bool
	GuestUntil   time.Time
}

// Export liefert alle gültigen Sitzungen.
func (s *Store) Export() ([]byte, error) {
	now := s.now()
	s.mu.Lock()
	defer s.mu.Unlock()
	list := []handed{}
	for _, v := range s.m {
		if !s.expired(v, now) {
			list = append(list, handed{v.Identity, v.ID, v.CSRF, v.Created, v.lastSeen, v.IP, v.Agent, v.Groups, v.Guest, v.GuestControl, v.GuestUntil})
		}
	}
	return json.Marshal(list)
}

// Adopt übernimmt exportierte Sitzungen mit ihren ursprünglichen Fristen. Abgelaufenes, Unvollständiges und
// bereits Vorhandenes wird übergangen.
func (s *Store) Adopt(data []byte) (int, error) {
	var list []handed
	if err := json.Unmarshal(data, &list); err != nil {
		return 0, err
	}
	n, now := 0, s.now()
	for _, h := range list {
		if len(h.ID) < 32 || len(h.CSRF) < 32 || rank(h.Role) == 0 || h.Created.After(now) || h.LastSeen.After(now) {
			continue
		}
		v := &Session{Identity: h.Identity, ID: h.ID, CSRF: h.CSRF, Created: h.Created, lastSeen: h.LastSeen, IP: h.IP, Agent: h.Agent,
			Groups: h.Groups, Guest: h.Guest, GuestControl: h.GuestControl, GuestUntil: h.GuestUntil}
		s.mu.Lock()
		if s.m[v.ID] == nil && !s.expired(v, now) {
			s.addLocked(v, now)
			n++
		}
		s.mu.Unlock()
	}
	return n, nil
}

// RevokeAll beendet alle Sitzungen samt ihrer offenen Verbindungen.
func (s *Store) RevokeAll() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for id := range s.m {
		s.revokeLocked(id)
	}
}
