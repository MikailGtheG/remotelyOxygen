package auth

// OpenID Connect: Authorization Code Flow mit PKCE (S256), state und nonce.
// ID-Tokens werden gegen die JWKS des Anbieters geprüft (RS256, ES256).

import (
	"context"
	"crypto"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/MikailGtheG/remotelyOxygen/internal/config"
)

const (
	oidcPendingTTL = 10 * time.Minute
	clockSkew      = 60 * time.Second
)

type discovery struct {
	Issuer                string `json:"issuer"`
	AuthorizationEndpoint string `json:"authorization_endpoint"`
	TokenEndpoint         string `json:"token_endpoint"`
	JWKSURI               string `json:"jwks_uri"`
}

type pending struct {
	verifier, nonce string
	created         time.Time
}

type OIDC struct {
	cfg   config.OIDC
	httpc *http.Client
	now   func() time.Time

	mu        sync.Mutex
	disc      *discovery
	keys      map[string]crypto.PublicKey
	keysAt    time.Time
	pendingBy map[string]pending // state → Daten
}

// Claims: was wir aus dem ID-Token übernehmen.
type Claims struct {
	Subject  string
	Name     string
	Groups   []string
	Issuer   string
	Audience []string
}

func NewOIDC(cfg config.OIDC, httpc *http.Client) *OIDC {
	if httpc == nil {
		httpc = &http.Client{Timeout: 10 * time.Second}
	}
	if len(cfg.Scopes) == 0 {
		cfg.Scopes = []string{"openid", "profile", "email", "groups"}
	}
	if cfg.GroupsClaim == "" {
		cfg.GroupsClaim = "groups"
	}
	return &OIDC{cfg: cfg, httpc: httpc, now: time.Now, pendingBy: map[string]pending{}}
}

func (o *OIDC) DisplayName() string {
	if o.cfg.DisplayName != "" {
		return o.cfg.DisplayName
	}
	return "Single Sign-On"
}

func (o *OIDC) getJSON(ctx context.Context, u string, v any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return err
	}
	resp, err := o.httpc.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%s: HTTP %d", u, resp.StatusCode)
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(v)
}

func (o *OIDC) discover(ctx context.Context) (*discovery, error) {
	o.mu.Lock()
	d := o.disc
	o.mu.Unlock()
	if d != nil {
		return d, nil
	}
	var nd discovery
	if err := o.getJSON(ctx, strings.TrimRight(o.cfg.Issuer, "/")+"/.well-known/openid-configuration", &nd); err != nil {
		return nil, err
	}
	if nd.Issuer != o.cfg.Issuer {
		return nil, fmt.Errorf("Issuer stimmt nicht: %q ≠ %q", nd.Issuer, o.cfg.Issuer)
	}
	for _, e := range []string{nd.AuthorizationEndpoint, nd.TokenEndpoint, nd.JWKSURI} {
		if !strings.HasPrefix(e, "https://") {
			return nil, fmt.Errorf("OIDC-Endpunkt ohne https: %q", e)
		}
	}
	o.mu.Lock()
	o.disc = &nd
	o.mu.Unlock()
	return &nd, nil
}

// Start liefert die Weiterleitungs-URL zum Anbieter und den state (für das Bindungs-Cookie).
func (o *OIDC) Start(ctx context.Context) (redirect, state string, err error) {
	d, err := o.discover(ctx)
	if err != nil {
		return "", "", err
	}
	state, nonce, verifier := Token(24), Token(24), Token(48)
	ch := sha256.Sum256([]byte(verifier))
	q := url.Values{
		"response_type":         {"code"},
		"client_id":             {o.cfg.ClientID},
		"redirect_uri":          {o.cfg.RedirectURL},
		"scope":                 {strings.Join(o.cfg.Scopes, " ")},
		"state":                 {state},
		"nonce":                 {nonce},
		"code_challenge":        {base64.RawURLEncoding.EncodeToString(ch[:])},
		"code_challenge_method": {"S256"},
	}
	o.mu.Lock()
	now := o.now()
	for k, p := range o.pendingBy {
		if now.Sub(p.created) > oidcPendingTTL {
			delete(o.pendingBy, k)
		}
	}
	if len(o.pendingBy) > 10000 {
		o.mu.Unlock()
		return "", "", errors.New("zu viele offene Anmeldungen")
	}
	o.pendingBy[state] = pending{verifier: verifier, nonce: nonce, created: now}
	o.mu.Unlock()
	sep := "?"
	if strings.Contains(d.AuthorizationEndpoint, "?") {
		sep = "&"
	}
	return d.AuthorizationEndpoint + sep + q.Encode(), state, nil
}

// Finish tauscht den Code ein und prüft das ID-Token. state wird nur einmal akzeptiert.
func (o *OIDC) Finish(ctx context.Context, state, code string) (*Claims, error) {
	o.mu.Lock()
	p, ok := o.pendingBy[state]
	delete(o.pendingBy, state)
	o.mu.Unlock()
	if !ok || o.now().Sub(p.created) > oidcPendingTTL {
		return nil, errors.New("unbekannter oder abgelaufener state")
	}
	d, err := o.discover(ctx)
	if err != nil {
		return nil, err
	}
	form := url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {code},
		"redirect_uri":  {o.cfg.RedirectURL},
		"code_verifier": {p.verifier},
	}
	if o.cfg.ClientSecret == "" {
		form.Set("client_id", o.cfg.ClientID)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, d.TokenEndpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	if o.cfg.ClientSecret != "" {
		req.SetBasicAuth(url.QueryEscape(o.cfg.ClientID), url.QueryEscape(o.cfg.ClientSecret))
	}
	resp, err := o.httpc.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	var tr struct {
		IDToken string `json:"id_token"`
		Error   string `json:"error"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&tr); err != nil {
		return nil, fmt.Errorf("Token-Antwort: %w", err)
	}
	if resp.StatusCode != http.StatusOK || tr.IDToken == "" {
		return nil, fmt.Errorf("Token-Endpunkt: HTTP %d %s", resp.StatusCode, tr.Error)
	}
	return o.verify(ctx, tr.IDToken, p.nonce)
}

func b64(s string) ([]byte, error) {
	return base64.RawURLEncoding.DecodeString(strings.TrimRight(s, "="))
}

func (o *OIDC) verify(ctx context.Context, raw, nonce string) (*Claims, error) {
	parts := strings.Split(raw, ".")
	if len(parts) != 3 {
		return nil, errors.New("ID-Token: kein JWS")
	}
	hb, err := b64(parts[0])
	if err != nil {
		return nil, err
	}
	var hdr struct {
		Alg string `json:"alg"`
		Kid string `json:"kid"`
		Typ string `json:"typ"`
	}
	if err := json.Unmarshal(hb, &hdr); err != nil {
		return nil, err
	}
	if hdr.Alg != "RS256" && hdr.Alg != "ES256" {
		return nil, fmt.Errorf("ID-Token: Algorithmus %q nicht erlaubt", hdr.Alg) // insbesondere kein "none"/HS256
	}
	sig, err := b64(parts[2])
	if err != nil {
		return nil, err
	}
	key, err := o.key(ctx, hdr.Kid)
	if err != nil {
		return nil, err
	}
	digest := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	switch hdr.Alg {
	case "RS256":
		pk, ok := key.(*rsa.PublicKey)
		if !ok || pk.N.BitLen() < 2048 {
			return nil, errors.New("ID-Token: Schlüssel passt nicht zu RS256")
		}
		if err := rsa.VerifyPKCS1v15(pk, crypto.SHA256, digest[:], sig); err != nil {
			return nil, errors.New("ID-Token: Signatur ungültig")
		}
	case "ES256":
		pk, ok := key.(*ecdsa.PublicKey)
		if !ok || pk.Curve != elliptic.P256() || len(sig) != 64 {
			return nil, errors.New("ID-Token: Schlüssel passt nicht zu ES256")
		}
		r, s := new(big.Int).SetBytes(sig[:32]), new(big.Int).SetBytes(sig[32:])
		if !ecdsa.Verify(pk, digest[:], r, s) {
			return nil, errors.New("ID-Token: Signatur ungültig")
		}
	default:
		return nil, fmt.Errorf("ID-Token: Algorithmus %q nicht erlaubt", hdr.Alg) // insbesondere kein "none"/HS256
	}

	pb, err := b64(parts[1])
	if err != nil {
		return nil, err
	}
	var c map[string]any
	if err := json.Unmarshal(pb, &c); err != nil {
		return nil, err
	}
	now := o.now()
	str := func(k string) string { s, _ := c[k].(string); return s }
	num := func(k string) (time.Time, bool) {
		f, ok := c[k].(float64)
		return time.Unix(int64(f), 0), ok
	}
	if str("iss") != o.cfg.Issuer {
		return nil, errors.New("ID-Token: falscher Issuer")
	}
	var aud []string
	switch a := c["aud"].(type) {
	case string:
		aud = []string{a}
	case []any:
		for _, x := range a {
			if s, ok := x.(string); ok {
				aud = append(aud, s)
			}
		}
	}
	found := false
	for _, a := range aud {
		found = found || a == o.cfg.ClientID
	}
	if !found {
		return nil, errors.New("ID-Token: nicht für diesen Client ausgestellt")
	}
	if len(aud) > 1 && str("azp") != o.cfg.ClientID {
		return nil, errors.New("ID-Token: azp passt nicht")
	}
	exp, ok := num("exp")
	if !ok || now.After(exp.Add(clockSkew)) {
		return nil, errors.New("ID-Token: abgelaufen")
	}
	if iat, ok := num("iat"); ok && iat.After(now.Add(clockSkew)) {
		return nil, errors.New("ID-Token: aus der Zukunft")
	}
	if n := str("nonce"); n == "" || subtle.ConstantTimeCompare([]byte(n), []byte(nonce)) != 1 {
		return nil, errors.New("ID-Token: nonce passt nicht")
	}
	cl := &Claims{Subject: str("sub"), Issuer: str("iss"), Audience: aud}
	for _, k := range []string{"preferred_username", "email", "name", "sub"} {
		if cl.Name = str(k); cl.Name != "" {
			break
		}
	}
	if g, ok := c[o.cfg.GroupsClaim].([]any); ok {
		for _, x := range g {
			if s, ok := x.(string); ok {
				cl.Groups = append(cl.Groups, s)
			}
		}
	}
	if cl.Subject == "" {
		return nil, errors.New("ID-Token: sub fehlt")
	}
	return cl, nil
}

// key liefert den Schlüssel zur kid; bei unbekannter kid wird die JWKS höchstens einmal pro Minute neu geladen.
func (o *OIDC) key(ctx context.Context, kid string) (crypto.PublicKey, error) {
	o.mu.Lock()
	k, ok := o.keys[kid]
	stale := o.now().Sub(o.keysAt) > time.Minute
	o.mu.Unlock()
	if ok {
		return k, nil
	}
	if !stale && o.keys != nil {
		return nil, errors.New("ID-Token: unbekannte kid")
	}
	d, err := o.discover(ctx)
	if err != nil {
		return nil, err
	}
	var set struct {
		Keys []struct {
			Kty, Kid, Use, Alg, N, E, Crv, X, Y string
		} `json:"keys"`
	}
	if err := o.getJSON(ctx, d.JWKSURI, &set); err != nil {
		return nil, err
	}
	keys := map[string]crypto.PublicKey{}
	for _, jk := range set.Keys {
		if jk.Use != "" && jk.Use != "sig" {
			continue
		}
		switch jk.Kty {
		case "RSA":
			n, err1 := b64(jk.N)
			e, err2 := b64(jk.E)
			if err1 != nil || err2 != nil || len(e) > 4 {
				continue
			}
			keys[jk.Kid] = &rsa.PublicKey{N: new(big.Int).SetBytes(n), E: int(new(big.Int).SetBytes(e).Int64())}
		case "EC":
			if jk.Crv != "P-256" {
				continue
			}
			x, err1 := b64(jk.X)
			y, err2 := b64(jk.Y)
			if err1 != nil || err2 != nil || len(x) != 32 || len(y) != 32 {
				continue
			}
			// crypto/ecdh prüft, ob der Punkt auf der Kurve liegt (Schutz vor Invalid-Curve-Angriffen)
			if _, err := ecdh.P256().NewPublicKey(append(append([]byte{4}, x...), y...)); err != nil {
				continue
			}
			keys[jk.Kid] = &ecdsa.PublicKey{Curve: elliptic.P256(), X: new(big.Int).SetBytes(x), Y: new(big.Int).SetBytes(y)}
		}
	}
	o.mu.Lock()
	o.keys, o.keysAt = keys, o.now()
	k, ok = keys[kid]
	o.mu.Unlock()
	if !ok {
		return nil, errors.New("ID-Token: unbekannte kid")
	}
	return k, nil
}
