package auth

import (
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/MikailGtheG/remotelyOxygen/internal/config"
)

func TestSessionExpiry(t *testing.T) {
	s := NewStore()
	now := time.Unix(1_000_000, 0)
	s.now = func() time.Time { return now }
	sess := s.Create(Identity{Name: "a", Role: config.RoleAdmin})
	if len(sess.ID) < 40 || sess.ID == sess.CSRF {
		t.Fatalf("Sitzungs-ID zu kurz oder gleich CSRF: %q", sess.ID)
	}
	now = now.Add(29 * time.Minute)
	if s.Get(sess.ID) == nil {
		t.Fatal("nach 29 min Leerlauf abgelaufen")
	}
	now = now.Add(31 * time.Minute)
	if s.Get(sess.ID) != nil {
		t.Fatal("nach 31 min Leerlauf noch gültig")
	}
	// absoluter Ablauf trotz Aktivität
	sess = s.Create(Identity{Name: "b", Role: config.RoleView})
	for i := 0; i < 50; i++ {
		now = now.Add(15 * time.Minute)
		if got := s.Get(sess.ID); (got != nil) != (i < 47+1) {
			t.Fatalf("nach %d h: gültig=%v", (i+1)*15/60, got != nil)
		}
	}
	if !sess.CheckCSRF(sess.CSRF) || sess.CheckCSRF("") || sess.CheckCSRF("x") {
		t.Fatal("CSRF-Prüfung")
	}
}

func TestRoles(t *testing.T) {
	rules := []config.AccessRule{
		{SID: "S-1-5-32-544", Role: config.RoleAdmin},
		{SID: "S-1-5-21-1-2-3-1001", Role: config.RoleView},
		{Group: "oxygen-admins", Role: config.RoleAdmin},
		{Group: "oxygen-view", Role: config.RoleView},
	}
	if r := RoleForSIDs(rules, []string{"S-1-5-21-1-2-3-1001", "s-1-5-32-544"}); r != config.RoleAdmin {
		t.Errorf("Admin-SID: %q", r)
	}
	if r := RoleForSIDs(rules, []string{"S-1-5-32-545"}); r != "" {
		t.Errorf("Benutzer ohne Regel: %q", r)
	}
	if r := RoleForGroups(rules, []string{"oxygen-view"}); r != config.RoleView {
		t.Errorf("OIDC view: %q", r)
	}
	if r := RoleForGroups(rules, []string{"S-1-5-32-544"}); r != "" {
		t.Errorf("SID-Regel darf nicht für OIDC-Gruppen gelten: %q", r)
	}
	if !AtLeast("admin", "view") || AtLeast("view", "admin") || AtLeast("", "view") || AtLeast("admin", "") {
		t.Error("AtLeast")
	}
}

func TestLimiter(t *testing.T) {
	l := NewLimiter(3, time.Minute)
	now := time.Unix(0, 0)
	l.now = func() time.Time { return now }
	for i := 0; i < 3; i++ {
		if l.Blocked("ip:1", "user:x") {
			t.Fatal("zu früh gesperrt")
		}
		l.Fail("ip:1", "user:x")
	}
	if !l.Blocked("ip:2", "user:x") {
		t.Fatal("Benutzer muss auch von anderer IP gesperrt sein")
	}
	if !l.Blocked("ip:1", "user:y") {
		t.Fatal("IP muss auch für anderen Benutzer gesperrt sein")
	}
	now = now.Add(61 * time.Second)
	if l.Blocked("ip:1", "user:x") {
		t.Fatal("nach Ablauf noch gesperrt")
	}
}

// ------------------------------------------------------------------ OIDC gegen einen Test-Anbieter

type fakeIdP struct {
	srv       *httptest.Server
	rsaKey    *rsa.PrivateKey
	ecKey     *ecdsa.PrivateKey
	alg       string // RS256 | ES256 | none | HS256
	claims    func(nonce string) map[string]any
	lastAuth  url.Values
	tamper    bool
	tokenSeen url.Values
}

func newFakeIdP(t *testing.T) *fakeIdP {
	t.Helper()
	f := &fakeIdP{alg: "RS256"}
	f.rsaKey, _ = rsa.GenerateKey(rand.Reader, 2048)
	f.ecKey, _ = ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	f.srv = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/.well-known/openid-configuration":
			_ = json.NewEncoder(w).Encode(map[string]string{"issuer": f.srv.URL, "authorization_endpoint": f.srv.URL + "/authorize",
				"token_endpoint": f.srv.URL + "/token", "jwks_uri": f.srv.URL + "/jwks"})
		case "/jwks":
			e := big.NewInt(int64(f.rsaKey.E)).Bytes()
			_ = json.NewEncoder(w).Encode(map[string]any{"keys": []map[string]string{
				{"kty": "RSA", "kid": "r1", "use": "sig", "n": b64u(f.rsaKey.N.Bytes()), "e": b64u(e)},
				{"kty": "EC", "kid": "e1", "crv": "P-256", "x": b64u(pad32(f.ecKey.X.Bytes())), "y": b64u(pad32(f.ecKey.Y.Bytes()))},
			}})
		case "/token":
			_ = r.ParseForm()
			f.tokenSeen = r.PostForm
			nonce := f.lastAuth.Get("nonce")
			_ = json.NewEncoder(w).Encode(map[string]string{"id_token": f.sign(f.claims(nonce))})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(f.srv.Close)
	f.claims = func(nonce string) map[string]any {
		return map[string]any{"iss": f.srv.URL, "aud": "oxygen", "sub": "u1", "preferred_username": "mikail",
			"exp": time.Now().Add(5 * time.Minute).Unix(), "iat": time.Now().Unix(), "nonce": nonce,
			"groups": []string{"oxygen-admins"}}
	}
	return f
}

func b64u(b []byte) string  { return base64.RawURLEncoding.EncodeToString(b) }
func pad32(b []byte) []byte { return append(make([]byte, 32-len(b)), b...) }

func (f *fakeIdP) sign(claims map[string]any) string {
	kid := map[string]string{"RS256": "r1", "ES256": "e1", "HS256": "r1", "none": "r1"}[f.alg]
	h, _ := json.Marshal(map[string]string{"alg": f.alg, "kid": kid, "typ": "JWT"})
	p, _ := json.Marshal(claims)
	in := b64u(h) + "." + b64u(p)
	d := sha256.Sum256([]byte(in))
	var sig []byte
	switch f.alg {
	case "RS256":
		sig, _ = rsa.SignPKCS1v15(rand.Reader, f.rsaKey, crypto.SHA256, d[:])
	case "ES256":
		r, s, _ := ecdsa.Sign(rand.Reader, f.ecKey, d[:])
		sig = append(pad32(r.Bytes()), pad32(s.Bytes())...)
	}
	if f.tamper {
		p2, _ := json.Marshal(map[string]any{"iss": claims["iss"], "aud": "oxygen", "sub": "angreifer",
			"exp": time.Now().Add(time.Hour).Unix(), "nonce": claims["nonce"], "groups": []string{"oxygen-admins"}})
		in = b64u(h) + "." + b64u(p2)
	}
	return in + "." + b64u(sig)
}

func (f *fakeIdP) client() *OIDC {
	return NewOIDC(config.OIDC{Issuer: f.srv.URL, ClientID: "oxygen", ClientSecret: "geheim",
		RedirectURL: "https://agent/auth/oidc/callback"}, f.srv.Client())
}

func (f *fakeIdP) login(t *testing.T, o *OIDC) (*Claims, error) {
	t.Helper()
	redirect, state, err := o.Start(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	u, _ := url.Parse(redirect)
	f.lastAuth = u.Query()
	return o.Finish(context.Background(), state, "code123")
}

func TestOIDCFlow(t *testing.T) {
	for _, alg := range []string{"RS256", "ES256"} {
		f := newFakeIdP(t)
		f.alg = alg
		o := f.client()
		c, err := f.login(t, o)
		if err != nil {
			t.Fatalf("%s: %v", alg, err)
		}
		if c.Name != "mikail" || len(c.Groups) != 1 || c.Groups[0] != "oxygen-admins" {
			t.Fatalf("%s: Claims %+v", alg, c)
		}
		q := f.lastAuth
		if q.Get("code_challenge_method") != "S256" || q.Get("code_challenge") == "" || q.Get("nonce") == "" {
			t.Fatalf("PKCE/nonce fehlt: %v", q)
		}
		// PKCE: Verifier im Token-Aufruf passt zur Challenge
		sum := sha256.Sum256([]byte(f.tokenSeen.Get("code_verifier")))
		if b64u(sum[:]) != q.Get("code_challenge") {
			t.Fatal("code_verifier passt nicht zur code_challenge")
		}
	}
}

func TestOIDCRejects(t *testing.T) {
	cases := map[string]func(f *fakeIdP){
		"manipuliertes Token": func(f *fakeIdP) { f.tamper = true },
		"alg none":            func(f *fakeIdP) { f.alg = "none" },
		"alg HS256":           func(f *fakeIdP) { f.alg = "HS256" },
		"falsche Audience":    func(f *fakeIdP) { f.patch(func(c map[string]any) { c["aud"] = "anderer-client" }) },
		"falscher Issuer":     func(f *fakeIdP) { f.patch(func(c map[string]any) { c["iss"] = "https://evil.example" }) },
		"abgelaufen": func(f *fakeIdP) {
			f.patch(func(c map[string]any) { c["exp"] = time.Now().Add(-2 * time.Minute).Unix() })
		},
		"nonce falsch":         func(f *fakeIdP) { f.patch(func(c map[string]any) { c["nonce"] = "fremd" }) },
		"nonce fehlt":          func(f *fakeIdP) { f.patch(func(c map[string]any) { delete(c, "nonce") }) },
		"mehrere aud ohne azp": func(f *fakeIdP) { f.patch(func(c map[string]any) { c["aud"] = []string{"oxygen", "x"} }) },
	}
	for name, mod := range cases {
		f := newFakeIdP(t)
		mod(f)
		_, err := f.login(t, f.client())
		if err == nil {
			t.Errorf("%s: akzeptiert", name)
		} else {
			t.Logf("%-22s → %v", name, err)
		}
	}
}

func (f *fakeIdP) patch(fn func(map[string]any)) {
	orig := f.claims
	f.claims = func(n string) map[string]any { c := orig(n); fn(c); return c }
}

func TestOIDCStateSingleUse(t *testing.T) {
	f := newFakeIdP(t)
	o := f.client()
	redirect, state, err := o.Start(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	u, _ := url.Parse(redirect)
	f.lastAuth = u.Query()
	if _, err := o.Finish(context.Background(), state, "c"); err != nil {
		t.Fatal(err)
	}
	if _, err := o.Finish(context.Background(), state, "c"); err == nil || !strings.Contains(err.Error(), "state") {
		t.Fatalf("state zweimal akzeptiert: %v", err)
	}
	if _, err := o.Finish(context.Background(), "erfunden", "c"); err == nil {
		t.Fatal("erfundener state akzeptiert")
	}
}

func TestOIDCIssuerMismatchInDiscovery(t *testing.T) {
	f := newFakeIdP(t)
	o := NewOIDC(config.OIDC{Issuer: f.srv.URL + "/anders", ClientID: "oxygen", RedirectURL: "https://a/cb"}, f.srv.Client())
	if _, _, err := o.Start(context.Background()); err == nil {
		t.Fatal("Discovery mit falschem Issuer akzeptiert")
	}
}

func TestPollingDoesNotRenewSession(t *testing.T) {
	s := NewStore()
	now := time.Unix(1000, 0)
	s.now = func() time.Time { return now }
	v := s.Create(Identity{})
	r := httptest.NewRequest("GET", "/api/sys/load", nil)
	r.AddCookie(&http.Cookie{Name: CookieName, Value: v.ID})
	now = now.Add(25 * time.Minute)
	if s.FromRequest(r) == nil {
		t.Fatal("premature expiry")
	}
	now = now.Add(6 * time.Minute)
	if s.FromRequest(r) != nil || v.Context().Err() == nil {
		t.Fatal("polling renewed session or failed to revoke streams")
	}
}

func TestSessionRevocation(t *testing.T) {
	s := NewStore()
	v := s.Create(Identity{})
	s.Delete(v.ID)
	if v.Context().Err() == nil {
		t.Fatal("logout did not cancel session")
	}
	for _, absolute := range []bool{false, true} {
		s := NewStore()
		if absolute {
			s.Absolute = 30 * time.Millisecond
		} else {
			s.Idle = 30 * time.Millisecond
		}
		v := s.Create(Identity{})
		select {
		case <-v.Context().Done():
		case <-time.After(3 * time.Second):
			t.Fatal("session not cancelled without requests")
		}
	}
}

func TestGuestRevocation(t *testing.T) {
	s := NewStore()
	v := s.Create(Identity{}, func(x *Session) {
		x.Guest = true
		x.GuestUntil = time.Now().Add(50 * time.Millisecond)
	})
	select {
	case <-v.Context().Done():
	case <-time.After(3 * time.Second):
		t.Fatal("Gast nach Ablauf noch verbunden")
	}
	v = s.Create(Identity{})
	if !s.Kill(PublicKey(v.ID)) || v.Context().Err() == nil {
		t.Fatal("Widerruf hat die Sitzung nicht abgebrochen")
	}
}
