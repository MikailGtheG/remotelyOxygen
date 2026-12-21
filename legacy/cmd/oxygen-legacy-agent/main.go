// remotelyOxygen Legacy: Agent für Windows XP (und Server 2003). Fernsteuerung und Dateitransfer mit
// derselben Weboberfläche und API wie der Agent; gebaut mit Go 1.10 (siehe legacy/build.sh).
//
//	oxygen-legacy-agent.exe                     installiert (Rückfrage) bzw. läuft, wenn installiert
//	oxygen-legacy-agent.exe -install [-silent] [-port 16500] [-firewall all|subnet|none] [-result datei.ini]
//	oxygen-legacy-agent.exe -uninstall [-silent]
//	oxygen-legacy-agent.exe -run [-data ordner]
//	oxygen-legacy-agent.exe -helper             Oxygen-Helfer für diesen XP-Arbeitsplatz (Laufwerke im Dateitransfer)
//	oxygen-legacy-agent.exe -install-helper [-silent]   nur den Helfer einrichten (Start bei Anmeldung)
package main

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"flag"
	"fmt"
	"io/ioutil"
	"log"
	"math/big"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

var version = "0.0.0-dev"

var portGiven bool // -port ausdrücklich angegeben

type config struct {
	Port int `json:"port"`
}

func main() {
	install := flag.Bool("install", false, "installieren")
	uninstall := flag.Bool("uninstall", false, "entfernen")
	run := flag.Bool("run", false, "Agent starten")
	helperMode := flag.Bool("helper", false, "Oxygen-Helfer starten (nur 127.0.0.1:16501)")
	installHelper := flag.Bool("install-helper", false, "nur den Oxygen-Helfer einrichten")
	silent := flag.Bool("silent", false, "ohne Rückfragen (Verteilung)")
	port := flag.Int("port", 16500, "HTTPS-Port")
	fw := flag.String("firewall", "all", "Firewall-Ausnahme: all, subnet oder none")
	result := flag.String("result", "", "Ergebnis (Rechner, Port, Fingerabdruck, Fehler) in diese INI-Datei schreiben")
	data := flag.String("data", defaultDataDir(), "Ordner für Konfiguration, Zertifikat und Protokoll")
	showVersion := flag.Bool("version", false, "Version anzeigen")
	if len(os.Args) > 1 && strings.HasPrefix(os.Args[1], "/") {
		args, err := setupArgs(os.Args[1:])
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		os.Args = append(os.Args[:1], args...)
	}
	flag.Parse()
	flag.Visit(func(f *flag.Flag) { portGiven = portGiven || f.Name == "port" })
	switch {
	case *showVersion:
		fmt.Println("oxygen-legacy-agent", version)
	case *helperMode:
		runHelper(helperDir())
	case *installHelper:
		os.Exit(doInstallHelper(*silent))
	case *install:
		os.Exit(doInstall(*data, *port, *fw, *silent, *result))
	case *uninstall:
		os.Exit(doUninstall(*data, *silent))
	case *run || isInstalledCopy():
		serve(*data)
	default:
		os.Exit(askInstall(*data, *port))
	}
}

func serve(dir string) {
	if err := os.MkdirAll(dir, 0700); err != nil {
		fatal("Datenordner: %v", err)
	}
	protectDir(dir)
	logf, err := os.OpenFile(filepath.Join(dir, "agent.log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if err == nil {
		log.SetOutput(logf)
	}
	cfg := loadConfig(dir)
	cert, fp, err := ensureCert(dir)
	if err != nil {
		fatal("Zertifikat: %v", err)
	}
	log.Printf("remotelyOxygen Legacy %s auf Port %d, Fingerabdruck %s", version, cfg.Port, fp)
	ln, err := net.Listen("tcp", fmt.Sprintf(":%d", cfg.Port))
	if err != nil {
		log.Printf("Port %d belegt – läuft der Agent schon? %v", cfg.Port, err)
		return
	}
	go runHelper(helperDir())
	go sampler.run()
	startNotice()
	s := newServer(&auditLog{file: filepath.Join(dir, "audit.log")})
	srv := &http.Server{
		Handler:           s.routes(),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       2 * time.Minute,
		TLSConfig: &tls.Config{
			Certificates: []tls.Certificate{cert},
			MinVersion:   tls.VersionTLS12,
			CipherSuites: []uint16{tls.TLS_ECDHE_ECDSA_WITH_AES_128_GCM_SHA256, tls.TLS_ECDHE_ECDSA_WITH_AES_256_GCM_SHA384,
				tls.TLS_ECDHE_ECDSA_WITH_CHACHA20_POLY1305},
			PreferServerCipherSuites: true,
			CurvePreferences:         []tls.CurveID{tls.X25519, tls.CurveP256},
		},
		ErrorLog: log.New(ioutil.Discard, "", 0), // TLS-Fehler von Scannern nicht protokollieren
	}
	log.Fatal(srv.ServeTLS(ln, "", ""))
}

func loadConfig(dir string) config {
	cfg := config{Port: 16500}
	if b, err := ioutil.ReadFile(filepath.Join(dir, "config.json")); err == nil {
		json.Unmarshal(b, &cfg)
	}
	if cfg.Port < 1 || cfg.Port > 65535 {
		cfg.Port = 16500
	}
	return cfg
}

func saveConfig(dir string, cfg config) error {
	b, _ := json.MarshalIndent(cfg, "", "  ")
	return ioutil.WriteFile(filepath.Join(dir, "config.json"), b, 0600)
}

// ensureCert: selbstsigniertes ECDSA-Zertifikat (P-256), 10 Jahre; Fingerabdruck wie beim Agenten.
func ensureCert(dir string) (tls.Certificate, string, error) {
	certFile, keyFile := filepath.Join(dir, "cert.pem"), filepath.Join(dir, "key.pem")
	if _, err := os.Stat(certFile); os.IsNotExist(err) {
		key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		if err != nil {
			return tls.Certificate{}, "", err
		}
		serial, _ := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 120))
		host, _ := os.Hostname()
		tmpl := &x509.Certificate{
			SerialNumber: serial, Subject: pkix.Name{CommonName: host, Organization: []string{"remotelyOxygen Legacy"}},
			NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().AddDate(10, 0, 0),
			KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
			DNSNames: []string{host, "localhost"}, IPAddresses: []net.IP{net.ParseIP("127.0.0.1")},
		}
		der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
		if err != nil {
			return tls.Certificate{}, "", err
		}
		kb, err := x509.MarshalECPrivateKey(key)
		if err != nil {
			return tls.Certificate{}, "", err
		}
		if err := ioutil.WriteFile(keyFile, pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: kb}), 0600); err != nil {
			return tls.Certificate{}, "", err
		}
		if err := ioutil.WriteFile(certFile, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0644); err != nil {
			return tls.Certificate{}, "", err
		}
	}
	cert, err := tls.LoadX509KeyPair(certFile, keyFile)
	if err != nil {
		return cert, "", err
	}
	return cert, fingerprint(cert.Certificate[0]), nil
}

func fingerprint(der []byte) string {
	sum := sha256.Sum256(der)
	parts := make([]string, len(sum))
	for i, v := range sum {
		parts[i] = fmt.Sprintf("%02X", v)
	}
	return strings.Join(parts, ":")
}

func fatal(format string, a ...interface{}) {
	msg := fmt.Sprintf(format, a...)
	log.Print(msg)
	showError(msg)
	os.Exit(1)
}

// ------------------------------------------------------------------ Lastmessung (Mini-Graph)

type sample struct {
	T   int64   `json:"t"`
	CPU float64 `json:"cpu"`
	Mem float64 `json:"mem"`
	In  float64 `json:"in"`
	Out float64 `json:"out"`
}

type loadSampler struct {
	mu   sync.Mutex
	hist []sample
}

var sampler = &loadSampler{}

func (s *loadSampler) run() {
	for range time.Tick(2 * time.Second) {
		cpu, mem := cpuMem()
		s.mu.Lock()
		s.hist = append(s.hist, sample{T: time.Now().UnixNano() / 1e6, CPU: cpu, Mem: mem})
		if len(s.hist) > 120 {
			s.hist = s.hist[len(s.hist)-120:]
		}
		s.mu.Unlock()
	}
}

func (s *loadSampler) history() []sample {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]sample{}, s.hist...)
}

// setupArgs übersetzt nur unterstützte Parameter. Insbesondere niemals eine
// geforderte Netzwerkbeschränkung stillschweigend durch „alle“ ersetzen.
func setupArgs(args []string) ([]string, error) {
	out := []string{"-install"}
	for _, arg := range args {
		parts := strings.SplitN(arg, "=", 2)
		switch strings.ToUpper(parts[0]) {
		case "/VERYSILENT", "/SILENT":
			out = append(out, "-silent")
		case "/SUPPRESSMSGBOXES", "/NORESTART":
		case "/PORT", "/OXYPORT", "/RESULT":
			if len(parts) != 2 || parts[1] == "" {
				return nil, fmt.Errorf("Wert fehlt für %s", parts[0])
			}
			key := "-port"
			if strings.EqualFold(parts[0], "/RESULT") {
				key = "-result"
			}
			out = append(out, key, parts[1])
		default:
			return nil, fmt.Errorf("Option für Legacy nicht verfügbar: %s", parts[0])
		}
	}
	return out, nil
}
