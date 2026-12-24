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
	"reflect"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/MikailGtheG/remotelyOxygen/internal/update"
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

// AD: Anmeldung an einem Active Directory, unabhängig von der Domänenmitgliedschaft des Rechners.
type AD struct {
	Enabled    bool   `json:"enabled"`
	Server     string `json:"server"`             // dc01.firma.local, optional mit :Port
	StartTLS   bool   `json:"starttls,omitempty"` // sonst LDAPS (Port 636)
	Domain     string `json:"domain"`             // firma.local
	BaseDN     string `json:"base_dn,omitempty"`  // leer: aus der Domäne
	AdminGroup string `json:"admin_group,omitempty"`
	ViewGroup  string `json:"view_group,omitempty"`
	CACert     string `json:"ca_cert,omitempty"` // PEM der eigenen Zertifizierungsstelle
}

// Endpoint liefert Rechnername, Port und ob StartTLS nötig ist.
func (a AD) Endpoint() (host, port string, startTLS bool) {
	port = "636"
	if a.StartTLS {
		port = "389"
	}
	host = a.Server
	if h, p, err := net.SplitHostPort(a.Server); err == nil {
		host, port = h, p
	}
	return host, port, a.StartTLS
}

// Base ist der Suchbereich.
func (a AD) Base() string {
	if a.BaseDN != "" {
		return a.BaseDN
	}
	return "DC=" + strings.ReplaceAll(a.Domain, ".", ",DC=")
}

// Check prüft die Angaben, mit denen eine Anmeldung möglich ist.
func (a AD) Check() error {
	host, _, _ := a.Endpoint()
	if host == "" || strings.ContainsAny(host, "/ ") {
		return errors.New("ad: server angeben, z. B. dc01.firma.local (ohne ldap://)")
	}
	if a.Domain == "" || strings.ContainsAny(a.Domain, `\/@,= `) {
		return errors.New("ad: domain angeben, z. B. firma.local")
	}
	if a.AdminGroup == "" && a.ViewGroup == "" {
		return errors.New("ad: mindestens eine Gruppe angeben")
	}
	if a.CACert != "" && !x509.NewCertPool().AppendCertsFromPEM([]byte(a.CACert)) {
		return errors.New("ad: CA-Zertifikat ist kein gültiges PEM")
	}
	return nil
}

type Config struct {
	Listen      string       `json:"listen"`
	CertFile    string       `json:"cert_file,omitempty"`
	KeyFile     string       `json:"key_file,omitempty"`
	Access      []AccessRule `json:"access"`
	OIDC        *OIDC        `json:"oidc,omitempty"`
	AD          *AD          `json:"ad,omitempty"`
	WindowsAuth *bool        `json:"windows_auth,omitempty"` // Standard: an (nur unter Windows wirksam)
	Allow       []string     `json:"allow,omitempty"`        // IP-Allowlist (CIDR), leer = alle
	UploadMaxMB int          `json:"upload_max_mb,omitempty"`

	Update        update.Settings `json:"update"`
	Lockout       *Lockout        `json:"lockout,omitempty"`
	Remote        *Remote         `json:"remote,omitempty"`
	PortForward   []PortForward   `json:"port_forward,omitempty"`
	AutoPriority  []AutoPriority  `json:"auto_priority,omitempty"`
	Alerts        *Alerts         `json:"alerts,omitempty"`
	AuditKeepDays int             `json:"audit_keep_days,omitempty"` // 0 = unbegrenzt

	Dir  string `json:"-"`
	path string
	mu   sync.RWMutex
}

// Lockout: Sperre nach Fehlversuchen (je IP und je Benutzername).
type Lockout struct {
	MaxFailures   int `json:"max_failures"`
	WindowMinutes int `json:"window_minutes"`
}

// Remote: Einstellungen der Fernsteuerung.
type Remote struct {
	NotifyUser bool `json:"notify_user"` // Hinweis auf dem Bildschirm des Rechners, wenn jemand verbindet
}

// PortForward: Portweiterleitung wie bei RA – Verbindungen auf Listen werden zu Target weitergereicht.
// Allow ist Pflicht (wer darf den Port benutzen); ohne Eintrag bleibt die Regel aus.
type PortForward struct {
	Name    string   `json:"name"`
	Listen  string   `json:"listen"` // z. B. 0.0.0.0:13389
	Target  string   `json:"target"` // z. B. 10.0.0.5:3389
	Allow   []string `json:"allow"`
	Enabled bool     `json:"enabled"`
}

// AutoPriority: Prozesse mit diesem Namen bekommen automatisch diese Priorität (RA „Automatische Prioritäten“).
type AutoPriority struct {
	Name     string `json:"name"`
	Priority string `json:"priority"` // idle, below, normal, above, high
}

// Alerts: Meldungen per E-Mail.
type Alerts struct {
	Enabled  bool        `json:"enabled"`
	SMTPHost string      `json:"smtp_host"`
	SMTPPort int         `json:"smtp_port"` // 587 (STARTTLS) oder 465 (TLS)
	Username string      `json:"username,omitempty"`
	Password string      `json:"password,omitempty"`
	From     string      `json:"from"`
	To       []string    `json:"to"`
	Rules    []AlertRule `json:"rules"`
}

type AlertRule struct {
	Kind      string  `json:"kind"`      // cpu, mem, disk, service, logins, start
	Threshold float64 `json:"threshold"` // Prozent bzw. Anzahl
	Minutes   int     `json:"minutes"`   // so lange muss der Zustand anhalten
	Target    string  `json:"target,omitempty"`
}

// Read führt fn mit Lesesperre aus (für Werte, die sich zur Laufzeit ändern können).
func (c *Config) Read(fn func(c *Config)) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	fn(c)
}

// Change ändert die Konfiguration atomar: fn ändert eine Kopie, die geprüft und gespeichert wird;
// erst danach wird sie übernommen. Bei Fehlern bleibt alles beim Alten.
func (c *Config) Change(fn func(n *Config) error) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	b, err := json.Marshal(c)
	if err != nil {
		return err
	}
	n := &Config{}
	if err := json.Unmarshal(b, n); err != nil {
		return err
	}
	n.Dir, n.path = c.Dir, c.path
	if err := fn(n); err != nil {
		return err
	}
	if err := n.Validate(); err != nil {
		return err
	}
	if err := n.save(); err != nil {
		return err
	}
	// alle exportierten Felder übernehmen (die Sperre selbst bleibt unangetastet)
	cv, nv := reflect.ValueOf(c).Elem(), reflect.ValueOf(n).Elem()
	for i := 0; i < cv.NumField(); i++ {
		if cv.Type().Field(i).IsExported() {
			cv.Field(i).Set(nv.Field(i))
		}
	}
	return nil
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
		Listen: ":2000",
		Access: []AccessRule{{SID: "S-1-5-32-544", Role: RoleAdmin}}, // VORDEFINIERT\Administratoren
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
	if a := c.AD; a != nil && a.Enabled {
		if err := a.Check(); err != nil {
			return err
		}
	}
	for _, a := range c.Allow {
		if _, err := ParseCIDR(a); err != nil {
			return fmt.Errorf("allow %q: %w", a, err)
		}
	}
	if err := c.Update.Validate(); err != nil {
		return err
	}
	if l := c.Lockout; l != nil && (l.MaxFailures < 1 || l.MaxFailures > 100 || l.WindowMinutes < 1 || l.WindowMinutes > 24*60) {
		return errors.New("lockout: max_failures 1–100, window_minutes 1–1440")
	}
	for i, p := range c.PortForward {
		if p.Name == "" || len(p.Name) > 64 {
			return fmt.Errorf("port_forward[%d]: Name fehlt", i)
		}
		if _, _, err := net.SplitHostPort(p.Listen); err != nil {
			return fmt.Errorf("port_forward %q: listen: %w", p.Name, err)
		}
		if _, _, err := net.SplitHostPort(p.Target); err != nil {
			return fmt.Errorf("port_forward %q: target: %w", p.Name, err)
		}
		if p.Enabled && len(p.Allow) == 0 {
			return fmt.Errorf("port_forward %q: allow (erlaubte Adressen) ist Pflicht", p.Name)
		}
		for _, a := range p.Allow {
			if _, err := ParseCIDR(a); err != nil {
				return fmt.Errorf("port_forward %q: allow %q: %w", p.Name, a, err)
			}
		}
	}
	for i, a := range c.AutoPriority {
		switch a.Priority {
		case "idle", "below", "normal", "above", "high":
		default:
			return fmt.Errorf("auto_priority[%d]: Priorität %q unbekannt", i, a.Priority)
		}
		if a.Name == "" || strings.ContainsAny(a.Name, `/\`) {
			return fmt.Errorf("auto_priority[%d]: Prozessname ungültig", i)
		}
	}
	if a := c.Alerts; a != nil && a.Enabled {
		if a.SMTPHost == "" || a.From == "" || len(a.To) == 0 || (a.SMTPPort != 465 && a.SMTPPort != 587 && a.SMTPPort != 25) {
			return errors.New("alerts: smtp_host, from, to und smtp_port (25, 465, 587) angeben")
		}
		for _, r := range a.Rules {
			switch r.Kind {
			case "cpu", "mem", "disk", "service", "logins", "start":
			default:
				return fmt.Errorf("alerts: Regel %q unbekannt", r.Kind)
			}
		}
	}
	if c.AuditKeepDays < 0 || c.AuditKeepDays > 3650 {
		return errors.New("audit_keep_days: 0–3650")
	}
	if c.UploadMaxMB < 0 || c.UploadMaxMB > 1<<20 {
		return errors.New("upload_max_mb ungültig")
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
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.save()
}

func (c *Config) save() error {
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

// GenCert erzeugt ein neues selbstsigniertes Zertifikat (auch über die Oberfläche).
func GenCert(certFile, keyFile string) error { return genCert(certFile, keyFile) }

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
