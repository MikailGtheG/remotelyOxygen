package main

import (
	"crypto/tls"
	"net"
	"net/http"
	"path/filepath"
	"testing"
	"time"

	"github.com/MikailGtheG/remotelyOxygen/internal/config"
)

// serve startet einen HTTPS-Server mit dem Zertifikat aus certDir und der Antwort code.
func serve(t *testing.T, certDir string, code int) int {
	t.Helper()
	pair, err := tls.LoadX509KeyPair(filepath.Join(certDir, "cert.pem"), filepath.Join(certDir, "key.pem"))
	if err != nil {
		t.Fatal(err)
	}
	ln, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{Certificates: []tls.Certificate{pair}})
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(code) })}
	go srv.Serve(ln)
	t.Cleanup(func() { srv.Close() })
	return ln.Addr().(*net.TCPAddr).Port
}

func agentDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	cfg, err := config.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := cfg.EnsureCert(); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestProbePinsCertificate(t *testing.T) {
	dir := agentDir(t)
	// richtiges Zertifikat: auch 403 (IP-Filter ohne Loopback) zählt als laufender Agent
	for _, code := range []int{200, 403} {
		if err := checkConsole(dir, serve(t, dir, code), 3*time.Second); err != nil {
			t.Fatalf("HTTP %d mit eigenem Zertifikat abgelehnt: %v", code, err)
		}
	}
	// eigenes Zertifikat ohne 127.0.0.1 als Namen: Pinning statt Hostname
	own := t.TempDir()
	if err := config.GenCert(filepath.Join(own, "cert.pem"), filepath.Join(own, "key.pem")); err != nil {
		t.Fatal(err)
	}
	cfg, _ := config.Load(dir)
	if err := cfg.Change(func(n *config.Config) error {
		n.CertFile, n.KeyFile = filepath.Join(own, "cert.pem"), filepath.Join(own, "key.pem")
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := checkConsole(dir, serve(t, own, 200), 3*time.Second); err != nil {
		t.Fatalf("eigenes Zertifikat abgelehnt: %v", err)
	}
	// fremder Dienst auf dem Port: muss erkannt werden
	if err := checkConsole(dir, serve(t, agentDir(t), 200), time.Second); err != errWrongCert {
		t.Fatalf("fremdes Zertifikat nicht erkannt: %v", err)
	}
	// nichts lauscht. Den freigegebenen Port kann gleich ein anderer Test belegen, deshalb mehrere Versuche.
	var err error
	for i := 0; i < 5; i++ {
		ln, _ := net.Listen("tcp", "127.0.0.1:0")
		port := ln.Addr().(*net.TCPAddr).Port
		ln.Close()
		if err = checkConsole(dir, port, time.Second); err != nil && err != errWrongCert {
			return
		}
	}
	t.Fatalf("freier Port als Agent erkannt: %v", err)
}
