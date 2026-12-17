//go:build windows

package files

import (
	"os"
	"syscall"
	"time"
	"unsafe"
)

var (
	kernel32                  = syscall.NewLazyDLL("kernel32.dll")
	shell32                   = syscall.NewLazyDLL("shell32.dll")
	ole32                     = syscall.NewLazyDLL("ole32.dll")
	procGetLogicalDrives      = kernel32.NewProc("GetLogicalDrives")
	procGetDriveTypeW         = kernel32.NewProc("GetDriveTypeW")
	procGetDiskFreeSpaceExW   = kernel32.NewProc("GetDiskFreeSpaceExW")
	procGetVolumeInformationW = kernel32.NewProc("GetVolumeInformationW")
	procSetErrorMode          = kernel32.NewProc("SetErrorMode")
	procSHGetKnownFolderPath  = shell32.NewProc("SHGetKnownFolderPath")
	procSHFileOperationW      = shell32.NewProc("SHFileOperationW")
	procCoTaskMemFree         = ole32.NewProc("CoTaskMemFree")
)

var driveKinds = map[uintptr]string{2: "removable", 3: "fixed", 4: "remote", 5: "cdrom", 6: "ramdisk"}

// Roots liefert die Laufwerke (A:\ … Z:\) mit Art, Bezeichnung und Platz. Wechsel- und Netzlaufwerke
// werden nicht abgefragt (kein Warten auf leere Kartenleser oder getrennte Freigaben).
func Roots() []Entry {
	old, _, _ := procSetErrorMode.Call(0x0001 | 0x8000) // SEM_FAILCRITICALERRORS | SEM_NOOPENFILEERRORBOX
	defer procSetErrorMode.Call(old)
	mask, _, _ := procGetLogicalDrives.Call()
	var out []Entry
	for i := 0; i < 26; i++ {
		if mask&(1<<i) == 0 {
			continue
		}
		p := string(rune('A'+i)) + `:\`
		pp, _ := syscall.UTF16PtrFromString(p)
		t, _, _ := procGetDriveTypeW.Call(uintptr(unsafe.Pointer(pp)))
		e := Entry{Name: p, Path: p, Dir: true, Kind: driveKinds[t]}
		if e.Kind == "" {
			e.Kind = "fixed"
		}
		if t == 3 || t == 6 {
			e.Total, e.Free = volumeSpace(p)
			var label [261]uint16
			if r, _, _ := procGetVolumeInformationW.Call(uintptr(unsafe.Pointer(pp)), uintptr(unsafe.Pointer(&label[0])), 261, 0, 0, 0, 0, 0); r != 0 {
				e.Label = syscall.UTF16ToString(label[:])
			}
		}
		out = append(out, e)
	}
	return out
}

func volumeSpace(p string) (total, free uint64) {
	pp, err := syscall.UTF16PtrFromString(p)
	if err != nil {
		return 0, 0
	}
	var avail, tot, totFree uint64
	r, _, _ := procGetDiskFreeSpaceExW.Call(uintptr(unsafe.Pointer(pp)), uintptr(unsafe.Pointer(&avail)), uintptr(unsafe.Pointer(&tot)), uintptr(unsafe.Pointer(&totFree)))
	if r == 0 {
		return 0, 0
	}
	return tot, avail
}

type guid struct {
	d1     uint32
	d2, d3 uint16
	d4     [8]byte
}

var (
	folderDesktop   = guid{0xB4BFCC3A, 0xDB2C, 0x424C, [8]byte{0xB0, 0x29, 0x7F, 0xE9, 0x9A, 0x87, 0xC6, 0x41}}
	folderDocuments = guid{0xFDD39AD0, 0x238F, 0x46AF, [8]byte{0xAD, 0xB4, 0x6C, 0x85, 0x48, 0x03, 0x69, 0xC7}}
	folderDownloads = guid{0x374DE290, 0x123F, 0x4565, [8]byte{0x91, 0x64, 0x39, 0xC4, 0x92, 0x5E, 0x46, 0x7B}}
	folderProfile   = guid{0x5E6C858F, 0x0E22, 0x4760, [8]byte{0x9A, 0xFE, 0xEA, 0x33, 0x17, 0xB6, 0x71, 0x73}}
)

func knownFolder(id *guid) string {
	var p *uint16
	if r, _, _ := procSHGetKnownFolderPath.Call(uintptr(unsafe.Pointer(id)), 0, 0, uintptr(unsafe.Pointer(&p))); r != 0 || p == nil {
		return ""
	}
	defer procCoTaskMemFree.Call(uintptr(unsafe.Pointer(p)))
	return syscall.UTF16ToString(unsafe.Slice(p, 32768))
}

// Places: Desktop, Dokumente, Downloads und Benutzerordner des Benutzers, unter dem der Agent läuft
// (die geplante Aufgabe startet ihn beim Anmelden als dieser Benutzer – auch bei OneDrive-Umleitung).
func Places() []Entry {
	out := []Entry{}
	for _, f := range []struct {
		id         *guid
		name, kind string
	}{{&folderDesktop, "Desktop", "desktop"}, {&folderDocuments, "Dokumente", "documents"},
		{&folderDownloads, "Downloads", "downloads"}, {&folderProfile, "Benutzerordner", "home"}} {
		if p := knownFolder(f.id); p != "" && len(p) < 32000 {
			out = append(out, Entry{Name: f.name, Path: p, Dir: true, Kind: f.kind})
		}
	}
	return out
}

const (
	attrReadOnly = 0x1
	attrHidden   = 0x2
	attrSystem   = 0x4
	attrArchive  = 0x20
)

func fillAttrs(e *Entry, fi os.FileInfo) {
	if d, ok := fi.Sys().(*syscall.Win32FileAttributeData); ok {
		a := d.FileAttributes
		e.ReadOnly, e.Hidden, e.System, e.Archive = a&attrReadOnly != 0, a&attrHidden != 0, a&attrSystem != 0, a&attrArchive != 0
	}
}

func fileTimes(fi os.FileInfo) (created, accessed *time.Time) {
	if d, ok := fi.Sys().(*syscall.Win32FileAttributeData); ok {
		c := time.Unix(0, d.CreationTime.Nanoseconds())
		a := time.Unix(0, d.LastAccessTime.Nanoseconds())
		return &c, &a
	}
	return nil, nil
}

func setAttrs(p string, req AttrReq) error {
	pp, err := syscall.UTF16PtrFromString(p)
	if err != nil {
		return err
	}
	a, err := syscall.GetFileAttributes(pp)
	if err != nil {
		return err
	}
	set := func(b *bool, bit uint32) {
		if b != nil {
			if *b {
				a |= bit
			} else {
				a &^= bit
			}
		}
	}
	set(req.ReadOnly, attrReadOnly)
	set(req.Hidden, attrHidden)
	set(req.System, attrSystem)
	set(req.Archive, attrArchive)
	return syscall.SetFileAttributes(pp, a)
}

// SHFILEOPSTRUCTW (64 Bit, natürliche Ausrichtung)
type shFileOp struct {
	hwnd    uintptr
	wFunc   uint32
	pFrom   *uint16
	pTo     *uint16
	fFlags  uint16
	aborted int32
	mapping uintptr
	title   *uint16
}

// moveToTrash schiebt in den Papierkorb des Laufwerks (FOF_ALLOWUNDO), ohne Rückfragen oder Fenster.
func moveToTrash(p string) error {
	from, err := syscall.UTF16FromString(p)
	if err != nil {
		return err
	}
	from = append(from, 0) // doppelt nullterminiert
	op := shFileOp{wFunc: 3 /* FO_DELETE */, pFrom: &from[0],
		fFlags: 0x0040 | 0x0010 | 0x0004 | 0x0400 /* ALLOWUNDO|NOCONFIRMATION|SILENT|NOERRORUI */}
	r, _, _ := procSHFileOperationW.Call(uintptr(unsafe.Pointer(&op)))
	if r != 0 || op.aborted != 0 {
		return os.ErrPermission
	}
	return nil
}
