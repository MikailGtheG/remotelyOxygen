package files

import (
	"archive/zip"
	"bytes"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestClean(t *testing.T) {
	for _, bad := range []string{"", "relativ/pfad", "//server/share", "/a\x00b", strings.Repeat("a", 5000)} {
		if _, err := Clean(bad); err == nil {
			t.Errorf("%q: Fehler erwartet", bad)
		}
	}
	if p, err := Clean("/tmp/../etc/./passwd"); err != nil || p != "/etc/passwd" {
		t.Errorf("Normalisierung: %q %v", p, err)
	}
}

func TestValidName(t *testing.T) {
	for _, n := range []string{"", ".", "..", "a/b", `a\b`, "x\x00"} {
		if ValidName(n) {
			t.Errorf("%q: ungültig erwartet", n)
		}
	}
	for _, n := range []string{"bericht.pdf", "Übersicht 2026.xlsx", ".bashrc"} {
		if !ValidName(n) {
			t.Errorf("%q: gültig erwartet", n)
		}
	}
}

type rec struct{ actions []string }

func (r *rec) audit(_ *http.Request, a string, d map[string]string) {
	r.actions = append(r.actions, a+" "+d["path"])
}

func TestHandlers(t *testing.T) {
	dir := t.TempDir()
	rc := &rec{}
	h := &Handler{MaxUpload: 1 << 20, Audit: rc.audit}
	do := func(fn http.HandlerFunc, method, target string, body io.Reader) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		fn(w, httptest.NewRequest(method, target, body))
		return w
	}
	q := url.QueryEscape

	// Hochladen
	w := do(h.UploadHandler, "POST", "/u?dir="+q(dir)+"&name="+q("a.html"), strings.NewReader("<script>alert(1)</script>"))
	if w.Code != 200 {
		t.Fatalf("Upload: %d %s", w.Code, w.Body)
	}
	// gleicher Name ohne overwrite → 409, mit overwrite → ok
	if w = do(h.UploadHandler, "POST", "/u?dir="+q(dir)+"&name=a.html", strings.NewReader("x")); w.Code != 409 {
		t.Fatalf("Upload ohne overwrite: %d", w.Code)
	}
	if w = do(h.UploadHandler, "POST", "/u?dir="+q(dir)+"&name=a.html&overwrite=1", strings.NewReader("<b>neu</b>")); w.Code != 200 {
		t.Fatalf("Upload mit overwrite: %d", w.Code)
	}
	// Pfad im Namen → abgelehnt
	if w = do(h.UploadHandler, "POST", "/u?dir="+q(dir)+"&name="+q("../böse"), strings.NewReader("x")); w.Code != 400 {
		t.Fatalf("Name mit ../: %d", w.Code)
	}
	// zu groß → 413, keine Reste
	if w = do(h.UploadHandler, "POST", "/u?dir="+q(dir)+"&name=gross.bin", bytes.NewReader(make([]byte, 2<<20))); w.Code != 413 {
		t.Fatalf("zu groß: %d", w.Code)
	}
	if es, _ := List(dir); len(es) != 1 {
		t.Fatalf("Reste eines abgebrochenen Uploads: %+v", es)
	}

	// Download: nie als HTML ausliefern
	w = do(h.DownloadHandler, "GET", "/d?path="+q(filepath.Join(dir, "a.html")), nil)
	if w.Code != 200 || w.Body.String() != "<b>neu</b>" {
		t.Fatalf("Download: %d %q", w.Code, w.Body)
	}
	if ct := w.Header().Get("Content-Type"); ct != "application/octet-stream" {
		t.Errorf("Content-Type %q", ct)
	}
	if cd := w.Header().Get("Content-Disposition"); !strings.HasPrefix(cd, "attachment") {
		t.Errorf("Content-Disposition %q", cd)
	}
	if csp := w.Header().Get("Content-Security-Policy"); !strings.Contains(csp, "sandbox") {
		t.Errorf("CSP %q", csp)
	}

	// Ordner, Umbenennen, Liste
	if w = do(h.MkdirHandler, "POST", "/m", strings.NewReader(`{"path":"`+filepath.Join(dir, "Ordner")+`"}`)); w.Code != 200 {
		t.Fatalf("mkdir: %d %s", w.Code, w.Body)
	}
	if w = do(h.RenameHandler, "POST", "/r", strings.NewReader(`{"from":"`+filepath.Join(dir, "a.html")+`","to":"`+filepath.Join(dir, "Ordner")+`"}`)); w.Code != 409 {
		t.Fatalf("Umbenennen auf bestehenden Namen: %d", w.Code)
	}
	if w = do(h.RenameHandler, "POST", "/r", strings.NewReader(`{"from":"`+filepath.Join(dir, "a.html")+`","to":"`+filepath.Join(dir, "Ordner", "b.txt")+`"}`)); w.Code != 200 {
		t.Fatalf("Umbenennen: %d %s", w.Code, w.Body)
	}
	w = do(h.ListHandler, "GET", "/l?path="+q(dir), nil)
	if !strings.Contains(w.Body.String(), `"name":"Ordner","path"`) || !strings.Contains(w.Body.String(), `"dir":true`) {
		t.Fatalf("Liste: %s", w.Body)
	}

	// Löschen: nicht leerer Ordner nur mit recursive, Wurzel nie
	if w = do(h.DeleteHandler, "POST", "/x", strings.NewReader(`{"path":"`+filepath.Join(dir, "Ordner")+`"}`)); w.Code == 200 {
		t.Fatal("nicht leerer Ordner ohne recursive gelöscht")
	}
	if w = do(h.DeleteHandler, "POST", "/x", strings.NewReader(`{"path":"`+filepath.Join(dir, "Ordner")+`","recursive":true}`)); w.Code != 200 {
		t.Fatalf("rekursiv löschen: %d", w.Code)
	}
	// Wurzelschutz nur über die Prüffunktion testen – nie einen echten Löschaufruf auf "/" absetzen.
	for _, root := range []string{"/", `C:\`} {
		if root == "/" && !isRoot(root) {
			t.Fatalf("%q nicht als Wurzel erkannt", root)
		}
	}
	if isRoot(dir) {
		t.Fatal("Temp-Ordner fälschlich als Wurzel erkannt")
	}
	want := []string{"files.upload", "files.upload", "files.download", "files.mkdir", "files.rename", "files.delete"}
	for i, a := range want {
		if i >= len(rc.actions) || !strings.HasPrefix(rc.actions[i], a) {
			t.Fatalf("Audit: %v", rc.actions)
		}
	}
}

func TestTreeResumeMtimeTrashAttr(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_DATA_HOME", filepath.Join(dir, "xdg"))
	h := &Handler{MaxUpload: 1 << 20, Audit: (&rec{}).audit}
	do := func(fn http.HandlerFunc, method, target string, body io.Reader) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		fn(w, httptest.NewRequest(method, target, body))
		return w
	}
	q := url.QueryEscape
	work := filepath.Join(dir, "w")
	if err := os.MkdirAll(filepath.Join(work, "a", "b"), 0o755); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(work, "a", "b", "x.txt"), []byte("hallo"), 0o644)
	os.Symlink("/etc", filepath.Join(work, "a", "link"))

	// Tree: relativ, ohne Verknüpfungen
	es, _, trunc, err := Tree(work)
	if err != nil || trunc {
		t.Fatal(err, trunc)
	}
	got := map[string]bool{}
	for _, e := range es {
		got[e.Rel] = e.Dir
	}
	if len(got) != 3 || !got["a"] || !got["a/b"] || got["a/b/x.txt"] {
		t.Fatalf("Tree: %v", got)
	}

	// Upload mit mtime, dann Fortsetzen nur bei passender Größe
	mt := time.Date(2025, 3, 4, 5, 6, 7, 0, time.UTC)
	w := do(h.UploadHandler, "POST", "/u?dir="+q(work)+"&name=big.bin&mtime="+fmt.Sprint(mt.UnixMilli()), strings.NewReader("01234"))
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body)
	}
	if fi, _ := os.Stat(filepath.Join(work, "big.bin")); fi.Mode().Perm() != 0o644 {
		t.Fatalf("Rechte neuer Upload: %v", fi.Mode())
	}
	if fi, _ := os.Stat(filepath.Join(work, "big.bin")); !fi.ModTime().Equal(mt) {
		t.Fatalf("mtime: %v", fi.ModTime())
	}
	if w = do(h.UploadHandler, "POST", "/u?dir="+q(work)+"&name=big.bin&offset=3", strings.NewReader("xx")); w.Code != 409 {
		t.Fatalf("Fortsetzen mit falschem Offset: %d", w.Code)
	}
	if w = do(h.UploadHandler, "POST", "/u?dir="+q(work)+"&name=big.bin&offset=5", strings.NewReader("56789")); w.Code != 200 {
		t.Fatalf("Fortsetzen: %d %s", w.Code, w.Body)
	}
	if b, _ := os.ReadFile(filepath.Join(work, "big.bin")); string(b) != "0123456789" {
		t.Fatalf("Inhalt nach Fortsetzen: %q", b)
	}

	h.MaxUpload = 11
	if w = do(h.UploadHandler, "POST", "/u?dir="+q(work)+"&name=big.bin&offset=10", strings.NewReader("ab")); w.Code != 413 {
		t.Fatalf("Limit beim Fortsetzen: %d", w.Code)
	}
	if b, _ := os.ReadFile(filepath.Join(work, "big.bin")); string(b) != "0123456789" {
		t.Fatalf("fehlgeschlagene Übertragung hat das Ziel geändert: %q", b)
	}
	h.MaxUpload = 1 << 20

	// Suche
	w = do(h.FindHandler, "GET", "/f?path="+q(work)+"&q=X.T", nil)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"name":"x.txt"`) {
		t.Fatalf("Suche: %d %s", w.Code, w.Body)
	}

	// ZIP
	w = do(h.ZipHandler, "GET", "/z?path="+q(filepath.Join(work, "a")), nil)
	zr, err := zip.NewReader(bytes.NewReader(w.Body.Bytes()), int64(w.Body.Len()))
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, f := range zr.File {
		names = append(names, f.Name)
	}
	if strings.Join(names, ",") != "a/b/,a/b/x.txt" {
		t.Fatalf("ZIP: %v", names)
	}

	// Attribute (Unix-Rechte)
	w = do(h.AttrHandler, "POST", "/a", strings.NewReader(`{"path":"`+filepath.Join(work, "big.bin")+`","mode":"rw-------"}`))
	if fi, _ := os.Stat(filepath.Join(work, "big.bin")); w.Code != 200 || fi.Mode().Perm() != 0o600 {
		t.Fatalf("chmod: %d %v", w.Code, fi.Mode())
	}
	if _, ok := parseMode("rwxr-xr-q"); ok {
		t.Fatal("ungültige Rechte akzeptiert")
	}

	// Papierkorb
	w = do(h.DeleteHandler, "POST", "/d", strings.NewReader(`{"path":"`+filepath.Join(work, "a")+`","trash":true}`))
	if w.Code != 200 {
		t.Fatalf("Papierkorb: %d %s", w.Code, w.Body)
	}
	if _, err := os.Stat(filepath.Join(dir, "xdg", "Trash", "files", "a", "b", "x.txt")); err != nil {
		t.Fatal("nicht im Papierkorb:", err)
	}
	info, _ := os.ReadFile(filepath.Join(dir, "xdg", "Trash", "info", "a.trashinfo"))
	if !strings.Contains(string(info), "Path="+filepath.Join(work, "a")) {
		t.Fatalf("trashinfo: %s", info)
	}
}

func TestUnlimitedUploadAndResume(t *testing.T) {
	dir := t.TempDir()
	h := &Handler{Audit: (&rec{}).audit}
	target := "/u?dir=" + url.QueryEscape(dir) + "&name=large.bin"
	for _, suffix := range []string{"", "&offset=2097152"} {
		r := httptest.NewRequest("POST", target+suffix, bytes.NewReader(make([]byte, 2<<20)))
		w := httptest.NewRecorder()
		h.UploadHandler(w, r)
		if w.Code != 200 {
			t.Fatalf("Upload %s: %d %s", suffix, w.Code, w.Body)
		}
	}
	st, err := os.Stat(filepath.Join(dir, "large.bin"))
	if err != nil || st.Size() != 4<<20 {
		t.Fatal("Datei unvollständig", err)
	}
	h.SetMaxUpload(4 << 20)
	w := httptest.NewRecorder()
	h.UploadHandler(w, httptest.NewRequest("POST", target+"&offset=4194304", strings.NewReader("x")))
	if w.Code != 413 {
		t.Fatal("Ausgeschöpftes Limit muss gelten")
	}
}

// Der Inhalt ist hier unerheblich. Nur die Länge des Streams wird geprüft.
type uploadStream struct{}

func (uploadStream) Read(b []byte) (int, error) { return len(b), nil }

func TestStreamAboveFourGiB(t *testing.T) {
	const size = 1<<32 + 1
	r := httptest.NewRequest("POST", "/", io.LimitReader(uploadStream{}, size))
	n, err := io.Copy(io.Discard, uploadBody(httptest.NewRecorder(), r, 0, 0))
	if err != nil || n != size {
		t.Fatalf("Unbegrenzter Stream bei %d Bytes abgebrochen: %v", n, err)
	}
}

func TestUploadAppend(t *testing.T) {
	work := t.TempDir()
	h := &Handler{Audit: func(*http.Request, string, map[string]string) {}}
	q := url.QueryEscape
	do := func(target, body string) int {
		w := httptest.NewRecorder()
		h.UploadHandler(w, httptest.NewRequest("POST", target, strings.NewReader(body)))
		return w.Code
	}
	base := "/u?dir=" + q(work) + "&name=s.bin"
	if c := do(base, "abc"); c != 200 {
		t.Fatalf("erster Abschnitt: %d", c)
	}
	if c := do(base+"&offset=3&append=1", "def"); c != 200 {
		t.Fatalf("anhängen: %d", c)
	}
	if c := do(base+"&offset=3&append=1", "x"); c != 409 { // falscher Stand
		t.Fatalf("falscher Offset: %d", c)
	}
	if c := do(base+"&offset=6&append=1&final=1", "g"); c != 200 {
		t.Fatalf("letzter Abschnitt: %d", c)
	}
	b, _ := os.ReadFile(filepath.Join(work, "s.bin"))
	if string(b) != "abcdefg" {
		t.Fatalf("Inhalt %q", b)
	}
}
