//go:build windows

package admin

import (
	"errors"
	"syscall"
	"time"
	"unsafe"
)

var (
	advapi32                  = syscall.NewLazyDLL("advapi32.dll")
	procOpenSCManagerW        = advapi32.NewProc("OpenSCManagerW")
	procOpenServiceW          = advapi32.NewProc("OpenServiceW")
	procCloseServiceHandle    = advapi32.NewProc("CloseServiceHandle")
	procEnumServicesStatusExW = advapi32.NewProc("EnumServicesStatusExW")
	procQueryServiceConfigW   = advapi32.NewProc("QueryServiceConfigW")
	procQueryServiceConfig2W  = advapi32.NewProc("QueryServiceConfig2W")
	procStartServiceW         = advapi32.NewProc("StartServiceW")
	procControlService        = advapi32.NewProc("ControlService")
	procQueryServiceStatus    = advapi32.NewProc("QueryServiceStatus")
	procChangeServiceConfigW  = advapi32.NewProc("ChangeServiceConfigW")
)

const (
	scManagerConnect        = 0x0001
	scManagerEnumerate      = 0x0004
	serviceQueryConfig      = 0x0001
	serviceChangeConfig     = 0x0002
	serviceQueryStatus      = 0x0004
	serviceStart            = 0x0010
	serviceStop             = 0x0020
	serviceWin32            = 0x30
	serviceDriver           = 0x0B
	serviceStateAll         = 3
	errMoreData             = 234
	errInsufficientBuffer   = 122
	serviceNoChange         = 0xFFFFFFFF
	serviceControlStop      = 1
	serviceConfigDescriptin = 1
)

type serviceStatusProcess struct {
	ServiceType, CurrentState, ControlsAccepted, Win32ExitCode, ServiceSpecificExitCode, CheckPoint, WaitHint, ProcessID, ServiceFlags uint32
}

type enumServiceStatusProcess struct {
	ServiceName *uint16
	DisplayName *uint16
	Status      serviceStatusProcess
}

type queryServiceConfig struct {
	ServiceType, StartType, ErrorControl uint32
	BinaryPathName, LoadOrderGroup       *uint16
	TagID                                uint32
	Dependencies, ServiceStartName       *uint16
	DisplayName                          *uint16
}

type serviceStatus struct {
	ServiceType, CurrentState, ControlsAccepted, Win32ExitCode, ServiceSpecificExitCode, CheckPoint, WaitHint uint32
}

var svcStates = map[uint32]string{1: "stopped", 2: "starting", 3: "stopping", 4: "running", 5: "starting", 6: "stopping", 7: "paused"}
var svcStarts = map[uint32]string{0: "boot", 1: "system", 2: "auto", 3: "manual", 4: "disabled"}

func u16(p *uint16) string {
	if p == nil {
		return ""
	}
	return syscall.UTF16ToString(unsafe.Slice(p, 32768))
}

func openSCM(access uintptr) (uintptr, error) {
	h, _, e := procOpenSCManagerW.Call(0, 0, access)
	if h == 0 {
		return 0, e
	}
	return h, nil
}

func closeSvc(h uintptr) { procCloseServiceHandle.Call(h) }

func (winSys) Services(drivers bool) ([]Service, error) {
	scm, err := openSCM(scManagerConnect | scManagerEnumerate)
	if err != nil {
		return nil, err
	}
	defer closeSvc(scm)
	typ := uintptr(serviceWin32)
	if drivers {
		typ = serviceDriver
	}
	var buf []uint64 // 8-Byte-ausgerichtet
	var needed, count, resume uint32
	var out []Service
	for {
		var p uintptr
		if len(buf) > 0 {
			p = uintptr(unsafe.Pointer(&buf[0]))
		}
		r, _, e := procEnumServicesStatusExW.Call(scm, 0, typ, serviceStateAll, p, uintptr(len(buf)*8),
			uintptr(unsafe.Pointer(&needed)), uintptr(unsafe.Pointer(&count)), uintptr(unsafe.Pointer(&resume)), 0)
		if r == 0 && e != syscall.Errno(errMoreData) {
			return nil, e
		}
		if count > 0 && len(buf) > 0 {
			items := unsafe.Slice((*enumServiceStatusProcess)(unsafe.Pointer(&buf[0])), count)
			for _, it := range items {
				s := Service{Name: u16(it.ServiceName), Display: u16(it.DisplayName), State: svcStates[it.Status.CurrentState], PID: int(it.Status.ProcessID)}
				out = append(out, s)
			}
		}
		if r != 0 {
			break
		}
		buf = make([]uint64, needed/8+1)
		count = 0
	}
	for i := range out {
		configOf(scm, &out[i])
	}
	return out, nil
}

// configOf ergänzt Starttyp, Pfad, Konto und Beschreibung.
func configOf(scm uintptr, s *Service) {
	name, _ := syscall.UTF16PtrFromString(s.Name)
	h, _, _ := procOpenServiceW.Call(scm, uintptr(unsafe.Pointer(name)), serviceQueryConfig)
	if h == 0 {
		return
	}
	defer closeSvc(h)
	var needed uint32
	procQueryServiceConfigW.Call(h, 0, 0, uintptr(unsafe.Pointer(&needed)))
	if needed > 0 && needed < 1<<20 {
		buf := make([]uint64, needed/8+1)
		if r, _, _ := procQueryServiceConfigW.Call(h, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)*8), uintptr(unsafe.Pointer(&needed))); r != 0 {
			c := (*queryServiceConfig)(unsafe.Pointer(&buf[0]))
			s.Start, s.Path, s.Account = svcStarts[c.StartType], u16(c.BinaryPathName), u16(c.ServiceStartName)
		}
	}
	needed = 0
	procQueryServiceConfig2W.Call(h, serviceConfigDescriptin, 0, 0, uintptr(unsafe.Pointer(&needed)))
	if needed > 0 && needed < 1<<20 {
		buf := make([]uint64, needed/8+1)
		if r, _, _ := procQueryServiceConfig2W.Call(h, serviceConfigDescriptin, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)*8), uintptr(unsafe.Pointer(&needed))); r != 0 {
			s.Desc = u16(*(**uint16)(unsafe.Pointer(&buf[0])))
		}
	}
}

func (winSys) ServiceAction(name, action string) error {
	if !reServiceName.MatchString(name) {
		return errors.New("ungültiger Dienstname")
	}
	scm, err := openSCM(scManagerConnect)
	if err != nil {
		return err
	}
	defer closeSvc(scm)
	n, _ := syscall.UTF16PtrFromString(name)
	h, _, e := procOpenServiceW.Call(scm, uintptr(unsafe.Pointer(n)), serviceStart|serviceStop|serviceQueryStatus|serviceChangeConfig|serviceQueryConfig)
	if h == 0 {
		return e
	}
	defer closeSvc(h)
	stop := func() error {
		var st serviceStatus
		if r, _, e := procControlService.Call(h, serviceControlStop, uintptr(unsafe.Pointer(&st))); r == 0 && e != syscall.Errno(1062) { // 1062: läuft nicht
			return e
		}
		for i := 0; i < 60; i++ { // bis zu 30 s warten
			if r, _, _ := procQueryServiceStatus.Call(h, uintptr(unsafe.Pointer(&st))); r != 0 && st.CurrentState == 1 {
				return nil
			}
			time.Sleep(500 * time.Millisecond)
		}
		return errors.New("Dienst hält nicht an (Zeitüberschreitung)")
	}
	start := func() error {
		if r, _, e := procStartServiceW.Call(h, 0, 0); r == 0 && e != syscall.Errno(1056) { // 1056: läuft schon
			return e
		}
		return nil
	}
	setStart := func(t uintptr) error {
		if r, _, e := procChangeServiceConfigW.Call(h, serviceNoChange, t, serviceNoChange, 0, 0, 0, 0, 0, 0, 0); r == 0 {
			return e
		}
		return nil
	}
	switch action {
	case "start":
		return start()
	case "stop":
		return stop()
	case "restart":
		if err := stop(); err != nil {
			return err
		}
		return start()
	case "auto":
		return setStart(2)
	case "manual":
		return setStart(3)
	case "disabled":
		return setStart(4)
	}
	return errors.New("unbekannte Aktion")
}
