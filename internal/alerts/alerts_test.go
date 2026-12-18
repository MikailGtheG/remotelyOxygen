package alerts

import (
	"strings"
	"testing"
	"time"

	"github.com/MikailGtheG/remotelyOxygen/internal/config"
)

func TestRules(t *testing.T) {
	cpu := 95.0
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	var mails []string
	e := New(Probe{
		Load:         func() (float64, float64, bool) { return cpu, 40, true },
		Disks:        func() map[string]float64 { return map[string]float64{`C:\`: 4} },
		ServiceState: func(string) (string, error) { return "stopped", nil },
		LoginFails:   func(time.Time) int { return 2 },
	})
	e.now = func() time.Time { return now }
	e.send = func(_ *config.Alerts, s, _ string) error { mails = append(mails, s); return nil }
	e.Apply(&config.Alerts{Enabled: true, Rules: []config.AlertRule{
		{Kind: "cpu", Threshold: 90, Minutes: 5}, {Kind: "disk", Threshold: 10}, {Kind: "service", Target: "Spooler"},
		{Kind: "logins", Threshold: 5}, {Kind: "start"}}})
	e.Tick(true)
	// sofort: Laufwerk, Dienst (Minuten 0) und Start; CPU erst nach 5 Minuten, Anmeldungen nicht (2 < 5)
	if len(mails) != 3 || !strings.Contains(strings.Join(mails, "|"), "nur noch 4 % frei") {
		t.Fatalf("Start: %v", mails)
	}
	now = now.Add(5 * time.Minute)
	e.Tick(false)
	if len(mails) != 4 || !strings.Contains(mails[3], "CPU-Last 95 %") {
		t.Fatalf("CPU: %v", mails)
	}
	now = now.Add(10 * time.Minute)
	e.Tick(false)
	if len(mails) != 4 {
		t.Fatalf("Wiederholung vor Ablauf einer Stunde: %v", mails)
	}
	cpu = 10
	now = now.Add(time.Hour)
	e.Tick(false)
	for _, m := range mails[4:] {
		if strings.Contains(m, "CPU") {
			t.Fatal("CPU gemeldet, obwohl normal")
		}
	}
	if q := mimeHeader("Laufwerk ä"); !strings.HasPrefix(q, "=?utf-8?q?Laufwerk_=C3=A4") {
		t.Fatalf("Kodierung: %s", q)
	}
	if err := Send(&config.Alerts{From: "a@b.de", To: []string{"x@y.de"}, SMTPHost: "127.0.0.1", SMTPPort: 587}, "a\r\nBcc: evil", ""); err == nil {
		t.Fatal("Kopfzeilen-Injektion nicht abgewiesen")
	}
}
