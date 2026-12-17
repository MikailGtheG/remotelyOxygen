// Package files: Dateiverwaltung im Browser (auflisten, laden, hochladen, Ordner, umbenennen, löschen).
// Berechtigung (Rolle admin), Origin und CSRF prüft die Web-Schicht.
package files

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"
)

type Entry struct {
	Name  string    `json:"name"`
	Path  string    `json:"path"`
	Dir   bool      `json:"dir"`
	Link  bool      `json:"link,omitempty"`
	Size  int64     `json:"size"`
	MTime time.Time `json:"mtime"`
}

var ErrBadPath = errors.New("ungültiger Pfad")

// Clean prüft und normalisiert einen absoluten Pfad. UNC-/Netzwerkpfade werden abgelehnt: Ein Zugriff
// darauf würde den Agenten (SYSTEM) per SMB an einem fremden Server anmelden.
func Clean(p string) (string, error) {
	if p == "" || strings.ContainsRune(p, 0) || len(p) > 4096 {
		return "", ErrBadPath
	}
	if runtime.GOOS == "windows" {
		p = strings.ReplaceAll(p, "/", `\`)
		if strings.HasPrefix(p, `\\`) || !isDrivePath(p) {
			return "", ErrBadPath
		}
	} else if strings.HasPrefix(p, "//") || !strings.HasPrefix(p, "/") {
		return "", ErrBadPath
	}
	p = filepath.Clean(p)
	if !filepath.IsAbs(p) {
		return "", ErrBadPath
	}
	return p, nil
}

func isDrivePath(p string) bool {
	return len(p) >= 3 && ((p[0] >= 'A' && p[0] <= 'Z') || (p[0] >= 'a' && p[0] <= 'z')) && p[1] == ':' && p[2] == '\\'
}

func isRoot(p string) bool { return filepath.Dir(p) == p }

// ValidName: nur ein einzelner Datei-/Ordnername, keine Pfadtrenner, keine reservierten Namen.
func ValidName(n string) bool {
	if n == "" || n == "." || n == ".." || len(n) > 255 || strings.ContainsAny(n, "/\\\x00") {
		return false
	}
	if runtime.GOOS == "windows" {
		if strings.ContainsAny(n, `<>:"|?*`) || strings.HasSuffix(n, ".") || strings.HasSuffix(n, " ") {
			return false
		}
		base := strings.ToUpper(strings.SplitN(n, ".", 2)[0])
		switch base {
		case "CON", "PRN", "AUX", "NUL", "COM1", "COM2", "COM3", "COM4", "COM5", "COM6", "COM7", "COM8", "COM9",
			"LPT1", "LPT2", "LPT3", "LPT4", "LPT5", "LPT6", "LPT7", "LPT8", "LPT9":
			return false
		}
	}
	return true
}

func List(dir string) ([]Entry, error) {
	des, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	out := make([]Entry, 0, len(des))
	for _, de := range des {
		e := Entry{Name: de.Name(), Path: filepath.Join(dir, de.Name()), Link: de.Type()&os.ModeSymlink != 0}
		if fi, err := os.Stat(e.Path); err == nil { // Ziel von Verknüpfungen
			e.Dir, e.Size, e.MTime = fi.IsDir(), fi.Size(), fi.ModTime()
		} else if fi, err := de.Info(); err == nil {
			e.Dir, e.Size, e.MTime = fi.IsDir(), fi.Size(), fi.ModTime()
		}
		if e.Dir {
			e.Size = 0
		}
		out = append(out, e)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Dir != out[j].Dir {
			return out[i].Dir
		}
		return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
	})
	return out, nil
}

// ------------------------------------------------------------------ HTTP

// AuditFunc protokolliert eine Dateiaktion (Aktion, Details).
type AuditFunc func(r *http.Request, action string, detail map[string]string)

type Handler struct {
	MaxUpload int64
	Audit     AuditFunc
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

func fail(w http.ResponseWriter, err error) {
	code := http.StatusBadRequest
	msg := "Aktion fehlgeschlagen"
	switch {
	case errors.Is(err, ErrBadPath):
		msg = ErrBadPath.Error()
	case errors.Is(err, os.ErrNotExist):
		code, msg = http.StatusNotFound, "nicht gefunden"
	case errors.Is(err, os.ErrPermission):
		code, msg = http.StatusForbidden, "keine Berechtigung"
	case errors.Is(err, os.ErrExist):
		code, msg = http.StatusConflict, "existiert bereits"
	default:
		var me *http.MaxBytesError
		if errors.As(err, &me) {
			code, msg = http.StatusRequestEntityTooLarge, "Datei zu groß"
		}
	}
	http.Error(w, msg, code)
}

// ListHandler: GET ?path= – leer liefert die Laufwerke bzw. "/".
func (h *Handler) ListHandler(w http.ResponseWriter, r *http.Request) {
	raw := r.URL.Query().Get("path")
	if raw == "" {
		writeJSON(w, map[string]any{"path": "", "parent": "", "entries": Roots()})
		return
	}
	p, err := Clean(raw)
	if err != nil {
		fail(w, err)
		return
	}
	es, err := List(p)
	if err != nil {
		fail(w, err)
		return
	}
	parent := filepath.Dir(p)
	if isRoot(p) {
		parent = ""
	}
	writeJSON(w, map[string]any{"path": p, "parent": parent, "entries": es})
}

// DownloadHandler: GET ?path= – immer als Anhang und application/octet-stream, damit der Browser
// hochgeladene HTML/SVG-Dateien nie im Origin des Agenten ausführt.
func (h *Handler) DownloadHandler(w http.ResponseWriter, r *http.Request) {
	p, err := Clean(r.URL.Query().Get("path"))
	if err != nil {
		fail(w, err)
		return
	}
	f, err := os.Open(p)
	if err != nil {
		fail(w, err)
		return
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil || fi.IsDir() {
		fail(w, ErrBadPath)
		return
	}
	h.Audit(r, "files.download", map[string]string{"path": p})
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": filepath.Base(p)}))
	w.Header().Set("Content-Security-Policy", "sandbox; default-src 'none'")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	http.ServeContent(w, r, "", fi.ModTime(), f)
}

// UploadHandler: POST ?dir=&name=[&overwrite=1], Body = Dateiinhalt. Wird erst in eine temporäre Datei
// im Zielordner geschrieben und danach umbenannt – kein halber Upload unter dem Zielnamen.
func (h *Handler) UploadHandler(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	dir, err := Clean(q.Get("dir"))
	if err != nil {
		fail(w, err)
		return
	}
	name := q.Get("name")
	if !ValidName(name) {
		fail(w, ErrBadPath)
		return
	}
	dst := filepath.Join(dir, name)
	overwrite := q.Get("overwrite") == "1"
	if fi, err := os.Lstat(dst); err == nil {
		if !overwrite || fi.IsDir() {
			fail(w, os.ErrExist)
			return
		}
	}
	tmp, err := os.CreateTemp(dir, ".oxygen-upload-*")
	if err != nil {
		fail(w, err)
		return
	}
	body := http.MaxBytesReader(w, r.Body, h.MaxUpload)
	n, err := io.Copy(tmp, body)
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		if !overwrite {
			// Zwischen Prüfung und Umbenennen könnte jemand die Datei angelegt haben: Link statt Rename
			// schlägt dann fehl, statt sie zu überschreiben (wo das Dateisystem Links kann).
			if lerr := os.Link(tmp.Name(), dst); lerr == nil {
				err = os.Remove(tmp.Name())
			} else if _, serr := os.Lstat(dst); serr == nil {
				err = os.ErrExist
			} else {
				err = os.Rename(tmp.Name(), dst)
			}
		} else {
			err = os.Rename(tmp.Name(), dst)
		}
	}
	if err != nil {
		os.Remove(tmp.Name())
		fail(w, err)
		return
	}
	h.Audit(r, "files.upload", map[string]string{"path": dst, "bytes": fmt.Sprint(n)})
	writeJSON(w, map[string]any{"path": dst, "size": n})
}

type pathReq struct {
	Path      string `json:"path"`
	From      string `json:"from"`
	To        string `json:"to"`
	Recursive bool   `json:"recursive"`
}

func readReq(w http.ResponseWriter, r *http.Request) (pathReq, bool) {
	var pr pathReq
	if err := json.NewDecoder(io.LimitReader(r.Body, 64<<10)).Decode(&pr); err != nil {
		http.Error(w, "ungültige Anfrage", http.StatusBadRequest)
		return pr, false
	}
	return pr, true
}

// MkdirHandler: POST {"path": "..."} – legt genau einen Ordner an (Elternordner muss existieren).
func (h *Handler) MkdirHandler(w http.ResponseWriter, r *http.Request) {
	pr, ok := readReq(w, r)
	if !ok {
		return
	}
	p, err := Clean(pr.Path)
	if err == nil && !ValidName(filepath.Base(p)) {
		err = ErrBadPath
	}
	if err == nil {
		err = os.Mkdir(p, 0o755)
	}
	if err != nil {
		fail(w, err)
		return
	}
	h.Audit(r, "files.mkdir", map[string]string{"path": p})
	writeJSON(w, map[string]string{"path": p})
}

// RenameHandler: POST {"from": "...", "to": "..."} – überschreibt nie.
func (h *Handler) RenameHandler(w http.ResponseWriter, r *http.Request) {
	pr, ok := readReq(w, r)
	if !ok {
		return
	}
	from, err1 := Clean(pr.From)
	to, err2 := Clean(pr.To)
	if err1 != nil || err2 != nil || isRoot(from) || !ValidName(filepath.Base(to)) {
		fail(w, ErrBadPath)
		return
	}
	if _, err := os.Lstat(to); err == nil {
		fail(w, os.ErrExist)
		return
	}
	if err := os.Rename(from, to); err != nil {
		fail(w, err)
		return
	}
	h.Audit(r, "files.rename", map[string]string{"from": from, "to": to})
	writeJSON(w, map[string]string{"path": to})
}

// DeleteHandler: POST {"path": "...", "recursive": bool}. Laufwerkswurzeln und "/" sind tabu;
// nicht leere Ordner nur mit recursive=true.
func (h *Handler) DeleteHandler(w http.ResponseWriter, r *http.Request) {
	pr, ok := readReq(w, r)
	if !ok {
		return
	}
	p, err := Clean(pr.Path)
	if err != nil || isRoot(p) {
		fail(w, ErrBadPath)
		return
	}
	fi, err := os.Lstat(p)
	if err != nil {
		fail(w, err)
		return
	}
	if fi.IsDir() && pr.Recursive {
		err = os.RemoveAll(p) // folgt keinen Verknüpfungen in Unterordner
	} else {
		err = os.Remove(p)
	}
	if err != nil {
		fail(w, err)
		return
	}
	h.Audit(r, "files.delete", map[string]string{"path": p, "recursive": fmt.Sprint(pr.Recursive && fi.IsDir())})
	writeJSON(w, map[string]string{"deleted": p})
}
