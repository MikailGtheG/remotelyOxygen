//go:build windows && (amd64 || arm64)

package main

import (
	"bufio"
	"bytes"
	"crypto/rand"
	"crypto/tls"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"image"
	"image/jpeg"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/http/cookiejar"
	"os"
	"strings"
	"testing"
	"time"
)

// Vollständiger Ablauf auf der Windows-Testmaschine: Anmeldebildschirm sehen, Strg+Alt+Entf senden, Konto und
// Kennwort eintippen, anmelden – danach muss der Agent des Benutzers übernehmen.
func TestSignInScreen(t *testing.T) {
	host := os.Getenv("OXY_TEST_SIGNIN")
	if host == "" || os.Getenv("GITHUB_ACTIONS") != "true" {
		t.Skip("Benötigt eine Testmaschine am Anmeldebildschirm")
	}
	user, pass := os.Getenv("OXY_TEST_USER"), os.Getenv("OXY_TEST_PASS")
	c := dial(t, host)
	c.login(user, pass)
	if !c.signIn {
		t.Fatal("Agent meldet keinen Anmeldebildschirm")
	}
	for _, p := range []string{"/api/files/list?path=C:", "/api/term", "/api/admin/services"} {
		if s := c.status(p); s != 503 {
			t.Errorf("%s: %d statt 503", p, s)
		}
	}
	first := c.frame()
	show(t, "Anmeldebildschirm", first)
	if colors(first) < 8 {
		t.Fatal("Bild ist leer")
	}
	ws := c.input()
	send := func(m map[string]any) {
		if err := ws.write(m); err != nil {
			t.Fatal(err)
		}
	}
	send(map[string]any{"t": "m", "x": 200, "y": 600, "iw": 1024, "ih": 768})
	time.Sleep(time.Second)
	moved := c.frame()
	t.Logf("nach Mausbewegung geändert: %.4f", changed(first, moved))
	send(map[string]any{"t": "sk", "s": "{CAD}"})
	time.Sleep(4 * time.Second)
	second := c.frame()
	show(t, "nach Strg+Alt+Entf", second)
	if changed(first, second) < 0.002 {
		t.Error("Strg+Alt+Entf ohne Wirkung")
	}
	send(map[string]any{"t": "txt", "s": user})
	send(map[string]any{"t": "sk", "s": "{TAB}"})
	send(map[string]any{"t": "txt", "s": pass})
	time.Sleep(time.Second)
	show(t, "Konto eingetippt", c.frame())
	send(map[string]any{"t": "sk", "s": "{ENTER}"})
	start := time.Now()
	for time.Since(start) < 4*time.Minute {
		time.Sleep(3 * time.Second)
		n := dial(t, host)
		if n.tryLogin(user, pass) && !n.signIn {
			t.Logf("Agent des Benutzers hat nach %s übernommen", time.Since(start).Round(time.Second))
			if s := n.status("/api/sys/procs"); s != 200 {
				t.Errorf("voller Zugriff fehlt: %d", s)
			}
			show(t, "Desktop", n.frame())
			return
		}
	}
	t.Fatal("Agent des Benutzers hat nicht übernommen")
}

type web struct {
	t      *testing.T
	host   string
	c      *http.Client
	csrf   string
	signIn bool
}

func dial(t *testing.T, host string) *web {
	jar, _ := cookiejar.New(nil)
	return &web{t: t, host: host, c: &http.Client{Jar: jar, Transport: &http.Transport{
		TLSClientConfig: &tls.Config{InsecureSkipVerify: true}, DisableKeepAlives: true}}}
}

func (c *web) login(user, pass string) {
	c.t.Helper()
	if !c.tryLogin(user, pass) {
		c.t.Fatal("Anmeldung an der Weboberfläche fehlgeschlagen")
	}
}

func (c *web) tryLogin(user, pass string) bool {
	body, _ := json.Marshal(map[string]string{"user": user, "password": pass})
	r, _ := http.NewRequest("POST", "https://"+c.host+"/auth/login", bytes.NewReader(body))
	r.Header.Set("Origin", "https://"+c.host)
	r.Header.Set("Content-Type", "application/json")
	resp, err := c.c.Do(r)
	if err != nil {
		return false
	}
	resp.Body.Close()
	if resp.StatusCode != 200 {
		c.t.Logf("Anmeldung: %d", resp.StatusCode)
		return false
	}
	resp, err = c.c.Get("https://" + c.host + "/api/me")
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	var me struct {
		CSRF     string
		Features struct{ SignIn bool }
	}
	if json.NewDecoder(resp.Body).Decode(&me) != nil {
		return false
	}
	c.csrf, c.signIn = me.CSRF, me.Features.SignIn
	return me.CSRF != ""
}

func (c *web) status(path string) int {
	resp, err := c.c.Get("https://" + c.host + path)
	if err != nil {
		c.t.Fatal(err)
	}
	resp.Body.Close()
	return resp.StatusCode
}

func (c *web) frame() image.Image {
	c.t.Helper()
	resp, err := c.c.Get("https://" + c.host + "/api/remote/stream?fps=5&scale=100&q=80")
	if err != nil {
		c.t.Fatal(err)
	}
	defer resp.Body.Close()
	_, p, err := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if err != nil {
		c.t.Fatalf("Bildstrom: %d %v", resp.StatusCode, err)
	}
	part, err := multipart.NewReader(resp.Body, p["boundary"]).NextPart()
	if err != nil {
		c.t.Fatal(err)
	}
	img, err := jpeg.Decode(part)
	if err != nil {
		c.t.Fatal(err)
	}
	return img
}

type socket struct{ c *tls.Conn }

func (c *web) input() *socket {
	c.t.Helper()
	conn, err := tls.Dial("tcp", c.host, &tls.Config{InsecureSkipVerify: true})
	if err != nil {
		c.t.Fatal(err)
	}
	c.t.Cleanup(func() { conn.Close() })
	key := make([]byte, 16)
	_, _ = rand.Read(key)
	r, _ := http.NewRequest("GET", "https://"+c.host+"/api/remote/input", nil)
	cookie := []string{}
	for _, k := range c.c.Jar.Cookies(r.URL) {
		cookie = append(cookie, k.Name+"="+k.Value)
	}
	fmt.Fprintf(conn, "GET /api/remote/input HTTP/1.1\r\nHost: %s\r\nUpgrade: websocket\r\nConnection: Upgrade\r\n"+
		"Sec-WebSocket-Version: 13\r\nSec-WebSocket-Key: %s\r\nOrigin: https://%s\r\nCookie: %s\r\n\r\n",
		c.host, base64.StdEncoding.EncodeToString(key), c.host, strings.Join(cookie, "; "))
	br := bufio.NewReader(conn)
	line, _ := br.ReadString('\n')
	if !strings.Contains(line, "101") {
		c.t.Fatalf("WebSocket: %s", line)
	}
	go func() { // Meldungen des Agenten im Klartext (Fehler, sicherer Desktop)
		for {
			var h [2]byte
			if _, err := io.ReadFull(br, h[:]); err != nil {
				return
			}
			n := int(h[1] & 127)
			if n == 126 {
				var l [2]byte
				_, _ = io.ReadFull(br, l[:])
				n = int(binary.BigEndian.Uint16(l[:]))
			}
			b := make([]byte, n)
			_, _ = io.ReadFull(br, b)
			if strings.Contains(string(b), `"err"`) || strings.Contains(string(b), `"secure"`) {
				fmt.Printf("Agent: %s\n", b)
			}
		}
	}()
	return &socket{conn}
}

func (s *socket) write(m map[string]any) error {
	b, _ := json.Marshal(m)
	head := []byte{0x81, 0x80 | byte(len(b))}
	if len(b) > 125 {
		head = binary.BigEndian.AppendUint16([]byte{0x81, 0x80 | 126}, uint16(len(b)))
	}
	head = append(head, 0, 0, 0, 0) // Maske 0: Inhalt unverändert
	_, err := s.c.Write(append(head, b...))
	return err
}

func lum(img image.Image, x, y int) uint32 {
	r, g, b, _ := img.At(x, y).RGBA()
	return (r*299 + g*587 + b*114) / 1000 >> 8
}

func colors(img image.Image) int {
	seen := map[uint32]bool{}
	b := img.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y += 3 {
		for x := b.Min.X; x < b.Max.X; x += 3 {
			seen[lum(img, x, y)] = true
		}
	}
	return len(seen)
}

func changed(a, b image.Image) float64 {
	n, all := 0, 0
	r := a.Bounds().Intersect(b.Bounds())
	for y := r.Min.Y; y < r.Max.Y; y += 2 {
		for x := r.Min.X; x < r.Max.X; x += 2 {
			all++
			if d := int(lum(a, x, y)) - int(lum(b, x, y)); d > 24 || d < -24 {
				n++
			}
		}
	}
	return float64(n) / float64(max(all, 1))
}

// show schreibt eine grobe Vorschau ins Protokoll, damit man den Ablauf ohne Bilddatei nachvollziehen kann.
func show(t *testing.T, title string, img image.Image) {
	const w, h = 100, 34
	b := img.Bounds()
	var s strings.Builder
	for y := 0; y < h; y++ {
		s.WriteString("\n|")
		for x := 0; x < w; x++ {
			var hi uint32
			for j := 0; j < 6; j++ {
				for i := 0; i < 5; i++ {
					hi = max(hi, lum(img, b.Min.X+(x*5+i)*b.Dx()/(w*5), b.Min.Y+(y*6+j)*b.Dy()/(h*6)))
				}
			}
			s.WriteByte(" .:-=+*#%@"[min(hi*10/256, 9)])
		}
	}
	t.Logf("%s (%dx%d, %d Helligkeiten)%s", title, b.Dx(), b.Dy(), colors(img), s.String())
}
