//go:build windows && (amd64 || arm64)

package term

import (
	"io"
	"testing"
)

func TestWindowsConsoleLifecycle(t *testing.T) {
	sh, err := find("cmd")
	if err != nil {
		t.Fatal(err)
	}
	p, err := Start(sh, 80, 24)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	drained := make(chan struct{})
	go func() {
		defer close(drained)
		io.Copy(io.Discard, p)
	}()
	if err := p.Resize(100, 30); err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(p, "exit\r\n"); err != nil {
		t.Fatal(err)
	}
	if err := p.Wait(); err != nil {
		t.Fatal(err)
	}
	p.Close()
	<-drained
}
