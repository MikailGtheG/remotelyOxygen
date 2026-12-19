package chat

import (
	"strings"
	"testing"
	"time"
)

func TestCleanAndOrder(t *testing.T) {
	h := New()
	opened := 0
	h.OnRemote(func() { opened++ })
	if _, err := h.SendRemote("admin", "  \x00\x07 "); err == nil {
		t.Fatal("leere Nachricht akzeptiert")
	}
	if _, err := h.SendRemote("admin", strings.Repeat("ä", MaxText+1)); err == nil {
		t.Fatal("zu lange Nachricht akzeptiert")
	}
	m, err := h.SendRemote("ad\u202emin\n", "Hallo\r\nZeile 2\u202e\x1b[31m")
	if err != nil || m.Text != "Hallo\nZeile 2[31m" || m.From != "admin" || opened != 1 {
		t.Fatalf("Bereinigung: %+v %v", m, err)
	}
	h.Note("Fernsteuerung gestartet")
	if opened != 1 {
		t.Fatal("Hinweis darf kein Fenster öffnen")
	}
	h.SetLocal("PC\\max", true)
	r, _ := h.SendLocal("Danke")
	st := h.Since(0)
	if len(st.Msgs) != 3 || st.Msgs[2].Side != Local || st.Msgs[2].From != "PC\\max" || st.ReadLocal != r.ID || !st.Window {
		t.Fatalf("Zustand: %+v", st)
	}
	if s := h.Since(st.Msgs[1].ID); len(s.Msgs) != 1 {
		t.Fatal("Since")
	}
}

func TestHistoryAndSubscribe(t *testing.T) {
	h := New()
	c, stop := h.Subscribe()
	defer stop()
	for i := 0; i < maxHistory+10; i++ {
		h.SendRemote("a", "x")
	}
	select {
	case <-c:
	case <-time.After(time.Second):
		t.Fatal("keine Benachrichtigung")
	}
	st := h.Since(0)
	if len(st.Msgs) != maxHistory || st.Msgs[0].ID != 11 {
		t.Fatalf("Verlauf: %d ab %d", len(st.Msgs), st.Msgs[0].ID)
	}
	h.MarkReadLocal(1 << 40)
	if h.Since(0).ReadLocal != h.Last() {
		t.Fatal("Lesemarke über das Ende hinaus")
	}
}
