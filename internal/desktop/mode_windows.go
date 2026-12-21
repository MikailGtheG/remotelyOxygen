//go:build windows && (amd64 || arm64)

package desktop

import (
	"fmt"
	"syscall"
	"unsafe"
)

// Auflösung des Hauptbildschirms vorübergehend ändern, wie die RA-Fernsteuerung.
// ChangeDisplaySettingsExW ohne CDS_UPDATEREGISTRY ändert nur die laufende Sitzung; mit lpDevMode = NULL
// stellt Windows die in den Anzeigeeinstellungen gespeicherte Auflösung wieder her.

var (
	procEnumDisplaySettingsW    = user32.NewProc("EnumDisplaySettingsW")
	procChangeDisplaySettingsEx = user32.NewProc("ChangeDisplaySettingsExW")
)

// devMode entspricht DEVMODEW (Bildschirm-Variante der Union), 220 Bytes.
type devMode struct {
	DeviceName       [32]uint16
	SpecVersion      uint16
	DriverVersion    uint16
	Size             uint16
	DriverExtra      uint16
	Fields           uint32
	PositionX        int32
	PositionY        int32
	Orientation      uint32
	FixedOutput      uint32
	Color            int16
	Duplex           int16
	YResolution      int16
	TTOption         int16
	Collate          int16
	FormName         [32]uint16
	LogPixels        uint16
	BitsPerPel       uint32
	PelsWidth        uint32
	PelsHeight       uint32
	DisplayFlags     uint32
	DisplayFrequency uint32
	ICMMethod        uint32
	ICMIntent        uint32
	MediaType        uint32
	DitherType       uint32
	Reserved1        uint32
	Reserved2        uint32
	PanningWidth     uint32
	PanningHeight    uint32
}

// Kompilierzeitprüfung: Größe muss exakt sizeof(DEVMODEW) sein.
var _ [220 - unsafe.Sizeof(devMode{})]byte
var _ [unsafe.Sizeof(devMode{}) - 220]byte

const (
	enumCurrentSettings = 0xFFFFFFFF
	dmBitsPerPel        = 0x00040000
	dmPelsWidth         = 0x00080000
	dmPelsHeight        = 0x00100000
	dmDisplayFrequency  = 0x00400000
	cdsTest             = 0x00000002
	dispChangeSuccess   = 0
)

type displayMode struct {
	*winDesktop
	device *uint16
}

// Display liefert nur aktuell von Windows aufgezählte Anzeigen.
func (d *winDesktop) Display(name string) Moder {
	for _, m := range d.Monitors() {
		if m.Device == name && name != "" {
			ptr, err := syscall.UTF16PtrFromString(name)
			if err == nil {
				return &displayMode{d, ptr}
			}
		}
	}
	return nil
}

func (d *winDesktop) Modes() (Mode, []Mode, error) {
	return (&displayMode{d, nil}).Modes()
}

func (d *winDesktop) SetMode(m Mode) error {
	return (&displayMode{d, nil}).SetMode(m)
}

func (d *winDesktop) RestoreMode() error {
	return (&displayMode{d, nil}).RestoreMode()
}

func (d *displayMode) enumMode(i uint32) (devMode, bool) {
	var dm devMode
	dm.Size = uint16(unsafe.Sizeof(dm))
	r, _, _ := procEnumDisplaySettingsW.Call(uintptr(unsafe.Pointer(d.device)), uintptr(i), uintptr(unsafe.Pointer(&dm)))
	return dm, r != 0
}

func (d *displayMode) Modes() (Mode, []Mode, error) {
	cur, ok := d.enumMode(enumCurrentSettings)
	if !ok {
		return Mode{}, nil, fmt.Errorf("aktuelle Auflösung nicht lesbar")
	}
	var all []Mode
	for i := uint32(0); i < 4096; i++ {
		dm, ok := d.enumMode(i)
		if !ok {
			break
		}
		// Nur Modi mit der aktuellen Farbtiefe, sonst wechselt Windows ggf. in einen 16-Bit-Modus
		if dm.BitsPerPel == cur.BitsPerPel {
			all = append(all, Mode{W: int(dm.PelsWidth), H: int(dm.PelsHeight), Hz: int(dm.DisplayFrequency)})
		}
	}
	return Mode{W: int(cur.PelsWidth), H: int(cur.PelsHeight), Hz: int(cur.DisplayFrequency)}, all, nil
}

func (d *displayMode) SetMode(m Mode) error {
	cur, ok := d.enumMode(enumCurrentSettings)
	if !ok {
		return fmt.Errorf("aktuelle Auflösung nicht lesbar")
	}
	dm := cur
	dm.PelsWidth, dm.PelsHeight = uint32(m.W), uint32(m.H)
	dm.Fields = dmPelsWidth | dmPelsHeight | dmBitsPerPel
	if m.Hz > 0 {
		dm.DisplayFrequency = uint32(m.Hz)
		dm.Fields |= dmDisplayFrequency
	}
	// Erst prüfen, dann umschalten: ein abgelehnter Modus lässt den Bildschirm unverändert
	if r, _, _ := procChangeDisplaySettingsEx.Call(uintptr(unsafe.Pointer(d.device)), uintptr(unsafe.Pointer(&dm)), 0, cdsTest, 0); int32(r) != dispChangeSuccess {
		return fmt.Errorf("Auflösung %d×%d abgelehnt (Code %d)", m.W, m.H, int32(r))
	}
	if r, _, _ := procChangeDisplaySettingsEx.Call(uintptr(unsafe.Pointer(d.device)), uintptr(unsafe.Pointer(&dm)), 0, 0, 0); int32(r) != dispChangeSuccess {
		return fmt.Errorf("Auflösung %d×%d nicht gesetzt (Code %d)", m.W, m.H, int32(r))
	}
	if actual, ok := d.enumMode(enumCurrentSettings); !ok || int(actual.PelsWidth) != m.W || int(actual.PelsHeight) != m.H {
		_ = d.RestoreMode()
		return fmt.Errorf("Windows hat die angeforderte Auflösung nicht übernommen")
	}
	d.mu.Lock()
	d.geometry()
	d.mu.Unlock()
	return nil
}

func (d *displayMode) RestoreMode() error {
	if r, _, _ := procChangeDisplaySettingsEx.Call(uintptr(unsafe.Pointer(d.device)), 0, 0, 0, 0); int32(r) != dispChangeSuccess {
		return fmt.Errorf("Auflösung nicht wiederhergestellt (Code %d)", int32(r))
	}
	d.mu.Lock()
	d.geometry()
	d.mu.Unlock()
	return nil
}
