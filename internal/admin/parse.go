package admin

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"sort"
	"strconv"
	"strings"
	"time"
)

// ------------------------------------------------------------------ systemd

func mapSystemdState(active, sub string) string {
	switch active {
	case "active":
		if sub == "exited" {
			return "exited"
		}
		return "running"
	case "inactive":
		return "stopped"
	case "failed":
		return "failed"
	case "activating", "reloading":
		return "starting"
	case "deactivating":
		return "stopping"
	}
	return active
}

func mapUnitFileState(s string) string {
	switch s {
	case "enabled", "enabled-runtime", "alias":
		return "auto"
	case "masked", "masked-runtime":
		return "disabled"
	case "static":
		return "static"
	case "":
		return "unknown"
	}
	return "manual"
}

// parseSystemdUnits liest „systemctl list-units --plain --no-legend“ und „systemctl list-unit-files --no-legend“.
func parseSystemdUnits(units, files []byte) []Service {
	start := map[string]string{}
	sc := bufio.NewScanner(bytes.NewReader(files))
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) >= 2 {
			start[f[0]] = mapUnitFileState(f[1])
		}
	}
	seen := map[string]bool{}
	var out []Service
	sc = bufio.NewScanner(bytes.NewReader(units))
	for sc.Scan() {
		f := strings.Fields(strings.TrimLeft(sc.Text(), "●* "))
		if len(f) < 4 || !strings.HasSuffix(f[0], ".service") {
			continue
		}
		name := f[0]
		seen[name] = true
		st := start[name]
		if st == "" {
			st = "manual"
		}
		out = append(out, Service{Name: strings.TrimSuffix(name, ".service"), Display: strings.Join(f[4:], " "),
			State: mapSystemdState(f[2], f[3]), Start: st})
	}
	// installierte, aber nie geladene Dienste
	for name, st := range start {
		if !seen[name] && strings.HasSuffix(name, ".service") && !strings.Contains(name, "@") {
			out = append(out, Service{Name: strings.TrimSuffix(name, ".service"), State: "stopped", Start: st})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// parseJournal liest „journalctl -o json“ (eine JSON-Zeile je Eintrag), neueste zuerst.
func parseJournal(b []byte) []Event {
	var out []Event
	sc := bufio.NewScanner(bytes.NewReader(b))
	sc.Buffer(make([]byte, 1<<20), 4<<20)
	for sc.Scan() {
		var m map[string]json.RawMessage
		if json.Unmarshal(sc.Bytes(), &m) != nil {
			continue
		}
		str := func(k string) string {
			var s string
			if json.Unmarshal(m[k], &s) == nil {
				return s
			}
			var bs []byte // Binärfelder: Zahlenarray
			var arr []int
			if json.Unmarshal(m[k], &arr) == nil {
				for _, v := range arr {
					bs = append(bs, byte(v))
				}
				return string(bs)
			}
			return ""
		}
		e := Event{Message: str("MESSAGE"), Source: str("SYSLOG_IDENTIFIER")}
		if e.Source == "" {
			e.Source = str("_COMM")
		}
		if us, err := strconv.ParseInt(str("__REALTIME_TIMESTAMP"), 10, 64); err == nil {
			e.Time = time.UnixMicro(us).UTC()
		}
		switch p, _ := strconv.Atoi(str("PRIORITY")); {
		case p <= 2:
			e.Level = "critical"
		case p == 3:
			e.Level = "error"
		case p == 4:
			e.Level = "warning"
		default:
			e.Level = "info"
		}
		if str("PRIORITY") == "" {
			e.Level = "info"
		}
		if len(e.Message) > 4000 {
			e.Message = e.Message[:4000] + " …"
		}
		out = append(out, e)
	}
	return out
}

// ------------------------------------------------------------------ /proc

var tcpStates = map[string]string{"01": "ESTABLISHED", "02": "SYN_SENT", "03": "SYN_RECV", "04": "FIN_WAIT1", "05": "FIN_WAIT2",
	"06": "TIME_WAIT", "07": "CLOSE", "08": "CLOSE_WAIT", "09": "LAST_ACK", "0A": "LISTEN", "0B": "CLOSING"}

// procAddr: "0100007F:0016" (IPv4) bzw. 32 Hex-Zeichen (IPv6), je 32-Bit-Wort in Host-Byte-Reihenfolge (little endian).
func procAddr(s string) string {
	h, p, ok := strings.Cut(s, ":")
	if !ok {
		return s
	}
	raw, err := hex.DecodeString(h)
	if err != nil || (len(raw) != 4 && len(raw) != 16) {
		return s
	}
	ip := make(net.IP, len(raw))
	for i := 0; i < len(raw); i += 4 {
		binary.BigEndian.PutUint32(ip[i:], binary.LittleEndian.Uint32(raw[i:]))
	}
	port, _ := strconv.ParseUint(p, 16, 16)
	return net.JoinHostPort(ip.String(), strconv.Itoa(int(port)))
}

// parseProcNet liest /proc/net/{tcp,tcp6,udp,udp6}; liefert Ports und Socket-Inode.
func parseProcNet(b []byte, proto string) (out []Port, inodes []string) {
	sc := bufio.NewScanner(bytes.NewReader(b))
	sc.Scan() // Kopfzeile
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) < 10 {
			continue
		}
		p := Port{Proto: proto, Local: procAddr(f[1]), Remote: procAddr(f[2])}
		if strings.HasPrefix(proto, "tcp") {
			p.State = tcpStates[f[3]]
		} else if f[3] == "07" {
			p.State = "LISTEN"
		}
		if strings.HasSuffix(p.Remote, ":0") && (strings.HasPrefix(p.Remote, "0.0.0.0") || strings.HasPrefix(p.Remote, "[::]")) {
			p.Remote = ""
		}
		out = append(out, p)
		inodes = append(inodes, f[9])
	}
	return
}

func parseModules(b []byte) []Module {
	var out []Module
	sc := bufio.NewScanner(bytes.NewReader(b))
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) >= 2 {
			n, _ := strconv.ParseInt(f[1], 10, 64)
			out = append(out, Module{Name: f[0], Size: n})
		}
	}
	return out
}

// parseMaps: geladene Bibliotheken aus /proc/<pid>/maps (je Datei einmal).
func parseMaps(b []byte) []Module {
	seen := map[string]bool{}
	var out []Module
	sc := bufio.NewScanner(bytes.NewReader(b))
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) < 6 || !strings.HasPrefix(f[5], "/") || seen[f[5]] {
			continue
		}
		seen[f[5]] = true
		p := f[5]
		out = append(out, Module{Name: p[strings.LastIndex(p, "/")+1:], Path: p})
	}
	return out
}

// parsePackages: Tabulator-getrennt Name, Version, Hersteller, Größe (KB bei dpkg, Byte bei rpm).
func parsePackages(b []byte, sizeInBytes bool) []App {
	var out []App
	sc := bufio.NewScanner(bytes.NewReader(b))
	for sc.Scan() {
		f := strings.Split(sc.Text(), "\t")
		if len(f) < 4 || f[0] == "" {
			continue
		}
		n, _ := strconv.ParseInt(strings.TrimSpace(f[3]), 10, 64)
		if sizeInBytes {
			n /= 1024
		}
		pub := f[2]
		if i := strings.Index(pub, " <"); i > 0 {
			pub = pub[:i]
		}
		out = append(out, App{Name: f[0], Version: f[1], Publisher: pub, SizeKB: n})
	}
	sort.Slice(out, func(i, j int) bool { return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name) })
	return out
}

func parsePasswd(passwd, group []byte) Accounts {
	var a Accounts
	sc := bufio.NewScanner(bytes.NewReader(passwd))
	for sc.Scan() {
		f := strings.Split(sc.Text(), ":")
		if len(f) < 7 || strings.HasPrefix(f[0], "#") {
			continue
		}
		sh := f[6]
		a.Users = append(a.Users, User{Name: f[0], Full: strings.Split(f[4], ",")[0], UID: f[2], Home: f[5], Shell: sh,
			Enabled: !strings.HasSuffix(sh, "nologin") && !strings.HasSuffix(sh, "/false")})
	}
	sc = bufio.NewScanner(bytes.NewReader(group))
	for sc.Scan() {
		f := strings.Split(sc.Text(), ":")
		if len(f) < 4 || strings.HasPrefix(f[0], "#") {
			continue
		}
		g := Group{Name: f[0], Members: []string{}}
		if f[3] != "" {
			g.Members = strings.Split(f[3], ",")
		}
		a.Groups = append(a.Groups, g)
	}
	if a.Users == nil {
		a.Users = []User{}
	}
	if a.Groups == nil {
		a.Groups = []Group{}
	}
	return a
}

// parseSystemdShow: Blöcke „Key=Wert“, durch Leerzeilen getrennt.
func parseSystemdShow(b []byte) []map[string]string {
	var out []map[string]string
	cur := map[string]string{}
	sc := bufio.NewScanner(bytes.NewReader(b))
	for sc.Scan() {
		line := sc.Text()
		if line == "" {
			if len(cur) > 0 {
				out = append(out, cur)
				cur = map[string]string{}
			}
			continue
		}
		if k, v, ok := strings.Cut(line, "="); ok {
			cur[k] = v
		}
	}
	if len(cur) > 0 {
		out = append(out, cur)
	}
	return out
}

// parseCrontab: Systemweite cron-Einträge als Aufgaben (Zeitplan + Befehl).
func parseCrontab(b []byte, file string) []Task {
	var out []Task
	sc := bufio.NewScanner(bytes.NewReader(b))
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || line[0] == '#' || strings.Contains(strings.SplitN(line, " ", 2)[0], "=") {
			continue
		}
		f := strings.Fields(line)
		var sched, cmd string
		switch {
		case strings.HasPrefix(f[0], "@") && len(f) >= 3:
			sched, cmd = f[0], strings.Join(f[2:], " ")
		case len(f) >= 7:
			sched, cmd = strings.Join(f[:5], " "), strings.Join(f[6:], " ")
		default:
			continue
		}
		out = append(out, Task{Name: file, Path: "cron", State: "aktiv", NextRun: sched, Action: cmd})
	}
	return out
}

// ------------------------------------------------------------------ PowerShell (ConvertTo-Json)

// psArray: ConvertTo-Json liefert bei genau einem Element ein Objekt statt einer Liste.
func psArray(b []byte) []byte {
	t := bytes.TrimSpace(b)
	if len(t) == 0 {
		return []byte("[]")
	}
	if t[0] == '{' {
		return append(append([]byte{'['}, t...), ']')
	}
	return t
}

// psTime: "\/Date(1702813200000)\/" (Windows PowerShell 5.1) oder ISO-Zeit (PowerShell 7).
type psTime struct{ time.Time }

func (p *psTime) UnmarshalJSON(b []byte) error {
	var s string
	if json.Unmarshal(b, &s) != nil || s == "" {
		return nil
	}
	if strings.HasPrefix(s, "/Date(") {
		num := strings.TrimSuffix(strings.TrimPrefix(s, "/Date("), ")/")
		if len(num) < 2 {
			return nil
		}
		if i := strings.IndexAny(num[1:], "+-"); i >= 0 {
			num = num[:i+1]
		}
		ms, err := strconv.ParseInt(num, 10, 64)
		if err != nil {
			return nil
		}
		if ms > 0 {
			p.Time = time.UnixMilli(ms).UTC()
		}
		return nil
	}
	if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
		p.Time = t.UTC()
	}
	return nil
}

func (p psTime) String() string {
	if p.IsZero() || p.Year() < 1980 {
		return ""
	}
	return p.UTC().Format(time.RFC3339)
}

func parsePSEvents(b []byte) ([]Event, error) {
	var raw []struct {
		TimeCreated  psTime
		ID           int `json:"Id"`
		Level        int
		ProviderName string
		Message      string
	}
	if err := json.Unmarshal(psArray(b), &raw); err != nil {
		return nil, fmt.Errorf("Ereignisse: %w", err)
	}
	out := make([]Event, 0, len(raw))
	for _, r := range raw {
		lv := "info"
		switch r.Level {
		case 1:
			lv = "critical"
		case 2:
			lv = "error"
		case 3:
			lv = "warning"
		}
		msg := r.Message
		if len(msg) > 4000 {
			msg = msg[:4000] + " …"
		}
		out = append(out, Event{Time: r.TimeCreated.Time, Level: lv, Source: r.ProviderName, ID: r.ID, Message: strings.TrimSpace(msg)})
	}
	return out, nil
}

func parsePSTasks(b []byte) ([]Task, error) {
	var raw []struct {
		TaskName, TaskPath, State, Action string
		LastRunTime, NextRunTime          psTime
		LastTaskResult                    int64
	}
	if err := json.Unmarshal(psArray(b), &raw); err != nil {
		return nil, fmt.Errorf("Aufgaben: %w", err)
	}
	out := make([]Task, 0, len(raw))
	for _, r := range raw {
		res := ""
		if !r.LastRunTime.IsZero() {
			res = fmt.Sprintf("0x%X", uint32(r.LastTaskResult))
			if r.LastTaskResult == 0 {
				res = "Erfolgreich"
			}
		}
		out = append(out, Task{Name: r.TaskName, Path: r.TaskPath, State: r.State, LastRun: r.LastRunTime.String(),
			NextRun: r.NextRunTime.String(), LastResult: res, Action: r.Action})
	}
	return out, nil
}

func parsePSAccounts(b []byte) (Accounts, error) {
	var raw struct {
		Users []struct {
			Name, FullName, Description string
			Enabled                     bool
			LastLogon                   psTime
		}
		Groups []struct {
			Name, Description string
			Members           []string
		}
	}
	var a Accounts
	if err := json.Unmarshal(bytes.TrimSpace(b), &raw); err != nil {
		return a, fmt.Errorf("Benutzer: %w", err)
	}
	a.Users, a.Groups = []User{}, []Group{}
	for _, u := range raw.Users {
		a.Users = append(a.Users, User{Name: u.Name, Full: u.FullName, Desc: u.Description, Enabled: u.Enabled, LastLogon: u.LastLogon.Time})
	}
	for _, g := range raw.Groups {
		m := g.Members
		if m == nil {
			m = []string{}
		}
		a.Groups = append(a.Groups, Group{Name: g.Name, Desc: g.Description, Members: m})
	}
	return a, nil
}

// parsePSInfo: Objekt mit Feldern → Schlüssel/Wert-Liste in fester Reihenfolge.
func parsePSInfo(b []byte, order []KV) ([]KV, error) {
	var m map[string]any
	if err := json.Unmarshal(bytes.TrimSpace(b), &m); err != nil {
		return nil, err
	}
	var out []KV
	for _, o := range order {
		v, ok := m[o.K]
		if !ok || v == nil {
			continue
		}
		s := fmt.Sprint(v)
		if f, ok := v.(float64); ok {
			s = strconv.FormatFloat(f, 'f', -1, 64)
		}
		if strings.HasPrefix(s, "/Date(") {
			var t psTime
			_ = t.UnmarshalJSON([]byte(strconv.Quote(s)))
			s = t.String()
		}
		if s != "" {
			out = append(out, KV{K: o.V, V: s})
		}
	}
	return out, nil
}

// parseEnvFile: /etc/environment (NAME=Wert, Wert optional in Anführungszeichen).
func parseEnvFile(b []byte) []KV {
	var out []KV
	sc := bufio.NewScanner(bytes.NewReader(b))
	for sc.Scan() {
		l := strings.TrimSpace(sc.Text())
		if l == "" || l[0] == '#' {
			continue
		}
		k, v, ok := strings.Cut(strings.TrimPrefix(l, "export "), "=")
		if !ok {
			continue
		}
		v = strings.TrimSpace(v)
		if len(v) >= 2 && (v[0] == '"' || v[0] == '\'') && v[len(v)-1] == v[0] {
			v = v[1 : len(v)-1]
		}
		out = append(out, KV{K: strings.TrimSpace(k), V: v})
	}
	return out
}

// parseSmbConf: Freigaben aus smb.conf ([name] … path = …), ohne [global].
func parseSmbConf(b []byte) []Share {
	var out []Share
	var cur *Share
	sc := bufio.NewScanner(bytes.NewReader(b))
	for sc.Scan() {
		l := strings.TrimSpace(sc.Text())
		if l == "" || l[0] == '#' || l[0] == ';' {
			continue
		}
		if l[0] == '[' && strings.HasSuffix(l, "]") {
			if cur != nil && cur.Path != "" {
				out = append(out, *cur)
			}
			name := l[1 : len(l)-1]
			cur = nil
			if name != "global" {
				cur = &Share{Name: name}
			}
			continue
		}
		if cur == nil {
			continue
		}
		k, v, ok := strings.Cut(l, "=")
		if !ok {
			continue
		}
		switch strings.ToLower(strings.TrimSpace(k)) {
		case "path":
			cur.Path = strings.TrimSpace(v)
		case "comment":
			cur.Desc = strings.TrimSpace(v)
		}
	}
	if cur != nil && cur.Path != "" {
		out = append(out, *cur)
	}
	return out
}
