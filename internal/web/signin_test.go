package web

import (
	"errors"
	"io"
	"net/http"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/MikailGtheG/remotelyOxygen/internal/desktop"
)

// Am Anmeldebildschirm läuft der Agent als SYSTEM: Auch Admins bekommen dort nur die Fernsteuerung.
func TestSignInOnlyRemote(t *testing.T) {
	e := newEnv(t, nil, func(o *Options) { o.SignIn = true })
	c := e.client()
	if r := c.req("GET", "/api/me", "", "", false); r.StatusCode != 401 {
		t.Fatalf("ohne Anmeldung: %d", r.StatusCode)
	}
	if s := c.login(t, "admin", "richtig-123"); s != 200 {
		t.Fatalf("Anmeldung: %d", s)
	}
	for _, p := range []string{"/", "/api/me", "/api/sys/info", "/api/remote/modes"} {
		if r := c.req("GET", p, "", "", false); r.StatusCode == 503 {
			t.Errorf("%s gesperrt", p)
		}
	}
	// jede im Quelltext registrierte Route, damit auch künftige erfasst sind
	n := 0
	for _, f := range []string{"server.go", "manage.go"} {
		src, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range regexp.MustCompile(`"(GET|POST)[ ",]+(/(?:api|auth|updates)/[a-z/]*)"`).FindAllStringSubmatch(string(src), -1) {
			if signInPaths[m[2]] || signInPublic[m[2]] {
				continue
			}
			n++
			if r := c.req(m[1], m[2], "{}", "", true); r.StatusCode != 503 {
				t.Errorf("%s %s am Anmeldebildschirm erreichbar: %d", m[1], m[2], r.StatusCode)
			}
		}
	}
	if n < 40 {
		t.Fatalf("nur %d gesperrte Routen gefunden", n)
	}
	for _, p := range []string{"/api/files/list", "/api/term", "/api/sys/kill", "/api/files/upload", "/api//files/list", "/api/remote/../files/list"} {
		if r := c.req("GET", p, "", "", false); r.StatusCode == 200 {
			t.Errorf("%s erreichbar", p)
		}
	}
	g := e.client() // Nur-Ansehen-Rolle bleibt eingeschränkt
	g.login(t, "gast", "gast-123")
	if r := g.req("POST", "/api/remote/mode", "{}", "", true); r.StatusCode != 403 {
		t.Errorf("Rolle view darf die Auflösung ändern: %d", r.StatusCode)
	}
}

// promptDesktop: Desktop mit Kennwortabfrage.
type promptDesktop struct {
	stubDesktop
	kind   string
	filled []string
}

func (d *promptDesktop) SecureActive() bool { return d.kind != "" }
func (d *promptDesktop) CredentialPrompt(string) (desktop.CredentialPrompt, error) {
	return desktop.CredentialPrompt{Kind: d.kind, Ready: true}, nil
}
func (d *promptDesktop) CredentialFill(account, password string) error {
	if d.kind != "password" {
		return errors.New("PIN")
	}
	d.filled = append(d.filled, account+"|"+password)
	return nil
}

func TestRemoteSignIn(t *testing.T) {
	d := &promptDesktop{kind: "password"}
	e := newEnv(t, nil, func(o *Options) {
		o.Desktop = d
		old := o.Password
		o.Password = func(a, p string) (string, []string, error) { return old(strings.TrimPrefix(a, `PC\`), p) }
	})
	post := func(c *client, body string, csrf bool) (int, string) {
		r, _ := http.NewRequest("POST", e.ts.URL+"/api/remote/signin", strings.NewReader(body))
		r.Header.Set("Origin", e.ts.URL)
		if csrf {
			r.Header.Set("X-Oxygen-CSRF", c.csrf)
		}
		resp, err := c.c.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(b)
	}
	c := e.client()
	c.login(t, "admin", "richtig-123")
	if s, _ := post(c, `{"password":"richtig-123"}`, false); s != 403 {
		t.Fatalf("ohne CSRF-Token: %d", s)
	}
	if s, _ := post(c, `{"password":"falsch"}`, true); s != 403 || len(d.filled) != 0 {
		t.Fatalf("falsches Kennwort: %d, getippt %v", s, d.filled)
	}
	if s, b := post(c, `{"password":"richtig-123"}`, true); s != 200 || len(d.filled) != 1 || d.filled[0] != `PC\admin|richtig-123` {
		t.Fatalf("%d %s %v", s, b, d.filled)
	}
	d.kind = "" // keine Abfrage: nichts tippen
	if s, _ := post(c, `{"password":"richtig-123"}`, true); s != 409 || len(d.filled) != 1 {
		t.Fatalf("ohne Abfrage: %d %v", s, d.filled)
	}
	g := e.client()
	g.login(t, "gast", "gast-123")
	if s, _ := post(g, `{"password":"gast-123"}`, true); s != 403 {
		t.Fatalf("Rolle view: %d", s)
	}
	if log := e.audit.String(); !strings.Contains(log, `"remote.signin"`) || !strings.Contains(log, `"remote.signin.fail"`) || strings.Contains(log, "richtig-123") {
		t.Fatalf("Audit-Log falsch oder enthält das Kennwort:\n%s", log)
	}
}
