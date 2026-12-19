package web

import "testing"

func TestRemoteUsers(t *testing.T) {
	s := new(Server)
	stop := s.trackRemote("B")
	other := s.trackRemote("A")
	input := s.trackRemote("B")
	stop()
	if names := s.RemoteUsers(); len(names) != 2 || names[0] != "A" || names[1] != "B" {
		t.Fatal(names)
	}
	input()
	other()
	if len(s.RemoteUsers()) != 0 {
		t.Fatal("Anzeige nach Verbindungsende noch aktiv")
	}
}
