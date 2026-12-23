// Package vdisplay steuert den virtuellen Monitor (Virtual Display Driver, MIT, signiert;
// https://github.com/VirtualDrivers/Virtual-Display-Driver). Damit funktioniert die Fernsteuerung an
// PCs ohne angeschlossenen Monitor, und Admins können auf einem zusätzlichen Monitor arbeiten, den am
// Ort niemand sieht.
//
// Sicherheit: Der Treiber öffnet, solange er läuft, eine Steuer-Pipe, auf die jeder Benutzer schreiben
// darf (Anzahl der Monitore, Neustart des Treibers). Deshalb ist das Gerät nur aktiv, solange ein
// virtueller Monitor gebraucht wird; sonst ist es deaktiviert und die Pipe existiert nicht. Die
// Einstellungen liegen im schreibgeschützten Programmordner statt in C:\VirtualDisplayDriver.
package vdisplay

import (
	"errors"
	"fmt"
)

// HardwareID des Geräts (Root-Enumerator).
const HardwareID = `Root\MttVDD`

// State beschreibt den Treiber.
type State struct {
	Installed bool   `json:"installed"`
	Enabled   bool   `json:"enabled"`
	Ready     bool   `json:"ready"`
	Reason    string `json:"reason,omitempty"` // warum aktiv: "auto" (kein Monitor) oder "session"
	// Problem: Code des Geräte-Managers (0 = keiner, 22 = ausgeschaltet)
	Problem uint32 `json:"problem,omitempty"`
}

// ProbDisabled: Gerät ist ausgeschaltet – der normale Ruhezustand.
const ProbDisabled = 22

// ProblemText erklärt einen Gerätefehler; leer, wenn keiner vorliegt.
func ProblemText(code uint32) string {
	hint := ""
	switch code {
	case 0, ProbDisabled:
		return ""
	case 14:
		hint = "Windows muss neu gestartet werden"
	case 28:
		hint = "Treiber fehlt, bitte das Setup mit „Virtuellen Monitor bereitstellen“ erneut ausführen"
	case 52:
		hint = "Windows akzeptiert die Signatur des Treibers nicht"
	default:
		hint = "Gerät konnte nicht starten"
	}
	return fmt.Sprintf("Virtueller Monitor: %s (Geräte-Manager-Code %d)", hint, code)
}

var ErrNotInstalled = errors.New("Der virtuelle Monitor ist nicht installiert (Setup: Aufgabe „Virtueller Monitor“)")
