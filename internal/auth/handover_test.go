package auth

import (
	"testing"
	"time"
)

func TestSessionHandover(t *testing.T) {
	now := time.Now()
	a, b := NewStore(), NewStore()
	a.now, b.now = func() time.Time { return now }, func() time.Time { return now }
	keep := a.Create(Identity{Name: `PC\a`, Source: "windows", Role: "admin"}, func(s *Session) { s.Groups = []string{"S-1"} })
	guest := a.Create(Identity{Name: "Gast", Role: "view"}, func(s *Session) { s.Guest, s.GuestUntil = true, now.Add(time.Minute) })
	old := a.Create(Identity{Name: "alt", Role: "admin"})
	old.lastSeen = now.Add(-29 * time.Minute)
	data, err := a.Export()
	if err != nil {
		t.Fatal(err)
	}
	a.RevokeAll()
	if keep.Context().Err() == nil || len(a.List()) != 0 {
		t.Fatal("alte Sitzungen laufen weiter")
	}
	now = now.Add(2 * time.Minute)
	if n, err := b.Adopt(data); err != nil || n != 1 {
		t.Fatalf("übernommen: %d %v", n, err)
	}
	got := b.Get(keep.ID)
	if got == nil || got.Name != keep.Name || !got.CheckCSRF(keep.CSRF) || got.Groups[0] != "S-1" || !got.Created.Equal(keep.Created) || got.Context().Err() != nil {
		t.Fatalf("Sitzung unvollständig: %+v", got)
	}
	if b.Get(guest.ID) != nil || b.Get(old.ID) != nil {
		t.Fatal("abgelaufene Sitzung wiederbelebt")
	}
	if n, _ := b.Adopt(data); n != 0 {
		t.Fatal("Sitzung doppelt übernommen")
	}
	if n, _ := b.Adopt([]byte(`[{"ID":"kurz","CSRF":"kurz","role":"admin"}]`)); n != 0 {
		t.Fatal("unvollständige Sitzung angenommen")
	}
	if _, err := b.Adopt([]byte("x")); err == nil {
		t.Fatal("ungültige Daten angenommen")
	}
}
