package portfwd

import (
	"io"
	"net"
	"testing"
	"time"

	"github.com/MikailGtheG/remotelyOxygen/internal/config"
)

func TestForwardAndAllow(t *testing.T) {
	echo, _ := net.Listen("tcp", "127.0.0.1:0")
	defer echo.Close()
	go func() {
		for {
			c, err := echo.Accept()
			if err != nil {
				return
			}
			go func() { io.Copy(c, c); c.Close() }()
		}
	}()
	free, _ := net.Listen("tcp", "127.0.0.1:0")
	addr := free.Addr().String()
	free.Close()
	m := New()
	defer m.Close()
	m.Apply([]config.PortForward{{Name: "echo", Listen: addr, Target: echo.Addr().String(), Allow: []string{"127.0.0.1"}, Enabled: true}})
	c, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	c.Write([]byte("hallo"))
	buf := make([]byte, 5)
	c.SetReadDeadline(time.Now().Add(3 * time.Second))
	if _, err := io.ReadFull(c, buf); err != nil || string(buf) != "hallo" {
		t.Fatalf("Weiterleitung: %q %v", buf, err)
	}
	c.Close()
	// Absender nicht erlaubt → sofort getrennt
	m.Apply([]config.PortForward{{Name: "echo", Listen: addr, Target: echo.Addr().String(), Allow: []string{"10.0.0.0/8"}, Enabled: true}})
	time.Sleep(50 * time.Millisecond)
	c, err = net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	c.SetReadDeadline(time.Now().Add(3 * time.Second))
	if _, err := c.Read(buf); err == nil {
		t.Fatal("nicht erlaubter Absender wurde weitergeleitet")
	}
	st := m.Status()
	if len(st) != 1 || st[0].Denied != 1 || !st[0].Running {
		t.Fatalf("Status: %+v", st)
	}
	m.Apply(nil)
	if len(m.Status()) != 0 {
		t.Fatal("Regel nicht entfernt")
	}
}
