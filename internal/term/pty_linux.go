//go:build linux

package term

import (
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"syscall"
	"unsafe"
)

const (
	tiocsptlck = 0x40045431
	tiocgptn   = 0x80045430
	tiocswinsz = 0x5414
)

func Shells() []Shell {
	var out []Shell
	for _, s := range []Shell{
		{ID: "bash", Name: "Bash", path: "/bin/bash", args: []string{"-l"}},
		{ID: "sh", Name: "sh", path: "/bin/sh", args: []string{"-l"}},
	} {
		if fi, err := os.Stat(s.path); err == nil && !fi.IsDir() {
			out = append(out, s)
		}
	}
	return out
}

type linuxPTY struct {
	m   *os.File
	cmd *exec.Cmd
}

func ioctl(fd, req, arg uintptr) error {
	if _, _, e := syscall.Syscall(syscall.SYS_IOCTL, fd, req, arg); e != 0 {
		return e
	}
	return nil
}

func Start(sh Shell, cols, rows int) (PTY, error) {
	m, err := os.OpenFile("/dev/ptmx", os.O_RDWR|syscall.O_NOCTTY|syscall.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	var unlock int32
	var n uint32
	if err := ioctl(m.Fd(), tiocsptlck, uintptr(unsafe.Pointer(&unlock))); err != nil {
		m.Close()
		return nil, fmt.Errorf("unlockpt: %w", err)
	}
	if err := ioctl(m.Fd(), tiocgptn, uintptr(unsafe.Pointer(&n))); err != nil {
		m.Close()
		return nil, fmt.Errorf("ptsname: %w", err)
	}
	s, err := os.OpenFile("/dev/pts/"+strconv.Itoa(int(n)), os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		m.Close()
		return nil, err
	}
	defer s.Close() // das Kind hat eigene Kopien
	p := &linuxPTY{m: m}
	_ = p.Resize(cols, rows)

	cmd := exec.Command(sh.path, sh.args...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = s, s, s
	cmd.Env = append(os.Environ(), "TERM=xterm-256color", "COLORTERM=truecolor")
	if home, err := os.UserHomeDir(); err == nil {
		cmd.Dir = home
	}
	// eigene Sitzung, PTY als steuerndes Terminal (Strg+C, Jobsteuerung)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true, Ctty: 0}
	if err := cmd.Start(); err != nil {
		m.Close()
		return nil, err
	}
	p.cmd = cmd
	return p, nil
}

func (p *linuxPTY) Read(b []byte) (int, error)  { return p.m.Read(b) }
func (p *linuxPTY) Write(b []byte) (int, error) { return p.m.Write(b) }

func (p *linuxPTY) Resize(cols, rows int) error {
	ws := struct{ Row, Col, X, Y uint16 }{uint16(rows), uint16(cols), 0, 0}
	return ioctl(p.m.Fd(), tiocswinsz, uintptr(unsafe.Pointer(&ws)))
}

func (p *linuxPTY) Close() error {
	if p.cmd != nil && p.cmd.Process != nil {
		// ganze Prozessgruppe der Sitzung beenden (Kinder der Shell eingeschlossen)
		_ = syscall.Kill(-p.cmd.Process.Pid, syscall.SIGHUP)
		_ = p.cmd.Process.Kill() // Wait() in Serve sammelt den Prozess ein
	}
	return p.m.Close()
}

func (p *linuxPTY) Wait() error { return p.cmd.Wait() }
