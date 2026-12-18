// Package admin: Computerverwaltung wie bei RemotelyAnywhere – Dienste, Treiber, Ereignisanzeige,
// Registrierung, Benutzer, Neustart, Umgebungsvariablen, Ports, Module, Anwendungen, Aufgaben usw.
//
// Regeln: Eingaben werden gegen feste Muster geprüft; externe Programme bekommen Werte nur als einzelne
// Argumente oder über Umgebungsvariablen – nie in eine Befehlszeile oder ein Skript eingesetzt.
package admin

import (
	"errors"
	"time"
)

// ErrUnsupported: Funktion gibt es auf diesem System nicht.
var ErrUnsupported = errors.New("auf diesem System nicht verfügbar")

type Service struct {
	Name    string `json:"name"`
	Display string `json:"display"`
	State   string `json:"state"` // running, stopped, starting, stopping, paused, failed
	Start   string `json:"start"` // auto, manual, disabled, boot, system, static
	PID     int    `json:"pid,omitempty"`
	Desc    string `json:"desc,omitempty"`
	Path    string `json:"path,omitempty"`
	Account string `json:"account,omitempty"`
}

type Event struct {
	Time    time.Time `json:"time"`
	Level   string    `json:"level"` // critical, error, warning, info
	Source  string    `json:"source"`
	ID      int       `json:"id"`
	Message string    `json:"message"`
}

type RegValue struct {
	Name string `json:"name"`
	Type string `json:"type"`
	Data string `json:"data"`
}

type RegKey struct {
	Path   string     `json:"path"`
	Keys   []string   `json:"keys"`
	Values []RegValue `json:"values"`
}

type User struct {
	Name      string    `json:"name"`
	Full      string    `json:"full,omitempty"`
	Desc      string    `json:"desc,omitempty"`
	Enabled   bool      `json:"enabled"`
	LastLogon time.Time `json:"last_logon,omitempty"`
	UID       string    `json:"uid,omitempty"`
	Shell     string    `json:"shell,omitempty"`
	Home      string    `json:"home,omitempty"`
}

type Group struct {
	Name    string   `json:"name"`
	Desc    string   `json:"desc,omitempty"`
	Members []string `json:"members"`
}

type Accounts struct {
	Users  []User  `json:"users"`
	Groups []Group `json:"groups"`
}

type EnvVar struct {
	Name  string `json:"name"`
	Value string `json:"value"`
	Scope string `json:"scope"` // system, user, process
}

type Port struct {
	Proto   string `json:"proto"`
	Local   string `json:"local"`
	Remote  string `json:"remote,omitempty"`
	State   string `json:"state,omitempty"`
	PID     int    `json:"pid,omitempty"`
	Process string `json:"process,omitempty"`
}

type OpenFile struct {
	Path    string `json:"path"`
	PID     int    `json:"pid,omitempty"`
	Process string `json:"process,omitempty"`
	User    string `json:"user,omitempty"`
	Mode    string `json:"mode,omitempty"`
}

type Module struct {
	Name string `json:"name"`
	Path string `json:"path"`
	Size int64  `json:"size,omitempty"`
}

type App struct {
	Name      string `json:"name"`
	Version   string `json:"version,omitempty"`
	Publisher string `json:"publisher,omitempty"`
	Installed string `json:"installed,omitempty"`
	SizeKB    int64  `json:"size_kb,omitempty"`
}

type KV struct {
	K string `json:"k"`
	V string `json:"v"`
}

type Sensor struct {
	Name  string  `json:"name"`
	Value float64 `json:"value"`
	Unit  string  `json:"unit"`
}

type Hardware struct {
	Info    []KV     `json:"info"`
	Sensors []Sensor `json:"sensors"`
}

type Task struct {
	Name       string `json:"name"`
	Path       string `json:"path,omitempty"`
	State      string `json:"state"`
	LastRun    string `json:"last_run,omitempty"`
	NextRun    string `json:"next_run,omitempty"`
	LastResult string `json:"last_result,omitempty"`
	Action     string `json:"action,omitempty"`
}

type Share struct {
	Name string `json:"name"`
	Path string `json:"path"`
	Desc string `json:"desc,omitempty"`
}

// Info-Seiten (Zeit, virtueller Speicher, Domäne) als Schlüssel/Wert-Liste plus optionale Tabelle.
type InfoPage struct {
	Info  []KV       `json:"info"`
	Table [][]string `json:"table,omitempty"`
	Head  []string   `json:"head,omitempty"`
}
