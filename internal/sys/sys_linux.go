//go:build linux

package sys

import (
	"bufio"
	"os"
	"os/user"
	"strconv"
	"strings"
	"syscall"
	"time"
)

var clkTck = 100.0 // USER_HZ; unter Linux praktisch immer 100

func platformInfo(in *Info) {
	in.OS = "Linux"
	if b, err := os.ReadFile("/etc/os-release"); err == nil {
		for _, l := range strings.Split(string(b), "\n") {
			if v, ok := strings.CutPrefix(l, "PRETTY_NAME="); ok {
				in.OS = strings.Trim(v, `"`)
			}
		}
	}
	var u syscall.Utsname
	if syscall.Uname(&u) == nil {
		in.OS += " (Kernel " + cstr(u.Release[:]) + ")"
	}
	if b, err := os.ReadFile("/proc/uptime"); err == nil {
		if f, err := strconv.ParseFloat(strings.Fields(string(b))[0], 64); err == nil {
			in.Uptime = time.Duration(f * float64(time.Second))
		}
	}
	if f, err := os.Open("/proc/meminfo"); err == nil {
		defer f.Close()
		sc := bufio.NewScanner(f)
		for sc.Scan() {
			fs := strings.Fields(sc.Text())
			if len(fs) < 2 {
				continue
			}
			kb, _ := strconv.ParseUint(fs[1], 10, 64)
			switch fs[0] {
			case "MemTotal:":
				in.MemTotal = kb * 1024
			case "MemAvailable:":
				in.MemFree = kb * 1024
			}
		}
	}
}

// cstr: Utsname-Felder sind je nach Architektur int8 oder uint8.
func cstr[T int8 | uint8](b []T) string {
	var s []byte
	for _, c := range b {
		if c == 0 {
			break
		}
		s = append(s, byte(c))
	}
	return string(s)
}

func List() ([]Proc, error) {
	des, err := os.ReadDir("/proc")
	if err != nil {
		return nil, err
	}
	users := map[string]string{}
	var out []Proc
	for _, de := range des {
		pid, err := strconv.Atoi(de.Name())
		if err != nil {
			continue
		}
		b, err := os.ReadFile("/proc/" + de.Name() + "/stat")
		if err != nil {
			continue // Prozess inzwischen beendet
		}
		// Format: pid (comm) state ppid … – comm kann Leerzeichen und Klammern enthalten
		s := string(b)
		l, r := strings.IndexByte(s, '('), strings.LastIndexByte(s, ')')
		if l < 0 || r < l {
			continue
		}
		p := Proc{PID: pid, Name: s[l+1 : r]}
		f := strings.Fields(s[r+1:])
		if len(f) > 21 {
			p.PPID, _ = strconv.Atoi(f[1])
			ut, _ := strconv.ParseFloat(f[11], 64)
			st, _ := strconv.ParseFloat(f[12], 64)
			p.CPUTime = (ut + st) / clkTck
			rss, _ := strconv.ParseUint(f[21], 10, 64)
			p.Mem = rss * uint64(os.Getpagesize())
		}
		if st, err := os.ReadFile("/proc/" + de.Name() + "/status"); err == nil {
			for _, line := range strings.Split(string(st), "\n") {
				if v, ok := strings.CutPrefix(line, "Uid:"); ok {
					uid := strings.Fields(v)[0]
					if _, ok := users[uid]; !ok {
						if u, err := user.LookupId(uid); err == nil {
							users[uid] = u.Username
						} else {
							users[uid] = uid
						}
					}
					p.User = users[uid]
					break
				}
			}
		}
		out = append(out, p)
	}
	return out, nil
}

func kill(pid int, force bool) error {
	sig := syscall.SIGTERM
	if force {
		sig = syscall.SIGKILL
	}
	return syscall.Kill(pid, sig)
}
