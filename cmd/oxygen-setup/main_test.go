package main

import (
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/MikailGtheG/remotelyOxygen/internal/config"
)

func TestSetup(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	o := options{dir: t.TempDir(), port: ln.Addr().(*net.TCPAddr).Port, days: 30}
	if configure(o) == nil {
		t.Fatal("Belegter Port akzeptiert")
	}
	ln.Close()
	o.info = filepath.Join(t.TempDir(), "setup-result.ini")
	checkPort := func() {
		t.Helper()
		data, err := os.ReadFile(o.info)
		_, port, _ := net.SplitHostPort(ln.Addr().String())
		if err != nil || !strings.Contains(string(data), "\r\nPort="+port+"\r\n") {
			t.Fatalf("Ergebnisdatei enthält nicht den gewählten Port %s: %v", port, err)
		}
	}
	o.check = true
	if err := configure(o); err != nil {
		t.Fatal(err)
	}
	checkPort()
	if _, err := os.Stat(filepath.Join(o.dir, "config.json")); !os.IsNotExist(err) {
		t.Fatal("Vorabprüfung schreibt Konfiguration")
	}
	o.check = false
	if err := configure(o); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(o.dir)
	if err != nil || cfg.Listen != ln.Addr().String() || cfg.UploadMaxMB != 0 || cfg.Remote == nil || !cfg.Remote.NotifyUser {
		t.Fatal("Einstellungen nicht übernommen", err)
	}
	checkPort()
	// Eine bewusst gesetzte Grenze bleibt bei „Einstellungen beibehalten“ erhalten.
	o.upload = 64
	if err := configure(o); err != nil {
		t.Fatal(err)
	}
	if cfg, err = config.Load(o.dir); err != nil || cfg.UploadMaxMB != 64 {
		t.Fatal("Ausdrückliche Uploadgrenze nicht übernommen", err)
	}
	o.keep, o.upload = true, 128
	if err := configure(o); err != nil {
		t.Fatal(err)
	}
	if cfg, err = config.Load(o.dir); err != nil || cfg.UploadMaxMB != 64 {
		t.Fatal("Vorhandene Einstellungen überschrieben")
	}
	o.unlimited = true
	if err := configure(o); err != nil {
		t.Fatal(err)
	}
	if cfg, err = config.Load(o.dir); err != nil || cfg.UploadMaxMB != 0 || cfg.AuditKeepDays != 30 || cfg.Listen != ln.Addr().String() {
		t.Fatal("Uploadlimit nicht isoliert aufgehoben", err)
	}
	// laufender eigener Agent belegt den Port: Vorabprüfung ok, echtes Konfigurieren nicht
	busy, err := net.Listen("tcp", cfg.Listen)
	if err != nil {
		t.Fatal(err)
	}
	defer busy.Close()
	o.port = 2000
	if err := os.Remove(o.info); err != nil {
		t.Fatal(err)
	}
	o.check = true
	if err := configure(o); err != nil {
		t.Fatalf("eigener Port bei Vorabprüfung abgelehnt: %v", err)
	}
	checkPort()
	o.check = false
	if configure(o) == nil {
		t.Fatal("belegter Port beim Konfigurieren akzeptiert")
	}
}

func TestNetwork(t *testing.T) {
	o := options{network: "192.168.8.25/24", port: 4443, upload: 1}
	addr, rules, err := o.listen()
	if err != nil || addr != ":4443" || rules[2] != "192.168.8.0/24" {
		t.Fatal(addr, rules, err)
	}
	for _, value := range []string{"0.0.0.0/0", "::/0", "kein-Netz"} {
		o.network = value
		if _, _, err := o.listen(); err == nil {
			t.Fatal(value)
		}
	}
}

func TestAllAddresses(t *testing.T) {
	o := options{port: 16500, all: true}
	addr, rules, err := o.listen()
	if err != nil || addr != ":16500" || len(rules) != 0 {
		t.Fatal(addr, rules, err)
	}
	o.network = "192.0.2.0/24"
	if _, _, err := o.listen(); err == nil {
		t.Fatal("Widersprüchliche Netzangaben akzeptiert")
	}
}
