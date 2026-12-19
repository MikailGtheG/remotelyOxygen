//go:build oxyfake

package main

// Test-Build: virtueller Monitor als zweiter Monitor rechts neben dem nachgebildeten Hauptbildschirm.

import (
	"sync"

	"github.com/MikailGtheG/remotelyOxygen/internal/desktop"
	"github.com/MikailGtheG/remotelyOxygen/internal/vdisplay"
	"github.com/MikailGtheG/remotelyOxygen/internal/web"
)

type fakeVD struct {
	mu sync.Mutex
	d  *desktop.FakeDesktop
}

func (f *fakeVD) Query() vdisplay.State {
	w, _, pw, _ := f.d.Screens()
	return vdisplay.State{Installed: true, Enabled: w > pw}
}

func (f *fakeVD) SetEnabled(on bool) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.d.SetVirtualMonitor(on)
	return nil
}

func attachVirtual(o *web.Options, dir string) {
	if d, ok := o.Desktop.(*desktop.FakeDesktop); ok {
		o.Virtual, o.DataDir = &fakeVD{d: d}, dir
	}
}
