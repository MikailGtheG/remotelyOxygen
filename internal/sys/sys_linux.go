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
	in.CPUModel = cpuModel
	defer func() { in.CommitTotal += in.MemTotal; in.CommitFree += in.MemFree }()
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
			case "SwapTotal:":
				in.CommitTotal += kb * 1024
			case "SwapFree:":
				in.CommitFree += kb * 1024
			}
		}
	}
}

// cstr: Utsname-Felder sind je nach Architektur int8 oder uint8.
func init() {
	// CPU-Modell einmal lesen
	if b, err := os.ReadFile("/proc/cpuinfo"); err == nil {
		for _, l := range strings.Split(string(b), "\n") {
			if k, v, ok := strings.Cut(l, ":"); ok && strings.TrimSpace(k) == "model name" {
				cpuModel = strings.TrimSpace(v)
				break
			}
		}
	}
}

var cpuModel string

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

// cpuTimes: Leerlauf- und Gesamtzeit aller Kerne aus /proc/stat (Jiffies).
func cpuTimes() (idle, total uint64, err error) {
	b, err := os.ReadFile("/proc/stat")
	if err != nil {
		return 0, 0, err
	}
	line, _, _ := strings.Cut(string(b), "\n")
	f := strings.Fields(line)
	if len(f) < 8 || f[0] != "cpu" {
		return 0, 0, os.ErrInvalid
	}
	for i := 1; i < len(f) && i <= 8; i++ { // user nice system idle iowait irq softirq steal
		v, _ := strconv.ParseUint(f[i], 10, 64)
		total += v
		if i == 4 || i == 5 {
			idle += v
		}
	}
	return idle, total, nil
}

// netCounters: empfangene/gesendete Bytes aller Schnittstellen außer lo.
func netCounters() (in, out uint64, err error) {
	b, err := os.ReadFile("/proc/net/dev")
	if err != nil {
		return 0, 0, err
	}
	for _, l := range strings.Split(string(b), "\n")[2:] {
		name, rest, ok := strings.Cut(l, ":")
		if !ok || strings.TrimSpace(name) == "lo" {
			continue
		}
		f := strings.Fields(rest)
		if len(f) < 9 {
			continue
		}
		rx, _ := strconv.ParseUint(f[0], 10, 64)
		tx, _ := strconv.ParseUint(f[8], 10, 64)
		in, out = in+rx, out+tx
	}
	return in, out, nil
}

var realFS = map[string]bool{"ext2": true, "ext3": true, "ext4": true, "xfs": true, "btrfs": true, "zfs": true,
	"vfat": true, "exfat": true, "ntfs": true, "ntfs3": true, "fuseblk": true, "f2fs": true, "overlay": false}

// Drives: echte Dateisysteme aus /proc/mounts, je Gerät einmal.
func Drives() ([]Drive, error) {
	b, err := os.ReadFile("/proc/mounts")
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	var out []Drive
	for _, l := range strings.Split(string(b), "\n") {
		f := strings.Fields(l)
		if len(f) < 3 || !realFS[f[2]] || seen[f[0]] {
			continue
		}
		var st syscall.Statfs_t
		if syscall.Statfs(f[1], &st) != nil || st.Blocks == 0 {
			continue
		}
		seen[f[0]] = true
		bs := uint64(st.Bsize)
		out = append(out, Drive{Name: f[1], FS: f[2], Total: st.Blocks * bs, Free: st.Bavail * bs})
	}
	if len(out) == 0 { // z. B. in Containern: wenigstens / anzeigen
		var st syscall.Statfs_t
		if syscall.Statfs("/", &st) == nil {
			out = append(out, Drive{Name: "/", Total: st.Blocks * uint64(st.Bsize), Free: st.Bavail * uint64(st.Bsize)})
		}
	}
	return out, nil
}
