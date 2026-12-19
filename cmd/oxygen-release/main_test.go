package main

import "testing"

func TestPlatformOf(t *testing.T) {
	for name, want := range map[string]string{
		"oxygen-agent-windows-amd64.exe":      "windows-amd64",
		"oxygen-agent-linux-arm64":            "linux-arm64",
		"oxygen-helper-windows-amd64.exe":     "",
		"oxygen-legacy-agent-windows-386.exe": "",
		"oxygen-agent.service":                "",
		"install.ps1":                         "",
	} {
		if got := platformOf(name); got != want {
			t.Errorf("platformOf(%q) = %q, erwartet %q", name, got, want)
		}
	}
}
