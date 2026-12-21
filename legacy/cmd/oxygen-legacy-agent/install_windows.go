//go:build windows
// +build windows

package main

// Selbstinstallation (Inno Setup 6 läuft nicht mehr auf XP): Programm nach %ProgramFiles%, Autostart
// über HKLM\Run (startet bei jeder Anmeldung in der Sitzung des Benutzers), Firewall-Ausnahme per
// netsh (XP SP2), Eintrag unter „Software“ zum Entfernen.

import (
	"fmt"
	"io"
	"io/ioutil"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"unsafe"
)

const (
	appName = "remotelyOxygen Legacy"
	runKey  = `HKLM\Software\Microsoft\Windows\CurrentVersion\Run`
	uninKey = `HKLM\Software\Microsoft\Windows\CurrentVersion\Uninstall\remotelyOxygenLegacy`
	exeName = "oxygen-legacy-agent.exe"
)

func programDir() string {
	pf := os.Getenv("ProgramFiles")
	if pf == "" {
		pf = `C:\Program Files`
	}
	return filepath.Join(pf, appName)
}

func isInstalledCopy() bool {
	exe, err := os.Executable()
	return err == nil && strings.EqualFold(filepath.Dir(exe), programDir())
}

func quiet(name string, args ...string) error {
	c := exec.Command(name, args...)
	c.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	return c.Run()
}

func ask(text string) bool {
	r, _, _ := pMessageBoxW.Call(0, uintptr(unsafe.Pointer(u16(text))), uintptr(unsafe.Pointer(u16(appName))), 0x04|0x20) // MB_YESNO|MB_ICONQUESTION
	return r == 6
}

func info(text string) {
	pMessageBoxW.Call(0, uintptr(unsafe.Pointer(u16(text))), uintptr(unsafe.Pointer(u16(appName))), 0x40)
}

func askInstall(data string, port int) int {
	if !ask(fmt.Sprintf("remotelyOxygen Legacy auf diesem Rechner installieren?\n\n"+
		"• Fernsteuerung und Dateitransfer über https://%s:%d/\n"+
		"• Anmeldung nur für Administratoren dieses Rechners\n"+
		"• Firewall-Ausnahme für den Port\n"+
		"• Start bei jeder Anmeldung\n\nVerteilung ohne Rückfragen: %s -install -silent [-port N]", hostname(), port, exeName)) {
		return 1
	}
	return doInstall(data, port, "all", false, "")
}

func hostname() string {
	h, _ := os.Hostname()
	return h
}

func stopOthers() {
	quiet("taskkill", "/F", "/IM", exeName, "/FI", "PID ne "+strconv.Itoa(os.Getpid()))
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	tmp := dst + ".neu"
	out, err := os.Create(tmp)
	if err != nil {
		return err
	}
	if _, err = io.Copy(out, in); err == nil {
		err = out.Close()
	} else {
		out.Close()
	}
	if err != nil {
		os.Remove(tmp)
		return err
	}
	os.Remove(dst)
	return os.Rename(tmp, dst)
}

func doInstall(data string, port int, fw string, silent bool, result string) (code int) {
	fail := func(msg string) int {
		writeResult(result, port, "", msg)
		if !silent {
			showError(msg)
		}
		return 1
	}
	if !isAdmin() {
		return fail("Für die Installation sind Administratorrechte nötig.")
	}
	if port < 1 || port > 65535 || (fw != "all" && fw != "subnet" && fw != "none") {
		return fail("Ungültige Parameter (-port 1–65535, -firewall all|subnet|none).")
	}
	self, err := os.Executable()
	if err != nil {
		return fail(err.Error())
	}
	dir := programDir()
	stopOthers()
	if err := os.MkdirAll(dir, 0755); err != nil {
		return fail("Programmordner: " + err.Error())
	}
	target := filepath.Join(dir, exeName)
	if !strings.EqualFold(self, target) {
		if err := copyFile(self, target); err != nil {
			return fail("Programm kopieren: " + err.Error())
		}
	}
	if err := os.MkdirAll(data, 0700); err != nil {
		return fail("Datenordner: " + err.Error())
	}
	protectDir(data)
	old := loadConfig(data)
	if _, err := os.Stat(filepath.Join(data, "config.json")); err == nil && !portGiven {
		port = old.Port // Neuinstallation ohne -port: Einstellung behalten
	}
	if err := saveConfig(data, config{Port: port}); err != nil {
		return fail("Konfiguration: " + err.Error())
	}
	_, fp, err := ensureCert(data)
	if err != nil {
		return fail("Zertifikat: " + err.Error())
	}
	quiet("reg", "delete", runKey, "/v", helperRun, "/f")
	quiet("reg", "add", runKey, "/v", appName, "/t", "REG_SZ", "/d", `"`+target+`" -run`, "/f")
	for k, v := range map[string]string{"DisplayName": appName, "DisplayVersion": version, "Publisher": "remotelyOxygen",
		"UninstallString": `"` + target + `" -uninstall`, "QuietUninstallString": `"` + target + `" -uninstall -silent`,
		"InstallLocation": dir} {
		quiet("reg", "add", uninKey, "/v", k, "/t", "REG_SZ", "/d", v, "/f")
	}
	quiet("reg", "add", uninKey, "/v", "NoModify", "/t", "REG_DWORD", "/d", "1", "/f")
	quiet("reg", "add", uninKey, "/v", "NoRepair", "/t", "REG_DWORD", "/d", "1", "/f")
	if fw != "none" {
		quiet("netsh", "firewall", "delete", "portopening", "protocol=TCP", "port="+strconv.Itoa(old.Port))
		quiet("netsh", "firewall", "add", "portopening", "protocol=TCP", "port="+strconv.Itoa(port),
			"name="+appName, "mode=ENABLE", "scope="+strings.ToUpper(fw))
	}
	c := exec.Command(target, "-run", "-data", data)
	if err := c.Start(); err != nil {
		return fail("Start: " + err.Error())
	}
	writeResult(result, port, fp, "")
	if !silent {
		info(fmt.Sprintf("remotelyOxygen Legacy ist installiert und läuft.\n\nAdresse: https://%s:%d/\n\n"+
			"Zertifikat (SHA-256) – beim ersten Verbinden vergleichen:\n%s", hostname(), port, fp))
	}
	return 0
}

func writeResult(path string, port int, fp, errText string) {
	if path == "" {
		return
	}
	s := fmt.Sprintf("[remotelyOxygen]\r\nComputer=%s\r\nPort=%d\r\nFingerprint=%s\r\nFehler=%s\r\nLegacy=1\r\n", hostname(), port, fp, errText)
	ioutil.WriteFile(path, []byte(s), 0644)
}

const helperRun = "remotelyOxygen Helfer"

// approve fragt den Benutzer dieses PCs (Standardknopf: Nein).
func approve(origin string) bool {
	text := "Die Weboberfläche\n\n    " + origin + "\n\nmöchte über den Oxygen-Helfer auf die Dateien dieses PCs zugreifen " +
		"(alle Laufwerke, mit Ihren Rechten).\n\nNur zulassen, wenn Sie das gerade selbst im Dateitransfer angefordert haben."
	r, _, _ := pMessageBoxW.Call(0, uintptr(unsafe.Pointer(u16(text))), uintptr(unsafe.Pointer(u16("remotelyOxygen-Helfer"))),
		0x04|0x30|0x100|0x40000|0x10000) // MB_YESNO|MB_ICONWARNING|MB_DEFBUTTON2|MB_TOPMOST|MB_SETFOREGROUND
	return r == 6
}

// doInstallHelper: Programm kopieren und den Helfer bei jeder Anmeldung starten (ohne Agent).
func doInstallHelper(silent bool) int {
	fail := func(msg string) int {
		if !silent {
			showError(msg)
		}
		return 1
	}
	if !isAdmin() {
		return fail("Für die Einrichtung sind Administratorrechte nötig.")
	}
	self, err := os.Executable()
	if err != nil {
		return fail(err.Error())
	}
	dir := programDir()
	if err := os.MkdirAll(dir, 0755); err != nil {
		return fail(err.Error())
	}
	target := filepath.Join(dir, exeName)
	if !strings.EqualFold(self, target) {
		quiet("taskkill", "/F", "/IM", exeName, "/FI", "PID ne "+strconv.Itoa(os.Getpid()))
		if err := copyFile(self, target); err != nil {
			return fail("Programm kopieren: " + err.Error())
		}
	}
	quiet("reg", "add", runKey, "/v", helperRun, "/t", "REG_SZ", "/d", `"`+target+`" -helper`, "/f")
	for k, v := range map[string]string{"DisplayName": appName, "DisplayVersion": version, "Publisher": "remotelyOxygen",
		"UninstallString": `"` + target + `" -uninstall`, "QuietUninstallString": `"` + target + `" -uninstall -silent`, "InstallLocation": dir} {
		quiet("reg", "add", uninKey, "/v", k, "/t", "REG_SZ", "/d", v, "/f")
	}
	exec.Command(target, "-helper").Start()
	if !silent {
		info("Der Oxygen-Helfer ist eingerichtet und startet bei jeder Anmeldung.\n\nIm Dateitransfer der Weboberfläche „Diesen PC verbinden“ wählen.")
	}
	return 0
}

func doUninstall(data string, silent bool) int {
	if !isAdmin() {
		if !silent {
			showError("Zum Entfernen sind Administratorrechte nötig.")
		}
		return 1
	}
	if !silent && !ask("remotelyOxygen Legacy von diesem Rechner entfernen?\n\nKonfiguration und Zertifikat bleiben in\n"+data) {
		return 1
	}
	stopOthers()
	cfg := loadConfig(data)
	quiet("reg", "delete", runKey, "/v", appName, "/f")
	quiet("reg", "delete", runKey, "/v", helperRun, "/f")
	quiet("reg", "delete", uninKey, "/f")
	quiet("netsh", "firewall", "delete", "portopening", "protocol=TCP", "port="+strconv.Itoa(cfg.Port))
	// Das laufende Programm kann sich nicht selbst löschen: kurz warten, dann den Ordner entfernen
	c := exec.Command("cmd", "/c", "ping -n 3 127.0.0.1 >nul & rd /s /q \""+programDir()+"\"")
	c.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	c.Start()
	if !silent {
		info("remotelyOxygen Legacy wurde entfernt.")
	}
	return 0
}
