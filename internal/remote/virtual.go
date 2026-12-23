package remote

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"os"
	"sync"
	"time"

	"github.com/MikailGtheG/remotelyOxygen/internal/desktop"
	"github.com/MikailGtheG/remotelyOxygen/internal/vdisplay"
)

// Virtueller Monitor: drei Gründe, warum er aktiv sein kann.
//
//	"auto"    – kein Monitor angeschlossen: ohne ihn gäbe es nichts zu sehen. Wird wieder abgeschaltet,
//	            sobald ein echter Monitor da ist und niemand fernsteuert.
//	"session" – ein Admin hat ihn für die Fernsteuerung eingeschaltet (unbemerkter zweiter Monitor).
//	            Endet die letzte Fernsteuerung, wird er nach einer Gnadenfrist wieder abgeschaltet.
//	"always"  – ein Admin hat ihn dauerhaft eingeschaltet.
//
// Ist er aus, ist das Gerät deaktiviert – dann existiert auch die Steuer-Pipe des Treibers nicht.
const virtualGrace = 30 * time.Second

// VirtualCtl ist der Treiber (vdisplay unter Windows, nachgebildet in Tests).
type VirtualCtl interface {
	Query() vdisplay.State
	SetEnabled(on bool) error
}

type virtualState struct {
	mu     sync.Mutex
	ctl    VirtualCtl
	file   string // merkt sich den Grund über einen Neustart des Agenten hinweg
	reason string
	timer  *time.Timer
	retry  time.Time // frühester nächster Einschaltversuch ohne Monitor
}

// virtualRetry: Abstand zwischen Einschaltversuchen, solange kein Monitor da ist (Variable für Tests).
var virtualRetry = 5 * time.Minute

// SetVirtualCtl richtet die Steuerung ein. stateFile: Datei für den Grund (leer = nur im Speicher).
func (rm *Remote) SetVirtualCtl(c VirtualCtl, stateFile string) {
	v := &rm.virt
	v.mu.Lock()
	defer v.mu.Unlock()
	v.ctl, v.file = c, stateFile
	if b, err := os.ReadFile(stateFile); err == nil {
		var s struct{ Reason string }
		if json.Unmarshal(b, &s) == nil {
			v.reason = s.Reason
		}
	}
	if st := c.Query(); st.Enabled && v.reason == "" {
		v.reason = "always"
		if headless(rm.d) { // am Anmeldebildschirm mangels Monitor eingeschaltet
			v.reason = "auto"
		}
		// sonst von außen (z. B. vor dem Update) eingeschaltet: nicht eigenmächtig abschalten
	}
	if v.reason == "session" { // Agent wurde während einer Sitzung beendet
		v.armLocked(rm)
	}
}

func (v *virtualState) saveLocked() {
	if v.file == "" {
		return
	}
	if v.reason == "" {
		_ = os.Remove(v.file)
		return
	}
	b, _ := json.Marshal(map[string]string{"reason": v.reason})
	_ = os.WriteFile(v.file, b, 0o600)
}

// VirtualState für den Viewer.
func (rm *Remote) VirtualState() vdisplay.State {
	v := &rm.virt
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.ctl == nil {
		return vdisplay.State{}
	}
	st := v.ctl.Query()
	if st.Enabled {
		st.Reason = v.reason
		st.Ready = virtualReady(rm.Monitors())
	}
	return st
}

var ErrNoVirtual = errors.New("Virtueller Monitor ist auf diesem System nicht verfügbar")

// SetVirtual schaltet den virtuellen Monitor: mode "session", "always" oder "off".
func (rm *Remote) SetVirtual(mode string) error {
	v := &rm.virt
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.ctl == nil {
		return ErrNoVirtual
	}
	switch mode {
	case "session", "always":
		if v.timer != nil {
			v.timer.Stop()
			v.timer = nil
		}
		started := !v.ctl.Query().Enabled
		if started {
			if err := v.ctl.SetEnabled(true); err != nil {
				return err
			}
		}
		// Ein gestartetes Gerät bedeutet noch keinen nutzbaren Desktop.
		if err := rm.waitVirtual(); err != nil {
			if started && !headless(rm.d) {
				if stopErr := v.ctl.SetEnabled(false); stopErr != nil {
					return errors.Join(err, stopErr)
				}
			}
			return err
		}
		v.reason = mode
	case "off":
		if v.reason == "auto" && headless(rm.d) {
			return errors.New("Ohne angeschlossenen Monitor wird der virtuelle Monitor gebraucht")
		}
		if err := v.ctl.SetEnabled(false); err != nil {
			return err
		}
		v.reason = ""
	default:
		return errors.New("unbekannter Modus")
	}
	v.saveLocked()
	rm.cap.Reset()
	return nil
}

// headless: kein echter (nicht virtueller) Monitor.
func headless(d desktop.Desktop) bool {
	for _, m := range desktop.Monitors(d) {
		if !m.Virtual {
			return false
		}
	}
	return true
}

// armLocked plant das Abschalten nach der Gnadenfrist (nur Grund "session", nur ohne Fernsteuerung).
func (v *virtualState) armLocked(rm *Remote) {
	if v.timer != nil {
		v.timer.Stop()
	}
	v.timer = time.AfterFunc(virtualGrace, func() {
		rm.modeMu.Lock()
		busy := rm.inputs > 0
		rm.modeMu.Unlock()
		v.mu.Lock()
		defer v.mu.Unlock()
		v.timer = nil
		if busy || v.reason != "session" || v.ctl == nil {
			return
		}
		if headless(rm.d) { // inzwischen ohne Monitor: weiter gebraucht
			v.reason = "auto"
		} else if v.ctl.SetEnabled(false) == nil {
			v.reason = ""
		}
		v.saveLocked()
		rm.cap.Reset()
	})
}

// virtualSessionStart/-End begleiten inputStart/inputEnd.
func (rm *Remote) virtualSessionStart() {
	v := &rm.virt
	v.mu.Lock()
	if v.timer != nil {
		v.timer.Stop()
		v.timer = nil
	}
	v.mu.Unlock()
}

func (rm *Remote) virtualSessionEnd() {
	v := &rm.virt
	v.mu.Lock()
	if v.ctl != nil && v.reason == "session" {
		v.armLocked(rm)
	}
	v.mu.Unlock()
}

// WatchHeadless schaltet den virtuellen Monitor ein, solange kein Monitor angeschlossen ist, und wieder
// aus, wenn ein echter Monitor da ist (nur wenn er aus diesem Grund lief und niemand fernsteuert).
func (rm *Remote) WatchHeadless(ctx context.Context, every time.Duration) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		rm.checkHeadless()
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

func (rm *Remote) checkHeadless() {
	v := &rm.virt
	rm.modeMu.Lock()
	busy := rm.inputs > 0
	rm.modeMu.Unlock()
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.ctl == nil {
		return
	}
	st := v.ctl.Query()
	if !st.Installed {
		return
	}
	if st.Enabled {
		v.retry = time.Time{}
	}
	switch {
	case headless(rm.d) && !st.Enabled:
		// Startet der Treiber nicht, hilft alle 15 Sekunden ein neuer Versuch nicht – seltener probieren
		if time.Now().Before(v.retry) {
			return
		}
		v.retry = time.Now().Add(virtualRetry)
		if err := v.ctl.SetEnabled(true); err != nil {
			log.Printf("Virtueller Monitor: Einschalten ohne angeschlossenen Monitor fehlgeschlagen: %v", err)
		} else {
			log.Print("Virtueller Monitor eingeschaltet: kein Monitor angeschlossen")
			v.reason = "auto"
			v.saveLocked()
			rm.cap.Reset()
		}
	case v.reason == "auto" && st.Enabled && !busy && !headless(rm.d):
		if v.ctl.SetEnabled(false) == nil {
			log.Print("Virtueller Monitor ausgeschaltet: Monitor angeschlossen")
			v.reason = ""
			v.saveLocked()
			rm.cap.Reset()
		}
	}
}

func (rm *Remote) waitVirtual() error {
	// Nur den eigenen Treiber erweitern. Physische Ausgänge nie umschalten.
	for attempt := 0; attempt < 32; attempt++ {
		if rm.virt.ctl.Query().Enabled && virtualReady(rm.Monitors()) {
			return nil
		}
		if attempt == 8 {
			if msg := vdisplay.ProblemText(rm.virt.ctl.Query().Problem); msg != "" {
				return errors.New(msg)
			}
		}
		if attempt == 8 || attempt == 16 {
			if d, ok := rm.d.(interface{ ExtendVirtual() }); ok {
				d.ExtendVirtual()
			}
		}
		if attempt == 24 { // z. B. gespiegelt: wie Windows+P → „Erweitern“, nur bei höchstens einem echten Monitor
			if d, ok := rm.d.(interface{ ExtendTopology() }); ok {
				d.ExtendTopology()
			}
		}
		time.Sleep(250 * time.Millisecond)
	}
	return errors.New("Windows hat keinen virtuellen Bildschirm bereitgestellt. Treiber und Anzeigeeinstellungen (Erweitern) prüfen")
}

// Geklonte oder leere Flächen sind kein eigener Bildschirm.
func virtualReady(list []desktop.Monitor) bool {
	for _, m := range list {
		if !m.Virtual || m.W <= 0 || m.H <= 0 {
			continue
		}
		separate := true
		for _, other := range list {
			if !other.Virtual && m.X < other.X+other.W && m.X+m.W > other.X && m.Y < other.Y+other.H && m.Y+m.H > other.Y {
				separate = false
				break
			}
		}
		if separate {
			return true
		}
	}
	return false
}
