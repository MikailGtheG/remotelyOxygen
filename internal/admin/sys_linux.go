//go:build linux

package admin

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/MikailGtheG/remotelyOxygen/internal/sys"
)

// linuxSys: Linux-Umsetzung über systemd, journald und /proc.
type linuxSys struct{ noSys }

func have(name string) bool { _, err := exec.LookPath(name); return err == nil }

var errNoSystemd = errors.New("systemd (systemctl) nicht gefunden")

func (linuxSys) Services(drivers bool) ([]Service, error) {
	if drivers {
		b, err := os.ReadFile("/proc/modules")
		if err != nil {
			return nil, err
		}
		var out []Service
		for _, m := range parseModules(b) {
			out = append(out, Service{Name: m.Name, Display: m.Name, State: "running", Start: "system"})
		}
		return out, nil
	}
	if !have("systemctl") {
		return nil, errNoSystemd
	}
	units, err := run(30*time.Second, nil, "systemctl", "list-units", "--type=service", "--all", "--no-legend", "--no-pager", "--plain")
	if err != nil {
		return nil, err
	}
	files, _ := run(30*time.Second, nil, "systemctl", "list-unit-files", "--type=service", "--no-legend", "--no-pager")
	return parseSystemdUnits(units, files), nil
}

func (linuxSys) ServiceAction(name, action string) error {
	if !reServiceName.MatchString(name) {
		return errors.New("ungültiger Dienstname")
	}
	if !have("systemctl") {
		return errNoSystemd
	}
	unit := name + ".service"
	var args [][]string
	switch action {
	case "start", "stop", "restart":
		args = [][]string{{action, unit}}
	case "auto":
		args = [][]string{{"unmask", unit}, {"enable", unit}}
	case "manual":
		args = [][]string{{"unmask", unit}, {"disable", unit}}
	case "disabled":
		args = [][]string{{"disable", unit}, {"mask", unit}}
	default:
		return errors.New("unbekannte Aktion")
	}
	for _, a := range args {
		if _, err := run(60*time.Second, nil, "systemctl", append([]string{"--no-ask-password"}, a...)...); err != nil {
			return err
		}
	}
	return nil
}

func (linuxSys) EventLogs() []KV {
	return []KV{{K: "system", V: "System (Journal)"}, {K: "kernel", V: "Kernel"}, {K: "auth", V: "Anmeldungen"}}
}

func (linuxSys) Events(log, level string, n int) ([]Event, error) {
	if !have("journalctl") {
		return nil, errors.New("journalctl nicht gefunden")
	}
	args := []string{"-o", "json", "-r", "--no-pager", "-n", strconv.Itoa(n)}
	switch log {
	case "system":
	case "kernel":
		args = append(args, "-k")
	case "auth":
		args = append(args, "SYSLOG_FACILITY=4", "SYSLOG_FACILITY=10")
	default:
		return nil, errors.New("unbekanntes Protokoll")
	}
	switch level {
	case "error":
		args = append(args, "-p", "err")
	case "warning":
		args = append(args, "-p", "warning")
	}
	b, err := run(30*time.Second, nil, "journalctl", args...)
	if err != nil {
		return nil, err
	}
	return parseJournal(b), nil
}

func (linuxSys) Accounts() (Accounts, error) {
	p, err := os.ReadFile("/etc/passwd")
	if err != nil {
		return Accounts{}, err
	}
	g, _ := os.ReadFile("/etc/group")
	return parsePasswd(p, g), nil
}

func (linuxSys) UserAction(name, action, password string) error {
	if !reUserName.MatchString(name) || strings.ContainsAny(name, " :") {
		return errors.New("ungültiger Benutzername")
	}
	switch action {
	case "enable":
		_, err := run(20*time.Second, nil, "usermod", "-U", name)
		return err
	case "disable":
		_, err := run(20*time.Second, nil, "usermod", "-L", name)
		return err
	case "password":
		if password == "" || strings.ContainsAny(password, "\n\r") {
			return errors.New("ungültiges Kennwort")
		}
		ctx := exec.Command("chpasswd") // Kennwort über stdin, nie als Argument
		ctx.Stdin = strings.NewReader(name + ":" + password + "\n")
		out, err := ctx.CombinedOutput()
		if err != nil {
			return fmt.Errorf("chpasswd: %s", strings.TrimSpace(string(out)))
		}
		return nil
	}
	return errors.New("unbekannte Aktion")
}

func (linuxSys) Power(action string, delay int, msg string, force bool) error {
	mins := "+" + strconv.Itoa((delay+59)/60)
	if delay == 0 {
		mins = "now"
	}
	var err error
	switch action {
	case "restart":
		_, err = run(20*time.Second, nil, "shutdown", "-r", mins, msg)
	case "shutdown":
		_, err = run(20*time.Second, nil, "shutdown", "-h", mins, msg)
	case "abort":
		_, err = run(20*time.Second, nil, "shutdown", "-c")
	case "lock":
		_, err = run(20*time.Second, nil, "loginctl", "lock-sessions")
	default:
		return errors.New("unter Linux nicht verfügbar")
	}
	return err
}

func (linuxSys) Env() ([]EnvVar, error) {
	var out []EnvVar
	if b, err := os.ReadFile("/etc/environment"); err == nil {
		for _, kv := range parseEnvFile(b) {
			out = append(out, EnvVar{Name: kv.K, Value: kv.V, Scope: "system"})
		}
	}
	for _, e := range os.Environ() {
		if k, v, ok := strings.Cut(e, "="); ok {
			out = append(out, EnvVar{Name: k, Value: v, Scope: "process"})
		}
	}
	return out, nil
}

func (linuxSys) SetEnv(scope, name, value string, del bool) error {
	if scope != "system" {
		return errors.New("unter Linux nur systemweit (/etc/environment)")
	}
	if !reEnvName.MatchString(name) || strings.ContainsAny(value, "\n\r\"") {
		return errors.New("ungültiger Name oder Wert")
	}
	b, _ := os.ReadFile("/etc/environment")
	vars := parseEnvFile(b)
	found := false
	var keep []KV
	for _, kv := range vars {
		if kv.K == name {
			found = true
			if del {
				continue
			}
			kv.V = value
		}
		keep = append(keep, kv)
	}
	if !found && !del {
		keep = append(keep, KV{K: name, V: value})
	}
	var buf bytes.Buffer
	for _, kv := range keep {
		fmt.Fprintf(&buf, "%s=\"%s\"\n", kv.K, kv.V)
	}
	tmp := "/etc/environment.oxygen"
	if err := os.WriteFile(tmp, buf.Bytes(), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, "/etc/environment")
}

func (linuxSys) VirtualMemory() (InfoPage, error) {
	p := InfoPage{Head: []string{"Datei/Gerät", "Typ", "Größe", "Genutzt", "Priorität"}}
	if b, err := os.ReadFile("/proc/meminfo"); err == nil {
		m := map[string]string{}
		sc := bufio.NewScanner(bytes.NewReader(b))
		for sc.Scan() {
			if k, v, ok := strings.Cut(sc.Text(), ":"); ok {
				m[k] = strings.TrimSpace(v)
			}
		}
		for _, k := range [][2]string{{"SwapTotal", "Auslagerung gesamt"}, {"SwapFree", "Auslagerung frei"}, {"Committed_AS", "Zugesichert"}, {"CommitLimit", "Zusicherungsgrenze"}} {
			if v, ok := m[k[0]]; ok {
				p.Info = append(p.Info, KV{K: k[1], V: v})
			}
		}
	}
	if b, err := os.ReadFile("/proc/swaps"); err == nil {
		sc := bufio.NewScanner(bytes.NewReader(b))
		sc.Scan()
		for sc.Scan() {
			f := strings.Fields(sc.Text())
			if len(f) >= 5 {
				p.Table = append(p.Table, []string{f[0], f[1], f[2] + " KB", f[3] + " KB", f[4]})
			}
		}
	}
	return p, nil
}

func (linuxSys) TimeInfo() (InfoPage, error) {
	now := time.Now()
	z, off := now.Zone()
	p := InfoPage{Info: []KV{{K: "Ortszeit", V: now.Format("02.01.2006 15:04:05")}, {K: "UTC", V: now.UTC().Format("02.01.2006 15:04:05")},
		{K: "Zeitzone", V: fmt.Sprintf("%s (UTC%+d)", z, off/3600)}}}
	if have("timedatectl") {
		if b, err := run(10*time.Second, nil, "timedatectl", "show"); err == nil {
			names := map[string]string{"Timezone": "Zeitzone (System)", "NTP": "Zeitsynchronisation aktiv", "NTPSynchronized": "Synchronisiert", "LocalRTC": "Hardware-Uhr in Ortszeit"}
			for _, m := range parseSystemdShow(b) {
				for _, k := range []string{"Timezone", "NTP", "NTPSynchronized", "LocalRTC"} {
					if v, ok := m[k]; ok {
						p.Info = append(p.Info, KV{K: names[k], V: yesNo(v)})
					}
				}
			}
		}
	}
	return p, nil
}

func yesNo(v string) string {
	switch v {
	case "yes":
		return "ja"
	case "no":
		return "nein"
	}
	return v
}

func (linuxSys) Shares() ([]Share, error) {
	var out []Share
	if b, err := os.ReadFile("/etc/samba/smb.conf"); err == nil {
		out = append(out, parseSmbConf(b)...)
	}
	if b, err := os.ReadFile("/etc/exports"); err == nil {
		sc := bufio.NewScanner(bytes.NewReader(b))
		for sc.Scan() {
			l := strings.TrimSpace(sc.Text())
			if l == "" || l[0] == '#' {
				continue
			}
			f := strings.Fields(l)
			out = append(out, Share{Name: "NFS", Path: f[0], Desc: strings.Join(f[1:], " ")})
		}
	}
	if out == nil {
		out = []Share{}
	}
	return out, nil
}

// socketOwners: Socket-Inode → PID über /proc/*/fd.
func socketOwners() map[string]int {
	owners := map[string]int{}
	pids, _ := filepath.Glob("/proc/[0-9]*/fd/*")
	for _, fd := range pids {
		l, err := os.Readlink(fd)
		if err != nil || !strings.HasPrefix(l, "socket:[") {
			continue
		}
		pid, _ := strconv.Atoi(strings.Split(fd, "/")[2])
		owners[strings.TrimSuffix(strings.TrimPrefix(l, "socket:["), "]")] = pid
	}
	return owners
}

func procNames() map[int]string {
	m := map[int]string{}
	if ps, err := sys.List(); err == nil {
		for _, p := range ps {
			m[p.PID] = p.Name
		}
	}
	return m
}

func (linuxSys) Ports() ([]Port, error) {
	owners, names := socketOwners(), procNames()
	var out []Port
	for _, proto := range []string{"tcp", "tcp6", "udp", "udp6"} {
		b, err := os.ReadFile("/proc/net/" + proto)
		if err != nil {
			continue
		}
		ps, inodes := parseProcNet(b, proto)
		for i := range ps {
			if pid, ok := owners[inodes[i]]; ok {
				ps[i].PID, ps[i].Process = pid, names[pid]
			}
		}
		out = append(out, ps...)
	}
	return out, nil
}

func (linuxSys) OpenFiles() ([]OpenFile, error) {
	names := procNames()
	fds, _ := filepath.Glob("/proc/[0-9]*/fd/*")
	var out []OpenFile
	for _, fd := range fds {
		l, err := os.Readlink(fd)
		if err != nil || !strings.HasPrefix(l, "/") || strings.HasPrefix(l, "/dev/") || strings.HasPrefix(l, "/proc/") || strings.HasPrefix(l, "/sys/") {
			continue
		}
		pid, _ := strconv.Atoi(strings.Split(fd, "/")[2])
		out = append(out, OpenFile{Path: strings.TrimSuffix(l, " (deleted)"), PID: pid, Process: names[pid]})
		if len(out) >= 5000 {
			break
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out, nil
}

func (linuxSys) Modules(pid int) ([]Module, error) {
	b, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/maps")
	if err != nil {
		return nil, err
	}
	return parseMaps(b), nil
}

func (linuxSys) Apps() ([]App, error) {
	switch {
	case have("dpkg-query"):
		b, err := run(60*time.Second, nil, "dpkg-query", "-W", "-f", "${Package}\t${Version}\t${Maintainer}\t${Installed-Size}\n")
		return parsePackages(b, false), err
	case have("rpm"):
		b, err := run(60*time.Second, nil, "rpm", "-qa", "--qf", "%{NAME}\t%{VERSION}-%{RELEASE}\t%{VENDOR}\t%{SIZE}\n")
		return parsePackages(b, true), err
	}
	return nil, errors.New("keine Paketverwaltung (dpkg/rpm) gefunden")
}

func readTrim(p string) string { b, _ := os.ReadFile(p); return strings.TrimSpace(string(b)) }

func (linuxSys) Hardware() (Hardware, error) {
	h := Hardware{Sensors: []Sensor{}}
	for _, f := range [][2]string{{"sys_vendor", "Hersteller"}, {"product_name", "Modell"}, {"board_vendor", "Mainboard-Hersteller"},
		{"board_name", "Mainboard"}, {"bios_vendor", "BIOS-Hersteller"}, {"bios_version", "BIOS-Version"}, {"bios_date", "BIOS-Datum"}} {
		if v := readTrim("/sys/class/dmi/id/" + f[0]); v != "" {
			h.Info = append(h.Info, KV{K: f[1], V: v})
		}
	}
	files, _ := filepath.Glob("/sys/class/hwmon/hwmon*/temp*_input")
	for _, f := range files {
		v, err := strconv.ParseFloat(readTrim(f), 64)
		if err != nil {
			continue
		}
		dir := filepath.Dir(f)
		label := readTrim(strings.TrimSuffix(f, "_input") + "_label")
		name := readTrim(filepath.Join(dir, "name"))
		if label != "" {
			name += " " + label
		}
		h.Sensors = append(h.Sensors, Sensor{Name: name, Value: v / 1000, Unit: "°C"})
	}
	zones, _ := filepath.Glob("/sys/class/thermal/thermal_zone*/temp")
	for _, f := range zones {
		if v, err := strconv.ParseFloat(readTrim(f), 64); err == nil {
			h.Sensors = append(h.Sensors, Sensor{Name: readTrim(filepath.Join(filepath.Dir(f), "type")), Value: v / 1000, Unit: "°C"})
		}
	}
	fans, _ := filepath.Glob("/sys/class/hwmon/hwmon*/fan*_input")
	for _, f := range fans {
		if v, err := strconv.ParseFloat(readTrim(f), 64); err == nil {
			h.Sensors = append(h.Sensors, Sensor{Name: readTrim(filepath.Join(filepath.Dir(f), "name")) + " Lüfter", Value: v, Unit: "U/min"})
		}
	}
	return h, nil
}

func (linuxSys) DeviceDrivers() ([]Module, error) {
	b, err := os.ReadFile("/proc/modules")
	if err != nil {
		return nil, err
	}
	return parseModules(b), nil
}

func (linuxSys) Tasks(bool) ([]Task, error) {
	var out []Task
	if have("systemctl") {
		if b, err := run(30*time.Second, nil, "systemctl", "show", "--all", "--type=timer", "-p", "Id", "-p", "ActiveState", "-p", "Unit",
			"-p", "NextElapseUSecRealtime", "-p", "LastTriggerUSec", "-p", "Result", "*.timer"); err == nil {
			for _, m := range parseSystemdShow(b) {
				if m["Id"] == "" {
					continue
				}
				out = append(out, Task{Name: m["Id"], Path: "systemd", State: map[string]string{"active": "Bereit", "inactive": "Deaktiviert"}[m["ActiveState"]],
					NextRun: m["NextElapseUSecRealtime"], LastRun: m["LastTriggerUSec"], LastResult: m["Result"], Action: m["Unit"]})
			}
		}
	}
	files := []string{"/etc/crontab"}
	more, _ := filepath.Glob("/etc/cron.d/*")
	for _, f := range append(files, more...) {
		if b, err := os.ReadFile(f); err == nil {
			out = append(out, parseCrontab(b, filepath.Base(f))...)
		}
	}
	if out == nil {
		out = []Task{}
	}
	return out, nil
}

func (linuxSys) TaskAction(path, name, action string) error {
	if path != "systemd" || !reServiceName.MatchString(name) || !strings.HasSuffix(name, ".timer") {
		return errors.New("nur systemd-Timer lassen sich steuern")
	}
	var args []string
	switch action {
	case "run":
		b, err := run(10*time.Second, nil, "systemctl", "show", "-p", "Unit", "--value", name)
		unit := strings.TrimSpace(string(b))
		if err != nil || !reServiceName.MatchString(unit) {
			return errors.New("Ziel des Timers unbekannt")
		}
		args = []string{"start", unit}
	case "enable":
		args = []string{"enable", "--now", name}
	case "disable":
		args = []string{"disable", "--now", name}
	default:
		return errors.New("unbekannte Aktion")
	}
	_, err := run(60*time.Second, nil, "systemctl", append([]string{"--no-ask-password"}, args...)...)
	return err
}

func (linuxSys) Domain() (InfoPage, error) {
	host, _ := os.Hostname()
	p := InfoPage{Info: []KV{{K: "Rechnername", V: host}}}
	if b, err := os.ReadFile("/etc/resolv.conf"); err == nil {
		sc := bufio.NewScanner(bytes.NewReader(b))
		for sc.Scan() {
			f := strings.Fields(sc.Text())
			if len(f) >= 2 && (f[0] == "search" || f[0] == "domain") {
				p.Info = append(p.Info, KV{K: "DNS-Suffix", V: strings.Join(f[1:], " ")})
			}
		}
	}
	if have("realm") {
		if b, err := run(15*time.Second, nil, "realm", "list"); err == nil && len(bytes.TrimSpace(b)) > 0 {
			sc := bufio.NewScanner(bytes.NewReader(b))
			for sc.Scan() {
				if k, v, ok := strings.Cut(strings.TrimSpace(sc.Text()), ":"); ok {
					p.Info = append(p.Info, KV{K: k, V: strings.TrimSpace(v)})
				} else if t := strings.TrimSpace(sc.Text()); t != "" {
					p.Info = append(p.Info, KV{K: "Bereich", V: t})
				}
			}
		}
	} else {
		p.Info = append(p.Info, KV{K: "Active Directory", V: "nicht eingebunden (realmd nicht installiert)"})
	}
	return p, nil
}

func (linuxSys) Message(title, text string) error {
	cmd := exec.Command("wall")
	cmd.Stdin = strings.NewReader(title + ": " + text + "\n")
	return cmd.Run()
}

func (linuxSys) SetPriority(pid int, class string) error {
	nice, ok := map[string]int{"idle": 19, "below": 10, "normal": 0, "above": -5, "high": -10}[class]
	if !ok {
		return errors.New("unbekannte Priorität")
	}
	return syscall.Setpriority(syscall.PRIO_PROCESS, pid, nice)
}
