// Package inventory verarbeitet ausschließlich Versionsmeldungen registrierter Geräte.
package inventory

import (
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"regexp"
	"sort"
	"sync"
	"time"

	"github.com/MikailGtheG/remotelyOxygen/internal/update"
)

const (
	ReportPath = "/inventory/v1/report"
	ListPath   = "/inventory/v1/devices"
)

var (
	namePattern    = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,62}$`)
	versionPattern = regexp.MustCompile(`^[0-9]{1,9}\.[0-9]{1,9}\.[0-9]{1,9}(-[a-zA-Z0-9.-]{1,48})?$`)
)

type Device struct {
	Name  string `json:"name"`
	Group string `json:"group"`
}

type Registry struct {
	Devices map[string]Device `json:"devices"`
	Readers []string          `json:"readers"`
	Targets map[string]string `json:"targets"`
}

type Report struct {
	Version  string `json:"version"`
	Platform string `json:"platform"`
}

type Status struct {
	Device
	Report
	Seen   *time.Time `json:"last_seen"`
	Online bool       `json:"online"`
	Target string     `json:"target,omitempty"`
	State  string     `json:"state"`
}

type Server struct {
	reg     Registry
	readers map[string]bool
	targets map[string]*update.Manifest
	mu      sync.Mutex
	latest  map[string]Status
	now     func() time.Time
}

func decode(r io.Reader, dst any) error {
	d := json.NewDecoder(r)
	d.DisallowUnknownFields()
	if err := d.Decode(dst); err != nil {
		return err
	}
	if d.Decode(new(any)) != io.EOF {
		return errors.New("zusätzliche Daten nach JSON")
	}
	return nil
}

func read(path string, limit int64) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, limit+1))
	if int64(len(b)) > limit {
		return nil, errors.New("Datei zu groß")
	}
	return b, err
}

func validID(s string) bool {
	b, err := hex.DecodeString(s)
	return err == nil && len(b) == sha256.Size && hex.EncodeToString(b) == s
}

func New(reg Registry) (*Server, error) {
	if len(reg.Readers) == 0 || len(reg.Devices) == 0 {
		return nil, errors.New("Leser und Geräte müssen eingetragen sein")
	}
	s := &Server{reg: reg, readers: map[string]bool{}, targets: map[string]*update.Manifest{}, latest: map[string]Status{}, now: time.Now}
	names := map[string]bool{}
	for id, dev := range reg.Devices {
		if !validID(id) || !namePattern.MatchString(dev.Name) || !namePattern.MatchString(dev.Group) || names[dev.Name] {
			return nil, fmt.Errorf("ungültiger oder doppelter Geräteeintrag für %q", dev.Name)
		}
		names[dev.Name] = true
	}
	for _, id := range reg.Readers {
		if _, device := reg.Devices[id]; device || !validID(id) || s.readers[id] {
			return nil, errors.New("ungültiger oder mehrfach verwendeter Zertifikatfingerabdruck")
		}
		s.readers[id] = true
	}
	for group, path := range reg.Targets {
		if !namePattern.MatchString(group) {
			return nil, errors.New("ungültige Gruppe")
		}
		data, err := read(path, update.MaxManifest)
		if err != nil {
			return nil, err
		}
		sig, err := read(path+".sig", 1024)
		if err != nil {
			return nil, err
		}
		m, err := update.Verify(data, sig, "")
		if err != nil {
			return nil, err
		}
		s.targets[group] = m
	}
	return s, nil
}

func fingerprint(cert *x509.Certificate) string {
	sum := sha256.Sum256(cert.Raw)
	return hex.EncodeToString(sum[:])
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if r.TLS == nil || len(r.TLS.VerifiedChains) == 0 || len(r.TLS.VerifiedChains[0]) == 0 || r.Header.Get("Origin") != "" && r.Method != http.MethodGet {
		http.Error(w, "Zugriff verweigert", http.StatusForbidden)
		return
	}
	cert := r.TLS.VerifiedChains[0][0]
	id := fingerprint(cert)
	dev, enrolled := s.reg.Devices[id]
	switch {
	case r.Method == http.MethodPost && r.URL.Path == ReportPath && enrolled:
		var v Report
		if decode(http.MaxBytesReader(w, r.Body, 1024), &v) != nil || !versionPattern.MatchString(v.Version) {
			http.Error(w, "Ungültige Versionsmeldung", http.StatusBadRequest)
			return
		}
		switch v.Platform {
		case "windows-amd64", "windows-arm64", "linux-amd64", "linux-arm64":
		default:
			http.Error(w, "Unbekannte Plattform", http.StatusBadRequest)
			return
		}
		now := s.now().UTC()
		s.mu.Lock()
		s.latest[id] = Status{Device: dev, Report: v, Seen: &now}
		s.mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
	case r.Method == http.MethodGet && r.URL.Path == ListPath && s.readers[id]:
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(s.list(r.URL.Query().Get("group")))
	default:
		http.Error(w, "Zugriff verweigert", http.StatusForbidden)
	}
}

func (s *Server) list(group string) []Status {
	now := s.now()
	out := []Status{}
	s.mu.Lock()
	for id, d := range s.reg.Devices {
		if group != "" && group != d.Group {
			continue
		}
		v := s.latest[id]
		v.Device = d
		v.Online = v.Seen != nil && now.Sub(*v.Seen) <= 3*time.Minute
		v.State = "ohne-ziel"
		if m := s.targets[d.Group]; m != nil {
			v.Target = m.Version
			_, ok := m.Files[v.Platform]
			switch {
			case v.Seen == nil:
				v.State = "unbekannt"
			case !ok:
				v.State = "plattform-fehlt"
			case m.MinVersion != "" && update.Compare(v.Version, m.MinVersion) < 0:
				v.State = "zwischenversion"
			case update.Compare(v.Version, m.Version) < 0:
				v.State = "älter"
			case update.Compare(v.Version, m.Version) > 0:
				v.State = "neuer"
			default:
				v.State = "aktuell"
			}
		}
		out = append(out, v)
	}
	s.mu.Unlock()
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

func credentials(cert, key, ca string) (*tls.Config, error) {
	pair, err := tls.LoadX509KeyPair(cert, key)
	if err != nil {
		return nil, err
	}
	pem, err := read(ca, 1<<20)
	if err != nil {
		return nil, err
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(pem) {
		return nil, errors.New("CA-Zertifikat ungültig")
	}
	return &tls.Config{Certificates: []tls.Certificate{pair}, RootCAs: pool, MinVersion: tls.VersionTLS13}, nil
}

func Listen(addr, cert, key, ca, registry string) error {
	cfg, err := credentials(cert, key, ca)
	if err != nil {
		return err
	}
	cfg.ClientAuth, cfg.ClientCAs = tls.RequireAndVerifyClientCert, cfg.RootCAs
	var reg Registry
	if err := loadJSON(registry, &reg); err != nil {
		return err
	}
	h, err := New(reg)
	if err != nil {
		return err
	}
	srv := &http.Server{Addr: addr, Handler: h, TLSConfig: cfg, ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout: 10 * time.Second, WriteTimeout: 15 * time.Second, IdleTimeout: 60 * time.Second, MaxHeaderBytes: 16 << 10}
	return srv.ListenAndServeTLS("", "")
}
