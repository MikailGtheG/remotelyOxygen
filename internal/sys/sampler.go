package sys

import (
	"net/http"
	"sort"
	"sync"
	"time"
)

// Sample ist ein Messpunkt für Mini-Graph und Netzwerkdiagramm.
type Sample struct {
	T      int64   `json:"t"`   // Unix-Millisekunden
	CPU    float64 `json:"cpu"` // Systemlast in %
	Mem    float64 `json:"mem"` // belegter Arbeitsspeicher in %
	NetIn  float64 `json:"in"`  // Byte/s
	NetOut float64 `json:"out"` // Byte/s
}

// Sampler misst im Hintergrund und hält die letzten Werte (Standard: 2 s × 120 = 4 min).
type Sampler struct {
	mu       sync.Mutex
	hist     []Sample
	max      int
	interval time.Duration

	prevIdle, prevTotal uint64
	prevIn, prevOut     uint64
	prevT               time.Time
}

func StartSampler(interval time.Duration, keep int) *Sampler {
	s := &Sampler{interval: interval, max: keep}
	s.measure() // Startwerte
	go func() {
		t := time.NewTicker(interval)
		defer t.Stop()
		for range t.C {
			s.measure()
		}
	}()
	return s
}

func (s *Sampler) measure() {
	now := time.Now()
	idle, total, errC := cpuTimes()
	in, out, errN := netCounters()
	var memPct float64
	var mi Info
	platformInfo(&mi)
	if mi.MemTotal > 0 {
		memPct = float64(mi.MemTotal-mi.MemFree) / float64(mi.MemTotal) * 100
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.prevT.IsZero() {
		smp := Sample{T: now.UnixMilli(), Mem: memPct}
		if errC == nil && total > s.prevTotal {
			dt := float64(total - s.prevTotal)
			smp.CPU = clampPct((1 - float64(idle-s.prevIdle)/dt) * 100)
		}
		if errN == nil {
			sec := now.Sub(s.prevT).Seconds()
			smp.NetIn = float64(counterDelta(s.prevIn, in)) / sec
			smp.NetOut = float64(counterDelta(s.prevOut, out)) / sec
		}
		s.hist = append(s.hist, smp)
		if len(s.hist) > s.max {
			s.hist = s.hist[len(s.hist)-s.max:]
		}
	}
	s.prevIdle, s.prevTotal, s.prevIn, s.prevOut, s.prevT = idle, total, in, out, now
}

// counterDelta: Zähler können nach einem Adapter-Neustart zurückspringen.
func counterDelta(prev, cur uint64) uint64 {
	if cur < prev {
		return 0
	}
	return cur - prev
}

func clampPct(v float64) float64 { return max(0, min(100, v)) }

func (s *Sampler) History() []Sample {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Sample(nil), s.hist...)
}

func (s *Sampler) LoadHandler(w http.ResponseWriter, r *http.Request) {
	h := s.History()
	if h == nil {
		h = []Sample{} // gleich nach dem Start: leere Liste statt null
	}
	writeJSON(w, map[string]any{"interval_ms": s.interval.Milliseconds(), "samples": h})
}

// ------------------------------------------------------------------ Laufwerke

type Drive struct {
	Name  string `json:"name"` // C:\ bzw. Einhängepunkt
	FS    string `json:"fs,omitempty"`
	Total uint64 `json:"total"`
	Free  uint64 `json:"free"`
}

func DrivesHandler(w http.ResponseWriter, r *http.Request) {
	ds, err := Drives()
	if err != nil {
		http.Error(w, "Laufwerke nicht verfügbar", http.StatusInternalServerError)
		return
	}
	writeJSON(w, ds)
}

// ------------------------------------------------------------------ CPU-% pro Prozess

var procCPU struct {
	mu   sync.Mutex
	prev map[int]float64 // PID → CPU-Zeit in s
	t    time.Time
}

// withCPUPercent ergänzt CPU-% seit dem letzten Aufruf (wie im Task-Manager: Anteil an allen Kernen).
func withCPUPercent(ps []Proc, ncpu int) {
	procCPU.mu.Lock()
	defer procCPU.mu.Unlock()
	now := time.Now()
	wall := now.Sub(procCPU.t).Seconds()
	cur := make(map[int]float64, len(ps))
	for i := range ps {
		cur[ps[i].PID] = ps[i].CPUTime
		if prev, ok := procCPU.prev[ps[i].PID]; ok && wall > 0.2 && ncpu > 0 {
			ps[i].CPU = clampPct((ps[i].CPUTime - prev) / wall / float64(ncpu) * 100)
		}
	}
	procCPU.prev, procCPU.t = cur, now
}

func sortProcs(ps []Proc, by string) {
	switch by {
	case "cpu":
		sort.SliceStable(ps, func(i, j int) bool { return ps[i].CPU > ps[j].CPU })
	default:
		sort.SliceStable(ps, func(i, j int) bool { return ps[i].Mem > ps[j].Mem })
	}
}
