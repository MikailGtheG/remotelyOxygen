// Package config lädt die Agent-Konfiguration und erzeugt beim ersten Start ein TLS-Zertifikat.
package config

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// Rollen. "view" darf Bildschirm und Systeminfo sehen, "admin" alles.
const (
	RoleView  = "view"
	RoleAdmin = "admin"
)

// AccessRule ordnet Windows-Gruppen/-Konten (per SID) oder OIDC-Gruppen einer Rolle zu.
type AccessRule struct {
	SID   string `json:"sid,omitempty"`   // Windows: z. B. S-1-5-32-544 (Administratoren)
	Group string `json:"group,omitempty"` // OIDC: Wert aus dem Gruppen-Claim
	Role  string `json:"role"`
}

type OIDC struct {
	Issuer       string   `json:"issuer"`
	ClientID     string   `json:"client_id"`
	ClientSecret string   `json:"client_secret,omitempty"`
	RedirectURL  string   `json:"redirect_url"` // https://rechner:2000/auth/oidc/callback
	Scopes       []string `json:"scopes,omitempty"`
	GroupsClaim  string   `json:"groups_claim,omitempty"`
	DisplayName  string   `json:"display_name,omitempty"` // Beschriftung des Buttons, z. B. "Authentik"
}

type Config struct {
	Listen      string       `json:"listen"`
	CertFile    string       `json:"cert_file,omitempty"`
	KeyFile     string       `json:"key_file,omitempty"`
	Access      []AccessRule `json:"access"`
	OIDC        *OIDC        `json:"oidc,omitempty"`
	WindowsAuth *bool        `json:"windows_auth,omitempty"` // Standard: an (nur unter Windows wirksam)
	Allow       []string     `json:"allow,omitempty"`        // IP-Allowlist (CIDR), leer = alle
	UploadMaxMB int          `json:"upload_max_mb,omitempty"`

	Dir  string `json:"-"`
	path string
}

// DefaultDir: Windows %ProgramData%\remotelyOxygen, Linux /var/lib/remotelyoxygen (root) bzw. ./oxygen-data.
func DefaultDir() string {
	if runtime.GOOS == "windows" {
		if pd := os.Getenv("ProgramData"); pd != "" {
			return filepath.Join(pd, "remotelyOxygen")
		}
	}
	if os.Geteuid() == 0 {
		return "/var/lib/remotelyoxygen"
	}
	return "oxygen-data"
}

func defaults() *Config {
	return &Config{
		Listen:      ":2000",
		Access:      []AccessRule{{SID: "S-1-5-32-544", Role: RoleAdmin}}, // VORDEFINIERT\Administratoren
		UploadMaxMB: 4096,
	}
}

func Load(dir string) (*Config, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	c := defaults()
	c.Dir, c.path = dir, filepath.Join(dir, "config.json")
	b, err := os.ReadFile(c.path)
	if errors.Is(err, os.ErrNotExist) {
		return c, c.Save()
	}
	if err != nil {
		return nil, err
	}
	b = bytes.TrimPrefix(b, []byte("\xef\xbb\xbf")) // UTF-8-BOM (Windows PowerShell)
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields() // Tippfehler in Sicherheitseinstellungen nicht stillschweigend ignorieren
	if err := dec.Decode(c); err != nil {
		return nil, fmt.Errorf("%s: %w", c.path, err)
	}
	return c, c.Validate()
}

func (c *Config) Validate() error {
	for i, r := range c.Access {
		if r.Role != RoleView && r.Role != RoleAdmin {
			return fmt.Errorf("access[%d]: Rolle %q unbekannt (view|admin)", i, r.Role)
		}
		if (r.SID == "") == (r.Group == "") {
			return fmt.Errorf("access[%d]: genau eines von sid oder group angeben", i)
		}
	}
	if o := c.OIDC; o != nil {
		if !strings.HasPrefix(o.Issuer, "https://") || o.ClientID == "" || !strings.HasPrefix(o.RedirectURL, "https://") {
			return errors.New("oidc: issuer und redirect_url müssen https:// sein, client_id ist Pflicht")
		}
	}
	for _, a := range c.Allow {
		if _, err := ParseCIDR(a); err != nil {
			return fmt.Errorf("allow %q: %w", a, err)
		}
	}
	return nil
}

// ParseCIDR akzeptiert auch einzelne Adressen.
func ParseCIDR(s string) (*net.IPNet, error) {
	if !strings.Contains(s, "/") {
		if strings.Contains(s, ":") {
			s += "/128"
		} else {
			s += "/32"
		}
	}
	_, n, err := net.ParseCIDR(s)
	return n, err
}

func (c *Config) WindowsAuthEnabled() bool { return c.WindowsAuth == nil || *c.WindowsAuth }

func (c *Config) Save() error {
	b, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	tmp := c.path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, c.path)
}

// EnsureCert liefert Zertifikat und Schlüssel; beim ersten Start wird ein selbstsigniertes erzeugt.
func (c *Config) EnsureCert() (certFile, keyFile, fingerprint string, err error) {
	certFile, keyFile = c.CertFile, c.KeyFile
	if certFile == "" {
		certFile, keyFile = filepath.Join(c.Dir, "cert.pem"), filepath.Join(c.Dir, "key.pem")
		if _, e := os.Stat(certFile); errors.Is(e, os.ErrNotExist) {
			if err = genCert(certFile, keyFile); err != nil {
				return
			}
		}
	}
	b, err := os.ReadFile(certFile)
	if err != nil {
		return
	}
	blk, _ := pem.Decode(b)
	if blk == nil {
		err = fmt.Errorf("%s: kein PEM", certFile)
		return
	}
	sum := sha256.Sum256(blk.Bytes)
	parts := make([]string, len(sum))
	for i, v := range sum {
		parts[i] = fmt.Sprintf("%02X", v)
	}
	fingerprint = strings.Join(parts, ":")
	return
}

func genCert(certFile, keyFile string) error {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return err
	}
	serial, _ := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 120))
	host, _ := os.Hostname()
	tmpl := &x509.Certificate{
		SerialNumber:          serial,
		Subject:               pkix.Name{CommonName: "remotelyOxygen " + host},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().AddDate(5, 0, 0),
		KeyUsage:              x509.KeyUsageDigitalSignature,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
		DNSNames:              []string{"localhost"},
		IPAddresses:           []net.IP{net.IPv4(127, 0, 0, 1), net.IPv6loopback},
	}
	if host != "" {
		tmpl.DNSNames = append(tmpl.DNSNames, host)
	}
	if addrs, err := net.InterfaceAddrs(); err == nil {
		for _, a := range addrs {
			if ipn, ok := a.(*net.IPNet); ok && !ipn.IP.IsLoopback() && !ipn.IP.IsLinkLocalUnicast() {
				tmpl.IPAddresses = append(tmpl.IPAddresses, ipn.IP)
			}
		}
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		return err
	}
	kb, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return err
	}
	if err := os.WriteFile(keyFile, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: kb}), 0o600); err != nil {
		return err
	}
	return os.WriteFile(certFile, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o644)
}
