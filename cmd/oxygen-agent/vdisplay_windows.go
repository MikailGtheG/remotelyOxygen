//go:build windows && !oxyfake

package main

import (
	"github.com/MikailGtheG/remotelyOxygen/internal/vdisplay"
	"github.com/MikailGtheG/remotelyOxygen/internal/web"
)

type winVD struct{}

func (winVD) Query() vdisplay.State    { return vdisplay.Query() }
func (winVD) SetEnabled(on bool) error { return vdisplay.SetEnabled(on) }

// attachVirtual: nur wenn der Treiber installiert ist (Setup-Aufgabe „Virtueller Monitor“).
func attachVirtual(o *web.Options, dir string) {
	if vdisplay.Query().Installed {
		o.Virtual, o.DataDir = winVD{}, dir
	}
}
