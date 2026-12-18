package update

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestCompare(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"0.2.0", "0.1.9", 1}, {"0.1.0", "0.1.0", 0}, {"v1.0.0", "1.0.0", 0}, {"1.0.0-beta.1", "1.0.0", -1},
		{"1.0.0-beta.2", "1.0.0-beta.10", -1}, {"1.10.0", "1.9.9", 1}, {"0.1.0-dev", "0.1.0", -1},
	}
	for _, c := range cases {
		if got := Compare(c.a, c.b); got != c.want {
			t.Errorf("Compare(%s, %s) = %d, want %d", c.a, c.b, got, c.want)
		}
	}
}

func TestWindowAndRollout(t *testing.T) {
	at := func(h, m int) time.Time { return time.Date(2026, 1, 1, h, m, 0, 0, time.Local) }
	if !InWindow("03:00-05:00", at(4, 0)) || InWindow("03:00-05:00", at(5, 0)) || InWindow("03:00-05:00", at(2, 59)) {
		t.Error("Fenster am Tag")
	}
	if !InWindow("22:00-04:00", at(23, 30)) || !InWindow("22:00-04:00", at(1, 0)) || InWindow("22:00-04:00", at(12, 0)) {
		t.Error("Fenster über Mitternacht")
	}
	if InWindow("kaputt", at(1, 0)) {
		t.Error("ungültiges Fenster")
	}
	n := 0
	for i := 0; i < 2000; i++ {
		if Eligible(fmt.Sprint("agent", i), "1.2.3", 25) {
			n++
		}
	}
	if n < 350 || n > 650 {
		t.Errorf("Rollout 25 %%: %d von 2000", n)
	}
	if !Eligible("x", "1", 100) {
		t.Error("100 % muss alle erreichen")
	}
}

type fixture struct {
	priv ed25519.PrivateKey
	pub  string
	srv  *httptest.Server
	bin  []byte
	man  []byte
}

func newFixture(t *testing.T, version, channel string, tamper bool) *fixture {
	pub, priv, _ := ed25519.GenerateKey(nil)
	f := &fixture{priv: priv, pub: base64.StdEncoding.EncodeToString(pub), bin: []byte("NEUE-PROGRAMMDATEI-" + version)}
	sum := sha256.Sum256(f.bin)
	m := Manifest{Product: "remotelyOxygen", Version: version, Channel: channel, Published: time.Now().UTC(), Rollout: 100,
		Files: map[string]File{Platform(): {Name: "agent-bin", SHA256: hex.EncodeToString(sum[:]), Size: int64(len(f.bin))}}}
	f.man, _ = json.Marshal(m)
	sig := Sign(f.man, priv)
	f.srv = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/rel/manifest.json":
			w.Write(f.man)
		case "/rel/manifest.json.sig":
			w.Write([]byte(sig))
		case "/rel/agent-bin":
			if tamper {
				w.Write([]byte("MANIPULIERT-" + strings.Repeat("x", len(f.bin)-12)))
				return
			}
			w.Write(f.bin)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fixture) settings() Settings {
	sum := sha256.Sum256(f.srv.Certificate().Raw)
	return Settings{ManifestURL: f.srv.URL + "/rel/manifest.json", PublicKey: f.pub, TLSFingerprint: hex.EncodeToString(sum[:]), Mode: "download"}
}

func TestVerifyRejects(t *testing.T) {
	f := newFixture(t, "0.2.0", "stable", false)
	sig := Sign(f.man, f.priv)
	if _, err := Verify(f.man, []byte(sig), f.pub); err != nil {
		t.Fatal(err)
	}
	bad := append([]byte{}, f.man...)
	bad[10] ^= 1
	if _, err := Verify(bad, []byte(sig), f.pub); err == nil {
		t.Error("verändertes Manifest akzeptiert")
	}
	_, other, _ := ed25519.GenerateKey(nil)
	if _, err := Verify(f.man, []byte(Sign(f.man, other)), f.pub); err == nil {
		t.Error("fremde Signatur akzeptiert")
	}
	if _, err := Verify(f.man, []byte("kaputt"), f.pub); err == nil {
		t.Error("kaputte Signatur akzeptiert")
	}
	// gültig signiert, aber Datei-URL ohne https
	m := Manifest{Product: "remotelyOxygen", Version: "1.0.0", Channel: "stable", Rollout: 100,
		Files: map[string]File{"x": {Name: "a", URL: "http://evil/a", SHA256: strings.Repeat("a", 64), Size: 1}}}
	b, _ := json.Marshal(m)
	if _, err := Verify(b, []byte(Sign(b, f.priv)), f.pub); err == nil {
		t.Error("http-URL akzeptiert")
	}
}

func TestCheckDownloadInstallMirror(t *testing.T) {
	f := newFixture(t, "0.2.0", "stable", false)
	dir := t.TempDir()
	u, err := New(dir, "0.1.0", f.settings())
	if err != nil {
		t.Fatal(err)
	}
	m, err := u.Check(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if st := u.Status(); !st.Newer || !st.Eligible || st.Ready {
		t.Fatalf("Status nach Prüfung: %+v", st)
	}
	if err := u.Download(context.Background(), m); err != nil {
		t.Fatal(err)
	}
	if !u.Status().Ready {
		t.Fatal("nicht bereit nach Download")
	}
	// Austausch einer „laufenden“ Programmdatei
	exe := filepath.Join(dir, "agent.exe")
	os.WriteFile(exe, []byte("ALT"), 0o755)
	if err := swap(exe, filepath.Join(dir, "update", "agent-bin"), m.Files[Platform()].SHA256); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(exe); string(b) != string(f.bin) {
		t.Fatal("neue Datei nicht an Ort und Stelle")
	}
	if b, _ := os.ReadFile(exe + ".old"); string(b) != "ALT" {
		t.Fatal("alte Datei fehlt für Rollback")
	}
	if err := swap(exe, filepath.Join(dir, "update", "agent-bin"), strings.Repeat("0", 64)); err == nil {
		t.Fatal("falscher Hash beim Austausch akzeptiert")
	}
	// Spiegel liefert Originaldateien nur, wenn eingeschaltet
	rec := httptest.NewRecorder()
	u.MirrorHandler(rec, httptest.NewRequest("GET", "/updates/manifest.json", nil))
	if rec.Code != 404 {
		t.Fatal("Spiegel ohne Freigabe aktiv")
	}
	s := f.settings()
	s.Mirror = true
	u.Apply(s)
	for _, n := range []string{"manifest.json", "manifest.json.sig", "agent-bin"} {
		rec = httptest.NewRecorder()
		u.MirrorHandler(rec, httptest.NewRequest("GET", "/updates/"+n, nil))
		if rec.Code != 200 {
			t.Fatalf("Spiegel %s: %d", n, rec.Code)
		}
	}
	for _, n := range []string{"state.json", "../config.json", ".dl-x"} {
		rec = httptest.NewRecorder()
		u.MirrorHandler(rec, httptest.NewRequest("GET", "/updates/"+n, nil))
		if rec.Code != 404 {
			t.Fatalf("Spiegel liefert %s aus", n)
		}
	}
}

func TestTamperedAndPinned(t *testing.T) {
	f := newFixture(t, "0.2.0", "stable", true)
	u, _ := New(t.TempDir(), "0.1.0", f.settings())
	m, err := u.Check(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if err := u.Download(context.Background(), m); err == nil || !strings.Contains(err.Error(), "Prüfsumme") {
		t.Fatalf("manipulierte Datei: %v", err)
	}
	s := f.settings()
	s.TLSFingerprint = strings.Repeat("ab", 32)
	u.Apply(s)
	if _, err := u.Check(context.Background()); err == nil {
		t.Fatal("falscher Zertifikats-Pin akzeptiert")
	}
	beta := newFixture(t, "0.3.0-beta.1", "beta", false)
	u2, _ := New(t.TempDir(), "0.1.0", beta.settings())
	if _, err := u2.Check(context.Background()); err == nil {
		t.Fatal("Beta-Release im Kanal stable akzeptiert")
	}
}

func TestBootRollback(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "agent")
	os.WriteFile(exe, []byte("NEU"), 0o755)
	os.WriteFile(exe+".old", []byte("ALT"), 0o755)
	os.MkdirAll(filepath.Join(dir, "update"), 0o700)
	st := State{Pending: &Pending{From: "0.1.0", To: "0.2.0", Exe: exe}}
	saveState(filepath.Join(dir, "update"), &st)
	for i := 0; i < 3; i++ {
		Boot(dir, "0.2.0", "")
	}
	if b, _ := os.ReadFile(exe); string(b) != "NEU" {
		t.Fatal("zu früh zurückgerollt")
	}
	restarted := ""
	restartFn = func(task string) { restarted = task }
	defer func() { restartFn = restart }()
	Boot(dir, "0.2.0", "")
	if b, _ := os.ReadFile(exe); string(b) != "ALT" || restarted != "remotelyOxygen" {
		t.Fatalf("kein Rollback: %q, Neustart %q", b, restarted)
	}
	st = loadState(filepath.Join(dir, "update"))
	if st.Pending != nil || len(st.History) != 1 || st.History[0].Result != "zurückgerollt" {
		t.Fatalf("Zustand nach Rollback: %+v", st)
	}
}

func TestStateFailurePreservesFiles(t *testing.T) {
	dir := t.TempDir()
	u, err := New(dir, "0.1.0", Settings{})
	if err != nil {
		t.Fatal(err)
	}
	exe := filepath.Join(dir, "agent")
	os.WriteFile(exe, []byte("alt"), 0o755)
	os.WriteFile(filepath.Join(u.dir, "neu"), []byte("neu"), 0o755)
	hash, _, _ := FileSHA256(filepath.Join(u.dir, "neu"))
	if err := os.Mkdir(filepath.Join(u.dir, "state.json.tmp"), 0o700); err != nil {
		t.Fatal(err)
	}
	if u.stageLocked(exe, "0.2.0", File{Name: "neu", SHA256: hash}) == nil || u.st.Pending != nil {
		t.Fatal("Tausch ohne gespeicherten Zustand")
	}
	if b, _ := os.ReadFile(exe); string(b) != "alt" {
		t.Fatal("Original verändert")
	}
	os.WriteFile(exe+".old", []byte("Backup"), 0o755)
	u.st.Pending = &Pending{To: u.version, Exe: exe}
	u.Commit()
	if b, _ := os.ReadFile(exe + ".old"); string(b) != "Backup" || u.st.Pending == nil {
		t.Fatal("Backup trotz fehlgeschlagener Bestätigung entfernt")
	}
}
