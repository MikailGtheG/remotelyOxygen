package main

import (
	"bytes"
	"crypto/tls"
	"encoding/pem"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"github.com/MikailGtheG/remotelyOxygen/internal/config"
)

// errWrongCert: Auf dem Port antwortet ein Dienst, aber nicht mit dem Zertifikat dieses Agenten.
var errWrongCert = errors.New("auf dem Port antwortet ein anderes Zertifikat")

// checkConsole: Erst wenn der Agent lokal per HTTPS antwortet, darf der Assistent die Weboberfläche öffnen.
//
// Geprüft wird das Serverzertifikat Byte für Byte gegen das konfigurierte (Zertifikats-Pinning), nicht über
// eine Kette mit Hostnamen. So bestehen auch eigene Zertifikate ohne 127.0.0.1 als Namen die Prüfung, während
// jeder andere Dienst auf dem Port sicher erkannt wird. Jede HTTP-Antwort gilt als Lebenszeichen; ein IP-Filter,
// der Loopback ablehnt (403), ändert nichts daran, dass der richtige Agent läuft.
func checkConsole(dir string, port int, wait time.Duration) error {
	cfg, err := config.Load(dir)
	if err != nil {
		return err
	}
	path := cfg.CertFile
	if path == "" {
		path = filepath.Join(dir, "cert.pem")
	}
	want, err := leafDER(path)
	if err != nil {
		return err
	}
	wrong := false
	client := &http.Client{
		Transport: &http.Transport{TLSClientConfig: &tls.Config{
			MinVersion: tls.VersionTLS12,
			// Die Kettenprüfung ersetzt VerifyConnection durch einen exakten Vergleich mit dem erwarteten Zertifikat.
			InsecureSkipVerify: true, //nolint:gosec
			VerifyConnection: func(cs tls.ConnectionState) error {
				if len(cs.PeerCertificates) == 0 || !bytes.Equal(cs.PeerCertificates[0].Raw, want) {
					wrong = true
					return errWrongCert
				}
				return nil
			},
		}},
		Timeout:       2 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	defer client.CloseIdleConnections()
	url := "https://127.0.0.1:" + strconv.Itoa(port) + "/"
	for deadline := time.Now().Add(wait); ; {
		resp, err := client.Get(url)
		if err == nil {
			resp.Body.Close()
			return nil
		}
		if !time.Now().Before(deadline) {
			if wrong {
				return errWrongCert
			}
			return errors.New("lokale Weboberfläche antwortet nicht")
		}
		time.Sleep(300 * time.Millisecond)
	}
}

// leafDER liest das erste Zertifikat einer PEM-Datei (bei Ketten das Serverzertifikat).
func leafDER(path string) ([]byte, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	for {
		var b *pem.Block
		b, data = pem.Decode(data)
		if b == nil {
			return nil, errors.New("lokales Zertifikat ungültig")
		}
		if b.Type == "CERTIFICATE" {
			return b.Bytes, nil
		}
	}
}
