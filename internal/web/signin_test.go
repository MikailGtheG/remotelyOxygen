package web

import (
	"os"
	"regexp"
	"testing"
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
