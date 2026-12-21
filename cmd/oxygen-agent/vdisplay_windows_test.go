//go:build windows && !oxyfake && (amd64 || arm64)

package main

import (
	"os"
	"testing"
	"time"

	"github.com/MikailGtheG/remotelyOxygen/internal/desktop"
	"github.com/MikailGtheG/remotelyOxygen/internal/remote"
)

// Nur auf der frischen Windows-Testmaschine nach dem Setup ausführen.
func TestInstalledVirtualDisplay(t *testing.T) {
	if os.Getenv("OXY_TEST_VDD") != "1" || os.Getenv("GITHUB_ACTIONS") != "true" {
		t.Skip("Benötigt den virtuellen Bildschirm im Setup-Lauf")
	}
	d, err := desktop.New()
	if err != nil {
		t.Fatal(err)
	}
	r := remote.New(d)
	r.SetVirtualCtl(winVD{}, "")
	before := r.Monitors()
	t.Logf("Vorher: %+v", before)
	if st := r.VirtualState(); !st.Installed || st.Enabled {
		t.Fatalf("Unerwarteter Ausgangszustand: %+v", st)
	}
	defer func() {
		if err := r.SetVirtual("off"); err != nil {
			t.Error(err)
		}
	}()
	if err := r.SetVirtual("session"); err != nil {
		t.Fatalf("Aktivierung: %v, Gerät: %+v, Ausgänge: %+v", err, r.VirtualState(), r.Monitors())
	}
	list := r.Monitors()
	t.Logf("Nachher: %+v", list)
	if !r.VirtualState().Ready || len(list) <= len(before) {
		t.Fatal("Keine zusätzliche Fläche")
	}
	for _, m := range list {
		if !m.Virtual || m.Device == "" {
			continue
		}
		cur, modes, _, err := r.DisplayModes(m.Device)
		if err != nil {
			t.Fatal(err)
		}
		for _, mode := range modes {
			if mode.W > 1920 || mode.H > 1080 || (mode.W == cur.W && mode.H == cur.H) {
				continue
			}
			t.Logf("Moduswechsel auf %s: %+v → %+v", m.Device, cur, mode)
			if err := r.SetDisplayMode(m.Device, mode.W, mode.H); err != nil {
				t.Fatal(err)
			}
			if err := r.RestoreDisplay(m.Device); err != nil {
				t.Fatal(err)
			}
			time.Sleep(500 * time.Millisecond)
			now, _, _, err := r.DisplayModes(m.Device)
			if err != nil || cur.W != now.W || cur.H != now.H {
				t.Fatalf("Wiederherstellung: %+v, %v", now, err)
			}
			return
		}
		t.Log("Kein alternativer Modus bis Full HD verfügbar")
		return
	}
	t.Fatal("Kein adressierbarer virtueller Bildschirm")
}
