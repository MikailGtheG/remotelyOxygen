package web

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/MikailGtheG/remotelyOxygen/internal/auth"
	"github.com/MikailGtheG/remotelyOxygen/internal/chat"
)

func TestChatPeers(t *testing.T) {
	s := &Server{chat: chat.New()}
	s.viewers.clients = map[string]clientInfo{"sitzung-eins": {user: "Anna", computer: "PC1"}}
	r := httptest.NewRequest("POST", "/api/chat", nil)
	a := &auth.Session{ID: "sitzung-eins", Identity: auth.Identity{Name: "admin"}}
	b := &auth.Session{ID: "sitzung-zwei", Identity: a.Identity}
	one, err := s.sendPeer(a, r, "Hallo")
	if err != nil || !strings.Contains(one.From, "Anna · PC1") || one.Peer != chatPeer(a) || one.Peer == a.ID {
		t.Fatalf("Absender: %+v, %v", one, err)
	}
	if got := s.chatSince(b, 0).Msgs[0].From; !strings.HasPrefix(got, "Teilnehmer #") || strings.Contains(got, "Anna") {
		t.Fatal("Helferdaten einer anderen Sitzung sichtbar")
	}
	if s.chatSince(a, 0).Msgs[0].From != one.From {
		t.Fatal("Absender im gemeinsamen Chatverlauf verändert")
	}
	two, err := s.sendPeer(b, r, "Antwort")
	if err != nil || two.Peer == one.Peer || !strings.Contains(two.From, "admin") {
		t.Fatalf("Zweite Sitzung: %+v, %v", two, err)
	}
}

// Ohne Helfer unterscheidet der Rechnername oder die IP-Adresse Sitzungen desselben Kontos.
func TestChatPeerWithoutHelper(t *testing.T) {
	s := &Server{chat: chat.New()}
	r := httptest.NewRequest("POST", "/api/chat", nil)
	r.RemoteAddr = "192.0.2.7:4711"
	m, err := s.sendPeer(&auth.Session{ID: "x", Identity: auth.Identity{Name: "admin"}}, r, "Hallo")
	if err != nil || !strings.HasSuffix(m.From, "admin · 192.0.2.7") {
		t.Fatalf("%+v, %v", m, err)
	}
}
