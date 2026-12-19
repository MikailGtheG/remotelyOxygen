package main

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"github.com/MikailGtheG/remotelyOxygen/internal/config"
)

// Erst nach erfolgreichem HTTPS-Aufruf darf der Assistent die Konsole öffnen.
func checkConsole(dir string, port int) error {
	cfg, err := config.Load(dir)
	if err != nil {
		return err
	}
	path := cfg.CertFile
	if path == "" {
		path = filepath.Join(dir, "cert.pem")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(data) {
		return errors.New("lokales Zertifikat ungültig")
	}
	client := &http.Client{
		Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12}},
		Timeout:   2 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	defer client.CloseIdleConnections()
	url := "https://127.0.0.1:" + strconv.Itoa(port) + "/"
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		resp, err := client.Get(url)
		if err == nil {
			resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return nil
			}
		}
		time.Sleep(300 * time.Millisecond)
	}
	return errors.New("lokale Weboberfläche antwortet nicht mit dem erwarteten Zertifikat")
}
