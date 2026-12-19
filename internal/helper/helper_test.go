package helper

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func req(t *testing.T, h http.Handler, method, path, origin, token, body string) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest(method, "http://127.0.0.1:16501"+path, strings.NewReader(body))
	if origin != "" {
		r.Header.Set("Origin", origin)
	}
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func TestPairingAndAccess(t *testing.T) {
	dir := t.TempDir()
	s, err := New(dir, "test")
	if err != nil {
		t.Fatal(err)
	}
	asked := 0
	allow := true
	s.Approve = func(o string) bool { asked++; return allow && o == "https://pc-a:16500" }
	s.Who = func() (string, string) { return "ADMIN-PC", `FIRMA\mikail` }
	h := s.Handler()
	A, B := "https://pc-a:16500", "https://evil.example"

	// Ohne Origin, mit http-Origin oder fremdem Host: nichts
	if w := req(t, h, "GET", "/v1/hello", "", "", ""); w.Code != 403 {
		t.Fatalf("ohne Origin: %d", w.Code)
	}
	if w := req(t, h, "GET", "/v1/hello", "http://pc-a:16500", "", ""); w.Code != 403 {
		t.Fatalf("http-Origin: %d", w.Code)
	}
	r := httptest.NewRequest("GET", "http://attacker.example:16501/v1/hello", nil)
	r.Header.Set("Origin", A)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != http.StatusMisdirectedRequest {
		t.Fatalf("DNS-Rebinding (fremder Host): %d", w.Code)
	}
	// hello verrät ohne Kopplung weder Rechner noch Benutzer
	if w := req(t, h, "GET", "/v1/hello", A, "", ""); w.Code != 200 || strings.Contains(w.Body.String(), "ADMIN-PC") {
		t.Fatalf("hello ungekoppelt: %d %s", w.Code, w.Body)
	}
	// Dateien ohne Kopplung: 401
	if w := req(t, h, "GET", "/api/files/list?path="+url.QueryEscape(dir), A, "", ""); w.Code != 401 {
		t.Fatalf("Dateien ohne Kopplung: %d", w.Code)
	}
	// Vorabanfrage mit Freigabe für Zugriffe aus dem Netzwerk
	if w := req(t, h, "OPTIONS", "/api/files/list", A, "", ""); w.Code != 204 || w.Header().Get("Access-Control-Allow-Private-Network") != "true" {
		t.Fatalf("Preflight: %d %v", w.Code, w.Header())
	}
	// Ablehnung und Sperrminute
	if w := req(t, h, "POST", "/v1/pair", B, "", ""); w.Code != 403 {
		t.Fatalf("abgelehnte Kopplung: %d", w.Code)
	}
	if w := req(t, h, "POST", "/v1/pair", B, "", ""); w.Code != 429 || asked != 1 {
		t.Fatalf("erneute Rückfrage sofort nach Ablehnung: %d (gefragt %d)", w.Code, asked)
	}
	// Kopplung für A
	w = req(t, h, "POST", "/v1/pair", A, "", "")
	var pr struct{ Token, Computer, User string }
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &pr) != nil || len(pr.Token) < 40 || pr.Computer != "ADMIN-PC" {
		t.Fatalf("Kopplung: %d %s", w.Code, w.Body)
	}
	// Schlüssel nur im Klartext beim Koppeln, gespeichert wird der Hash
	if b, _ := os.ReadFile(filepath.Join(dir, "helper.json")); strings.Contains(string(b), pr.Token) {
		t.Fatal("Schlüssel im Klartext gespeichert")
	}
	if fi, _ := os.Stat(filepath.Join(dir, "helper.json")); fi.Mode().Perm() != 0o600 {
		t.Fatalf("Rechte der Kopplungsdatei: %v", fi.Mode().Perm())
	}
	// Mit Schlüssel: Dateien von A; derselbe Schlüssel von B: nein
	os.WriteFile(filepath.Join(dir, "x.txt"), []byte("hallo"), 0o600)
	if w := req(t, h, "GET", "/api/files/list?path="+url.QueryEscape(dir), A, pr.Token, ""); w.Code != 200 || !strings.Contains(w.Body.String(), "x.txt") {
		t.Fatalf("Liste: %d %s", w.Code, w.Body)
	}
	if w := req(t, h, "GET", "/api/files/list?path="+url.QueryEscape(dir), B, pr.Token, ""); w.Code != 401 {
		t.Fatalf("Schlüssel von fremder Origin: %d", w.Code)
	}
	if w := req(t, h, "GET", "/api/files/download?path="+url.QueryEscape(filepath.Join(dir, "x.txt")), A, pr.Token, ""); w.Body.String() != "hallo" {
		t.Fatalf("Download: %q", w.Body)
	}
	// Kopplung überlebt einen Neustart
	s2, _ := New(dir, "test")
	if w := req(t, s2.Handler(), "GET", "/v1/hello", A, pr.Token, ""); !strings.Contains(w.Body.String(), `"paired":true`) {
		t.Fatalf("nach Neustart: %s", w.Body)
	}
	// Zurückgeben
	if w := req(t, h, "POST", "/v1/unpair", A, pr.Token, ""); w.Code != 200 {
		t.Fatal("unpair")
	}
	if w := req(t, h, "GET", "/api/files/list?path="+url.QueryEscape(dir), A, pr.Token, ""); w.Code != 401 {
		t.Fatal("Schlüssel gilt nach dem Zurückgeben noch")
	}
}
