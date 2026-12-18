//go:build windows

package admin

import (
	"os"
	"strings"
	"time"
)

// ps führt ein festes PowerShell-Skript aus. Werte kommen ausschließlich über Umgebungsvariablen OXY_*
// in das Skript – so kann kein Eingabewert als Befehl ausgeführt werden. Ausgabe: UTF-8.
func ps(script string, timeout time.Duration, vars map[string]string) ([]byte, error) {
	env := os.Environ()
	for k, v := range vars {
		env = append(env, "OXY_"+k+"="+v)
	}
	full := "$ErrorActionPreference='Stop'; $ProgressPreference='SilentlyContinue'; [Console]::OutputEncoding=[Text.Encoding]::UTF8; " + script
	exe := os.Getenv("SystemRoot") + `\System32\WindowsPowerShell\v1.0\powershell.exe`
	if _, err := os.Stat(exe); err != nil {
		exe = "powershell.exe"
	}
	// -EncodedCommand: Skript als UTF-16LE-Base64, unabhängig von Anführungszeichen und Codepage
	return run(timeout, env, exe, "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-EncodedCommand", encodePS(full))
}

func encodePS(s string) string {
	u := make([]byte, 0, len(s)*2)
	for _, r := range s {
		if r > 0xFFFF {
			r = '?'
		}
		u = append(u, byte(r), byte(r>>8))
	}
	return b64(u)
}

func psEsc(s string) string { return strings.ReplaceAll(s, "'", "''") }
