//go:build windows

package admin

import (
	"encoding/binary"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"unicode/utf16"
	"unsafe"
)

var (
	procRegOpenKeyExW    = advapi32.NewProc("RegOpenKeyExW")
	procRegCloseKey      = advapi32.NewProc("RegCloseKey")
	procRegQueryInfoKeyW = advapi32.NewProc("RegQueryInfoKeyW")
	procRegEnumKeyExW    = advapi32.NewProc("RegEnumKeyExW")
	procRegEnumValueW    = advapi32.NewProc("RegEnumValueW")
	procRegQueryValueExW = advapi32.NewProc("RegQueryValueExW")
	procRegSetValueExW   = advapi32.NewProc("RegSetValueExW")
	procRegDeleteValueW  = advapi32.NewProc("RegDeleteValueW")
	procRegDeleteTreeW   = advapi32.NewProc("RegDeleteTreeW")
	procRegCreateKeyExW  = advapi32.NewProc("RegCreateKeyExW")
)

const (
	keyRead      = 0x20019
	keyWrite     = 0x20006
	keyAll       = 0xF003F
	keyWow64_64  = 0x0100
	regNone      = 0
	regSZ        = 1
	regExpandSZ  = 2
	regBinary    = 3
	regDWORD     = 4
	regMultiSZ   = 7
	regQWORD     = 11
	maxRegValues = 5000
)

var regRoots = []struct {
	short, long string
	h           uintptr
}{
	{"HKLM", "HKEY_LOCAL_MACHINE", 0x80000002}, {"HKCU", "HKEY_CURRENT_USER", 0x80000001},
	{"HKCR", "HKEY_CLASSES_ROOT", 0x80000000}, {"HKU", "HKEY_USERS", 0x80000003}, {"HKCC", "HKEY_CURRENT_CONFIG", 0x80000005},
}

var regTypeNames = map[uint32]string{regNone: "REG_NONE", regSZ: "REG_SZ", regExpandSZ: "REG_EXPAND_SZ", regBinary: "REG_BINARY",
	regDWORD: "REG_DWORD", 5: "REG_DWORD_BIG_ENDIAN", 6: "REG_LINK", regMultiSZ: "REG_MULTI_SZ", 8: "REG_RESOURCE_LIST", regQWORD: "REG_QWORD"}

// splitRegPath: "HKLM\SOFTWARE\x" → Wurzel, Unterpfad, normalisierter Pfad.
func splitRegPath(p string) (uintptr, string, string, error) {
	p = strings.Trim(strings.ReplaceAll(p, "/", `\`), `\`)
	if len(p) > 2000 || strings.ContainsRune(p, 0) {
		return 0, "", "", errors.New("Pfad ungültig")
	}
	head, rest, _ := strings.Cut(p, `\`)
	for _, r := range regRoots {
		if strings.EqualFold(head, r.short) || strings.EqualFold(head, r.long) {
			norm := r.short
			if rest != "" {
				norm += `\` + rest
			}
			return r.h, rest, norm, nil
		}
	}
	return 0, "", "", errors.New("unbekannter Stammschlüssel (HKLM, HKCU, HKCR, HKU, HKCC)")
}

func regOpen(root uintptr, sub string, access uintptr) (uintptr, error) {
	var h uintptr
	s, err := syscall.UTF16PtrFromString(sub)
	if err != nil {
		return 0, err
	}
	if r, _, _ := procRegOpenKeyExW.Call(root, uintptr(unsafe.Pointer(s)), 0, access|keyWow64_64, uintptr(unsafe.Pointer(&h))); r != 0 {
		return 0, syscall.Errno(r)
	}
	return h, nil
}

func regClose(h uintptr) { procRegCloseKey.Call(h) }

func regFormat(typ uint32, d []byte) string {
	switch typ {
	case regSZ, regExpandSZ:
		return utf16z(d)
	case regMultiSZ:
		return strings.Join(splitMulti(d), "\n")
	case regDWORD:
		if len(d) >= 4 {
			v := binary.LittleEndian.Uint32(d)
			return fmt.Sprintf("0x%08x (%d)", v, v)
		}
	case regQWORD:
		if len(d) >= 8 {
			v := binary.LittleEndian.Uint64(d)
			return fmt.Sprintf("0x%016x (%d)", v, v)
		}
	}
	if len(d) > 256 {
		return fmt.Sprintf("% x … (%d Bytes)", d[:256], len(d))
	}
	return fmt.Sprintf("% x", d)
}

func utf16z(d []byte) string {
	u := make([]uint16, len(d)/2)
	for i := range u {
		u[i] = binary.LittleEndian.Uint16(d[i*2:])
	}
	for i, c := range u {
		if c == 0 {
			u = u[:i]
			break
		}
	}
	return string(utf16.Decode(u))
}

func splitMulti(d []byte) []string {
	u := make([]uint16, len(d)/2)
	for i := range u {
		u[i] = binary.LittleEndian.Uint16(d[i*2:])
	}
	var out []string
	start := 0
	for i, c := range u {
		if c == 0 {
			if i == start {
				break
			}
			out = append(out, string(utf16.Decode(u[start:i])))
			start = i + 1
		}
	}
	return out
}

// regRead liest Unterschlüssel und Werte eines geöffneten Schlüssels.
func regRead(h uintptr) (keys []string, vals []RegValue, err error) {
	var nKeys, maxKey, nVals, maxName, maxData uint32
	if r, _, _ := procRegQueryInfoKeyW.Call(h, 0, 0, 0, uintptr(unsafe.Pointer(&nKeys)), uintptr(unsafe.Pointer(&maxKey)), 0,
		uintptr(unsafe.Pointer(&nVals)), uintptr(unsafe.Pointer(&maxName)), uintptr(unsafe.Pointer(&maxData)), 0, 0); r != 0 {
		return nil, nil, syscall.Errno(r)
	}
	kb := make([]uint16, maxKey+2)
	for i := uint32(0); i < nKeys && i < 20000; i++ {
		n := uint32(len(kb))
		if r, _, _ := procRegEnumKeyExW.Call(h, uintptr(i), uintptr(unsafe.Pointer(&kb[0])), uintptr(unsafe.Pointer(&n)), 0, 0, 0, 0); r == 0 {
			keys = append(keys, syscall.UTF16ToString(kb[:n]))
		}
	}
	nb := make([]uint16, maxName+2)
	db := make([]byte, maxData+2)
	for i := uint32(0); i < nVals && i < maxRegValues; i++ {
		n, dn := uint32(len(nb)), uint32(len(db))
		var typ uint32
		if r, _, _ := procRegEnumValueW.Call(h, uintptr(i), uintptr(unsafe.Pointer(&nb[0])), uintptr(unsafe.Pointer(&n)), 0,
			uintptr(unsafe.Pointer(&typ)), uintptr(unsafe.Pointer(&db[0])), uintptr(unsafe.Pointer(&dn))); r != 0 {
			continue
		}
		name := syscall.UTF16ToString(nb[:n])
		t := regTypeNames[typ]
		if t == "" {
			t = "REG_" + strconv.Itoa(int(typ))
		}
		vals = append(vals, RegValue{Name: name, Type: t, Data: regFormat(typ, db[:dn])})
	}
	sort.Slice(keys, func(i, j int) bool { return strings.ToLower(keys[i]) < strings.ToLower(keys[j]) })
	sort.Slice(vals, func(i, j int) bool { return strings.ToLower(vals[i].Name) < strings.ToLower(vals[j].Name) })
	return keys, vals, nil
}

func (winSys) Registry(path string) (RegKey, error) {
	if strings.Trim(path, `\/ `) == "" {
		k := RegKey{Path: "", Values: []RegValue{}}
		for _, r := range regRoots {
			k.Keys = append(k.Keys, r.short)
		}
		return k, nil
	}
	root, sub, norm, err := splitRegPath(path)
	if err != nil {
		return RegKey{}, err
	}
	h, err := regOpen(root, sub, keyRead)
	if err != nil {
		return RegKey{}, err
	}
	defer regClose(h)
	keys, vals, err := regRead(h)
	if keys == nil {
		keys = []string{}
	}
	if vals == nil {
		vals = []RegValue{}
	}
	return RegKey{Path: norm, Keys: keys, Values: vals}, err
}

func utf16Bytes(s string) []byte {
	u := utf16.Encode([]rune(s))
	b := make([]byte, 0, len(u)*2+2)
	for _, c := range u {
		b = append(b, byte(c), byte(c>>8))
	}
	return append(b, 0, 0)
}

func (winSys) RegistrySet(path, name, typ, data string) error {
	root, sub, _, err := splitRegPath(path)
	if err != nil {
		return err
	}
	if len(name) > 16383 || strings.ContainsRune(name, 0) {
		return errors.New("Wertname ungültig")
	}
	var t uint32
	var raw []byte
	switch typ {
	case "REG_SZ":
		t, raw = regSZ, utf16Bytes(data)
	case "REG_EXPAND_SZ":
		t, raw = regExpandSZ, utf16Bytes(data)
	case "REG_MULTI_SZ":
		t = regMultiSZ
		for _, l := range strings.Split(strings.ReplaceAll(data, "\r", ""), "\n") {
			if l != "" {
				raw = append(raw, utf16Bytes(l)...)
			}
		}
		raw = append(raw, 0, 0)
	case "REG_DWORD":
		v, err := strconv.ParseUint(strings.TrimSpace(data), 0, 32)
		if err != nil {
			return errors.New("REG_DWORD: Zahl (dezimal oder 0x…) erwartet")
		}
		t, raw = regDWORD, binary.LittleEndian.AppendUint32(nil, uint32(v))
	case "REG_QWORD":
		v, err := strconv.ParseUint(strings.TrimSpace(data), 0, 64)
		if err != nil {
			return errors.New("REG_QWORD: Zahl erwartet")
		}
		t, raw = regQWORD, binary.LittleEndian.AppendUint64(nil, v)
	default:
		return errors.New("Typ nicht unterstützt (REG_SZ, REG_EXPAND_SZ, REG_MULTI_SZ, REG_DWORD, REG_QWORD)")
	}
	h, err := regOpen(root, sub, keyWrite)
	if err != nil {
		return err
	}
	defer regClose(h)
	n, _ := syscall.UTF16PtrFromString(name)
	if r, _, _ := procRegSetValueExW.Call(h, uintptr(unsafe.Pointer(n)), 0, uintptr(t), uintptr(unsafe.Pointer(&raw[0])), uintptr(len(raw))); r != 0 {
		return syscall.Errno(r)
	}
	return nil
}

func (winSys) RegistryDelete(path, name string, key bool) error {
	root, sub, _, err := splitRegPath(path)
	if err != nil {
		return err
	}
	if key {
		// Nie einen Stammschlüssel oder dessen direkte Kinder (z. B. HKLM\SOFTWARE) löschen
		if strings.Count(sub, `\`) < 1 {
			return errors.New("Schlüssel der obersten beiden Ebenen werden nicht gelöscht")
		}
		i := strings.LastIndex(sub, `\`)
		parent, leaf := sub[:i], sub[i+1:]
		h, err := regOpen(root, parent, keyAll)
		if err != nil {
			return err
		}
		defer regClose(h)
		l, _ := syscall.UTF16PtrFromString(leaf)
		if r, _, _ := procRegDeleteTreeW.Call(h, uintptr(unsafe.Pointer(l))); r != 0 {
			return syscall.Errno(r)
		}
		h2, err := regOpen(root, parent, keyAll)
		if err == nil {
			defer regClose(h2)
			// RegDeleteTree leert nur; den leeren Schlüssel selbst entfernt RegDeleteKeyEx
			procRegDeleteKeyExW := advapi32.NewProc("RegDeleteKeyExW")
			procRegDeleteKeyExW.Call(h2, uintptr(unsafe.Pointer(l)), keyWow64_64, 0)
		}
		return nil
	}
	h, err := regOpen(root, sub, keyWrite)
	if err != nil {
		return err
	}
	defer regClose(h)
	n, _ := syscall.UTF16PtrFromString(name)
	if r, _, _ := procRegDeleteValueW.Call(h, uintptr(unsafe.Pointer(n))); r != 0 {
		return syscall.Errno(r)
	}
	return nil
}

func (winSys) RegistryCreate(path string) error {
	root, sub, _, err := splitRegPath(path)
	if err != nil || sub == "" {
		return errors.New("Pfad ungültig")
	}
	s, _ := syscall.UTF16PtrFromString(sub)
	var h uintptr
	if r, _, _ := procRegCreateKeyExW.Call(root, uintptr(unsafe.Pointer(s)), 0, 0, 0, keyWrite|keyWow64_64, 0, uintptr(unsafe.Pointer(&h)), 0); r != 0 {
		return syscall.Errno(r)
	}
	regClose(h)
	return nil
}

// regString liest einen Zeichenkettenwert (für Anwendungen/Umgebung).
func regValue(h uintptr, name string) (uint32, []byte) {
	n, _ := syscall.UTF16PtrFromString(name)
	var typ, size uint32
	if r, _, _ := procRegQueryValueExW.Call(h, uintptr(unsafe.Pointer(n)), 0, uintptr(unsafe.Pointer(&typ)), 0, uintptr(unsafe.Pointer(&size))); r != 0 || size == 0 || size > 1<<20 {
		return 0, nil
	}
	b := make([]byte, size)
	if r, _, _ := procRegQueryValueExW.Call(h, uintptr(unsafe.Pointer(n)), 0, uintptr(unsafe.Pointer(&typ)), uintptr(unsafe.Pointer(&b[0])), uintptr(unsafe.Pointer(&size))); r != 0 {
		return 0, nil
	}
	return typ, b[:size]
}

func regString(h uintptr, name string) string {
	t, b := regValue(h, name)
	switch t {
	case regSZ, regExpandSZ:
		return utf16z(b)
	case regDWORD:
		if len(b) >= 4 {
			return strconv.FormatUint(uint64(binary.LittleEndian.Uint32(b)), 10)
		}
	}
	return ""
}

func (winSys) Apps() ([]App, error) {
	seen := map[string]bool{}
	var out []App
	for _, src := range []struct {
		root uintptr
		path string
	}{
		{0x80000002, `SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall`},
		{0x80000002, `SOFTWARE\WOW6432Node\Microsoft\Windows\CurrentVersion\Uninstall`},
		{0x80000001, `SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall`},
	} {
		h, err := regOpen(src.root, src.path, keyRead)
		if err != nil {
			continue
		}
		keys, _, _ := regRead(h)
		regClose(h)
		for _, k := range keys {
			sh, err := regOpen(src.root, src.path+`\`+k, keyRead)
			if err != nil {
				continue
			}
			a := App{Name: regString(sh, "DisplayName"), Version: regString(sh, "DisplayVersion"), Publisher: regString(sh, "Publisher")}
			if d := regString(sh, "InstallDate"); len(d) == 8 {
				a.Installed = d[6:8] + "." + d[4:6] + "." + d[0:4]
			}
			if n, err := strconv.ParseInt(regString(sh, "EstimatedSize"), 10, 64); err == nil {
				a.SizeKB = n
			}
			system := regString(sh, "SystemComponent") == "1" || regString(sh, "ParentKeyName") != ""
			regClose(sh)
			key := strings.ToLower(a.Name + "|" + a.Version)
			if a.Name == "" || system || seen[key] {
				continue
			}
			seen[key] = true
			out = append(out, a)
		}
	}
	sort.Slice(out, func(i, j int) bool { return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name) })
	return out, nil
}

const envSystem = `SYSTEM\CurrentControlSet\Control\Session Manager\Environment`

func (winSys) Env() ([]EnvVar, error) {
	var out []EnvVar
	for _, src := range []struct {
		root  uintptr
		path  string
		scope string
	}{{0x80000002, envSystem, "system"}, {0x80000001, "Environment", "user"}} {
		h, err := regOpen(src.root, src.path, keyRead)
		if err != nil {
			continue
		}
		_, vals, _ := regRead(h)
		regClose(h)
		for _, v := range vals {
			out = append(out, EnvVar{Name: v.Name, Value: v.Data, Scope: src.scope})
		}
	}
	return out, nil
}

var (
	user32                  = syscall.NewLazyDLL("user32.dll")
	procSendMessageTimeoutW = user32.NewProc("SendMessageTimeoutW")
)

func (w winSys) SetEnv(scope, name, value string, del bool) error {
	if !reEnvName.MatchString(name) || len(value) > 32767 || strings.ContainsRune(value, 0) {
		return errors.New("ungültiger Name oder Wert")
	}
	path := `HKLM\` + envSystem
	if scope == "user" {
		path = `HKCU\Environment`
	} else if scope != "system" {
		return errors.New("Bereich system oder user")
	}
	var err error
	if del {
		err = w.RegistryDelete(path, name, false)
	} else {
		typ := "REG_SZ"
		if strings.Contains(value, "%") {
			typ = "REG_EXPAND_SZ"
		}
		err = w.RegistrySet(path, name, typ, value)
	}
	if err != nil {
		return err
	}
	// laufende Programme (Explorer) über die Änderung informieren
	env, _ := syscall.UTF16PtrFromString("Environment")
	var res uintptr
	procSendMessageTimeoutW.Call(0xFFFF, 0x001A, 0, uintptr(unsafe.Pointer(env)), 0x0002, 5000, uintptr(unsafe.Pointer(&res)))
	return nil
}
