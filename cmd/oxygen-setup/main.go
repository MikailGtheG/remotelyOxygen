// Konfigurationshelfer des grafischen Windows-Installationsprogramms.
package main

import (
	"crypto/tls"
	"errors"
	"flag"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"github.com/MikailGtheG/remotelyOxygen/internal/config"
)

type options struct {
	dir, network, info string
	port, upload, days int
	keep, check        bool
	unlimited, all     bool
}

func (o options) listen() (string, []string, error) {
	if o.port < 1 || o.port > 65535 || o.upload < 0 || o.upload > 1048576 || o.days < 0 || o.days > 3650 {
		return "", nil, errors.New("Port, Dateigrenze oder Aufbewahrung ungültig")
	}
	if o.all {
		if o.network != "" {
			return "", nil, errors.New("Netz und alle Quelladressen schließen sich aus")
		}
		return net.JoinHostPort("", strconv.Itoa(o.port)), nil, nil
	}
	host := "127.0.0.1"
	allow := []string{"127.0.0.1/32", "::1/128"}
	if o.network != "" {
		n, err := config.ParseCIDR(o.network)
		if err != nil {
			return "", nil, errors.New("Bitte eine gültige IP-Adresse oder ein CIDR-Netz angeben")
		}
		if bits, _ := n.Mask.Size(); bits == 0 {
			return "", nil, errors.New("Bitte den Zugriff auf ein konkretes Netz beschränken")
		}
		host = ""
		allow = append(allow, n.String())
	}
	return net.JoinHostPort(host, strconv.Itoa(o.port)), allow, nil
}

func configure(o options) error {
	addr, allow, err := o.listen()
	if err != nil {
		return err
	}
	var cfg *config.Config
	if o.keep {
		if _, err := os.Stat(filepath.Join(o.dir, "config.json")); err != nil {
			return err
		}
		cfg, err = config.Load(o.dir)
		if err != nil {
			return err
		}
		addr = cfg.Listen
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		// Bei der Vorabprüfung darf der Port noch vom eigenen, laufenden Agenten belegt sein:
		// das Setup beendet ihn vor dem Austausch der Dateien.
		if !(o.check && ownPort(o.dir, addr)) {
			return fmt.Errorf("Port in %s ist belegt. Bitte einen anderen Port wählen", addr)
		}
	} else {
		defer ln.Close()
	}
	if o.check {
		return writeInfo(o.info, addr, "")
	}
	if cfg == nil {
		cfg, err = config.Load(o.dir)
		if err != nil {
			return err
		}
	}
	cert, key, fingerprint, err := cfg.EnsureCert()
	if err != nil {
		return err
	}
	if _, err := tls.LoadX509KeyPair(cert, key); err != nil {
		return err
	}
	if o.keep && o.unlimited {
		if err := cfg.Change(func(n *config.Config) error {
			n.UploadMaxMB = 0
			return nil
		}); err != nil {
			return err
		}
	}
	if !o.keep {
		err = cfg.Change(func(n *config.Config) error {
			n.Listen, n.Allow = addr, allow
			n.UploadMaxMB, n.AuditKeepDays = o.upload, o.days
			n.Remote = &config.Remote{NotifyUser: true}
			return nil
		})
		if err != nil {
			return err
		}
	}
	return writeInfo(o.info, addr, fingerprint)
}

func writeInfo(path, addr, fingerprint string) error {
	if path != "" {
		_, port, err := net.SplitHostPort(addr)
		if err != nil {
			return err
		}
		return os.WriteFile(path, []byte(fmt.Sprintf("[Setup]\r\nPort=%s\r\nFingerprint=%s\r\n", port, fingerprint)), 0o600)
	}
	return nil
}

// ownPort: Port gehört laut vorhandener Konfiguration zu diesem Agenten.
func ownPort(dir, addr string) bool {
	if _, err := os.Stat(filepath.Join(dir, "config.json")); err != nil {
		return false
	}
	cfg, err := config.Load(dir)
	if err != nil {
		return false
	}
	_, a, err1 := net.SplitHostPort(addr)
	_, b, err2 := net.SplitHostPort(cfg.Listen)
	return err1 == nil && err2 == nil && a == b
}

func main() {
	var o options
	probe := flag.Bool("probe", false, "Lokale Weboberfläche prüfen")
	flag.StringVar(&o.dir, "data", "", "Datenverzeichnis")
	flag.StringVar(&o.network, "network", "", "Freigegebene IP-Adresse oder CIDR")
	flag.StringVar(&o.info, "info", "", "Ergebnis für das Setup")
	flag.BoolVar(&o.all, "all-addresses", false, "Alle Quelladressen zulassen")
	flag.IntVar(&o.port, "port", 16500, "HTTPS-Port")
	flag.IntVar(&o.upload, "upload", 0, "Uploadlimit in MiB (0 = unbegrenzt)")
	flag.IntVar(&o.days, "days", 90, "Protokollaufbewahrung in Tagen")
	flag.BoolVar(&o.unlimited, "unlimited", false, "Nur das bisherige Uploadlimit aufheben")
	flag.BoolVar(&o.keep, "keep", false, "Bestehende Einstellungen übernehmen")
	flag.BoolVar(&o.check, "check", false, "Nur prüfen")
	flag.Parse()
	if o.dir == "" {
		os.Exit(2)
	}
	if *probe {
		if err := checkConsole(o.dir, o.port, 20*time.Second); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	if err := configure(o); err != nil {
		fmt.Fprintln(os.Stderr, err)
		if o.info != "" {
			os.WriteFile(o.info, []byte("\xef\xbb\xbf"+err.Error()), 0o600)
		}
		os.Exit(1)
	}
}
