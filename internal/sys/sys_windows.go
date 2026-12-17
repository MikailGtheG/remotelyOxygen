//go:build windows

package sys

import (
	"fmt"
	"syscall"
	"time"
	"unsafe"
)

var (
	kernel32                 = syscall.NewLazyDLL("kernel32.dll")
	ntdll                    = syscall.NewLazyDLL("ntdll.dll")
	procGetTickCount64       = kernel32.NewProc("GetTickCount64")
	procGlobalMemoryStatusEx = kernel32.NewProc("GlobalMemoryStatusEx")
	procK32GetProcessMemInfo = kernel32.NewProc("K32GetProcessMemoryInfo")
	procRtlGetVersion        = ntdll.NewProc("RtlGetVersion")
)

const (
	processQueryLimitedInformation = 0x1000
	processTerminate               = 0x0001
)

type memoryStatusEx struct {
	Length               uint32
	MemoryLoad           uint32
	TotalPhys, AvailPhys uint64
	TotalPageFile        uint64
	AvailPageFile        uint64
	TotalVirtual         uint64
	AvailVirtual         uint64
	AvailExtendedVirtual uint64
}

type osVersionInfo struct {
	Size                          uint32
	Major, Minor, Build, Platform uint32
	CSDVersion                    [128]uint16
}

type processMemoryCounters struct {
	Cb                         uint32
	PageFaultCount             uint32
	PeakWorkingSetSize         uintptr
	WorkingSetSize             uintptr
	QuotaPeakPagedPoolUsage    uintptr
	QuotaPagedPoolUsage        uintptr
	QuotaPeakNonPagedPoolUsage uintptr
	QuotaNonPagedPoolUsage     uintptr
	PagefileUsage              uintptr
	PeakPagefileUsage          uintptr
}

func platformInfo(in *Info) {
	v := osVersionInfo{Size: uint32(unsafe.Sizeof(osVersionInfo{}))}
	procRtlGetVersion.Call(uintptr(unsafe.Pointer(&v)))
	name := "Windows 10"
	if v.Build >= 22000 {
		name = "Windows 11"
	}
	in.OS = fmt.Sprintf("%s (Build %d)", name, v.Build)
	if t, _, _ := procGetTickCount64.Call(); t != 0 {
		in.Uptime = time.Duration(t) * time.Millisecond
	}
	m := memoryStatusEx{Length: uint32(unsafe.Sizeof(memoryStatusEx{}))}
	if r, _, _ := procGlobalMemoryStatusEx.Call(uintptr(unsafe.Pointer(&m))); r != 0 {
		in.MemTotal, in.MemFree = m.TotalPhys, m.AvailPhys
	}
}

func filetimeSeconds(ft syscall.Filetime) float64 {
	return float64(uint64(ft.HighDateTime)<<32|uint64(ft.LowDateTime)) / 1e7
}

func List() ([]Proc, error) {
	snap, err := syscall.CreateToolhelp32Snapshot(syscall.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return nil, err
	}
	defer syscall.CloseHandle(snap)
	var e syscall.ProcessEntry32
	e.Size = uint32(unsafe.Sizeof(e))
	var out []Proc
	for err = syscall.Process32First(snap, &e); err == nil; err = syscall.Process32Next(snap, &e) {
		p := Proc{PID: int(e.ProcessID), PPID: int(e.ParentProcessID), Name: syscall.UTF16ToString(e.ExeFile[:])}
		if h, err := syscall.OpenProcess(processQueryLimitedInformation, false, e.ProcessID); err == nil {
			mc := processMemoryCounters{Cb: uint32(unsafe.Sizeof(processMemoryCounters{}))}
			if r, _, _ := procK32GetProcessMemInfo.Call(uintptr(h), uintptr(unsafe.Pointer(&mc)), uintptr(mc.Cb)); r != 0 {
				p.Mem = uint64(mc.WorkingSetSize)
			}
			var c, x, k, u syscall.Filetime
			if syscall.GetProcessTimes(h, &c, &x, &k, &u) == nil {
				p.CPUTime = filetimeSeconds(k) + filetimeSeconds(u)
			}
			syscall.CloseHandle(h)
		}
		out = append(out, p)
	}
	return out, nil
}

func kill(pid int, _ bool) error {
	h, err := syscall.OpenProcess(processTerminate, false, uint32(pid))
	if err != nil {
		return err
	}
	defer syscall.CloseHandle(h)
	return syscall.TerminateProcess(h, 1)
}
