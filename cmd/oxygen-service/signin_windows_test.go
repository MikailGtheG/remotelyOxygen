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
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/MikailGtheG/remotelyOxygen/internal/desktop"
)

// Vollständiger Ablauf auf der Windows-Testmaschine: Anmeldebildschirm sehen, Strg+Alt+Entf, mit dem Angebot
// anmelden, Übergabe an den Agenten des Benutzers, Sitzung sperren und entsperren, UAC-Abfrage bestätigen.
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
	ws.keys(t, "{CAD}")
	time.Sleep(4 * time.Second)
	show(t, "nach Strg+Alt+Entf", c.frame())
	ws.wait(t, "password", true, 20*time.Second)
	show(t, "Kennwortabfrage", c.frame())
	c.confirm(pass)
	start := time.Now()
	time.Sleep(time.Second)
	if c.refresh() == 200 && c.signIn {
		show(t, "nach der Bestätigung", c.frame())
	}
	// Dieselbe Browsersitzung läuft beim Agenten des Benutzers weiter, ohne neue Anmeldung
	n, down := c, time.Time{}
	var gap time.Duration
	for {
		code := n.refresh()
		if code == 401 {
			t.Fatal("Browsersitzung ging bei der Übergabe verloren")
		}
		if code != 200 && down.IsZero() {
			down = time.Now()
		}
		if code == 200 && !down.IsZero() {
			gap, down = max(gap, time.Since(down)), time.Time{}
		}
		if code == 200 && !n.signIn {
			break
		}
		if time.Since(start) > 4*time.Minute {
			t.Fatal("Agent des Benutzers hat nicht übernommen")
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Logf("längste Lücke bei der Übergabe: %s", gap.Round(10*time.Millisecond))
	if gap > 5*time.Second {
		t.Errorf("Übergabe mit %s Unterbrechung", gap)
	}
	t.Logf("Agent des Benutzers hat nach %s übernommen", time.Since(start).Round(time.Second))
	if s := n.status("/api/sys/procs"); s != 200 {
		t.Errorf("voller Zugriff fehlt: %d", s)
	}

	// Sperrbildschirm
	time.Sleep(20 * time.Second) // erste Anmeldung: Desktop aufbauen lassen
	ws = n.input()
	desk := n.frame()
	show(t, "Desktop", desk)
	ws.keys(t, "#l")
	time.Sleep(5 * time.Second)
	locked := n.frame()
	show(t, "gesperrt", locked)
	if changed(desk, locked) < 0.05 {
		t.Fatal("Sperrbildschirm nicht im Bild")
	}
	if s := n.post("/api/remote/signin", map[string]string{"password": "falsch"}); s != 403 {
		t.Errorf("falsches Kennwort: %d", s)
	}
	ws.keys(t, "{CAD}")
	ws.wait(t, "password", true, 20*time.Second)
	n.confirm(pass)
	ws.wait(t, "", false, 30*time.Second)
	time.Sleep(3 * time.Second)
	show(t, "entsperrt", n.frame())
	if s := n.post("/api/remote/signin", map[string]string{"password": pass}); s != 409 {
		t.Errorf("ohne Kennwortabfrage: %d statt 409", s)
	}

	// Remotedesktop zieht die Sitzung vom Gerät ab. tsdiscon hinterlässt genau diesen Zustand: Am Gerät steht die
	// Windows-Anmeldung, der Agent läuft in einer Sitzung ohne Bildschirm weiter.
	if out, err := exec.Command("tsdiscon", sessionOf(t, user), "/V").CombinedOutput(); err != nil {
		t.Fatalf("tsdiscon: %v %s", err, out)
	}
	start = time.Now()
	ws.until(t, "Anmeldung am Gerät", 20*time.Second, func(s status) bool { return s.Away && !s.On })
	t.Logf("Anmeldung am Gerät nach %s bedienbar", time.Since(start).Round(100*time.Millisecond))
	time.Sleep(2 * time.Second)
	away := n.frame()
	show(t, "Sitzung nicht am Gerät", away)
	if colors(away) < 8 {
		t.Fatal("Anmeldung am Gerät nicht im Bild")
	}
	ws.keys(t, "{CAD}")
	ws.wait(t, "password", true, 20*time.Second)
	n.confirm(pass)
	ws.until(t, "Sitzung zurück am Gerät", 60*time.Second, func(s status) bool { return !s.Away && !s.On })
	time.Sleep(3 * time.Second)
	show(t, "Sitzung wieder am Gerät", n.frame())

	// UAC: erhöhten Prozess über „Ausführen“ starten
	if os.Getenv("OXY_TEST_UAC") != "1" {
		t.Log("UAC auf dieser Maschine abgeschaltet")
		return
	}
	ws.keys(t, "#r")
	time.Sleep(3 * time.Second)
	ws.send(t, map[string]any{"t": "txt", "s": `powershell -w hidden -c "saps charmap -verb runas"`})
	time.Sleep(time.Second)
	show(t, "Ausführen", n.frame())
	ws.keys(t, "{ENTER}")
	ws.wait(t, "password", true, 60*time.Second)
	show(t, "UAC-Abfrage", n.frame())
	n.confirm(pass)
	ws.wait(t, "", false, 30*time.Second)
}

// sessionOf liefert die Nummer der Windows-Sitzung eines Kontos.
func sessionOf(t *testing.T, user string) string {
	t.Helper()
	out, _ := exec.Command("query", "session", user).CombinedOutput()
	for _, line := range strings.Split(string(out), "\n") {
		f := strings.Fields(line)
		for i, w := range f {
			if strings.EqualFold(w, user) && i+1 < len(f) {
				return f[i+1]
			}
		}
	}
	t.Fatalf("Sitzung von %s nicht gefunden: %s", user, out)
	return ""
}

type status struct {
	On, Away   bool
	Why, Phase string
}

// until wartet auf einen gemeldeten Zustand des Bildschirms.
func (s *socket) until(t *testing.T, what string, limit time.Duration, ok func(status) bool) {
	t.Helper()
	for end := time.Now().Add(limit); time.Now().Before(end); time.Sleep(100 * time.Millisecond) {
		s.mu.Lock()
		st := s.st
		s.mu.Unlock()
		if ok(st) {
			return
		}
	}
	t.Fatalf("%s: Zustand %+v", what, s.st)
}

// refresh liest /api/me mit der bestehenden Sitzung. 0 = nicht erreichbar.
func (c *web) refresh() int {
	resp, err := c.c.Get("https://" + c.host + "/api/me")
	if err != nil {
		return 0
	}
	defer resp.Body.Close()
	var me struct {
		CSRF     string
		Features struct{ SignIn bool }
	}
	if resp.StatusCode == 200 && json.NewDecoder(resp.Body).Decode(&me) == nil {
		c.csrf, c.signIn = me.CSRF, me.Features.SignIn
	}
	return resp.StatusCode
}

func (c *web) post(path string, body any) int {
	c.t.Helper()
	b, _ := json.Marshal(body)
	r, _ := http.NewRequest("POST", "https://"+c.host+path, bytes.NewReader(b))
	r.Header.Set("Origin", "https://"+c.host)
	r.Header.Set("X-Oxygen-CSRF", c.csrf)
	resp, err := c.c.Do(r)
	if err != nil {
		c.t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 300))
		c.t.Logf("%s: %d %s", path, resp.StatusCode, bytes.TrimSpace(msg))
	}
	return resp.StatusCode
}

// confirm nimmt das Anmeldeangebot an.
func (c *web) confirm(pass string) {
	c.t.Helper()
	if s := c.post("/api/remote/signin", map[string]string{"password": pass}); s != 200 {
		show(c.t, "Anmeldeangebot fehlgeschlagen", c.frame())
		c.t.Fatalf("Anmeldeangebot: %d", s)
	}
}

func (s *socket) send(t *testing.T, m map[string]any) {
	t.Helper()
	if err := s.write(m); err != nil {
		t.Fatal(err)
	}
}

func (s *socket) keys(t *testing.T, k string) {
	t.Helper()
	s.send(t, map[string]any{"t": "sk", "s": k})
}

// wait wartet auf die gemeldete Kennwortabfrage.
func (s *socket) wait(t *testing.T, kind string, ready bool, limit time.Duration) {
	t.Helper()
	for end := time.Now().Add(limit); time.Now().Before(end); time.Sleep(200 * time.Millisecond) {
		s.mu.Lock()
		p := s.prompt
		s.mu.Unlock()
		if p.Kind == kind && p.Ready == ready {
			return
		}
	}
	t.Fatalf("Kennwortabfrage: %+v, erwartet %q %v", s.prompt, kind, ready)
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

type socket struct {
	c      *tls.Conn
	mu     sync.Mutex
	prompt desktop.CredentialPrompt
	st     status
}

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
	for h := line; strings.TrimSpace(h) != ""; { // restliche Kopfzeilen, sonst beginnen die Rahmen versetzt
		var err error
		if h, err = br.ReadString('\n'); err != nil {
			c.t.Fatal(err)
		}
	}
	s := &socket{c: conn}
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
			var m struct {
				T      string
				Prompt desktop.CredentialPrompt
				status
			}
			ok := json.Unmarshal(b, &m) == nil
			if ok && m.T == "secure" {
				s.mu.Lock()
				s.st = m.status
				s.mu.Unlock()
			}
			if ok && m.T == "cred" {
				fmt.Printf("Agent: %s\n", b)
				s.mu.Lock()
				s.prompt = m.Prompt
				s.mu.Unlock()
			}
			if strings.Contains(string(b), `"err"`) || strings.Contains(string(b), `"secure"`) {
				fmt.Printf("Agent: %s\n", b)
			}
		}
	}()
	return s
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
