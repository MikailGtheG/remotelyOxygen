//go:build windows

package sys

import (
	"errors"
	"fmt"
	"strings"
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
	procGetSystemTimes       = kernel32.NewProc("GetSystemTimes")
	procGetDriveTypeW        = kernel32.NewProc("GetDriveTypeW")
	procGetDiskFreeSpaceExW  = kernel32.NewProc("GetDiskFreeSpaceExW")
	procGetVolumeInfoW       = kernel32.NewProc("GetVolumeInformationW")
	procGetLogicalDrives     = kernel32.NewProc("GetLogicalDrives")
	procWTSGetConsoleSession = kernel32.NewProc("WTSGetActiveConsoleSessionId")

	iphlpapi          = syscall.NewLazyDLL("iphlpapi.dll")
	procGetIfTable2   = iphlpapi.NewProc("GetIfTable2")
	procFreeMibTable  = iphlpapi.NewProc("FreeMibTable")
	wtsapi32          = syscall.NewLazyDLL("wtsapi32.dll")
	procWTSQuerySess  = wtsapi32.NewProc("WTSQuerySessionInformationW")
	procWTSFreeMemory = wtsapi32.NewProc("WTSFreeMemory")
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
		in.CommitTotal, in.CommitFree = m.TotalPageFile, m.AvailPageFile // zugesicherter Speicher
	}
	in.CPUModel = cpuModelOnce()
	in.User = consoleUser()
}

var cpuModelCache string

func cpuModelOnce() string {
	if cpuModelCache != "" {
		return cpuModelCache
	}
	var k syscall.Handle
	path, _ := syscall.UTF16PtrFromString(`HARDWARE\DESCRIPTION\System\CentralProcessor\0`)
	if syscall.RegOpenKeyEx(syscall.HKEY_LOCAL_MACHINE, path, 0, syscall.KEY_READ, &k) != nil {
		return ""
	}
	defer syscall.RegCloseKey(k)
	name, _ := syscall.UTF16PtrFromString("ProcessorNameString")
	var buf [256]uint16
	n := uint32(len(buf) * 2)
	var typ uint32
	if syscall.RegQueryValueEx(k, name, nil, &typ, (*byte)(unsafe.Pointer(&buf[0])), &n) == nil {
		cpuModelCache = strings.TrimSpace(syscall.UTF16ToString(buf[:]))
	}
	return cpuModelCache
}

// consoleUser: DOMÄNE\Benutzer der Konsolensitzung (wie "Interaktiver Benutzer" bei RA).
func consoleUser() string {
	sid, _, _ := procWTSGetConsoleSession.Call()
	if uint32(sid) == 0xFFFFFFFF || procWTSQuerySess.Find() != nil {
		return ""
	}
	q := func(class uintptr) string {
		var p *uint16
		var n uint32
		if r, _, _ := procWTSQuerySess.Call(0, sid, class, uintptr(unsafe.Pointer(&p)), uintptr(unsafe.Pointer(&n))); r == 0 || p == nil {
			return ""
		}
		defer procWTSFreeMemory.Call(uintptr(unsafe.Pointer(p)))
		return syscall.UTF16ToString(unsafe.Slice(p, n/2))
	}
	user := q(5) // WTSUserName
	if user == "" {
		return ""
	}
	if dom := q(7); dom != "" { // WTSDomainName
		return dom + `\` + user
	}
	return user
}

func cpuTimes() (idle, total uint64, err error) {
	var i, k, u syscall.Filetime
	if r, _, e := procGetSystemTimes.Call(uintptr(unsafe.Pointer(&i)), uintptr(unsafe.Pointer(&k)), uintptr(unsafe.Pointer(&u))); r == 0 {
		return 0, 0, e
	}
	ft := func(f syscall.Filetime) uint64 { return uint64(f.HighDateTime)<<32 | uint64(f.LowDateTime) }
	return ft(i), ft(k) + ft(u), nil // Kernel-Zeit enthält die Leerlaufzeit
}

// netCounters summiert die Bytes aller aktiven Hardware-Adapter (GetIfTable2). Filter-Treiber
// (WFP, QoS) und Loopback werden ausgelassen, sonst würde Verkehr doppelt gezählt.
// Offsets in MIB_IF_ROW2 (x64/arm64, Größe 1352 Byte): Type 1128, Flags 1152, OperStatus 1156,
// InOctets 1208, OutOctets 1280.
func netCounters() (in, out uint64, err error) {
	if procGetIfTable2.Find() != nil {
		return 0, 0, procGetIfTable2.Find()
	}
	var tbl unsafe.Pointer
	if r, _, _ := procGetIfTable2.Call(uintptr(unsafe.Pointer(&tbl))); r != 0 || tbl == nil {
		return 0, 0, errors.New("GetIfTable2 fehlgeschlagen")
	}
	defer procFreeMibTable.Call(uintptr(tbl))
	const rowSize, tableOff = 1352, 8
	n := *(*uint32)(tbl)
	for i := uint32(0); i < n && i < 1024; i++ {
		row := unsafe.Add(tbl, tableOff+uintptr(i)*rowSize)
		typ := *(*uint32)(unsafe.Add(row, 1128))
		flags := *(*uint8)(unsafe.Add(row, 1152))
		oper := *(*uint32)(unsafe.Add(row, 1156))
		hardware, filter := flags&0x01 != 0, flags&0x02 != 0
		if typ == 24 || !hardware || filter || oper != 1 { // 24 = Loopback, 1 = IfOperStatusUp
			continue
		}
		in += *(*uint64)(unsafe.Add(row, 1208))
		out += *(*uint64)(unsafe.Add(row, 1280))
	}
	return in, out, nil
}

// Drives: lokale Festplatten und Wechseldatenträger mit Größe und freiem Platz.
func Drives() ([]Drive, error) {
	mask, _, _ := procGetLogicalDrives.Call()
	var out []Drive
	for i := 0; i < 26; i++ {
		if mask&(1<<i) == 0 {
			continue
		}
		root := string(rune('A'+i)) + `:\`
		p, _ := syscall.UTF16PtrFromString(root)
		if t, _, _ := procGetDriveTypeW.Call(uintptr(unsafe.Pointer(p))); t != 2 && t != 3 { // 2 = Wechsel-, 3 = Festplatte
			continue
		}
		var avail, total, free uint64
		if r, _, _ := procGetDiskFreeSpaceExW.Call(uintptr(unsafe.Pointer(p)), uintptr(unsafe.Pointer(&avail)),
			uintptr(unsafe.Pointer(&total)), uintptr(unsafe.Pointer(&free))); r == 0 {
			continue // z. B. leeres Kartenlesegerät
		}
		var fs [32]uint16
		procGetVolumeInfoW.Call(uintptr(unsafe.Pointer(p)), 0, 0, 0, 0, 0, uintptr(unsafe.Pointer(&fs[0])), uintptr(len(fs)))
		out = append(out, Drive{Name: root, FS: syscall.UTF16ToString(fs[:]), Total: total, Free: avail})
	}
	return out, nil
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
