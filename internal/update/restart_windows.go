//go:build windows

package update

import (
	"log"
	"os"
	"os/exec"
	"strconv"
	"syscall"
	"time"
)

const (
	detachedProcess       = 0x00000008
	createNewProcessGroup = 0x00000200
	createNoWindow        = 0x08000000
	synchronize           = 0x00100000
)

// restart: Eine abgekoppelte Hilfsinstanz (die neue Programmdatei mit -update-restart) wartet, bis dieser
// Prozess beendet ist, und startet dann die geplante Aufgabe neu – so läuft die neue Version wieder unter
// der Aufgabenplanung (mit deren Neustart-bei-Fehler-Einstellungen).
func restart(task string) {
	exe, err := os.Executable()
	if err == nil {
		args := append([]string{"-update-restart", strconv.Itoa(os.Getpid()), "-update-task", task, "--"}, os.Args[1:]...)
		cmd := exec.Command(exe, args...)
		cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: detachedProcess | createNewProcessGroup | createNoWindow, HideWindow: true}
		err = cmd.Start()
	}
	if err != nil {
		log.Printf("Neustart-Hilfe nicht gestartet: %v", err)
	}
	// Exit-Code 1: Falls die Hilfe scheitert, startet die Aufgabenplanung („Bei Fehler neu starten“) die neue Version.
	os.Exit(1)
}

// RestartHelper läuft in der Hilfsinstanz: warten, bis der alte Prozess weg ist, dann Aufgabe starten;
// gibt es keine Aufgabe, den Agenten direkt mit den alten Argumenten starten.
func RestartHelper(pid int, task string, args []string) {
	if h, err := syscall.OpenProcess(synchronize, false, uint32(pid)); err == nil {
		_, _ = syscall.WaitForSingleObject(h, 60*1000)
		syscall.CloseHandle(h)
	}
	time.Sleep(time.Second)
	schtasks := func(action, name string) error {
		run := exec.Command("schtasks.exe", action, "/TN", name)
		run.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: createNoWindow}
		return run.Run()
	}
	if schtasks("/Run", task) == nil {
		// Der integrierte Helfer nutzt dieselbe Programmdatei: ebenfalls auf die neue Fassung bringen.
		// Ohne Helferaufgabe (ältere Installation) schlägt das folgenlos fehl.
		if schtasks("/End", task+"-Helfer") == nil {
			time.Sleep(time.Second)
			_ = schtasks("/Run", task+"-Helfer")
		}
		return
	}
	exe, err := os.Executable()
	if err != nil {
		return
	}
	cmd := exec.Command(exe, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: detachedProcess | createNewProcessGroup | createNoWindow, HideWindow: true}
	_ = cmd.Start()
}
