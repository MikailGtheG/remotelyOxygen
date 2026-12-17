//go:build windows

package files

import "syscall"

var procGetLogicalDrives = syscall.NewLazyDLL("kernel32.dll").NewProc("GetLogicalDrives")

// Roots liefert die lokalen Laufwerke (A:\ … Z:\).
func Roots() []Entry {
	mask, _, _ := procGetLogicalDrives.Call()
	var out []Entry
	for i := 0; i < 26; i++ {
		if mask&(1<<i) != 0 {
			p := string(rune('A'+i)) + `:\`
			out = append(out, Entry{Name: p, Path: p, Dir: true})
		}
	}
	return out
}
