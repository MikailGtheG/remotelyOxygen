package web

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"io"
	"math/big"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"
)

// get: Antwortkörper dekodieren
func (c *client) json(method, path, body string, out any) int {
	r, _ := http.NewRequest(method, c.e.ts.URL+path, strings.NewReader(body))
	r.Header.Set("Origin", c.e.ts.URL)
	r.Header.Set("X-Oxygen-CSRF", c.csrf)
	resp, err := c.c.Do(r)
	if err != nil {
		panic(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	if resp.StatusCode >= 400 && testing.Verbose() {
		println(method, path, resp.StatusCode, string(b))
	}
	if out != nil {
		_ = json.Unmarshal(b, out)
	}
	return resp.StatusCode
}

func TestAdminAPIRequiresAdmin(t *testing.T) {
	e := newEnv(t, nil)
	v := e.client()
	v.login(t, "gast", "gast-123")
	for _, p := range []string{"/api/admin/services", "/api/admin/registry?path=HKLM", "/api/admin/ports", "/api/security/sessions",
		"/api/update/status", "/api/settings", "/api/invites", "/api/remote/clipboard", "/api/sys/procicon?pid=1"} {
		if s := v.json("GET", p, "", nil); s != 403 {
			t.Errorf("Ansicht-Rolle GET %s: %d", p, s)
		}
	}
	for _, p := range []string{"/api/admin/services", "/api/admin/power", "/api/security/ipfilter", "/api/security/tls", "/api/invites"} {
		if s := v.json("POST", p, "{}", nil); s != 403 {
			t.Errorf("Ansicht-Rolle POST %s: %d", p, s)
		}
	}
}

func TestSelfLockoutProtection(t *testing.T) {
	e := newEnv(t, nil)
	a := e.client()
	a.login(t, "admin", "richtig-123")
	// IP-Filter ohne eigene Adresse wird abgelehnt
	if s := a.json("POST", "/api/security/ipfilter", `{"allow":["10.9.9.0/24"]}`, nil); s != 409 {
		t.Fatalf("IP-Filter ohne eigene Adresse: %d", s)
	}
	if s := a.json("POST", "/api/security/ipfilter", `{"allow":["127.0.0.1","10.9.9.0/24"]}`, nil); s != 200 {
		t.Fatalf("IP-Filter mit eigener Adresse: %d", s)
	}
	// Zugriffsregeln, nach denen man selbst kein Admin mehr ist
	if s := a.json("POST", "/api/security/access", `{"rules":[{"sid":"S-1-5-32-545","role":"admin"}]}`, nil); s != 409 {
		t.Fatalf("Selbstaussperrung über Zugriffsregeln: %d", s)
	}
	if s := a.json("POST", "/api/security/access", `{"rules":[{"sid":"`+adminSID+`","role":"admin"},{"sid":"S-1-5-32-545","role":"view"}]}`, nil); s != 200 {
		t.Fatalf("gültige Zugriffsregeln: %d", s)
	}
	if s := a.json("POST", "/api/security/access", `{"rules":[{"sid":"x","role":"gott"}]}`, nil); s != 409 && s != 400 {
		t.Fatalf("ungültige Rolle: %d", s)
	}
}

func TestSessionsAndKill(t *testing.T) {
	e := newEnv(t, nil)
	a, g := e.client(), e.client()
	a.login(t, "admin", "richtig-123")
	g.login(t, "gast", "gast-123")
	var res struct {
		Sessions []struct{ Key, Name, Agent string }
		Self     string
	}
	if st := a.json("GET", "/api/security/sessions", "", &res); st != 200 {
		t.Fatalf("Liste: %d", st)
	}
	if len(res.Sessions) != 2 {
		t.Fatalf("Sitzungen: %+v", res)
	}
	var other string
	for _, s := range res.Sessions {
		if s.Key != res.Self {
			other = s.Key
		}
	}
	if s := a.json("POST", "/api/security/sessions/kill", `{"key":"`+res.Self+`"}`, nil); s != 400 {
		t.Fatalf("eigene Sitzung beenden: %d", s)
	}
	if s := a.json("POST", "/api/security/sessions/kill", `{"key":"`+other+`"}`, nil); s != 200 {
		t.Fatalf("fremde Sitzung beenden: %d", s)
	}
	if s := g.json("GET", "/api/me", "", nil); s != 401 {
		t.Fatalf("beendete Sitzung noch gültig: %d", s)
	}
}

func TestInviteGuest(t *testing.T) {
	e := newEnv(t, nil)
	a := e.client()
	a.login(t, "admin", "richtig-123")
	var inv struct {
		Link   string
		Invite struct{ ID string }
	}
	if s := a.json("POST", "/api/invites", `{"minutes":30,"control":false,"note":"Support"}`, &inv); s != 200 {
		t.Fatalf("Einladung: %d", s)
	}
	token := inv.Link[strings.Index(inv.Link, "#/einladung/")+len("#/einladung/"):]
	gst := e.client()
	if s := gst.json("POST", "/auth/invite", `{"token":"`+inv.Invite.ID+`.falsch"}`, nil); s != 401 {
		t.Fatalf("falscher Token: %d", s)
	}
	if s := gst.json("POST", "/auth/invite", `{"token":"`+token+`"}`, nil); s != 200 {
		t.Fatalf("Einlösen: %d", s)
	}
	var me struct {
		CSRF     string
		Role     string
		Features map[string]any
	}
	gst.json("GET", "/api/me", "", &me)
	gst.csrf = me.CSRF
	if me.Features["guest"] != true || me.Role != "view" {
		t.Fatalf("Gast: %+v", me)
	}
	for _, p := range []string{"/api/sys/load", "/api/audit/recent", "/api/sys/drives"} {
		if s := gst.json("GET", p, "", nil); s != 403 {
			t.Errorf("Gast darf %s: %d", p, s)
		}
	}
	if s := e.client().json("POST", "/auth/invite", `{"token":"`+token+`"}`, nil); s != 401 {
		t.Fatalf("zweites Einlösen: %d", s)
	}
	if s := a.json("POST", "/api/invites/revoke", `{"id":"`+inv.Invite.ID+`"}`, nil); s != 200 {
		t.Fatalf("Widerruf: %d", s)
	}
	if s := gst.json("GET", "/api/me", "", nil); s != 401 {
		t.Fatalf("Gast nach Widerruf noch angemeldet: %d", s)
	}
}

func TestTLSUpload(t *testing.T) {
	e := newEnv(t, nil)
	a := e.client()
	a.login(t, "admin", "richtig-123")
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(7), Subject: pkix.Name{CommonName: "pc01.example"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(24 * time.Hour), DNSNames: []string{"pc01.example"}}
	der, _ := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	kb, _ := x509.MarshalPKCS8PrivateKey(key)
	certPEM := string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
	keyPEM := string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: kb}))
	body, _ := json.Marshal(map[string]string{"cert": certPEM, "key": keyPEM})
	var ci struct{ Subject string }
	if s := a.json("POST", "/api/security/tls", string(body), &ci); s != 200 || !strings.Contains(ci.Subject, "pc01.example") {
		t.Fatalf("Upload: %d %+v", s, ci)
	}
	c, _ := e.srv.GetCertificate(nil)
	if leaf, _ := x509.ParseCertificate(c.Certificate[0]); leaf.Subject.CommonName != "pc01.example" {
		t.Fatal("neues Zertifikat nicht aktiv")
	}
	other, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	ob, _ := x509.MarshalPKCS8PrivateKey(other)
	body, _ = json.Marshal(map[string]string{"cert": certPEM, "key": string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: ob}))})
	if s := a.json("POST", "/api/security/tls", string(body), nil); s != 400 {
		t.Fatalf("fremder Schlüssel: %d", s)
	}
}

func TestRecoverer(t *testing.T) {
	h := recoverer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { panic("kaputt") }))
	rec := &respRec{h: http.Header{}}
	h.ServeHTTP(rec, &http.Request{Method: "GET", URL: mustURL("/x")})
	if rec.code != 500 {
		t.Fatalf("Panik nicht abgefangen: %d", rec.code)
	}
}

type respRec struct {
	h    http.Header
	code int
}

func (r *respRec) Header() http.Header         { return r.h }
func (r *respRec) Write(b []byte) (int, error) { return len(b), nil }
func (r *respRec) WriteHeader(c int)           { r.code = c }

func mustURL(s string) *url.URL { u, _ := url.Parse(s); return u }

func TestUnlimitedUploadSettings(t *testing.T) {
	e := newEnv(t, nil)
	c := e.client()
	c.login(t, "admin", "richtig-123")
	var v settingsView
	if c.json("GET", "/api/settings", "", &v) != 200 || v.UploadMaxMB != 0 {
		t.Fatalf("Standardwert: %+v", v)
	}
	target := "/api/files/upload?dir=" + url.QueryEscape(t.TempDir()) + "&name=test.bin&overwrite=1"
	body := strings.Repeat("x", (1<<20)+1)
	check := func(want int) {
		t.Helper()
		if got := c.req("POST", target, body, "", true).StatusCode; got != want {
			t.Fatalf("Upload bei %d MiB: HTTP %d statt %d", v.UploadMaxMB, got, want)
		}
	}
	check(200)
	for _, limit := range []int{1, 0, 4096, 0} {
		v.UploadMaxMB = limit
		data, err := json.Marshal(v)
		if err != nil || c.json("POST", "/api/settings", string(data), nil) != 200 {
			t.Fatal("Einstellungen nicht gespeichert", err)
		}
		v = settingsView{UploadMaxMB: -1}
		if c.json("GET", "/api/settings", "", &v) != 200 || v.UploadMaxMB != limit {
			t.Fatalf("Uploadgrenze: %d statt %d", v.UploadMaxMB, limit)
		}
		if limit == 1 {
			check(413)
		} else {
			check(200)
		}
	}
}
