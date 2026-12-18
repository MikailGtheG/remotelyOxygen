// Package update: zentrales, signiertes Update-System des Agenten.
//
// Ablauf: Der Agent lädt ein Manifest (JSON) und dessen Ed25519-Signatur von einer frei wählbaren Quelle
// (GitHub-Release, eigener Server oder ein anderer Agent im LAN als Spiegel). Nur ein Manifest mit gültiger
// Signatur des Projektschlüssels wird akzeptiert; jede Datei wird zusätzlich per SHA-256 und Größe geprüft.
// Die Quelle muss also nicht vertrauenswürdig sein – sie kann nichts Fremdes unterschieben.
package update

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// PublicKey: öffentlicher Ed25519-Schlüssel des Projekts (Base64). Er ist öffentlich und gehört ins Repo;
// der private Schlüssel bleibt beim Herausgeber (offline bzw. als GitHub-Secret OXYGEN_SIGNING_KEY).
var PublicKey = "NIrCWbqsJxgDHx7zCyRcA5csEqrmXeSRxYAyaybM7pM="

// File: eine Datei des Releases für eine Plattform (z. B. "windows-amd64").
type File struct {
	Name   string `json:"name"`
	URL    string `json:"url,omitempty"` // leer: relativ zur Manifest-Adresse
	SHA256 string `json:"sha256"`
	Size   int64  `json:"size"`
}

type Manifest struct {
	Product    string          `json:"product"`
	Version    string          `json:"version"`
	Channel    string          `json:"channel"`
	Published  time.Time       `json:"published"`
	Rollout    int             `json:"rollout"`               // 1–100: Anteil der Agenten, die das Update bekommen
	MinVersion string          `json:"min_version,omitempty"` // ältere Agenten müssen erst auf diese Version
	Notes      string          `json:"notes,omitempty"`
	Files      map[string]File `json:"files"`
}

var (
	reVersion  = regexp.MustCompile(`^\d+\.\d+\.\d+(-[0-9A-Za-z.]+)?$`)
	reFileName = regexp.MustCompile(`^[A-Za-z0-9._-]{1,100}$`)
	reHex      = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

// MaxManifest begrenzt die Größe von Manifest und Signatur.
const MaxManifest = 256 << 10

// Verify prüft Signatur und Inhalt und liefert das Manifest. pub leer = eingebauter Schlüssel.
func Verify(data, sig []byte, pub string) (*Manifest, error) {
	if pub == "" {
		pub = PublicKey
	}
	key, err := base64.StdEncoding.DecodeString(strings.TrimSpace(pub))
	if err != nil || len(key) != ed25519.PublicKeySize {
		return nil, errors.New("öffentlicher Schlüssel ungültig")
	}
	s, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(sig)))
	if err != nil || len(s) != ed25519.SignatureSize {
		return nil, errors.New("Signatur ungültig")
	}
	if !ed25519.Verify(ed25519.PublicKey(key), data, s) {
		return nil, errors.New("Signatur passt nicht zum Manifest – Update abgelehnt")
	}
	var m Manifest
	if err := json.Unmarshal(data, &m); err != nil {
		return nil, fmt.Errorf("Manifest: %w", err)
	}
	return &m, m.validate()
}

func (m *Manifest) validate() error {
	if m.Product != "remotelyOxygen" {
		return errors.New("Manifest gehört nicht zu remotelyOxygen")
	}
	if !reVersion.MatchString(m.Version) {
		return fmt.Errorf("Version %q ungültig", m.Version)
	}
	if m.Rollout < 1 || m.Rollout > 100 {
		return errors.New("rollout muss 1–100 sein")
	}
	if len(m.Files) == 0 {
		return errors.New("Manifest ohne Dateien")
	}
	for plat, f := range m.Files {
		if !reFileName.MatchString(f.Name) || !reHex.MatchString(f.SHA256) || f.Size <= 0 || f.Size > 512<<20 {
			return fmt.Errorf("Datei für %s ungültig", plat)
		}
		if f.URL != "" && !strings.HasPrefix(f.URL, "https://") {
			return fmt.Errorf("Datei für %s: nur https", plat)
		}
	}
	return nil
}

// Sign signiert ein Manifest (Werkzeug cmd/oxygen-release).
func Sign(data []byte, priv ed25519.PrivateKey) string {
	return base64.StdEncoding.EncodeToString(ed25519.Sign(priv, data))
}

// FileSHA256 berechnet Hash und Größe einer Datei.
func FileSHA256(path string) (string, int64, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", 0, err
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(h, f)
	return hex.EncodeToString(h.Sum(nil)), n, err
}

// Compare vergleicht Versionen nach SemVer-Regeln (ohne Build-Metadaten): -1, 0, 1.
// Eine Vorabversion (1.2.0-beta.1) ist kleiner als die fertige (1.2.0).
func Compare(a, b string) int {
	a, b = strings.TrimPrefix(a, "v"), strings.TrimPrefix(b, "v")
	ac, ap, _ := strings.Cut(a, "-")
	bc, bp, _ := strings.Cut(b, "-")
	as, bs := strings.Split(ac, "."), strings.Split(bc, ".")
	for i := 0; i < 3; i++ {
		x, y := num(as, i), num(bs, i)
		if x != y {
			if x < y {
				return -1
			}
			return 1
		}
	}
	switch {
	case ap == bp:
		return 0
	case ap == "":
		return 1
	case bp == "":
		return -1
	}
	pa, pb := strings.Split(ap, "."), strings.Split(bp, ".")
	for i := 0; i < len(pa) && i < len(pb); i++ {
		x, ex := strconv.Atoi(pa[i])
		y, ey := strconv.Atoi(pb[i])
		switch {
		case ex == nil && ey == nil && x != y:
			if x < y {
				return -1
			}
			return 1
		case ex != nil || ey != nil:
			if c := strings.Compare(pa[i], pb[i]); c != 0 {
				return c
			}
		}
	}
	switch {
	case len(pa) < len(pb):
		return -1
	case len(pa) > len(pb):
		return 1
	}
	return 0
}

func num(p []string, i int) int {
	if i >= len(p) {
		return 0
	}
	n, _ := strconv.Atoi(p[i])
	return n
}
