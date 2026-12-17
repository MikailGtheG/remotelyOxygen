// Package sys: Systeminformationen und Prozessverwaltung.
package sys

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"runtime"
	"strconv"
	"strings"
	"time"
)

type Info struct {
	Hostname string        `json:"hostname"`
	OS       string        `json:"os"`
	Arch     string        `json:"arch"`
	Uptime   time.Duration `json:"uptime_ns"`
	CPUs     int           `json:"cpus"`
	MemTotal uint64        `json:"mem_total"`
	MemFree  uint64        `json:"mem_free"`
	// Zugesicherter Speicher (Windows: Commit-Limit; Linux: RAM + Swap)
	CommitTotal uint64 `json:"commit_total"`
	CommitFree  uint64 `json:"commit_free"`
	CPUModel    string `json:"cpu_model,omitempty"`
	User        string `json:"interactive_user,omitempty"` // an der Konsole angemeldeter Benutzer
	Version     string `json:"version"`
}

type Proc struct {
	PID     int     `json:"pid"`
	PPID    int     `json:"ppid"`
	Name    string  `json:"name"`
	User    string  `json:"user,omitempty"`
	Mem     uint64  `json:"mem"`      // Arbeitsspeicher (RSS/Working Set) in Byte
	CPUTime float64 `json:"cpu_time"` // CPU-Zeit in Sekunden seit Start
	CPU     float64 `json:"cpu"`      // CPU-Last in % seit der letzten Abfrage
}

func GetInfo(version string) Info {
	h, _ := os.Hostname()
	in := Info{Hostname: h, Arch: runtime.GOARCH, CPUs: runtime.NumCPU(), Version: version}
	platformInfo(&in)
	return in
}

// Prozesse, deren Beenden das System abstürzen lässt oder den Agenten selbst trifft.
var protected = map[string]bool{
	"csrss.exe": true, "wininit.exe": true, "smss.exe": true, "lsass.exe": true, "services.exe": true,
	"winlogon.exe": true, "system": true, "registry": true, "memory compression": true,
	"init": true, "systemd": true, "kthreadd": true,
}

var ErrProtected = errors.New("dieser Prozess darf nicht beendet werden")

// CheckKill prüft, ob ein Prozess beendet werden darf.
func CheckKill(pid int, name string) error {
	if pid <= 1 || pid == 4 || pid == os.Getpid() || protected[strings.ToLower(name)] {
		return ErrProtected
	}
	return nil
}

func Kill(pid int, force bool) (string, error) {
	procs, err := List()
	if err != nil {
		return "", err
	}
	for _, p := range procs {
		if p.PID == pid {
			if err := CheckKill(pid, p.Name); err != nil {
				return p.Name, err
			}
			return p.Name, kill(pid, force)
		}
	}
	return "", os.ErrNotExist
}

// ------------------------------------------------------------------ HTTP

type AuditFunc func(r *http.Request, action string, detail map[string]string)

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

func InfoHandler(version string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) { writeJSON(w, GetInfo(version)) }
}

// ProcsHandler: GET ?sort=cpu|mem&limit=N
func ProcsHandler(w http.ResponseWriter, r *http.Request) {
	ps, err := List()
	if err != nil {
		http.Error(w, "Prozessliste nicht verfügbar", http.StatusInternalServerError)
		return
	}
	withCPUPercent(ps, runtime.NumCPU())
	sortProcs(ps, r.URL.Query().Get("sort"))
	if n, err := strconv.Atoi(r.URL.Query().Get("limit")); err == nil && n > 0 && n < len(ps) {
		ps = ps[:n]
	}
	writeJSON(w, ps)
}

func KillHandler(audit AuditFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			PID   int  `json:"pid"`
			Force bool `json:"force"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&req); err != nil {
			http.Error(w, "ungültige Anfrage", http.StatusBadRequest)
			return
		}
		name, err := Kill(req.PID, req.Force)
		switch {
		case errors.Is(err, ErrProtected):
			http.Error(w, err.Error(), http.StatusForbidden)
			return
		case errors.Is(err, os.ErrNotExist):
			http.Error(w, "Prozess nicht gefunden", http.StatusNotFound)
			return
		case err != nil:
			http.Error(w, "Beenden fehlgeschlagen", http.StatusInternalServerError)
			return
		}
		audit(r, "sys.kill", map[string]string{"pid": itoa(req.PID), "name": name})
		writeJSON(w, map[string]any{"pid": req.PID, "name": name})
	}
}

func itoa(n int) string {
	b, _ := json.Marshal(n)
	return string(b)
}
