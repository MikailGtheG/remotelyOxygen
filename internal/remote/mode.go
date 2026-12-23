package remote

import (
	"errors"
	"sort"

	"github.com/MikailGtheG/remotelyOxygen/internal/desktop"
)

// Mode und Moder stehen im Paket desktop, damit Desktops sie ohne Importzyklus umsetzen.
type Mode = desktop.Mode

var ErrNoModes = errors.New("Auflösung kann auf diesem System nicht geändert werden")

func (rm *Remote) moder(device string) desktop.Moder {
	if rm == nil {
		return nil
	}
	if device != "" {
		if displays, ok := rm.d.(interface{ Display(string) desktop.Moder }); ok {
			return displays.Display(device)
		}
		return nil
	}
	m, _ := rm.d.(desktop.Moder)
	return m
}

// CanChangeMode: Der Browser bietet „Auflösung“ nur an, wenn das System es kann.
func (rm *Remote) CanChangeMode() bool { return rm.moder("") != nil }

// Modes liefert die aktuelle und alle wählbaren Auflösungen (absteigend, je Größe die höchste Bildrate).
func (rm *Remote) Modes() (Mode, []Mode, bool, error) {
	return rm.DisplayModes("")
}

func (rm *Remote) DisplayModes(device string) (Mode, []Mode, bool, error) {
	md := rm.moder(device)
	if md == nil {
		return Mode{}, nil, false, ErrNoModes
	}
	cur, all, err := md.Modes()
	if err != nil {
		return Mode{}, nil, false, err
	}
	best := map[[2]int]Mode{}
	for _, m := range all {
		if m.W < 640 || m.H < 480 {
			continue
		}
		k := [2]int{m.W, m.H}
		if b, ok := best[k]; !ok || m.Hz > b.Hz {
			best[k] = m
		}
	}
	out := make([]Mode, 0, len(best))
	for _, m := range best {
		out = append(out, m)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].W != out[j].W {
			return out[i].W > out[j].W
		}
		return out[i].H > out[j].H
	})
	rm.modeMu.Lock()
	changed := rm.changed[device]
	rm.modeMu.Unlock()
	return cur, out, changed, nil
}

// SetMode stellt nur Auflösungen ein, die das System selbst anbietet.
func (rm *Remote) SetMode(w, h int) error {
	return rm.SetDisplayMode("", w, h)
}

func (rm *Remote) SetDisplayMode(device string, w, h int) error {
	_, all, _, err := rm.DisplayModes(device)
	if err != nil {
		return err
	}
	for _, m := range all {
		if m.W == w && m.H == h {
			rm.modeMu.Lock()
			defer rm.modeMu.Unlock()
			md := rm.moder(device)
			if md == nil {
				return ErrNoModes
			}
			if err := md.SetMode(m); err != nil {
				return err
			}
			if rm.changed == nil {
				rm.changed = make(map[string]bool)
			}
			rm.changed[device] = true
			rm.cap.Reset()
			return nil
		}
	}
	return errors.New("Auflösung wird vom Bildschirm nicht angeboten")
}

// FitDisplayMode wählt unter den angebotenen Auflösungen die passendste für ein Fenster von w×h Bildpunkten und
// stellt sie ein (wie die Fensteranpassung von VMware oder Remotedesktop). changed: es wurde umgeschaltet.
func (rm *Remote) FitDisplayMode(device string, w, h int) (m Mode, changed bool, err error) {
	if w < 64 || h < 64 || w > 16384 || h > 16384 {
		return Mode{}, false, errors.New("Ungültige Fenstergröße")
	}
	cur, all, _, err := rm.DisplayModes(device)
	if err != nil {
		return Mode{}, false, err
	}
	m, ok := bestMode(all, w, h)
	if !ok {
		return Mode{}, false, ErrNoModes
	}
	if m.W == cur.W && m.H == cur.H {
		return cur, false, nil
	}
	return m, true, rm.SetDisplayMode(device, m.W, m.H)
}

// fitSlack: Bis zu diesem Rest zeigt der Browser das Bild 1:1 mit schmalem Rand statt es unscharf zu vergrößern
// (gleicher Wert in web/js/remote.js).
const fitSlack = 1.15

// bestMode: möglichst viel Fläche des Fensters füllen, Verkleinern und Vergrößern kosten Punkte.
func bestMode(all []Mode, w, h int) (best Mode, ok bool) {
	top := 0.0
	for _, m := range all {
		s := min(float64(w)/float64(m.W), float64(h)/float64(m.H))
		loss := 0.0
		switch {
		case s < 1:
			loss = 0.6 * (1/s - 1)
		case s < fitSlack:
			s = 1
		default:
			loss = s - 1
		}
		score := float64(m.W)*s*float64(m.H)*s/(float64(w)*float64(h)) - loss
		if !ok || score > top {
			best, top, ok = m, score, true
		}
	}
	return best, ok
}

// RestoreMode stellt die in Windows eingestellte Auflösung wieder her.
func (rm *Remote) RestoreMode() error {
	return rm.RestoreDisplay("")
}

func (rm *Remote) RestoreDisplay(device string) error {
	rm.modeMu.Lock()
	defer rm.modeMu.Unlock()
	return rm.restoreLocked(device)
}

func (rm *Remote) restoreLocked(device string) error {
	md := rm.moder(device)
	if md == nil {
		if rm.changed[device] { // Anzeige inzwischen weg (z. B. virtueller Monitor aus): nichts zurückzusetzen
			delete(rm.changed, device)
			return nil
		}
		return ErrNoModes
	}
	if !rm.changed[device] {
		return nil
	}
	if err := md.RestoreMode(); err != nil {
		return err
	}
	delete(rm.changed, device)
	rm.cap.Reset()
	return nil
}

func (rm *Remote) inputStart() {
	rm.modeMu.Lock()
	rm.inputs++
	rm.modeMu.Unlock()
}

// inputEnd: Endet die letzte Fernsteuerung, bekommt der Benutzer vor Ort seine Auflösung zurück.
func (rm *Remote) inputEnd() {
	rm.modeMu.Lock()
	defer rm.modeMu.Unlock()
	if rm.inputs--; rm.inputs <= 0 {
		rm.inputs = 0
		for device := range rm.changed {
			_ = rm.restoreLocked(device)
		}
	}
}
