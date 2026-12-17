package sys

import (
	"os"
	"os/exec"
	"testing"
	"time"
)

func TestInfoAndList(t *testing.T) {
	in := GetInfo("test")
	if in.Hostname == "" || in.CPUs < 1 || in.MemTotal == 0 || in.Uptime <= 0 {
		t.Fatalf("Info unvollständig: %+v", in)
	}
	ps, err := List()
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, p := range ps {
		if p.PID == os.Getpid() {
			found = p.Mem > 0 && p.Name != ""
		}
	}
	if !found {
		t.Fatal("eigener Prozess fehlt oder ohne Speicher/Name")
	}
}

func TestKillProtection(t *testing.T) {
	for _, c := range []struct {
		pid  int
		name string
	}{{0, "x"}, {1, "init"}, {4, "System"}, {os.Getpid(), "oxygen"}, {500, "lsass.exe"}, {501, "CSRSS.EXE"}} {
		if CheckKill(c.pid, c.name) == nil {
			t.Errorf("%d %s: muss geschützt sein", c.pid, c.name)
		}
	}
	cmd := exec.Command("sleep", "30")
	if err := cmd.Start(); err != nil {
		t.Skip("sleep nicht verfügbar")
	}
	if _, err := Kill(cmd.Process.Pid, false); err != nil {
		t.Fatalf("Kill: %v", err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("Prozess nicht beendet")
	}
}

func TestSamplerDrivesAndCPU(t *testing.T) {
	s := StartSampler(100*time.Millisecond, 5)
	// etwas CPU-Last erzeugen, damit der Wert > 0 sein kann
	end := time.Now().Add(450 * time.Millisecond)
	for time.Now().Before(end) {
	}
	h := s.History()
	if len(h) < 3 || len(h) > 5 {
		t.Fatalf("Verlauf: %d Werte", len(h))
	}
	for _, x := range h {
		if x.CPU < 0 || x.CPU > 100 || x.Mem <= 0 || x.Mem > 100 || x.NetIn < 0 {
			t.Fatalf("unplausibler Messwert %+v", x)
		}
	}
	ds, err := Drives()
	if err != nil || len(ds) == 0 || ds[0].Total == 0 || ds[0].Free > ds[0].Total {
		t.Fatalf("Laufwerke: %+v %v", ds, err)
	}
	ps, _ := List()
	withCPUPercent(ps, 1)
	ps, _ = List()
	withCPUPercent(ps, 1) // < 0,2 s: noch kein Wert, darf aber nicht negativ sein
	for _, p := range ps {
		if p.CPU < 0 || p.CPU > 100 {
			t.Fatalf("CPU-%%: %+v", p)
		}
	}
	if in := GetInfo("x"); in.CommitTotal < in.MemTotal {
		t.Fatalf("zugesicherter Speicher kleiner als RAM: %+v", in)
	}
}
