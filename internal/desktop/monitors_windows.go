//go:build windows && (amd64 || arm64)

package desktop

// Monitore des virtuellen Desktops (EnumDisplayMonitors) mit Bezeichnung des Geräts. Virtuelle Monitore
// (Virtual Display Driver, Hardware-ID Root\MttVDD) werden gekennzeichnet, damit der Viewer sie
// unterscheiden kann.

import (
	"sort"
	"strings"
	"sync"
	"syscall"
	"unsafe"
)

var (
	procEnumDisplayMonitors = user32.NewProc("EnumDisplayMonitors")
	procGetMonitorInfoW     = user32.NewProc("GetMonitorInfoW")
	procEnumDisplayDevicesW = user32.NewProc("EnumDisplayDevicesW")
	procSetDisplayConfig    = user32.NewProc("SetDisplayConfig")
)

type rect32 struct{ Left, Top, Right, Bottom int32 }

type monitorInfoEx struct {
	Size    uint32
	Monitor rect32
	Work    rect32
	Flags   uint32
	Device  [32]uint16
}

type displayDevice struct {
	Cb     uint32
	Name   [32]uint16
	String [128]uint16
	State  uint32
	ID     [128]uint16
	Key    [128]uint16
}

func init() {
	if unsafe.Sizeof(monitorInfoEx{}) != 104 || unsafe.Sizeof(displayDevice{}) != 840 {
		panic("unerwartete Strukturgrößen für Monitorinfo")
	}
}

var (
	monMu    sync.Mutex // EnumDisplayMonitors ruft den Rückruf synchron auf; einer gleichzeitig
	monFound []monitorInfoEx
	monCB    = syscall.NewCallback(func(hmon, hdc, rc, lparam uintptr) uintptr {
		mi := monitorInfoEx{Size: uint32(unsafe.Sizeof(monitorInfoEx{}))}
		if r, _, _ := procGetMonitorInfoW.Call(hmon, uintptr(unsafe.Pointer(&mi))); r != 0 && len(monFound) < 64 {
			monFound = append(monFound, mi)
		}
		return 1
	})
)

// adapters: Gerätename (\\.\DISPLAYn) → Adapter und angeschlossener Monitor.
func adapters() map[string][2]displayDevice {
	out := map[string][2]displayDevice{}
	for i := uint32(0); i < 64; i++ {
		ad := displayDevice{Cb: uint32(unsafe.Sizeof(displayDevice{}))}
		if r, _, _ := procEnumDisplayDevicesW.Call(0, uintptr(i), uintptr(unsafe.Pointer(&ad)), 0); r == 0 {
			break
		}
		mon := displayDevice{Cb: uint32(unsafe.Sizeof(displayDevice{}))}
		procEnumDisplayDevicesW.Call(uintptr(unsafe.Pointer(&ad.Name[0])), 0, uintptr(unsafe.Pointer(&mon)), 0)
		out[syscall.UTF16ToString(ad.Name[:])] = [2]displayDevice{ad, mon}
	}
	return out
}

func (d *winDesktop) Monitors() []Monitor {
	monMu.Lock()
	monFound = monFound[:0]
	procEnumDisplayMonitors.Call(0, 0, monCB, 0)
	found := append([]monitorInfoEx(nil), monFound...)
	monMu.Unlock()

	vx, vy := metric(smXVirtualScreen), metric(smYVirtualScreen)
	devs := adapters()
	var list []Monitor
	for _, mi := range found {
		dev := syscall.UTF16ToString(mi.Device[:])
		m := Monitor{
			X: int(mi.Monitor.Left) - vx, Y: int(mi.Monitor.Top) - vy,
			W: int(mi.Monitor.Right - mi.Monitor.Left), H: int(mi.Monitor.Bottom - mi.Monitor.Top),
			Primary: mi.Flags&1 != 0, // MONITORINFOF_PRIMARY
		}
		name := strings.TrimPrefix(dev, `\\.\`)
		if a, ok := devs[dev]; ok {
			adapter := syscall.UTF16ToString(a[0].String[:])
			id := strings.ToLower(syscall.UTF16ToString(a[0].ID[:]))
			m.Virtual = strings.Contains(id, "mttvdd") || strings.Contains(strings.ToLower(adapter), "virtual display")
			if s := syscall.UTF16ToString(a[1].String[:]); s != "" && !strings.HasPrefix(s, "Generic") && !strings.HasPrefix(s, "Generischer") {
				name = s
			} else if adapter != "" {
				name = adapter
			}
		}
		m.Name, m.Device = name, dev
		list = append(list, m)
	}
	// Reihenfolge wie in den Windows-Anzeigeeinstellungen: Hauptbildschirm zuerst, dann von links nach rechts
	sort.SliceStable(list, func(i, j int) bool {
		if list[i].Primary != list[j].Primary {
			return list[i].Primary
		}
		if list[i].X != list[j].X {
			return list[i].X < list[j].X
		}
		return list[i].Y < list[j].Y
	})
	return list
}

// ExtendTopology schaltet die Anzeige auf „Erweitern“. Das löst eine gemerkte Spiegelung mit dem virtuellen
// Monitor. Bei mehreren echten Monitoren geschieht nichts, damit deren Anordnung erhalten bleibt.
func (d *winDesktop) ExtendTopology() {
	physical := 0
	for name, a := range adapters() {
		if strings.Contains(strings.ToLower(syscall.UTF16ToString(a[0].ID[:])), "mttvdd") {
			continue
		}
		ptr, err := syscall.UTF16PtrFromString(name)
		if err != nil {
			continue
		}
		for i := uint32(0); i < 16; i++ {
			mon := displayDevice{Cb: uint32(unsafe.Sizeof(displayDevice{}))}
			if r, _, _ := procEnumDisplayDevicesW.Call(uintptr(unsafe.Pointer(ptr)), uintptr(i), uintptr(unsafe.Pointer(&mon)), 0); r == 0 {
				break
			}
			physical++
		}
	}
	if physical <= 1 {
		procSetDisplayConfig.Call(0, 0, 0, 0, 0x84) // SDC_APPLY | SDC_TOPOLOGY_EXTEND
	}
}

// ExtendVirtual hängt einen noch nicht aktiven MttVDD-Ausgang rechts an den Desktop.
// Keine globale Topologieänderung und keine dauerhafte Änderung der Registrierung.
func (d *winDesktop) ExtendVirtual() {
	for _, a := range adapters() {
		ad := a[0]
		id := strings.ToLower(syscall.UTF16ToString(ad.ID[:]))
		if ad.State&1 != 0 || !strings.Contains(id, "mttvdd") {
			continue
		}
		display := displayMode{d, &ad.Name[0]}
		dm, ok := display.enumMode(0xfffffffe) // ENUM_REGISTRY_SETTINGS
		if !ok || dm.PelsWidth == 0 || dm.PelsHeight == 0 {
			dm, ok = display.enumMode(0)
		}
		if !ok || dm.PelsWidth == 0 || dm.PelsHeight == 0 {
			continue
		}
		dm.PositionX = int32(metric(smXVirtualScreen) + metric(smCXVirtualScreen))
		dm.PositionY = 0
		dm.Fields = 0x20 | dmPelsWidth | dmPelsHeight // DM_POSITION
		if r, _, _ := procChangeDisplaySettingsEx.Call(uintptr(unsafe.Pointer(display.device)), uintptr(unsafe.Pointer(&dm)), 0, cdsTest, 0); int32(r) == dispChangeSuccess {
			procChangeDisplaySettingsEx.Call(uintptr(unsafe.Pointer(display.device)), uintptr(unsafe.Pointer(&dm)), 0, 0, 0)
		}
		return
	}
}
