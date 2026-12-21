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

import "errors"

// HardwareID des Geräts (Root-Enumerator).
const HardwareID = `Root\MttVDD`

// State beschreibt den Treiber.
type State struct {
	Installed bool   `json:"installed"`
	Enabled   bool   `json:"enabled"`
	Ready     bool   `json:"ready"`
	Reason    string `json:"reason,omitempty"` // warum aktiv: "auto" (kein Monitor) oder "session"
}

var ErrNotInstalled = errors.New("Der virtuelle Monitor ist nicht installiert (Setup: Aufgabe „Virtueller Monitor“)")
