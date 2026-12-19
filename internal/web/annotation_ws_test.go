package web

import (
	"crypto/tls"
	"encoding/binary"
	"testing"
	"time"
)

// wsText schickt einen maskierten Text-Frame (Client → Server).
func wsText(t *testing.T, conn *tls.Conn, s string) {
	t.Helper()
	p := []byte(s)
	hdr := []byte{0x81}
	switch {
	case len(p) < 126:
		hdr = append(hdr, 0x80|byte(len(p)))
	default:
		hdr = append(hdr, 0x80|126, 0, 0)
		binary.BigEndian.PutUint16(hdr[2:], uint16(len(p)))
	}
	mask := []byte{1, 2, 3, 4}
	hdr = append(hdr, mask...)
	for i := range p {
		p[i] ^= mask[i%4]
	}
	if _, err := conn.Write(append(hdr, p...)); err != nil {
		t.Fatal(err)
	}
}

// Zeichnen und Laser über die Eingabeverbindung dürfen die Eingabe nicht blockieren,
// und die Verbindung muss danach sauber enden (sonst bleibt z. B. eine geänderte Auflösung stehen).
func TestAnnotationOverInputDoesNotBlock(t *testing.T) {
	e := newEnv(t, nil)
	c := e.client()
	c.login(t, "admin", "richtig-123")
	status, conn := openSocket(t, e, c, "/api/remote/input", e.ts.URL)
	if status != 101 {
		t.Fatalf("upgrade: %d", status)
	}
	wsText(t, conn, `{"t":"an","tool":"laser","x":5000,"y":5000}`)
	wsText(t, conn, `{"t":"an","tool":"pen","pts":[[0,0],[100,100],[200,50]]}`)
	wsText(t, conn, `{"t":"m","x":10,"y":10,"iw":64,"ih":48}`)
	wsText(t, conn, `{"t":"an","tool":"undo"}`)
	wsText(t, conn, `{"t":"d","b":0}`)
	wsText(t, conn, `{"t":"u","b":0}`)
	time.Sleep(300 * time.Millisecond)
	if len(e.srv.RemoteUsers()) != 1 {
		t.Fatal("Sitzung nicht als aktiv gemeldet")
	}
	conn.Close()
	deadline := time.Now().Add(3 * time.Second)
	for len(e.srv.RemoteUsers()) != 0 {
		if time.Now().After(deadline) {
			t.Fatal("Eingabe-Schleife endet nach dem Schließen nicht (blockiert)")
		}
		time.Sleep(50 * time.Millisecond)
	}
}
