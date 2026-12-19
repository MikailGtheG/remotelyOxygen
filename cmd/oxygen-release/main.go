// oxygen-release – Werkzeug für Herausgeber: Schlüssel erzeugen, Manifest bauen und signieren, prüfen, spiegeln.
//
//	oxygen-release keygen  -out signing.key                 → privater Schlüssel (PEM) + öffentlicher (Base64)
//	oxygen-release manifest -dist dist -version 0.2.0 [-channel stable] [-rollout 100] [-notes datei]
//	oxygen-release sign    -key signing.key -in dist/manifest.json   (oder Schlüssel in $OXYGEN_SIGNING_KEY)
//	oxygen-release verify  -in dist/manifest.json [-pub BASE64] [-dist dist]
//	oxygen-release mirror  -url https://…/manifest.json -out /srv/oxygen/stable [-pub BASE64]
package main

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/MikailGtheG/remotelyOxygen/internal/update"
)

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "Befehle: keygen, manifest, sign, verify, mirror")
		os.Exit(2)
	}
	var err error
	switch os.Args[1] {
	case "keygen":
		err = keygen(os.Args[2:])
	case "manifest":
		err = manifest(os.Args[2:])
	case "sign":
		err = sign(os.Args[2:])
	case "verify":
		err = verify(os.Args[2:])
	case "mirror":
		err = mirror(os.Args[2:])
	default:
		err = fmt.Errorf("unbekannter Befehl %q", os.Args[1])
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "Fehler:", err)
		os.Exit(1)
	}
}

func keygen(args []string) error {
	fs := flag.NewFlagSet("keygen", flag.ExitOnError)
	out := fs.String("out", "signing.key", "Datei für den privaten Schlüssel")
	_ = fs.Parse(args)
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return err
	}
	der, err := x509.MarshalPKCS8PrivateKey(priv)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(*out, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	if err := pem.Encode(f, &pem.Block{Type: "PRIVATE KEY", Bytes: der}); err != nil {
		return err
	}
	fmt.Println("öffentlicher Schlüssel:", base64.StdEncoding.EncodeToString(pub))
	return nil
}

func loadKey(file string) (ed25519.PrivateKey, error) {
	var b []byte
	if v := os.Getenv("OXYGEN_SIGNING_KEY"); v != "" && file == "" {
		b = []byte(v)
	} else {
		var err error
		if b, err = os.ReadFile(file); err != nil {
			return nil, err
		}
	}
	blk, _ := pem.Decode(b)
	if blk == nil {
		return nil, errors.New("Schlüssel: kein PEM")
	}
	k, err := x509.ParsePKCS8PrivateKey(blk.Bytes)
	if err != nil {
		return nil, err
	}
	priv, ok := k.(ed25519.PrivateKey)
	if !ok {
		return nil, errors.New("kein Ed25519-Schlüssel")
	}
	return priv, nil
}

// Dateinamen → Plattform: oxygen-agent-windows-amd64.exe → windows-amd64
// platformOf: nur Programme des Agenten (oxygen-agent-<os>-<arch>[.exe]) gehören ins Update-Manifest,
// nicht der Helfer oder andere Beigaben.
func platformOf(name string) string {
	if !strings.HasPrefix(name, "oxygen-agent-") {
		return ""
	}
	n := strings.TrimSuffix(strings.TrimPrefix(name, "oxygen-agent-"), ".exe")
	if !strings.Contains(n, "-") {
		return ""
	}
	return n
}

func manifest(args []string) error {
	fs := flag.NewFlagSet("manifest", flag.ExitOnError)
	dist := fs.String("dist", "dist", "Ordner mit den Programmdateien")
	version := fs.String("version", "", "Version, z. B. 0.2.0")
	channel := fs.String("channel", "stable", "stable oder beta")
	rollout := fs.Int("rollout", 100, "Anteil der Agenten in Prozent")
	minv := fs.String("min-version", "", "Mindestversion für dieses Update")
	notes := fs.String("notes", "", "Datei mit Versionshinweisen")
	_ = fs.Parse(args)
	if *version == "" {
		return errors.New("-version fehlt")
	}
	m := update.Manifest{Product: "remotelyOxygen", Version: strings.TrimPrefix(*version, "v"), Channel: *channel,
		Published: time.Now().UTC().Truncate(time.Second), Rollout: *rollout, MinVersion: *minv, Files: map[string]update.File{}}
	if *notes != "" {
		b, err := os.ReadFile(*notes)
		if err != nil {
			return err
		}
		m.Notes = strings.TrimSpace(string(b))
	}
	entries, err := os.ReadDir(*dist)
	if err != nil {
		return err
	}
	for _, e := range entries {
		p := platformOf(e.Name())
		if p == "" || e.IsDir() {
			continue
		}
		sum, n, err := update.FileSHA256(filepath.Join(*dist, e.Name()))
		if err != nil {
			return err
		}
		m.Files[p] = update.File{Name: e.Name(), SHA256: sum, Size: n} // URL leer: relativ zum Manifest
	}
	b, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	out := filepath.Join(*dist, "manifest.json")
	if err := os.WriteFile(out, append(b, '\n'), 0o644); err != nil {
		return err
	}
	keys := make([]string, 0, len(m.Files))
	for k := range m.Files {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	fmt.Printf("%s: %s %s (%s)\n", out, m.Version, m.Channel, strings.Join(keys, ", "))
	return nil
}

func sign(args []string) error {
	fs := flag.NewFlagSet("sign", flag.ExitOnError)
	key := fs.String("key", "", "privater Schlüssel (sonst $OXYGEN_SIGNING_KEY)")
	in := fs.String("in", "dist/manifest.json", "Manifest")
	_ = fs.Parse(args)
	priv, err := loadKey(*key)
	if err != nil {
		return err
	}
	b, err := os.ReadFile(*in)
	if err != nil {
		return err
	}
	if _, err := update.Verify(b, []byte(update.Sign(b, priv)), base64.StdEncoding.EncodeToString(priv.Public().(ed25519.PublicKey))); err != nil {
		return err
	}
	return os.WriteFile(*in+".sig", []byte(update.Sign(b, priv)+"\n"), 0o644)
}

func verify(args []string) error {
	fs := flag.NewFlagSet("verify", flag.ExitOnError)
	in := fs.String("in", "dist/manifest.json", "Manifest")
	pub := fs.String("pub", "", "öffentlicher Schlüssel (Standard: eingebauter)")
	dist := fs.String("dist", "", "zusätzlich Dateien in diesem Ordner prüfen")
	_ = fs.Parse(args)
	b, err := os.ReadFile(*in)
	if err != nil {
		return err
	}
	sig, err := os.ReadFile(*in + ".sig")
	if err != nil {
		return err
	}
	m, err := update.Verify(b, sig, *pub)
	if err != nil {
		return err
	}
	fmt.Printf("Signatur gültig: %s %s, Rollout %d %%\n", m.Version, m.Channel, m.Rollout)
	if *dist != "" {
		for p, f := range m.Files {
			sum, n, err := update.FileSHA256(filepath.Join(*dist, f.Name))
			if err != nil || sum != f.SHA256 || n != f.Size {
				return fmt.Errorf("%s (%s): stimmt nicht mit dem Manifest überein", f.Name, p)
			}
			fmt.Println("  ok", p, f.Name)
		}
	}
	return nil
}

func mirror(args []string) error {
	fs := flag.NewFlagSet("mirror", flag.ExitOnError)
	src := fs.String("url", update.DefaultManifestURL, "Manifest-Adresse der Quelle")
	out := fs.String("out", "mirror", "Zielordner (z. B. von nginx ausgeliefert)")
	pub := fs.String("pub", "", "öffentlicher Schlüssel (Standard: eingebauter)")
	_ = fs.Parse(args)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()
	get := func(u string, limit int64) ([]byte, error) {
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
		if t := os.Getenv("GITHUB_TOKEN"); t != "" && strings.HasPrefix(u, "https://github.com/") {
			req.Header.Set("Authorization", "Bearer "+t) // private Repos
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			return nil, err
		}
		defer resp.Body.Close()
		if resp.StatusCode != 200 {
			return nil, fmt.Errorf("%s: HTTP %d", u, resp.StatusCode)
		}
		return io.ReadAll(io.LimitReader(resp.Body, limit))
	}
	b, err := get(*src, update.MaxManifest)
	if err != nil {
		return err
	}
	sig, err := get(*src+".sig", 1024)
	if err != nil {
		return err
	}
	m, err := update.Verify(b, sig, *pub)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(*out, 0o755); err != nil {
		return err
	}
	base, _ := url.Parse(*src)
	for p, f := range m.Files {
		dst := filepath.Join(*out, f.Name)
		if sum, n, err := update.FileSHA256(dst); err == nil && sum == f.SHA256 && n == f.Size {
			continue
		}
		u := f.URL
		if u == "" {
			c := *base
			c.Path = path.Join(path.Dir(c.Path), f.Name)
			u = c.String()
		}
		data, err := get(u, f.Size+1)
		if err != nil {
			return err
		}
		if err := os.WriteFile(dst+".part", data, 0o644); err != nil {
			return err
		}
		if sum, n, _ := update.FileSHA256(dst + ".part"); sum != f.SHA256 || n != f.Size {
			os.Remove(dst + ".part")
			return fmt.Errorf("%s: Prüfsumme falsch", f.Name)
		}
		if err := os.Rename(dst+".part", dst); err != nil {
			return err
		}
		fmt.Println("  geladen", p, f.Name)
	}
	// Manifest und Signatur zuletzt: Agenten sehen die neue Version erst, wenn alle Dateien da sind.
	if err := os.WriteFile(filepath.Join(*out, "manifest.json.sig"), sig, 0o644); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(*out, "manifest.json"), b, 0o644); err != nil {
		return err
	}
	fmt.Printf("Spiegel aktuell: %s %s in %s\n", m.Version, m.Channel, *out)
	return nil
}
