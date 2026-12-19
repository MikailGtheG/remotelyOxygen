package remote

import (
	"errors"
	"sort"

	"github.com/MikailGtheG/remotelyOxygen/internal/desktop"
)

// Mode und Moder stehen im Paket desktop, damit Desktops sie ohne Importzyklus umsetzen.
type Mode = desktop.Mode

var ErrNoModes = errors.New("Auflösung kann auf diesem System nicht geändert werden")

func (rm *Remote) moder() desktop.Moder {
	if rm == nil {
		return nil
	}
	m, _ := rm.d.(desktop.Moder)
	return m
}

// CanChangeMode: Der Browser bietet „Auflösung“ nur an, wenn das System es kann.
func (rm *Remote) CanChangeMode() bool { return rm.moder() != nil }

// Modes liefert die aktuelle und alle wählbaren Auflösungen (absteigend, je Größe die höchste Bildrate).
func (rm *Remote) Modes() (Mode, []Mode, bool, error) {
	md := rm.moder()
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
	changed := rm.changed
	rm.modeMu.Unlock()
	return cur, out, changed, nil
}

// SetMode stellt nur Auflösungen ein, die das System selbst anbietet.
func (rm *Remote) SetMode(w, h int) error {
	_, all, _, err := rm.Modes()
	if err != nil {
		return err
	}
	for _, m := range all {
		if m.W == w && m.H == h {
			rm.modeMu.Lock()
			defer rm.modeMu.Unlock()
			if err := rm.moder().SetMode(m); err != nil {
				return err
			}
			rm.changed = true
			rm.cap.Reset()
			return nil
		}
	}
	return errors.New("Auflösung wird vom Bildschirm nicht angeboten")
}

// RestoreMode stellt die in Windows eingestellte Auflösung wieder her.
func (rm *Remote) RestoreMode() error {
	md := rm.moder()
	if md == nil {
		return ErrNoModes
	}
	rm.modeMu.Lock()
	defer rm.modeMu.Unlock()
	return rm.restoreLocked()
}

func (rm *Remote) restoreLocked() error {
	if !rm.changed {
		return nil
	}
	if err := rm.moder().RestoreMode(); err != nil {
		return err
	}
	rm.changed = false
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
		if rm.moder() != nil {
			_ = rm.restoreLocked()
		}
	}
}
