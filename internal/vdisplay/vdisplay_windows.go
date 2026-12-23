//go:build windows && (amd64 || arm64)

package vdisplay

import (
	"errors"
	"fmt"
	"strings"
	"syscall"
	"unsafe"
)

var (
	setupapi = syscall.NewLazyDLL("setupapi.dll")
	newdev   = syscall.NewLazyDLL("newdev.dll")
	cfgmgr   = syscall.NewLazyDLL("cfgmgr32.dll")

	procGetClassDevs       = setupapi.NewProc("SetupDiGetClassDevsW")
	procEnumDeviceInfo     = setupapi.NewProc("SetupDiEnumDeviceInfo")
	procGetDeviceProperty  = setupapi.NewProc("SetupDiGetDeviceRegistryPropertyW")
	procSetDeviceProperty  = setupapi.NewProc("SetupDiSetDeviceRegistryPropertyW")
	procDestroyList        = setupapi.NewProc("SetupDiDestroyDeviceInfoList")
	procSetClassParams     = setupapi.NewProc("SetupDiSetClassInstallParamsW")
	procCallClassInstaller = setupapi.NewProc("SetupDiCallClassInstaller")
	procGetINFClass        = setupapi.NewProc("SetupDiGetINFClassW")
	procCreateInfoList     = setupapi.NewProc("SetupDiCreateDeviceInfoList")
	procCreateDeviceInfo   = setupapi.NewProc("SetupDiCreateDeviceInfoW")
	procUpdateDriverForPnP = newdev.NewProc("UpdateDriverForPlugAndPlayDevicesW")
	procGetDevNodeStatus   = cfgmgr.NewProc("CM_Get_DevNode_Status")
	invalidHandle          = ^uintptr(0)
	errNoDevice            = errors.New("Gerät nicht gefunden")
)

const (
	digcfAllClasses   = 0x4
	spdrpHardwareID   = 0x1
	difRemove         = 0x5
	difPropertyChange = 0x12
	difRegisterDevice = 0x19
	dicsEnable        = 1
	dicsDisable       = 2
	dicsPropChange    = 3
	dicsFlagGlobal    = 1
	dicdGenerateID    = 1
	installFlagForce  = 1
	dnHasProblem      = 0x400
	dnStarted         = 0x8
)

type devInfoData struct {
	Size     uint32
	Class    [16]byte
	DevInst  uint32
	Reserved uintptr
}

type classInstallHeader struct {
	Size     uint32
	Function uint32
}

type propChangeParams struct {
	Header    classInstallHeader
	State     uint32
	Scope     uint32
	HwProfile uint32
}

type removeParams struct {
	Header    classInstallHeader
	Scope     uint32
	HwProfile uint32
}

func init() {
	if unsafe.Sizeof(devInfoData{}) != 32 || unsafe.Sizeof(propChangeParams{}) != 20 || unsafe.Sizeof(removeParams{}) != 16 {
		panic("unerwartete Strukturgrößen für SetupAPI")
	}
}

func lastErr(err error, what string) error {
	if e, ok := err.(syscall.Errno); ok && e != 0 {
		return fmt.Errorf("%s: %w", what, e)
	}
	return errors.New(what + " fehlgeschlagen")
}

// withDevice ruft f für jedes Gerät mit unserer Hardware-ID auf (auch deaktivierte).
func withDevice(f func(h uintptr, d *devInfoData) error) error {
	h, _, err := procGetClassDevs.Call(0, 0, 0, digcfAllClasses)
	if h == invalidHandle {
		return lastErr(err, "SetupDiGetClassDevs")
	}
	defer procDestroyList.Call(h)
	found := false
	for i := uint32(0); i < 4096; i++ {
		d := devInfoData{Size: uint32(unsafe.Sizeof(devInfoData{}))}
		if r, _, _ := procEnumDeviceInfo.Call(h, uintptr(i), uintptr(unsafe.Pointer(&d))); r == 0 {
			break
		}
		var buf [512]uint16
		var typ, need uint32
		r, _, _ := procGetDeviceProperty.Call(h, uintptr(unsafe.Pointer(&d)), spdrpHardwareID,
			uintptr(unsafe.Pointer(&typ)), uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)*2), uintptr(unsafe.Pointer(&need)))
		if r == 0 || !hasID(buf[:]) {
			continue
		}
		found = true
		if err := f(h, &d); err != nil {
			return err
		}
	}
	if !found {
		return errNoDevice
	}
	return nil
}

// hasID prüft eine REG_MULTI_SZ-Liste auf unsere Hardware-ID.
func hasID(ms []uint16) bool {
	for start := 0; start < len(ms) && ms[start] != 0; {
		end := start
		for end < len(ms) && ms[end] != 0 {
			end++
		}
		if strings.EqualFold(syscall.UTF16ToString(ms[start:end]), HardwareID) {
			return true
		}
		start = end + 1
	}
	return false
}

// Query liefert, ob das Gerät existiert und aktiv ist.
func Query() State {
	var st State
	_ = withDevice(func(h uintptr, d *devInfoData) error {
		st.Installed = true
		var status, problem uint32
		if r, _, _ := procGetDevNodeStatus.Call(uintptr(unsafe.Pointer(&status)), uintptr(unsafe.Pointer(&problem)), uintptr(d.DevInst), 0); r == 0 {
			if status&dnStarted != 0 && status&dnHasProblem == 0 && problem == 0 {
				st.Enabled = true
			} else if status&dnHasProblem != 0 {
				st.Problem = problem
			}
		}
		return nil
	})
	return st
}

// SetEnabled aktiviert oder deaktiviert das Gerät (dauerhaft, für alle Hardwareprofile).
func SetEnabled(on bool) error {
	state := uint32(dicsDisable)
	if on {
		state = dicsEnable
		// Eingeschaltet, aber mit Fehler stehen geblieben: Einschalten ändert nichts, das Gerät braucht einen Neustart
		if st := Query(); st.Problem != 0 && st.Problem != ProbDisabled {
			state = dicsPropChange
		}
	}
	err := withDevice(func(h uintptr, d *devInfoData) error {
		p := propChangeParams{Header: classInstallHeader{Size: uint32(unsafe.Sizeof(classInstallHeader{})), Function: difPropertyChange},
			State: state, Scope: dicsFlagGlobal}
		if r, _, err := procSetClassParams.Call(h, uintptr(unsafe.Pointer(d)), uintptr(unsafe.Pointer(&p)), unsafe.Sizeof(p)); r == 0 {
			return lastErr(err, "SetupDiSetClassInstallParams")
		}
		if r, _, err := procCallClassInstaller.Call(difPropertyChange, h, uintptr(unsafe.Pointer(d))); r == 0 {
			return lastErr(err, "Virtuellen Monitor umschalten (Administratorrechte nötig)")
		}
		return nil
	})
	if errors.Is(err, errNoDevice) {
		return ErrNotInstalled
	}
	return err
}

// Install legt das Root-Gerät an und installiert den Treiber aus inf (wie devcon install).
// Ein bereits vorhandenes Gerät wird nur aktualisiert.
func Install(inf string) error {
	infW, err := syscall.UTF16PtrFromString(inf)
	if err != nil {
		return err
	}
	idW, _ := syscall.UTF16PtrFromString(HardwareID)
	if Query().Installed {
		return updateDriver(infW, idW)
	}
	var guid [16]byte
	var class [64]uint16
	if r, _, err := procGetINFClass.Call(uintptr(unsafe.Pointer(infW)), uintptr(unsafe.Pointer(&guid)),
		uintptr(unsafe.Pointer(&class[0])), uintptr(len(class)), 0); r == 0 {
		return lastErr(err, "SetupDiGetINFClass")
	}
	h, _, err := procCreateInfoList.Call(uintptr(unsafe.Pointer(&guid)), 0)
	if h == invalidHandle {
		return lastErr(err, "SetupDiCreateDeviceInfoList")
	}
	defer procDestroyList.Call(h)
	d := devInfoData{Size: uint32(unsafe.Sizeof(devInfoData{}))}
	if r, _, err := procCreateDeviceInfo.Call(h, uintptr(unsafe.Pointer(&class[0])), uintptr(unsafe.Pointer(&guid)), 0, 0,
		dicdGenerateID, uintptr(unsafe.Pointer(&d))); r == 0 {
		return lastErr(err, "SetupDiCreateDeviceInfo")
	}
	ids := append(syscall.StringToUTF16(HardwareID), 0) // REG_MULTI_SZ: doppelt nullterminiert
	if r, _, err := procSetDeviceProperty.Call(h, uintptr(unsafe.Pointer(&d)), spdrpHardwareID,
		uintptr(unsafe.Pointer(&ids[0])), uintptr(len(ids)*2)); r == 0 {
		return lastErr(err, "SetupDiSetDeviceRegistryProperty")
	}
	if r, _, err := procCallClassInstaller.Call(difRegisterDevice, h, uintptr(unsafe.Pointer(&d))); r == 0 {
		return lastErr(err, "Gerät registrieren")
	}
	if err := updateDriver(infW, idW); err != nil {
		removeOne(h, &d) // kein halb installiertes Gerät zurücklassen
		return err
	}
	return nil
}

func updateDriver(infW, idW *uint16) error {
	var reboot int32
	if r, _, err := procUpdateDriverForPnP.Call(0, uintptr(unsafe.Pointer(idW)), uintptr(unsafe.Pointer(infW)),
		installFlagForce, uintptr(unsafe.Pointer(&reboot))); r == 0 {
		return lastErr(err, "Treiber installieren")
	}
	return nil
}

func removeOne(h uintptr, d *devInfoData) error {
	p := removeParams{Header: classInstallHeader{Size: uint32(unsafe.Sizeof(classInstallHeader{})), Function: difRemove}, Scope: dicsFlagGlobal}
	if r, _, err := procSetClassParams.Call(h, uintptr(unsafe.Pointer(d)), uintptr(unsafe.Pointer(&p)), unsafe.Sizeof(p)); r == 0 {
		return lastErr(err, "SetupDiSetClassInstallParams")
	}
	if r, _, err := procCallClassInstaller.Call(difRemove, h, uintptr(unsafe.Pointer(d))); r == 0 {
		return lastErr(err, "Gerät entfernen")
	}
	return nil
}

// Remove entfernt alle Geräte mit unserer Hardware-ID (den Treiber im Treiberspeicher entfernt das Setup).
func Remove() error {
	err := withDevice(removeOne)
	if errors.Is(err, errNoDevice) {
		return nil
	}
	return err
}
