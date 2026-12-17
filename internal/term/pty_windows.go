//go:build windows

package term

// ConPTY (Windows 10 1809+): CreatePseudoConsole + CreateProcess mit STARTUPINFOEX.

import (
	"errors"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"unsafe"
)

var (
	kernel32                              = syscall.NewLazyDLL("kernel32.dll")
	procCreatePseudoConsole               = kernel32.NewProc("CreatePseudoConsole")
	procResizePseudoConsole               = kernel32.NewProc("ResizePseudoConsole")
	procClosePseudoConsole                = kernel32.NewProc("ClosePseudoConsole")
	procInitializeProcThreadAttributeList = kernel32.NewProc("InitializeProcThreadAttributeList")
	procUpdateProcThreadAttribute         = kernel32.NewProc("UpdateProcThreadAttribute")
	procDeleteProcThreadAttributeList     = kernel32.NewProc("DeleteProcThreadAttributeList")
)

const (
	procThreadAttributePseudoconsole = 0x00020016
	extendedStartupinfoPresent       = 0x00080000
	createUnicodeEnvironment         = 0x00000400
)

type startupInfoEx struct {
	syscall.StartupInfo
	AttributeList uintptr
}

func Shells() []Shell {
	root := os.Getenv("SystemRoot")
	if root == "" {
		root = `C:\Windows`
	}
	var out []Shell
	for _, s := range []Shell{
		{ID: "powershell", Name: "PowerShell", path: filepath.Join(root, `System32\WindowsPowerShell\v1.0\powershell.exe`), args: []string{"-NoLogo"}},
		{ID: "cmd", Name: "Eingabeaufforderung", path: filepath.Join(root, `System32\cmd.exe`)},
	} {
		if _, err := os.Stat(s.path); err == nil {
			out = append(out, s)
		}
	}
	return out
}

type conPTY struct {
	hpc     uintptr
	in, out *os.File
	proc    syscall.Handle
	thread  syscall.Handle
	once    sync.Once
}

func coord(cols, rows int) uintptr { return uintptr(uint32(uint16(cols)) | uint32(uint16(rows))<<16) }

func Start(sh Shell, cols, rows int) (PTY, error) {
	if procCreatePseudoConsole.Find() != nil {
		return nil, errors.New("ConPTY nicht verfügbar (Windows 10 1809 oder neuer nötig)")
	}
	var inR, inW, outR, outW syscall.Handle
	if err := syscall.CreatePipe(&inR, &inW, nil, 0); err != nil {
		return nil, err
	}
	if err := syscall.CreatePipe(&outR, &outW, nil, 0); err != nil {
		syscall.CloseHandle(inR)
		syscall.CloseHandle(inW)
		return nil, err
	}
	var hpc uintptr
	hr, _, _ := procCreatePseudoConsole.Call(coord(cols, rows), uintptr(inR), uintptr(outW), 0, uintptr(unsafe.Pointer(&hpc)))
	// Diese Enden gehören jetzt der Pseudokonsole
	syscall.CloseHandle(inR)
	syscall.CloseHandle(outW)
	if hr != 0 {
		syscall.CloseHandle(inW)
		syscall.CloseHandle(outR)
		return nil, errors.New("CreatePseudoConsole fehlgeschlagen")
	}
	p := &conPTY{hpc: hpc, in: os.NewFile(uintptr(inW), "conpty-in"), out: os.NewFile(uintptr(outR), "conpty-out")}

	var size uintptr
	procInitializeProcThreadAttributeList.Call(0, 1, 0, uintptr(unsafe.Pointer(&size)))
	attr := make([]byte, size)
	if r, _, err := procInitializeProcThreadAttributeList.Call(uintptr(unsafe.Pointer(&attr[0])), 1, 0,
		uintptr(unsafe.Pointer(&size))); r == 0 {
		p.Close()
		return nil, err
	}
	defer procDeleteProcThreadAttributeList.Call(uintptr(unsafe.Pointer(&attr[0])))
	if r, _, err := procUpdateProcThreadAttribute.Call(uintptr(unsafe.Pointer(&attr[0])), 0,
		procThreadAttributePseudoconsole, hpc, unsafe.Sizeof(hpc), 0, 0); r == 0 {
		p.Close()
		return nil, err
	}

	si := startupInfoEx{AttributeList: uintptr(unsafe.Pointer(&attr[0]))}
	si.Cb = uint32(unsafe.Sizeof(si))
	cmdline := syscall.EscapeArg(sh.path)
	for _, a := range sh.args {
		cmdline += " " + syscall.EscapeArg(a)
	}
	cl, err := syscall.UTF16PtrFromString(cmdline)
	if err != nil {
		p.Close()
		return nil, err
	}
	var dir *uint16
	if home := os.Getenv("USERPROFILE"); home != "" {
		dir, _ = syscall.UTF16PtrFromString(home)
	}
	var pi syscall.ProcessInformation
	if err := syscall.CreateProcess(nil, cl, nil, nil, false, extendedStartupinfoPresent|createUnicodeEnvironment,
		nil, dir, &si.StartupInfo, &pi); err != nil {
		p.Close()
		return nil, err
	}
	p.proc, p.thread = pi.Process, pi.Thread
	return p, nil
}

func (p *conPTY) Read(b []byte) (int, error)  { return p.out.Read(b) }
func (p *conPTY) Write(b []byte) (int, error) { return p.in.Write(b) }

func (p *conPTY) Resize(cols, rows int) error {
	if hr, _, _ := procResizePseudoConsole.Call(p.hpc, coord(cols, rows)); hr != 0 {
		return errors.New("ResizePseudoConsole fehlgeschlagen")
	}
	return nil
}

func (p *conPTY) Close() error {
	p.once.Do(func() {
		if p.proc != 0 {
			syscall.TerminateProcess(p.proc, 1)
		}
		procClosePseudoConsole.Call(p.hpc) // beendet auch den Lesekanal
		p.in.Close()
		p.out.Close()
		if p.thread != 0 {
			syscall.CloseHandle(p.thread)
		}
		if p.proc != 0 {
			syscall.CloseHandle(p.proc)
		}
	})
	return nil
}

func (p *conPTY) Wait() error {
	_, err := syscall.WaitForSingleObject(p.proc, syscall.INFINITE)
	return err
}
