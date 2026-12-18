// Package alerts: Meldungen per E-Mail (RA „Meldungen per E-Mail“). Regeln werden jede Minute geprüft;
// eine Regel meldet, wenn ihr Zustand die eingestellte Zeit anhält, und danach höchstens einmal je Stunde.
package alerts

import (
	"crypto/tls"
	"errors"
	"fmt"
	"log"
	"net"
	"net/mail"
	"net/smtp"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/MikailGtheG/remotelyOxygen/internal/config"
)

// Probe liefert die Messwerte. So bleibt das Paket unabhängig von sys/admin/audit.
type Probe struct {
	Load         func() (cpu, mem float64, ok bool) // Mittel der letzten Minute
	Disks        func() map[string]float64          // Laufwerk → freier Anteil in %
	ServiceState func(name string) (string, error)  // running, stopped, …
	LoginFails   func(since time.Time) int
}

type Engine struct {
	mu      sync.Mutex
	cfg     *config.Alerts
	probe   Probe
	since   map[int]time.Time
	sent    map[int]time.Time
	History []Sent
	now     func() time.Time
	send    func(a *config.Alerts, subject, body string) error
}

type Sent struct {
	Time    time.Time `json:"time"`
	Subject string    `json:"subject"`
	Error   string    `json:"error,omitempty"`
}

func New(p Probe) *Engine {
	return &Engine{probe: p, since: map[int]time.Time{}, sent: map[int]time.Time{}, now: time.Now, send: Send}
}

func (e *Engine) Apply(a *config.Alerts) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.cfg = a
	e.since, e.sent = map[int]time.Time{}, map[int]time.Time{}
}

func (e *Engine) Recent() []Sent {
	e.mu.Lock()
	defer e.mu.Unlock()
	return append([]Sent{}, e.History...)
}

// Run prüft jede Minute; beim Start wird eine „start“-Regel einmal ausgelöst.
func (e *Engine) Run(stop <-chan struct{}) {
	e.Tick(true)
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	for {
		select {
		case <-stop:
			return
		case <-t.C:
			e.Tick(false)
		}
	}
}

// Tick wertet alle Regeln einmal aus.
func (e *Engine) Tick(starting bool) {
	e.mu.Lock()
	a := e.cfg
	e.mu.Unlock()
	if a == nil || !a.Enabled {
		return
	}
	host, _ := os.Hostname()
	now := e.now()
	for i, r := range a.Rules {
		hit, what := e.eval(r, starting, now)
		e.mu.Lock()
		if !hit {
			delete(e.since, i)
			e.mu.Unlock()
			continue
		}
		if _, ok := e.since[i]; !ok {
			e.since[i] = now
		}
		due := now.Sub(e.since[i]) >= time.Duration(r.Minutes)*time.Minute && now.Sub(e.sent[i]) >= time.Hour
		if r.Kind == "start" {
			due = starting
		}
		if due {
			e.sent[i] = now
		}
		e.mu.Unlock()
		if !due {
			continue
		}
		subject := fmt.Sprintf("[remotelyOxygen] %s: %s", host, what)
		body := fmt.Sprintf("Rechner: %s\r\nZeit: %s\r\nMeldung: %s\r\n", host, now.Format("02.01.2006 15:04:05"), what)
		err := e.send(a, subject, body)
		s := Sent{Time: now.UTC(), Subject: subject}
		if err != nil {
			s.Error = err.Error()
			log.Printf("Meldung nicht versendet: %v", err)
		}
		e.mu.Lock()
		e.History = append(e.History, s)
		if len(e.History) > 50 {
			e.History = e.History[len(e.History)-50:]
		}
		e.mu.Unlock()
	}
}

func pct(v float64) string { return strconv.FormatFloat(v, 'f', 0, 64) + " %" }

func (e *Engine) eval(r config.AlertRule, starting bool, now time.Time) (bool, string) {
	switch r.Kind {
	case "start":
		return starting, "Agent gestartet"
	case "cpu", "mem":
		if e.probe.Load == nil {
			return false, ""
		}
		cpu, mem, ok := e.probe.Load()
		v, name := cpu, "CPU-Last"
		if r.Kind == "mem" {
			v, name = mem, "Speicherlast"
		}
		return ok && v >= r.Threshold, fmt.Sprintf("%s %s (Grenze %s seit %d min)", name, pct(v), pct(r.Threshold), r.Minutes)
	case "disk":
		if e.probe.Disks == nil {
			return false, ""
		}
		for d, free := range e.probe.Disks() {
			if (r.Target == "" || strings.EqualFold(r.Target, d)) && free <= r.Threshold {
				return true, fmt.Sprintf("Laufwerk %s nur noch %s frei", d, pct(free))
			}
		}
	case "service":
		if e.probe.ServiceState == nil || r.Target == "" {
			return false, ""
		}
		st, err := e.probe.ServiceState(r.Target)
		if err == nil && st != "running" {
			return true, fmt.Sprintf("Dienst %s ist nicht gestartet (%s)", r.Target, st)
		}
	case "logins":
		if e.probe.LoginFails == nil {
			return false, ""
		}
		n := e.probe.LoginFails(now.Add(-15 * time.Minute))
		return float64(n) >= r.Threshold, fmt.Sprintf("%d fehlgeschlagene Anmeldungen in 15 Minuten", n)
	}
	return false, ""
}

// Send verschickt eine Nachricht – immer verschlüsselt (Port 465: TLS, sonst STARTTLS ist Pflicht).
func Send(a *config.Alerts, subject, body string) error {
	from, err := mail.ParseAddress(a.From)
	if err != nil {
		return fmt.Errorf("Absender: %w", err)
	}
	var to []string
	for _, t := range a.To {
		ad, err := mail.ParseAddress(t)
		if err != nil {
			return fmt.Errorf("Empfänger %q: %w", t, err)
		}
		to = append(to, ad.Address)
	}
	if strings.ContainsAny(subject, "\r\n") {
		return errors.New("Betreff ungültig")
	}
	addr := net.JoinHostPort(a.SMTPHost, strconv.Itoa(a.SMTPPort))
	tc := &tls.Config{ServerName: a.SMTPHost, MinVersion: tls.VersionTLS12}
	var c *smtp.Client
	d := &net.Dialer{Timeout: 20 * time.Second}
	if a.SMTPPort == 465 {
		conn, err := tls.DialWithDialer(d, "tcp", addr, tc)
		if err != nil {
			return err
		}
		if c, err = smtp.NewClient(conn, a.SMTPHost); err != nil {
			conn.Close()
			return err
		}
	} else {
		conn, err := d.Dial("tcp", addr)
		if err != nil {
			return err
		}
		if c, err = smtp.NewClient(conn, a.SMTPHost); err != nil {
			conn.Close()
			return err
		}
		if ok, _ := c.Extension("STARTTLS"); !ok {
			c.Close()
			return errors.New("Mailserver bietet kein STARTTLS – unverschlüsselt wird nicht gesendet")
		}
		if err := c.StartTLS(tc); err != nil {
			c.Close()
			return err
		}
	}
	defer c.Close()
	if a.Username != "" {
		if err := c.Auth(smtp.PlainAuth("", a.Username, a.Password, a.SMTPHost)); err != nil {
			return err
		}
	}
	if err := c.Mail(from.Address); err != nil {
		return err
	}
	for _, t := range to {
		if err := c.Rcpt(t); err != nil {
			return err
		}
	}
	w, err := c.Data()
	if err != nil {
		return err
	}
	msg := "From: " + from.String() + "\r\nTo: " + strings.Join(to, ", ") + "\r\nSubject: " + mimeHeader(subject) +
		"\r\nDate: " + time.Now().Format(time.RFC1123Z) + "\r\nMIME-Version: 1.0\r\nContent-Type: text/plain; charset=utf-8\r\n" +
		"Content-Transfer-Encoding: 8bit\r\n\r\n" + body
	if _, err := w.Write([]byte(msg)); err != nil {
		return err
	}
	if err := w.Close(); err != nil {
		return err
	}
	return c.Quit()
}

func mimeHeader(s string) string {
	for _, r := range s {
		if r > 127 {
			return "=?utf-8?q?" + qEncode(s) + "?="
		}
	}
	return s
}

func qEncode(s string) string {
	var b strings.Builder
	for _, c := range []byte(s) {
		switch {
		case c == ' ':
			b.WriteByte('_')
		case c >= '0' && c <= '9', c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', strings.IndexByte("!*+-/", c) >= 0:
			b.WriteByte(c)
		default:
			fmt.Fprintf(&b, "=%02X", c)
		}
	}
	return b.String()
}

// Test schickt eine Probemeldung.
func (e *Engine) Test(a *config.Alerts) error {
	host, _ := os.Hostname()
	return e.send(a, "[remotelyOxygen] "+host+": Testmeldung", "Diese Testmeldung bestätigt, dass Meldungen per E-Mail ankommen.\r\n")
}
