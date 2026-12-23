//go:build !windows
// +build !windows

package main

// Nachbildung für Tests unter Linux: Testbild mit Mauszeiger, Eingaben im Protokoll, Anmeldung aus
// OXY_LEGACY_TEST="benutzer:passwort". Nur für Entwicklung – Releases werden für Windows gebaut.

import (
	"errors"
	"fmt"
	"image"
	"image/color"
	"log"
	"os"
	"strings"
	"sync"
	"syscall"
	"time"
)

var fake struct {
	sync.Mutex
	x, y  int
	btn   [3]bool
	typed []string
}

func defaultDataDir() string { return "/tmp/oxygen-legacy" }
func protectDir(string)      {}
func isInstalledCopy() bool  { return false }
func showError(msg string)   { fmt.Fprintln(os.Stderr, msg) }
func askInstall(string, int) int {
	fmt.Fprintln(os.Stderr, "Installation nur unter Windows; Test: -run")
	return 2
}
func doInstall(string, int, string, bool, string) int { return askInstall("", 0) }
func doUninstall(string, bool) int                    { return askInstall("", 0) }
func doInstallHelper(bool) int                        { return askInstall("", 0) }

// approve: im Test über OXY_HELPER_AUTO=1
func approve(origin string) bool { return os.Getenv("OXY_HELPER_AUTO") == "1" }

func screens() (vw, vh, pw, ph int) { return 1920, 800, 1280, 800 }

func monitors() []monitor {
	return []monitor{{Name: "Testbildschirm", W: 1280, H: 800, Primary: true}, {Name: "Zweiter Monitor", X: 1280, W: 640, H: 800}}
}

func capture() (*image.RGBA, error) {
	fake.Lock()
	defer fake.Unlock()
	img := image.NewRGBA(image.Rect(0, 0, 1920, 800))
	for i := 0; i < len(img.Pix); i += 4 {
		img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = 40, 90, 60, 255
	}
	for y := 0; y < 18; y++ { // Mauszeiger
		for x := 0; x <= y/2+1; x++ {
			if p := (image.Point{fake.x + x, fake.y + y}); p.In(img.Rect) {
				img.Set(p.X, p.Y, color.White)
			}
		}
	}
	for i, d := range fake.btn {
		c := color.RGBA{60, 60, 60, 255}
		if d {
			c = color.RGBA{250, 200, 60, 255}
		}
		for y := 10; y < 34; y++ {
			for x := 10 + i*30; x < 34+i*30; x++ {
				img.Set(x, y, c)
			}
		}
	}
	return img, nil
}

func mouseMove(x, y int) {
	fake.Lock()
	fake.x, fake.y = x, y
	fake.Unlock()
	log.Printf("Test: move %d,%d", x, y)
}
func mouseButton(b int, down bool) { fake.Lock(); fake.btn[b] = down; fake.Unlock() }
func wheel(dy int)                 { log.Printf("Test: wheel %d", dy) }
func keyScan(sc uint16, ext, down bool) {
	log.Printf("Test: key %02X ext=%v down=%v", sc, ext, down)
}
func key(vk uint16, down bool) { log.Printf("Test: vk %02X down=%v", vk, down) }
func typeRune(r rune)          { fake.Lock(); fake.typed = append(fake.typed, string(r)); fake.Unlock() }
func secureDesktop() bool      { return false }

func logon(user, pw string) (string, error) {
	spec := os.Getenv("OXY_LEGACY_TEST")
	if i := strings.IndexByte(spec, ':'); i > 0 && user == spec[:i] && pw == spec[i+1:] {
		return `TEST\` + user, nil
	}
	return "", errors.New("credentials")
}

func roots() []entry {
	return []entry{{Name: "/", Path: "/", Dir: true, Kind: "fixed"}}
}
func places() []entry {
	return []entry{{Name: "Benutzerordner", Path: "/tmp", Dir: true, Kind: "home"}}
}

func volumeSpace(p string) (uint64, uint64) {
	var st syscall.Statfs_t
	if syscall.Statfs(p, &st) != nil {
		return 0, 0
	}
	return st.Blocks * uint64(st.Bsize), st.Bavail * uint64(st.Bsize)
}

func fileAttrs(*entry, os.FileInfo)                  {}
func fileTimes(os.FileInfo) (*time.Time, *time.Time) { return nil, nil }
func setAttrs(string, attrReq) error                 { return errors.New("nicht unterstützt") }
func platformInfo() map[string]interface{}           { return map[string]interface{}{"os": "linux (Test)"} }
func cpuMem() (float64, float64)                     { return 12, 34 }
func startNotice()                                   {}
func updateNotice(rm *remote)                        { log.Printf("Hinweis: %q", rm.noticeText()) }

func lockStation() error { return nil }
