package admin

import (
	"strings"
	"testing"
	"time"
)

func TestSystemd(t *testing.T) {
	units := []byte("ssh.service loaded active running OpenBSD Secure Shell server\n" +
		"cron.service loaded inactive dead Regular background program\n" +
		"● bad.service loaded failed failed Broken thing\n" +
		"setup.service loaded active exited One shot\n")
	files := []byte("ssh.service enabled enabled\ncron.service disabled enabled\nbad.service masked -\nsetup.service static -\nunused.service disabled enabled\n")
	s := parseSystemdUnits(units, files)
	got := map[string]Service{}
	for _, x := range s {
		got[x.Name] = x
	}
	want := map[string][2]string{"ssh": {"running", "auto"}, "cron": {"stopped", "manual"}, "bad": {"failed", "disabled"},
		"setup": {"exited", "static"}, "unused": {"stopped", "manual"}}
	for n, w := range want {
		if got[n].State != w[0] || got[n].Start != w[1] {
			t.Errorf("%s: %+v, erwartet %v", n, got[n], w)
		}
	}
	if got["ssh"].Display != "OpenBSD Secure Shell server" {
		t.Errorf("Anzeigename: %q", got["ssh"].Display)
	}
}

func TestJournal(t *testing.T) {
	b := []byte(`{"__REALTIME_TIMESTAMP":"1700000000000000","PRIORITY":"3","SYSLOG_IDENTIFIER":"sshd","MESSAGE":"Fehler"}
{"__REALTIME_TIMESTAMP":"1700000001000000","PRIORITY":"6","_COMM":"kernel","MESSAGE":[72,97,108,108,111]}
kaputt
`)
	ev := parseJournal(b)
	if len(ev) != 2 || ev[0].Level != "error" || ev[0].Source != "sshd" || ev[1].Message != "Hallo" || ev[1].Source != "kernel" || ev[1].Level != "info" {
		t.Fatalf("%+v", ev)
	}
	if !ev[0].Time.Equal(time.Unix(1700000000, 0)) {
		t.Errorf("Zeit %v", ev[0].Time)
	}
}

func TestProcNet(t *testing.T) {
	tcp := []byte(`  sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode
   0: 0100007F:0016 00000000:0000 0A 00000000:00000000 00:00000000 00000000     0        0 12345 1 0000000000000000 100 0 0 10 0
   1: 0F02000A:C350 0102000A:01BB 01 00000000:00000000 00:00000000 00000000  1000        0 67890 1 0000000000000000 20 4 30 10 -1
`)
	p, in := parseProcNet(tcp, "tcp")
	if len(p) != 2 || p[0].Local != "127.0.0.1:22" || p[0].State != "LISTEN" || p[0].Remote != "" || in[0] != "12345" {
		t.Fatalf("%+v %v", p, in)
	}
	if p[1].Local != "10.0.2.15:50000" || p[1].Remote != "10.0.2.1:443" || p[1].State != "ESTABLISHED" {
		t.Fatalf("%+v", p[1])
	}
	tcp6 := []byte("h\n   0: 00000000000000000000000001000000:1F90 00000000000000000000000000000000:0000 0A 0 0 0 0 0 1 0\n")
	p, _ = parseProcNet(tcp6, "tcp6")
	if p[0].Local != "[::1]:8080" {
		t.Fatalf("IPv6: %+v", p)
	}
}

func TestFilesAndPackages(t *testing.T) {
	m := parseMaps([]byte("7f00-7f01 r-xp 0 08:01 1 /usr/lib/libc.so.6\n7f01-7f02 r--p 0 08:01 1 /usr/lib/libc.so.6\n7f02-7f03 rw-p 0 0 0 [heap]\n"))
	if len(m) != 1 || m[0].Name != "libc.so.6" {
		t.Fatalf("maps: %+v", m)
	}
	mods := parseModules([]byte("ext4 1003520 1 - Live 0x0\nvfat 24576 0 - Live 0x0\n"))
	if len(mods) != 2 || mods[0].Size != 1003520 {
		t.Fatalf("modules: %+v", mods)
	}
	apps := parsePackages([]byte("zlib\t1.3\tUbuntu Devs <x@y>\t200\nbash\t5.2\tDebian\t7000\n"), false)
	if len(apps) != 2 || apps[0].Name != "bash" || apps[1].Publisher != "Ubuntu Devs" {
		t.Fatalf("pakete: %+v", apps)
	}
	acc := parsePasswd([]byte("root:x:0:0:root:/root:/bin/bash\nnobody:x:65534:65534:nobody:/:/usr/sbin/nologin\n"), []byte("sudo:x:27:mikail,anas\nadm:x:4:\n"))
	if !acc.Users[0].Enabled || acc.Users[1].Enabled || len(acc.Groups[0].Members) != 2 || len(acc.Groups[1].Members) != 0 {
		t.Fatalf("konten: %+v", acc)
	}
	tasks := parseCrontab([]byte("SHELL=/bin/sh\n# Kommentar\n17 * * * * root cd / && run-parts --report /etc/cron.hourly\n@reboot root /opt/start.sh\n"), "crontab")
	if len(tasks) != 2 || tasks[0].NextRun != "17 * * * *" || tasks[1].Action != "/opt/start.sh" {
		t.Fatalf("cron: %+v", tasks)
	}
	env := parseEnvFile([]byte("PATH=\"/usr/bin:/bin\"\n# x\nLANG='de_DE.UTF-8'\nexport EDITOR=vim\n"))
	if len(env) != 3 || env[0].V != "/usr/bin:/bin" || env[1].V != "de_DE.UTF-8" || env[2].K != "EDITOR" {
		t.Fatalf("env: %+v", env)
	}
	sh := parseSmbConf([]byte("[global]\nworkgroup = W\n[daten]\n path = /srv/daten\n comment = Team\n[leer]\n"))
	if len(sh) != 1 || sh[0].Path != "/srv/daten" || sh[0].Desc != "Team" {
		t.Fatalf("smb: %+v", sh)
	}
}

func TestPowerShellJSON(t *testing.T) {
	one := []byte(`{"TimeCreated":"\/Date(1702813200000)\/","Id":7036,"Level":4,"ProviderName":"Service Control Manager","Message":"Dienst läuft."}`)
	ev, err := parsePSEvents(one)
	if err != nil || len(ev) != 1 || ev[0].ID != 7036 || ev[0].Level != "info" || ev[0].Time.Year() != 2023 {
		t.Fatalf("%v %+v", err, ev)
	}
	many := []byte(`[{"TimeCreated":"2026-12-17T10:00:00+01:00","Id":1,"Level":2,"ProviderName":"A","Message":null},{"TimeCreated":null,"Id":2,"Level":1,"ProviderName":"B","Message":"x"}]`)
	ev, err = parsePSEvents(many)
	if err != nil || ev[0].Level != "error" || ev[1].Level != "critical" || ev[0].Time.Hour() != 9 {
		t.Fatalf("%v %+v", err, ev)
	}
	if ev, err := parsePSEvents([]byte("  ")); err != nil || len(ev) != 0 {
		t.Fatal("leere Ausgabe")
	}
	tasks, err := parsePSTasks([]byte(`{"TaskName":"Sicherung","TaskPath":"\\","State":"Ready","Action":"backup.exe","LastRunTime":"\/Date(-62135596800000)\/","NextRunTime":"\/Date(1702813200000)\/","LastTaskResult":267011}`))
	if err != nil || tasks[0].LastRun != "" || tasks[0].NextRun == "" || tasks[0].LastResult != "" {
		t.Fatalf("%v %+v", err, tasks)
	}
	acc, err := parsePSAccounts([]byte(`{"Users":[{"Name":"Administrator","FullName":"","Description":"Vordefiniert","Enabled":false,"LastLogon":null}],"Groups":[{"Name":"Administratoren","Description":"","Members":["PC\\Mikail"]},{"Name":"Gäste","Description":"","Members":null}]}`))
	if err != nil || acc.Users[0].Enabled || acc.Groups[0].Members[0] != `PC\Mikail` || acc.Groups[1].Members == nil {
		t.Fatalf("%v %+v", err, acc)
	}
	info, err := parsePSInfo([]byte(`{"CPU":"Intel","RAM":15.9,"Kerne":8,"BIOSDatum":"\/Date(1600000000000)\/","Leer":null}`),
		[]KV{{K: "CPU", V: "Prozessor"}, {K: "Kerne", V: "Kerne"}, {K: "RAM", V: "RAM"}, {K: "BIOSDatum", V: "Datum"}, {K: "Leer", V: "x"}})
	if err != nil || len(info) != 4 || info[2].V != "15.9" || !strings.HasPrefix(info[3].V, "2020-09-13") {
		t.Fatalf("%v %+v", err, info)
	}
}

func FuzzParsers(f *testing.F) {
	f.Add([]byte(`{"MESSAGE":"x","PRIORITY":"1"}`))
	f.Add([]byte("0: 0100007F:0016 00000000:0000 0A 0 0 0 0 0 1"))
	f.Add([]byte(`[{"TimeCreated":"\/Date(1+0100)\/"}]`))
	f.Fuzz(func(t *testing.T, b []byte) {
		parseJournal(b)
		parseProcNet(b, "tcp")
		parseSystemdUnits(b, b)
		parseSystemdShow(b)
		parseCrontab(b, "x")
		parsePasswd(b, b)
		parseEnvFile(b)
		parseSmbConf(b)
		parseMaps(b)
		_, _ = parsePSEvents(b)
		_, _ = parsePSTasks(b)
		_, _ = parsePSAccounts(b)
		procAddr(string(b))
	})
}
