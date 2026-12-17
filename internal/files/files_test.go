package files

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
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
