package web

import "testing"

func TestAnnotationAccess(t *testing.T) {
	e := newEnv(t, nil)
	c := e.client()
	const path = "/api/remote/annotation"
	const body = `{"tool":"laser","x":5000,"y":5000}`
	c.login(t, "gast", "gast-123")
	if c.req("POST", path, body, "", true).StatusCode != 403 {
		t.Fatal("Markierung ohne Berechtigung")
	}
	c = e.client()
	c.login(t, "admin", "richtig-123")
	if c.req("POST", path, body, "", false).StatusCode != 403 || c.req("POST", path, body, "", true).StatusCode != 200 {
		t.Fatal("CSRF oder Markierung")
	}
	if c.req("GET", "/api/remote/stream?width=4096&height=4096", "", "", false).StatusCode != 400 {
		t.Fatal("Zu großes Bild akzeptiert")
	}
}
