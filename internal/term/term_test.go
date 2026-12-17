//go:build linux

package term

import (
	"bytes"
	"strings"
	"testing"
	"time"
)

func TestPTYShell(t *testing.T) {
	sh, err := find("sh")
	if err != nil {
		t.Skip("keine /bin/sh")
	}
	p, err := Start(sh, 100, 30)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	out := make(chan []byte, 100)
	go func() {
		buf := make([]byte, 4096)
		for {
			n, err := p.Read(buf)
			if n > 0 {
				out <- append([]byte(nil), buf[:n]...)
			}
			if err != nil {
				close(out)
				return
			}
		}
	}()
	if _, err := p.Write([]byte("stty size; echo OXY$((6*7))\n")); err != nil {
		t.Fatal(err)
	}
	var got bytes.Buffer
	deadline := time.After(5 * time.Second)
	for !strings.Contains(got.String(), "OXY42") {
		select {
		case b, ok := <-out:
			if !ok {
				t.Fatalf("PTY geschlossen: %q", got.String())
			}
			got.Write(b)
		case <-deadline:
			t.Fatalf("keine Ausgabe: %q", got.String())
		}
	}
	if !strings.Contains(got.String(), "30 100") {
		t.Errorf("Terminalgröße nicht gesetzt: %q", got.String())
	}
}

func TestUnknownShellRejected(t *testing.T) {
	if _, err := find("/bin/bash -c 'id'"); err != ErrUnknownShell {
		t.Fatalf("beliebiger Befehl als Shell: %v", err)
	}
}
