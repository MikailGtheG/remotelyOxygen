//go:build oxyfake && linux

package admin

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"image/png"
	"sort"
	"strings"
	"sync"
	"time"
)

// fakeSys: Testsystem für die End-to-End-Tests. Liest echte /proc-Daten (Ports, Module, …), simuliert aber
// Dienste, Ereignisse, Registrierung, Aufgaben und Zwischenablage, damit die Oberfläche vollständig prüfbar ist.
type fakeSys struct {
	linuxSys
	mu       sync.Mutex
	services map[string]*Service
	reg      map[string]map[string]RegValue // Pfad → Werte
	regKeys  map[string]bool
	tasks    map[string]*Task
	clip     string
	users    map[string]bool
	env      map[string]string
	messages []string
	power    string
}

func New() System {
	f := &fakeSys{services: map[string]*Service{}, reg: map[string]map[string]RegValue{}, regKeys: map[string]bool{},
		tasks: map[string]*Task{}, users: map[string]bool{"admin": true, "gast": true, "alt": false}, env: map[string]string{"OXY_DEMO": "1"}}
	for _, s := range []Service{
		{Name: "Spooler", Display: "Druckwarteschlange", State: "running", Start: "auto", PID: 1234, Desc: "Lädt Dateien in den Speicher, um sie später zu drucken."},
		{Name: "wuauserv", Display: "Windows Update", State: "stopped", Start: "manual", Desc: "Ermöglicht das Erkennen, Herunterladen und Installieren von Updates."},
		{Name: "W32Time", Display: "Windows-Zeitgeber", State: "running", Start: "auto", PID: 980},
		{Name: "Fax", Display: "Fax", State: "stopped", Start: "disabled"},
	} {
		s := s
		f.services[s.Name] = &s
	}
	for _, k := range []string{"HKLM", "HKLM\\SOFTWARE", "HKLM\\SOFTWARE\\remotelyOxygen", "HKCU", "HKCU\\Environment"} {
		f.regKeys[k] = true
	}
	f.reg["HKLM\\SOFTWARE\\remotelyOxygen"] = map[string]RegValue{"Version": {Name: "Version", Type: "REG_SZ", Data: "0.2.0"},
		"Port": {Name: "Port", Type: "REG_DWORD", Data: "0x000007d0 (2000)"}}
	f.tasks["\\|Sicherung"] = &Task{Name: "Sicherung", Path: "\\", State: "Ready", NextRun: time.Now().Add(6 * time.Hour).UTC().Format(time.RFC3339), LastResult: "Erfolgreich", Action: "C:\\Tools\\backup.exe /all"}
	f.tasks["\\|Bereinigung"] = &Task{Name: "Bereinigung", Path: "\\", State: "Disabled", Action: "cleanmgr.exe /sagerun:1"}
	return f
}

func (f *fakeSys) Services(drivers bool) ([]Service, error) {
	if drivers {
		if s, err := f.linuxSys.Services(true); err == nil {
			return s, nil
		}
		return []Service{{Name: "disk", Display: "Datenträgertreiber", State: "running", Start: "boot", Path: `\SystemRoot\System32\drivers\disk.sys`},
			{Name: "Tcpip", Display: "TCP/IP-Protokolltreiber", State: "running", Start: "boot"}, {Name: "Beep", Display: "Beep", State: "stopped", Start: "system"}}, nil
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []Service
	for _, s := range f.services {
		out = append(out, *s)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

func (f *fakeSys) ServiceAction(name, action string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	s := f.services[name]
	if s == nil || !reServiceName.MatchString(name) {
		return errors.New("Dienst nicht gefunden")
	}
	switch action {
	case "start", "restart":
		if s.Start == "disabled" {
			return errors.New("Der Dienst kann nicht gestartet werden, da er deaktiviert ist.")
		}
		s.State, s.PID = "running", 4321
	case "stop":
		s.State, s.PID = "stopped", 0
	case "auto", "manual", "disabled":
		s.Start = action
	default:
		return errors.New("unbekannte Aktion")
	}
	return nil
}

func (f *fakeSys) EventLogs() []KV {
	return []KV{{K: "System", V: "System"}, {K: "Application", V: "Anwendung"}}
}

func (f *fakeSys) Events(log, level string, n int) ([]Event, error) {
	now := time.Now().UTC()
	all := []Event{
		{Time: now.Add(-2 * time.Minute), Level: "error", Source: "Service Control Manager", ID: 7000, Message: "Der Dienst \"Fax\" wurde aufgrund folgenden Fehlers nicht gestartet: Der Dienst ist deaktiviert."},
		{Time: now.Add(-10 * time.Minute), Level: "warning", Source: "Time-Service", ID: 129, Message: "NtpClient konnte keine Zeitquelle erreichen."},
		{Time: now.Add(-1 * time.Hour), Level: "info", Source: "EventLog", ID: 6005, Message: "Der Ereignisprotokolldienst wurde gestartet."},
		{Time: now.Add(-3 * time.Hour), Level: "critical", Source: "Kernel-Power", ID: 41, Message: "Das System wurde neu gestartet, ohne dass es zuvor ordnungsgemäß heruntergefahren wurde."},
	}
	var out []Event
	for _, e := range all {
		if level == "error" && e.Level != "error" && e.Level != "critical" {
			continue
		}
		if level == "warning" && e.Level == "info" {
			continue
		}
		if log == "Application" {
			e.Source = "Application " + e.Source
		}
		out = append(out, e)
	}
	if len(out) > n {
		out = out[:n]
	}
	return out, nil
}

func (f *fakeSys) Registry(path string) (RegKey, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	path = strings.Trim(path, `\`)
	if path != "" && !f.regKeys[path] {
		return RegKey{}, errors.New("Das System kann den angegebenen Pfad nicht finden.")
	}
	k := RegKey{Path: path, Keys: []string{}, Values: []RegValue{}}
	for p := range f.regKeys {
		parent, leaf := "", p
		if i := strings.LastIndex(p, `\`); i >= 0 {
			parent, leaf = p[:i], p[i+1:]
		}
		if parent == path {
			k.Keys = append(k.Keys, leaf)
		}
	}
	sort.Strings(k.Keys)
	for _, v := range f.reg[path] {
		k.Values = append(k.Values, v)
	}
	sort.Slice(k.Values, func(i, j int) bool { return k.Values[i].Name < k.Values[j].Name })
	return k, nil
}

func (f *fakeSys) RegistrySet(path, name, typ, data string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	path = strings.Trim(path, `\`)
	if !f.regKeys[path] || !strings.Contains(path, `\`) {
		return errors.New("Schlüssel nicht gefunden")
	}
	if f.reg[path] == nil {
		f.reg[path] = map[string]RegValue{}
	}
	f.reg[path][name] = RegValue{Name: name, Type: typ, Data: data}
	return nil
}

func (f *fakeSys) RegistryDelete(path, name string, key bool) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	path = strings.Trim(path, `\`)
	if key {
		if strings.Count(path, `\`) < 2 {
			return errors.New("Schlüssel der obersten beiden Ebenen werden nicht gelöscht")
		}
		for p := range f.regKeys {
			if p == path || strings.HasPrefix(p, path+`\`) {
				delete(f.regKeys, p)
				delete(f.reg, p)
			}
		}
		return nil
	}
	delete(f.reg[path], name)
	return nil
}

func (f *fakeSys) RegistryCreate(path string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	path = strings.Trim(path, `\`)
	i := strings.LastIndex(path, `\`)
	if i < 0 || !f.regKeys[path[:i]] {
		return errors.New("übergeordneter Schlüssel fehlt")
	}
	f.regKeys[path] = true
	return nil
}

func (f *fakeSys) Accounts() (Accounts, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	a := Accounts{Users: []User{}, Groups: []Group{{Name: "Administratoren", Desc: "Vollzugriff", Members: []string{"PC\\admin"}}, {Name: "Benutzer", Members: []string{"PC\\gast", "PC\\alt"}}}}
	for _, n := range []string{"admin", "alt", "gast"} {
		a.Users = append(a.Users, User{Name: n, Enabled: f.users[n], LastLogon: time.Now().Add(-time.Hour).UTC()})
	}
	return a, nil
}

func (f *fakeSys) UserAction(name, action, password string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, ok := f.users[name]; !ok {
		return errors.New("Benutzer nicht gefunden")
	}
	switch action {
	case "enable":
		f.users[name] = true
	case "disable":
		f.users[name] = false
	case "password":
		if len(password) < 8 {
			return errors.New("Kennwort erfüllt die Kennwortrichtlinie nicht")
		}
	default:
		return errors.New("unbekannte Aktion")
	}
	return nil
}

func (f *fakeSys) Power(action string, delay int, msg string, force bool) error {
	f.mu.Lock()
	f.power = action
	f.mu.Unlock()
	return nil
}

func (f *fakeSys) Env() ([]EnvVar, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := []EnvVar{{Name: "Path", Value: `C:\Windows\system32;C:\Windows`, Scope: "system"}}
	for k, v := range f.env {
		out = append(out, EnvVar{Name: k, Value: v, Scope: "user"})
	}
	return out, nil
}

func (f *fakeSys) SetEnv(scope, name, value string, del bool) error {
	if !reEnvName.MatchString(name) {
		return errors.New("ungültiger Name")
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if del {
		delete(f.env, name)
	} else {
		f.env[name] = value
	}
	return nil
}

func (f *fakeSys) Tasks(bool) ([]Task, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []Task
	for _, t := range f.tasks {
		out = append(out, *t)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

func (f *fakeSys) TaskAction(path, name, action string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	t := f.tasks[path+"|"+name]
	if t == nil {
		return errors.New("Aufgabe nicht gefunden")
	}
	switch action {
	case "run":
		t.LastRun, t.State = time.Now().UTC().Format(time.RFC3339), "Running"
	case "end", "enable":
		t.State = "Ready"
	case "disable":
		t.State = "Disabled"
	default:
		return errors.New("unbekannte Aktion")
	}
	return nil
}

func (f *fakeSys) Message(title, text string) error {
	f.mu.Lock()
	f.messages = append(f.messages, title+": "+text)
	f.mu.Unlock()
	return nil
}

func (f *fakeSys) ClipboardGet() (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.clip, nil
}
func (f *fakeSys) ClipboardSet(s string) error { f.mu.Lock(); f.clip = s; f.mu.Unlock(); return nil }

// ProcessIcon: kleines farbiges Quadrat je PID, damit die Symbolspalte getestet werden kann.
func (f *fakeSys) ProcessIcon(pid int) ([]byte, error) {
	img := image.NewNRGBA(image.Rect(0, 0, 16, 16))
	c := color.NRGBA{R: uint8(pid * 37), G: uint8(pid * 91), B: 200, A: 255}
	for y := 2; y < 14; y++ {
		for x := 2; x < 14; x++ {
			img.SetNRGBA(x, y, c)
		}
	}
	var b bytes.Buffer
	_ = png.Encode(&b, img)
	return b.Bytes(), nil
}

func (f *fakeSys) ChangePassword(account, oldPw, newPw string) error {
	if oldPw != "geheim123" {
		return errors.New("altes Kennwort ist falsch")
	}
	return nil
}

func (f *fakeSys) Shares() ([]Share, error) {
	return []Share{{Name: "ADMIN$", Path: `C:\Windows`, Desc: "Remoteverwaltung"}, {Name: "Daten", Path: `D:\Daten`, Desc: "Team"}}, nil
}

func (f *fakeSys) OpenFiles() ([]OpenFile, error) {
	return []OpenFile{{Path: `D:\Daten\Plan.xlsx`, User: `PC\mikail @ 10.0.0.12`}}, nil
}

func (f *fakeSys) Hotfixes() ([]App, error) {
	return []App{{Name: "KB5048685", Version: "Update", Installed: "11.12.2026", Publisher: `NT-AUTORITÄT\SYSTEM`},
		{Name: "KB5046617", Version: "Security Update", Installed: "13.11.2026", Publisher: `NT-AUTORITÄT\SYSTEM`}}, nil
}

func (f *fakeSys) DeviceDrivers() ([]Module, error) {
	if m, err := f.linuxSys.DeviceDrivers(); err == nil {
		return m, nil
	}
	return []Module{{Name: "ntoskrnl.exe", Path: `C:\Windows\system32\ntoskrnl.exe`}, {Name: "disk.sys", Path: `C:\Windows\System32\drivers\disk.sys`}}, nil
}
