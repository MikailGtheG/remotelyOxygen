//go:build windows && (amd64 || arm64)

package winsession

import "testing"

func TestTrusted(t *testing.T) {
	t.Setenv("ProgramW6432", `C:\Program Files`)
	for exe, want := range map[string]bool{
		`C:\Program Files\remotelyOxygen\oxygen-agent.exe`: true,
		`c:\program files\remotelyOxygen\oxygen-agent.exe`: true,
		`C:\Program Files\..\Users\x\oxygen-agent.exe`:     false,
		`C:\Program Files (x86)\oxygen-agent.exe`:          false,
		`C:\Program FilesX\oxygen-agent.exe`:               false,
		`D:\Tools\oxygen-agent.exe`:                        false,
		`oxygen-agent.exe`:                                 false,
	} {
		if Trusted(exe) != want {
			t.Errorf("%s: %v", exe, !want)
		}
	}
	if IsSystem() {
		t.Skip("Test läuft als SYSTEM")
	}
	if _, err := StartAtSignIn(`D:\Tools\x.exe`); err == nil {
		t.Error("Programm außerhalb von Program Files gestartet")
	}
}
