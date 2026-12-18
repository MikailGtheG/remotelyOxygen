package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestChangeAtomic(t *testing.T) {
	dir := t.TempDir()
	c, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Change(func(n *Config) error { n.Allow = []string{"10.0.0.0/8"}; n.Listen = ":2100"; return nil }); err != nil {
		t.Fatal(err)
	}
	var allow []string
	c.Read(func(c *Config) { allow = c.Allow })
	if len(allow) != 1 || c.Listen != ":2100" {
		t.Fatalf("Änderung nicht übernommen: %v %s", allow, c.Listen)
	}
	b, _ := os.ReadFile(filepath.Join(dir, "config.json"))
	if !strings.Contains(string(b), "10.0.0.0/8") {
		t.Fatal("nicht gespeichert")
	}
	// ungültige Änderung: nichts übernommen, nichts gespeichert
	if err := c.Change(func(n *Config) error { n.Allow = []string{"kein-netz"}; return nil }); err == nil {
		t.Fatal("ungültige Änderung akzeptiert")
	}
	c.Read(func(c *Config) { allow = c.Allow })
	if allow[0] != "10.0.0.0/8" {
		t.Fatal("ungültige Änderung teilweise übernommen")
	}
	if err := c.Change(func(n *Config) error {
		n.PortForward = []PortForward{{Name: "rdp", Listen: ":13389", Target: "10.0.0.5:3389", Enabled: true}}
		return nil
	}); err == nil {
		t.Fatal("Portweiterleitung ohne allow akzeptiert")
	}
	c2, err := Load(dir)
	if err != nil || c2.Listen != ":2100" {
		t.Fatalf("Neu laden: %v %s", err, c2.Listen)
	}
}
