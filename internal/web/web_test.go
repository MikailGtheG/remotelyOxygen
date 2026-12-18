package web

import (
	"bufio"
	"bytes"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"errors"
	"image"
	"io"
	"math/big"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/MikailGtheG/remotelyOxygen/internal/audit"
	"github.com/MikailGtheG/remotelyOxygen/internal/auth"
	"github.com/MikailGtheG/remotelyOxygen/internal/config"
)

const (
	adminSID = "S-1-5-32-544"
	viewSID  = "S-1-5-21-1-2-3-1001"
)

// stubDesktop: minimaler Desktop für Web-Tests.
type stubDesktop struct{}

func (stubDesktop) Capture() (*image.RGBA, error) {
	return image.NewRGBA(image.Rect(0, 0, 64, 48)), nil
}
func (stubDesktop) MouseMove(int, int)            {}
func (stubDesktop) MouseMovePrimary(int, int)     {}
func (stubDesktop) Screens() (int, int, int, int) { return 64, 48, 64, 48 }
func (stubDesktop) MouseButton(int, bool)         {}
func (stubDesktop) Wheel(int, int)                {}
func (stubDesktop) Key(uint16, bool)              {}
func (stubDesktop) KeyScan(uint16, bool, bool)    {}
func (stubDesktop) Unicode(rune)                  {}
func (stubDesktop) SecureAttention() error        { return nil }
func (stubDesktop) InputDesktopSecure() bool      { return false }

type env struct {
	ts    *httptest.Server
	srv   *Server
	audit *bytes.Buffer
	cfg   *config.Config
}

func newEnv(t *testing.T, oidc *auth.OIDC) *env {
	t.Helper()
	cfg, err := config.Load(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cfg.Access = []config.AccessRule{{SID: adminSID, Role: "admin"}, {SID: viewSID, Role: "view"},
		{Group: "oxy-admins", Role: "admin"}}
	buf := &bytes.Buffer{}
	users := map[string][2]string{"admin": {"richtig-123", adminSID}, "gast": {"gast-123", viewSID}, "fremd": {"fremd-123", "S-1-5-32-545"}}
	srv := New(Options{
		Cfg: cfg, Version: "test", Desktop: stubDesktop{}, Audit: audit.New(buf), OIDC: oidc,
		UI: fstest.MapFS{"index.html": {Data: []byte("<!doctype html><title>UI</title>")}},
		Password: func(a, p string) (string, []string, error) {
			if u, ok := users[a]; ok && u[0] == p {
				return `PC\` + a, []string{u[1]}, nil
			}
			return "", nil, errors.New("falsch")
		},
	})
	ts := httptest.NewTLSServer(srv.Handler())
	t.Cleanup(ts.Close)
	return &env{ts: ts, srv: srv, audit: buf, cfg: cfg}
}

type client struct {
	e    *env
	c    *http.Client
	csrf string
}

func (e *env) client() *client {
	jar, _ := cookiejar.New(nil)
	hc := *e.ts.Client() // eigene Kopie: jeder Testclient braucht seine eigene Cookie-Dose
	c := &hc
	c.Jar = jar
	c.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &client{e: e, c: c}
}

// req: origin "" = eigener Origin, "-" = keiner
func (c *client) req(method, path, body, origin string, csrf bool) *http.Response {
	r, _ := http.NewRequest(method, c.e.ts.URL+path, strings.NewReader(body))
	if body != "" {
		r.Header.Set("Content-Type", "application/json")
	}
	switch origin {
	case "":
		r.Header.Set("Origin", c.e.ts.URL)
	case "-":
	default:
		r.Header.Set("Origin", origin)
	}
	if csrf {
		r.Header.Set("X-Oxygen-CSRF", c.csrf)
	}
	resp, err := c.c.Do(r)
	if err != nil {
		panic(err)
	}
	io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	return resp
}

func (c *client) login(t *testing.T, user, pw string) int {
	t.Helper()
	resp := c.req("POST", "/auth/login", `{"user":"`+user+`","password":"`+pw+`"}`, "", false)
	if resp.StatusCode == 200 {
		r, _ := c.c.Get(c.e.ts.URL + "/api/me")
		var me struct{ CSRF, Role string }
		json.NewDecoder(r.Body).Decode(&me)
		r.Body.Close()
		c.csrf = me.CSRF
	}
	return resp.StatusCode
}

func TestUnauthenticatedEverythingDenied(t *testing.T) {
	e := newEnv(t, nil)
	c := e.client()
	for _, p := range []string{"/api/me", "/api/sys/info", "/api/sys/procs", "/api/files/list?path=/", "/api/files/download?path=/etc/passwd",
		"/api/term?shell=sh", "/api/remote/stream", "/api/remote/input"} {
		if r := c.req("GET", p, "", "", false); r.StatusCode != 401 {
			t.Errorf("GET %s ohne Anmeldung: %d", p, r.StatusCode)
		}
	}
	for _, p := range []string{"/api/sys/kill", "/api/files/upload?dir=/tmp&name=x", "/api/files/delete", "/auth/logout"} {
		if r := c.req("POST", p, "{}", "", false); r.StatusCode != 401 {
			t.Errorf("POST %s ohne Anmeldung: %d", p, r.StatusCode)
		}
	}
	if r := c.req("GET", "/api/gibtsnicht", "", "", false); r.StatusCode != 404 {
		t.Errorf("unbekannter API-Pfad: %d", r.StatusCode)
	}
}

func TestLoginAndCookie(t *testing.T) {
	e := newEnv(t, nil)
	c := e.client()
	if s := c.login(t, "admin", "falsch"); s != 401 {
		t.Fatalf("falsches Passwort: %d", s)
	}
	if s := c.login(t, "fremd", "fremd-123"); s != 401 {
		t.Fatalf("Konto ohne Rolle: %d (muss wie falsches Passwort aussehen)", s)
	}
	for _, o := range []string{"-", "https://evil.example"} {
		if r := c.req("POST", "/auth/login", `{"user":"admin","password":"richtig-123"}`, o, false); r.StatusCode != 403 {
			t.Fatalf("Login mit Origin %q: %d", o, r.StatusCode)
		}
	}
	resp := c.req("POST", "/auth/login", `{"user":"admin","password":"richtig-123"}`, "", false)
	if resp.StatusCode != 200 {
		t.Fatalf("Login: %d", resp.StatusCode)
	}
	sc := resp.Header.Get("Set-Cookie")
	for _, want := range []string{"__Host-oxy_sid=", "Path=/", "HttpOnly", "Secure", "SameSite=Strict"} {
		if !strings.Contains(sc, want) {
			t.Errorf("Cookie ohne %s: %s", want, sc)
		}
	}
	if strings.Contains(strings.ToLower(sc), "domain=") {
		t.Errorf("Cookie mit Domain: %s", sc)
	}
	log := e.audit.String()
	if !strings.Contains(log, `"login.ok"`) || !strings.Contains(log, `"no-role"`) || strings.Contains(log, "richtig-123") {
		t.Errorf("Audit-Log falsch oder enthält Passwort:\n%s", log)
	}
}

func TestLoginThrottle(t *testing.T) {
	e := newEnv(t, nil)
	c := e.client()
	for i := 0; i < loginFailMax; i++ {
		c.login(t, "admin", "falsch")
	}
	if s := c.login(t, "admin", "richtig-123"); s != 429 {
		t.Fatalf("nach %d Fehlversuchen: %d, erwartet 429", loginFailMax, s)
	}
	if s := c.login(t, "gast", "gast-123"); s != 429 {
		t.Fatalf("gleiche IP, anderer Benutzer: %d, erwartet 429", s)
	}
}

func TestCSRFOriginAndRoles(t *testing.T) {
	e := newEnv(t, nil)
	admin := e.client()
	if admin.login(t, "admin", "richtig-123") != 200 {
		t.Fatal("Login admin")
	}
	dir := t.TempDir()
	body := `{"path":"` + filepath.ToSlash(dir) + `/neu"}`
	if r := admin.req("POST", "/api/files/mkdir", body, "", false); r.StatusCode != 403 {
		t.Errorf("ohne CSRF-Token: %d", r.StatusCode)
	}
	admin2 := *admin
	admin2.csrf = "falsch"
	if r := admin2.req("POST", "/api/files/mkdir", body, "", true); r.StatusCode != 403 {
		t.Errorf("falsches CSRF-Token: %d", r.StatusCode)
	}
	if r := admin.req("POST", "/api/files/mkdir", body, "https://evil.example", true); r.StatusCode != 403 {
		t.Errorf("fremder Origin: %d", r.StatusCode)
	}
	if r := admin.req("POST", "/api/files/mkdir", body, "-", true); r.StatusCode != 403 {
		t.Errorf("ohne Origin: %d", r.StatusCode)
	}
	if r := admin.req("POST", "/api/files/mkdir", body, "", true); r.StatusCode != 200 {
		t.Errorf("korrekt: %d", r.StatusCode)
	}
	if r := admin.req("DELETE", "/api/files/delete", body, "", true); r.StatusCode != 405 {
		t.Errorf("DELETE-Methode: %d", r.StatusCode)
	}

	view := e.client()
	if view.login(t, "gast", "gast-123") != 200 {
		t.Fatal("Login gast")
	}
	for _, p := range []string{"/api/me", "/api/sys/info"} {
		if r := view.req("GET", p, "", "", false); r.StatusCode != 200 {
			t.Errorf("view GET %s: %d", p, r.StatusCode)
		}
	}
	for _, p := range []string{"/api/sys/procs", "/api/files/list?path=/", "/api/files/download?path=/etc/hostname", "/api/term?shell=sh"} {
		if r := view.req("GET", p, "", "", false); r.StatusCode != 403 {
			t.Errorf("view GET %s: %d, erwartet 403", p, r.StatusCode)
		}
	}
	for _, p := range []string{"/api/sys/kill", "/api/files/mkdir", "/api/files/delete"} {
		if r := view.req("POST", p, body, "", true); r.StatusCode != 403 {
			t.Errorf("view POST %s: %d, erwartet 403", p, r.StatusCode)
		}
	}
}

func TestSecurityHeaders(t *testing.T) {
	e := newEnv(t, nil)
	r, _ := e.ts.Client().Get(e.ts.URL + "/")
	r.Body.Close()
	h := r.Header
	if csp := h.Get("Content-Security-Policy"); !strings.Contains(csp, "script-src 'self'") || strings.Contains(csp, "unsafe-eval") ||
		strings.Contains(csp, "script-src 'self' 'unsafe-inline'") || !strings.Contains(csp, "frame-ancestors 'none'") {
		t.Errorf("CSP: %s", csp)
	}
	for k, v := range map[string]string{"X-Frame-Options": "DENY", "X-Content-Type-Options": "nosniff", "Strict-Transport-Security": "max-age=31536000"} {
		if h.Get(k) != v {
			t.Errorf("%s = %q", k, h.Get(k))
		}
	}
	r, _ = e.ts.Client().Get(e.ts.URL + "/api/me")
	r.Body.Close()
	if r.Header.Get("Cache-Control") != "no-store" {
		t.Errorf("API ohne no-store")
	}
}

func TestLogoutAndFixation(t *testing.T) {
	e := newEnv(t, nil)
	c := e.client()
	c.login(t, "admin", "richtig-123")
	u, _ := url.Parse(e.ts.URL)
	first := c.c.Jar.Cookies(u)[0].Value
	c.login(t, "admin", "richtig-123") // erneut anmelden: alte Sitzung muss verschwinden
	if e.srv.Sessions().Get(first) != nil {
		t.Fatal("alte Sitzung nach neuem Login noch gültig (Session Fixation)")
	}
	second := c.c.Jar.Cookies(u)[0].Value
	if r := c.req("POST", "/auth/logout", "", "", false); r.StatusCode != 403 {
		t.Fatalf("Logout ohne CSRF: %d", r.StatusCode)
	}
	if r := c.req("POST", "/auth/logout", "", "", true); r.StatusCode != 200 {
		t.Fatalf("Logout: %d", r.StatusCode)
	}
	old := e.client()
	if len(c.c.Jar.Cookies(u)) != 0 {
		t.Error("Cookie nach Logout nicht gelöscht")
	}
	old.c.Jar.SetCookies(u, []*http.Cookie{{Name: auth.CookieName, Value: second}})
	if r := old.req("GET", "/api/me", "", "", false); r.StatusCode != 401 {
		t.Fatalf("Sitzung nach Logout: %d", r.StatusCode)
	}
}

// ---- WebSocket-Origin

func wsDial(t *testing.T, e *env, c *client, path, origin string) int {
	t.Helper()
	status, conn := openSocket(t, e, c, path, origin)
	conn.Close()
	return status
}

func openSocket(t *testing.T, e *env, c *client, path, origin string) (int, *tls.Conn) {
	t.Helper()
	u, _ := url.Parse(e.ts.URL)
	conn, err := tls.Dial("tcp", u.Host, &tls.Config{InsecureSkipVerify: true})
	if err != nil {
		t.Fatal(err)
	}
	var ck []string
	for _, x := range c.c.Jar.Cookies(u) {
		ck = append(ck, x.Name+"="+x.Value)
	}
	key := base64.StdEncoding.EncodeToString(make([]byte, 16))
	conn.Write([]byte("GET " + path + " HTTP/1.1\r\nHost: " + u.Host + "\r\nUpgrade: websocket\r\nConnection: Upgrade\r\n" +
		"Sec-WebSocket-Version: 13\r\nSec-WebSocket-Key: " + key + "\r\nOrigin: " + origin + "\r\nCookie: " + strings.Join(ck, "; ") + "\r\n\r\n"))
	resp, err := http.ReadResponse(bufio.NewReader(conn), nil)
	if err != nil {
		t.Fatal(err)
	}
	return resp.StatusCode, conn
}

func TestLogoutClosesInput(t *testing.T) {
	e := newEnv(t, nil)
	c := e.client()
	c.login(t, "admin", "richtig-123")
	status, conn := openSocket(t, e, c, "/api/remote/input", e.ts.URL)
	defer conn.Close()
	if status != 101 {
		t.Fatalf("upgrade: %d", status)
	}
	if r := c.req("POST", "/auth/logout", "", "", true); r.StatusCode != 200 {
		t.Fatalf("logout: %d", r.StatusCode)
	}
	conn.SetReadDeadline(time.Now().Add(3 * time.Second))
	if _, err := io.Copy(io.Discard, conn); os.IsTimeout(err) {
		t.Fatal("socket still open after logout")
	}
}

func TestWebSocketOriginAndRole(t *testing.T) {
	e := newEnv(t, nil)
	admin := e.client()
	admin.login(t, "admin", "richtig-123")
	if s := wsDial(t, e, admin, "/api/remote/input", "https://evil.example"); s != 403 {
		t.Errorf("Cross-Site-WebSocket: %d", s)
	}
	if s := wsDial(t, e, admin, "/api/remote/input", e.ts.URL); s != 101 {
		t.Errorf("eigener Origin: %d", s)
	}
	view := e.client()
	view.login(t, "gast", "gast-123")
	if s := wsDial(t, e, view, "/api/term?shell=sh", e.ts.URL); s != 403 {
		t.Errorf("Terminal für view: %d", s)
	}
}

// ---- OIDC: Bindung von state an den Browser und Rollen aus Gruppen

func b64(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }

func TestOIDCCallback(t *testing.T) {
	key, _ := rsa.GenerateKey(rand.Reader, 2048)
	var idp *httptest.Server
	var nonce string
	groups := []string{"oxy-admins"}
	idp = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/.well-known/openid-configuration":
			json.NewEncoder(w).Encode(map[string]string{"issuer": idp.URL, "authorization_endpoint": idp.URL + "/auth",
				"token_endpoint": idp.URL + "/token", "jwks_uri": idp.URL + "/jwks"})
		case "/jwks":
			json.NewEncoder(w).Encode(map[string]any{"keys": []map[string]string{{"kty": "RSA", "kid": "k", "n": b64(key.N.Bytes()),
				"e": b64(big.NewInt(int64(key.E)).Bytes())}}})
		case "/token":
			h, _ := json.Marshal(map[string]string{"alg": "RS256", "kid": "k"})
			p, _ := json.Marshal(map[string]any{"iss": idp.URL, "aud": "oxy", "sub": "s1", "preferred_username": "mikail",
				"exp": time.Now().Add(time.Minute).Unix(), "nonce": nonce, "groups": groups})
			in := b64(h) + "." + b64(p)
			d := sha256.Sum256([]byte(in))
			sig, _ := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, d[:])
			json.NewEncoder(w).Encode(map[string]string{"id_token": in + "." + b64(sig)})
		}
	}))
	defer idp.Close()
	o := auth.NewOIDC(config.OIDC{Issuer: idp.URL, ClientID: "oxy", RedirectURL: "https://agent/auth/oidc/callback"}, idp.Client())
	e := newEnv(t, o)

	flow := func(c *client, tamperState bool) *http.Response {
		r, _ := c.c.Get(e.ts.URL + "/auth/oidc/start")
		r.Body.Close()
		loc, _ := url.Parse(r.Header.Get("Location"))
		nonce = loc.Query().Get("nonce")
		state := loc.Query().Get("state")
		if tamperState {
			// Angreifer schiebt seinen eigenen Rücksprung unter (Login-CSRF): Cookie gehört zu anderem state
			other := e.client()
			r2, _ := other.c.Get(e.ts.URL + "/auth/oidc/start")
			r2.Body.Close()
			l2, _ := url.Parse(r2.Header.Get("Location"))
			state = l2.Query().Get("state")
		}
		resp, _ := c.c.Get(e.ts.URL + "/auth/oidc/callback?state=" + url.QueryEscape(state) + "&code=abc")
		resp.Body.Close()
		return resp
	}
	c := e.client()
	if r := flow(c, true); r.Header.Get("Location") != "/?fehler=sso" {
		t.Fatalf("fremder state akzeptiert: %s", r.Header.Get("Location"))
	}
	if r := flow(c, false); r.Header.Get("Location") != "/" {
		t.Fatalf("OIDC-Login: %d %s", r.StatusCode, r.Header.Get("Location"))
	}
	r, _ := c.c.Get(e.ts.URL + "/api/me")
	var me struct{ Name, Role, Source string }
	json.NewDecoder(r.Body).Decode(&me)
	r.Body.Close()
	if me.Name != "mikail" || me.Role != "admin" || me.Source != "oidc" {
		t.Fatalf("Identität: %+v", me)
	}
	groups = []string{"andere-gruppe"}
	if r := flow(e.client(), false); r.Header.Get("Location") != "/?fehler=rolle" {
		t.Fatalf("Gruppe ohne Rolle: %s", r.Header.Get("Location"))
	}
}

func TestActivityRequiresCSRF(t *testing.T) {
	e := newEnv(t, nil)
	c := e.client()
	c.login(t, "gast", "gast-123")
	if r := c.req("POST", "/api/activity", "", "", false); r.StatusCode != 403 {
		t.Fatalf("activity without token: %d", r.StatusCode)
	}
	if r := c.req("POST", "/api/activity", "", "", true); r.StatusCode != 204 {
		t.Fatalf("activity with token: %d", r.StatusCode)
	}
}

func TestBusyTransferPoolAllowsLogout(t *testing.T) {
	e := newEnv(t, nil)
	c := e.client()
	c.login(t, "admin", "richtig-123")
	for i := 0; i < cap(e.srv.bulk); i++ {
		e.srv.bulk <- struct{}{}
	}
	if r := c.req("GET", "/api/files/tree", "", "", false); r.StatusCode != 429 {
		t.Fatalf("transfer limit: %d", r.StatusCode)
	}
	if r := c.req("POST", "/auth/logout", "", "", true); r.StatusCode != 200 {
		t.Fatalf("logout blocked: %d", r.StatusCode)
	}
}

func TestStreamSlotsPerSessionAndRole(t *testing.T) {
	e := newEnv(t, nil)
	srv := e.srv
	view := &auth.Session{Identity: auth.Identity{Name: "gast", Role: config.RoleView}, ID: "v1"}
	adm := &auth.Session{Identity: auth.Identity{Name: "admin", Role: config.RoleAdmin}, ID: "a1"}
	var rel []func()
	for i := 0; i < slotsPerSession; i++ {
		f, ok := srv.acquire(srv.streams, view, true)
		if !ok {
			t.Fatalf("Platz %d verweigert", i)
		}
		rel = append(rel, f)
	}
	if _, ok := srv.acquire(srv.streams, view, true); ok {
		t.Fatal("mehr als slotsPerSession für eine Sitzung")
	}
	// weitere Nicht-Admin-Sitzungen füllen den Anteil für Nicht-Admins
	for i := 0; ; i++ {
		v := &auth.Session{Identity: view.Identity, ID: "v" + strconv.Itoa(i+2)}
		f, ok := srv.acquire(srv.streams, v, true)
		if !ok {
			break
		}
		rel = append(rel, f)
	}
	if len(rel) != lowSlotsMax {
		t.Fatalf("Nicht-Admins belegen %d statt %d Plätze", len(rel), lowSlotsMax)
	}
	f, ok := srv.acquire(srv.streams, adm, true)
	if !ok {
		t.Fatal("Admin ausgesperrt, obwohl Gäste alles belegen wollen")
	}
	rel = append(rel, f)
	for _, f := range rel {
		f()
	}
	if len(srv.slots) != 0 || srv.lowSlots != 0 || len(srv.streams) != 0 {
		t.Fatalf("Plätze nicht freigegeben: %v %d %d", srv.slots, srv.lowSlots, len(srv.streams))
	}
}

func TestMonitorAccess(t *testing.T) {
	e := newEnv(t, nil)
	c := e.client()
	if r := c.req("GET", "/api/remote/monitors", "", "", false); r.StatusCode != 401 {
		t.Fatal("Monitorliste ohne Anmeldung")
	}
	c.login(t, "gast", "gast-123")
	if r := c.req("GET", "/api/remote/monitors", "", "", false); r.StatusCode != 200 {
		t.Fatal("Monitorliste für Betrachter nicht verfügbar")
	}
	if r := c.req("GET", "/api/remote/stream?monitor=unbekannt", "", "", false); r.StatusCode != 409 {
		t.Fatal("Unbekannter Monitor muss abgewiesen werden")
	}
}
