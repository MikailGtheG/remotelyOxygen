package files

import (
	"encoding/json"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func TestWindowsDrive(t *testing.T) {
	h := &Handler{Audit: (&rec{}).audit}
	for _, path := range []string{"C:", "C:/", `C:\`} {
		w := httptest.NewRecorder()
		h.ListHandler(w, httptest.NewRequest("GET", "/?path="+url.QueryEscape(path), nil))
		var v struct {
			Path    string
			Entries []Entry
		}
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &v) != nil || v.Path != `C:\` || v.Entries == nil {
			t.Fatalf("Laufwerksliste für %q: HTTP %d", path, w.Code)
		}
	}
	for _, p := range []string{"C:relativ", `\\server\ordner`, "1:"} {
		if _, err := browserPath(p); err == nil {
			t.Fatal("Unzulässiger Pfad angenommen")
		}
	}
	dir := t.TempDir()
	name := "Übertragung mit Leerzeichen.txt"
	w := httptest.NewRecorder()
	h.UploadHandler(w, httptest.NewRequest("POST", "/?dir="+url.QueryEscape(dir)+"&name="+url.QueryEscape(name), strings.NewReader("Prüfdaten")))
	if w.Code != 200 {
		t.Fatalf("Hochladen: HTTP %d", w.Code)
	}
	w = httptest.NewRecorder()
	h.DownloadHandler(w, httptest.NewRequest("GET", "/?path="+url.QueryEscape(dir+`\`+name), nil))
	if w.Code != 200 || w.Body.String() != "Prüfdaten" {
		t.Fatalf("Herunterladen: HTTP %d", w.Code)
	}
}
