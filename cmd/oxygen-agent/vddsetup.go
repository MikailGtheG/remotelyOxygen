package main

import (
	"fmt"
	"os"

	"github.com/MikailGtheG/remotelyOxygen/internal/vdisplay"
)

// vddSetup wird vom Setup (als Administrator) aufgerufen. Nach der Installation ist das Gerät
// deaktiviert: Der Agent schaltet es nur ein, wenn ein virtueller Monitor gebraucht wird.
func vddSetup(inf string, remove bool) int {
	if remove {
		if err := vdisplay.Remove(); err != nil {
			fmt.Fprintln(os.Stderr, "Virtuellen Monitor entfernen:", err)
			return 1
		}
		return 0
	}
	existed := vdisplay.Query().Installed
	if err := vdisplay.Install(inf); err != nil {
		fmt.Fprintln(os.Stderr, "Virtuellen Monitor installieren:", err)
		return 1
	}
	if existed { // Update: Zustand (z. B. dauerhaft eingeschaltet) bleibt
		return 0
	}
	if err := vdisplay.SetEnabled(false); err != nil {
		fmt.Fprintln(os.Stderr, "Virtuellen Monitor deaktivieren:", err)
		return 1
	}
	return 0
}
