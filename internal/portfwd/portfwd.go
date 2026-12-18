// Package portfwd: Portweiterleitung wie bei RemotelyAnywhere. Jede Regel lauscht auf einer Adresse und
// reicht TCP-Verbindungen an ein Ziel weiter – nur für Absender aus der Regel-Allowlist.
package portfwd

import (
	"io"
	"log"
	"net"
	"sync"
	"sync/atomic"
	"time"

	"github.com/MikailGtheG/remotelyOxygen/internal/config"
)

const maxConnsPerRule = 64

type Status struct {
	Name     string `json:"name"`
	Listen   string `json:"listen"`
	Target   string `json:"target"`
	Enabled  bool   `json:"enabled"`
	Running  bool   `json:"running"`
	Error    string `json:"error,omitempty"`
	Active   int64  `json:"active"`
	Total    int64  `json:"total"`
	Denied   int64  `json:"denied"`
	BytesIn  int64  `json:"bytes_in"`
	BytesOut int64  `json:"bytes_out"`
}

type rule struct {
	cfg                            config.PortForward
	allow                          []*net.IPNet
	ln                             net.Listener
	err                            string
	active, total, denied, in, out atomic.Int64
	conns                          sync.Map // net.Conn → struct{}
}

// Manager startet und stoppt Regeln passend zur Konfiguration.
type Manager struct {
	mu    sync.Mutex
	rules map[string]*rule
	Audit func(action string, detail map[string]string)
}

func New() *Manager {
	return &Manager{rules: map[string]*rule{}, Audit: func(string, map[string]string) {}}
}

// Apply übernimmt die Regeln: Entfernte/geänderte werden gestoppt, neue gestartet.
func (m *Manager) Apply(rules []config.PortForward) {
	m.mu.Lock()
	defer m.mu.Unlock()
	want := map[string]config.PortForward{}
	for _, r := range rules {
		want[r.Name] = r
	}
	for name, r := range m.rules {
		w, ok := want[name]
		if !ok || !same(w, r.cfg) {
			r.stop()
			delete(m.rules, name)
		}
	}
	for name, c := range want {
		if _, ok := m.rules[name]; ok {
			continue
		}
		r := &rule{cfg: c}
		for _, a := range c.Allow {
			if n, err := config.ParseCIDR(a); err == nil {
				r.allow = append(r.allow, n)
			}
		}
		m.rules[name] = r
		if c.Enabled && len(r.allow) > 0 {
			r.start(m.Audit)
		}
	}
}

func same(a, b config.PortForward) bool {
	if a.Listen != b.Listen || a.Target != b.Target || a.Enabled != b.Enabled || len(a.Allow) != len(b.Allow) {
		return false
	}
	for i := range a.Allow {
		if a.Allow[i] != b.Allow[i] {
			return false
		}
	}
	return true
}

func (r *rule) start(audit func(string, map[string]string)) {
	ln, err := net.Listen("tcp", r.cfg.Listen)
	if err != nil {
		r.err = err.Error()
		log.Printf("Portweiterleitung %s: %v", r.cfg.Name, err)
		return
	}
	r.ln = ln
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return // Listener geschlossen
			}
			ip := net.ParseIP(hostOf(c.RemoteAddr().String()))
			ok := false
			for _, n := range r.allow {
				ok = ok || (ip != nil && n.Contains(ip))
			}
			if !ok || r.active.Load() >= maxConnsPerRule {
				r.denied.Add(1)
				c.Close()
				continue
			}
			r.total.Add(1)
			go r.pipe(c, audit)
		}
	}()
}

func hostOf(a string) string {
	h, _, err := net.SplitHostPort(a)
	if err != nil {
		return a
	}
	return h
}

func (r *rule) pipe(c net.Conn, audit func(string, map[string]string)) {
	r.active.Add(1)
	r.conns.Store(c, struct{}{})
	defer func() { r.active.Add(-1); r.conns.Delete(c); c.Close() }()
	t, err := net.DialTimeout("tcp", r.cfg.Target, 10*time.Second)
	if err != nil {
		return
	}
	r.conns.Store(t, struct{}{})
	defer func() { r.conns.Delete(t); t.Close() }()
	audit("portfwd.connect", map[string]string{"rule": r.cfg.Name, "from": c.RemoteAddr().String()})
	done := make(chan struct{}, 2)
	go func() { n, _ := io.Copy(t, c); r.in.Add(n); closeWrite(t); done <- struct{}{} }()
	go func() { n, _ := io.Copy(c, t); r.out.Add(n); closeWrite(c); done <- struct{}{} }()
	<-done
	<-done
}

func closeWrite(c net.Conn) {
	if tc, ok := c.(*net.TCPConn); ok {
		_ = tc.CloseWrite()
	}
}

func (r *rule) stop() {
	if r.ln != nil {
		r.ln.Close()
	}
	r.conns.Range(func(k, _ any) bool { k.(net.Conn).Close(); return true })
}

func (m *Manager) Status() []Status {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []Status{}
	for _, r := range m.rules {
		out = append(out, Status{Name: r.cfg.Name, Listen: r.cfg.Listen, Target: r.cfg.Target, Enabled: r.cfg.Enabled,
			Running: r.ln != nil, Error: r.err, Active: r.active.Load(), Total: r.total.Load(), Denied: r.denied.Load(),
			BytesIn: r.in.Load(), BytesOut: r.out.Load()})
	}
	return out
}

func (m *Manager) Close() {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, r := range m.rules {
		r.stop()
	}
}
