// Package files: Dateiverwaltung im Browser (auflisten, laden, hochladen, Ordner, umbenennen, löschen).
// Berechtigung (Rolle admin), Origin und CSRF prüft die Web-Schicht.
package files

import (
	"archive/zip"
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
	"strconv"
	"strings"
	"sync"
	"time"
)

type Entry struct {
	Name     string    `json:"name"`
	Path     string    `json:"path"`
	Dir      bool      `json:"dir"`
	Link     bool      `json:"link,omitempty"`
	Size     int64     `json:"size"`
	MTime    time.Time `json:"mtime"`
	Hidden   bool      `json:"hidden,omitempty"`
	System   bool      `json:"system,omitempty"`
	ReadOnly bool      `json:"readonly,omitempty"`
	Archive  bool      `json:"archive,omitempty"`
	Mode     string    `json:"mode,omitempty"`  // Unix: rwxr-xr-x
	Owner    string    `json:"owner,omitempty"` // Unix
	Group    string    `json:"group,omitempty"` // Unix
	// nur für Laufwerke/Orte
	Kind  string `json:"kind,omitempty"` // fixed, removable, remote, cdrom, ramdisk, place
	Label string `json:"label,omitempty"`
	Total uint64 `json:"total,omitempty"`
	Free  uint64 `json:"free,omitempty"`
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
			fill(&e, fi)
		} else if fi, err := de.Info(); err == nil {
			fill(&e, fi)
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

func fill(e *Entry, fi os.FileInfo) {
	e.Dir, e.Size, e.MTime = fi.IsDir(), fi.Size(), fi.ModTime()
	if e.Dir {
		e.Size = 0
	}
	fillAttrs(e, fi)
}

// TreeEntry: ein Eintrag eines rekursiven Auflistens, Pfad relativ zum Startordner mit "/".
type TreeEntry struct {
	Rel   string    `json:"rel"`
	Dir   bool      `json:"dir"`
	Size  int64     `json:"size"`
	MTime time.Time `json:"mtime"`
}

// MaxTree begrenzt rekursive Auflistungen (Übertragen, Replizieren, Synchronisieren).
const MaxTree = 200000

// Tree listet einen Ordner rekursiv. Verknüpfungen werden nicht verfolgt (keine Schleifen, kein
// Ausbrechen aus dem gewählten Ordner); nicht lesbare Unterordner werden gezählt und übersprungen.
func Tree(root string) (out []TreeEntry, skipped int, truncated bool, err error) {
	fi, err := os.Lstat(root)
	if err != nil {
		return nil, 0, false, err
	}
	if fi.Mode()&os.ModeSymlink != 0 {
		return nil, 0, false, ErrBadPath
	}
	if !fi.IsDir() {
		return []TreeEntry{{Rel: "", Size: fi.Size(), MTime: fi.ModTime()}}, 0, false, nil
	}
	err = filepath.WalkDir(root, func(p string, d os.DirEntry, werr error) error {
		if werr != nil {
			if p == root {
				return werr
			}
			skipped++
			if d != nil && d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if p == root {
			return nil
		}
		if d.Type()&os.ModeSymlink != 0 || (!d.IsDir() && !d.Type().IsRegular()) {
			skipped++
			return nil
		}
		info, ierr := d.Info()
		if ierr != nil {
			skipped++
			return nil
		}
		if len(out) >= MaxTree {
			truncated = true
			return filepath.SkipAll
		}
		rel, _ := filepath.Rel(root, p)
		te := TreeEntry{Rel: filepath.ToSlash(rel), Dir: d.IsDir(), MTime: info.ModTime()}
		if !te.Dir {
			te.Size = info.Size()
		}
		out = append(out, te)
		return nil
	})
	return out, skipped, truncated, err
}

// ------------------------------------------------------------------ HTTP

// AuditFunc protokolliert eine Dateiaktion (Aktion, Details).
type AuditFunc func(r *http.Request, action string, detail map[string]string)

type Handler struct {
	MaxUpload int64
	Audit     AuditFunc
	mu        sync.RWMutex
}

// SetMaxUpload ändert die Obergrenze zur Laufzeit.
func (h *Handler) SetMaxUpload(n int64) { h.mu.Lock(); h.MaxUpload = n; h.mu.Unlock() }

func (h *Handler) maxUpload() int64 { h.mu.RLock(); defer h.mu.RUnlock(); return h.MaxUpload }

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

// Ein einzelner Laufwerksbuchstabe mit Doppelpunkt bezeichnet im Dateimanager
// immer die Wurzel. Relative Pfade wie C:Ordner bleiben ungültig.
func browserPath(p string) (string, error) {
	if runtime.GOOS == "windows" && len(p) == 2 && p[1] == ':' {
		p += `\`
	}
	return Clean(p)
}

// ListHandler: GET ?path= – leer liefert die Laufwerke bzw. "/".
func (h *Handler) ListHandler(w http.ResponseWriter, r *http.Request) {
	raw := r.URL.Query().Get("path")
	if raw == "" {
		writeJSON(w, map[string]any{"path": "", "parent": "", "entries": Roots(), "places": Places()})
		return
	}
	p, err := browserPath(raw)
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
	total, free := volumeSpace(p)
	writeJSON(w, map[string]any{"path": p, "parent": parent, "entries": es, "total": total, "free": free})
}

// StatHandler: GET ?path= – Eigenschaften eines Eintrags (für Konfliktabfragen und „Eigenschaften“).
func (h *Handler) StatHandler(w http.ResponseWriter, r *http.Request) {
	p, err := browserPath(r.URL.Query().Get("path"))
	if err != nil {
		fail(w, err)
		return
	}
	fi, err := os.Stat(p)
	if err != nil {
		fail(w, err)
		return
	}
	e := Entry{Name: filepath.Base(p), Path: p}
	fill(&e, fi)
	created, accessed := fileTimes(fi)
	writeJSON(w, map[string]any{"entry": e, "created": created, "accessed": accessed})
}

// TreeHandler: GET ?path= – rekursive Liste (relativ, ohne Verknüpfungen), höchstens MaxTree Einträge.
func (h *Handler) TreeHandler(w http.ResponseWriter, r *http.Request) {
	p, err := Clean(r.URL.Query().Get("path"))
	if err != nil {
		fail(w, err)
		return
	}
	es, skipped, truncated, err := Tree(p)
	if err != nil {
		fail(w, err)
		return
	}
	if es == nil {
		es = []TreeEntry{}
	}
	writeJSON(w, map[string]any{"root": p, "entries": es, "skipped": skipped, "truncated": truncated})
}

// FindHandler: GET ?path=&q= – sucht rekursiv nach Namen (Teilstring oder Muster mit * und ?,
// Groß-/Kleinschreibung egal). Höchstens 1000 Treffer und 20 Sekunden.
func (h *Handler) FindHandler(w http.ResponseWriter, r *http.Request) {
	p, err := Clean(r.URL.Query().Get("path"))
	q := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("q")))
	if err != nil || q == "" || len(q) > 255 {
		fail(w, ErrBadPath)
		return
	}
	pattern := q
	if !strings.ContainsAny(q, "*?") {
		pattern = "*" + q + "*"
	}
	if _, err := filepath.Match(pattern, ""); err != nil {
		fail(w, ErrBadPath)
		return
	}
	deadline := time.Now().Add(20 * time.Second)
	var hits []Entry
	truncated := false
	_ = filepath.WalkDir(p, func(fp string, d os.DirEntry, werr error) error {
		if werr != nil {
			if d != nil && d.IsDir() && fp != p {
				return filepath.SkipDir
			}
			return nil
		}
		if r.Context().Err() != nil || time.Now().After(deadline) || len(hits) >= 1000 {
			truncated = true
			return filepath.SkipAll
		}
		if fp == p {
			return nil
		}
		if ok, _ := filepath.Match(pattern, strings.ToLower(d.Name())); ok {
			if fi, err := d.Info(); err == nil {
				e := Entry{Name: d.Name(), Path: fp, Link: d.Type()&os.ModeSymlink != 0}
				fill(&e, fi)
				hits = append(hits, e)
			}
		}
		return nil
	})
	if hits == nil {
		hits = []Entry{}
	}
	writeJSON(w, map[string]any{"path": p, "entries": hits, "truncated": truncated})
}

// ZipHandler: GET ?path= – lädt einen Ordner als ZIP-Archiv (für Browser ohne Zugriff auf lokale Ordner).
func (h *Handler) ZipHandler(w http.ResponseWriter, r *http.Request) {
	p, err := Clean(r.URL.Query().Get("path"))
	if err != nil {
		fail(w, err)
		return
	}
	es, _, truncated, err := Tree(p)
	if err != nil {
		fail(w, err)
		return
	}
	if truncated {
		http.Error(w, "zu viele Dateien für ein ZIP-Archiv", http.StatusRequestEntityTooLarge)
		return
	}
	name := filepath.Base(p)
	if isRoot(p) {
		name = "Laufwerk"
	}
	h.Audit(r, "files.download", map[string]string{"path": p, "zip": "1"})
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name + ".zip"}))
	w.Header().Set("Content-Security-Policy", "sandbox; default-src 'none'")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	zw := zip.NewWriter(w)
	for _, e := range es {
		hdr := &zip.FileHeader{Name: name + "/" + e.Rel, Method: zip.Deflate, Modified: e.MTime}
		if e.Dir {
			hdr.Name += "/"
			hdr.Method = zip.Store
			if _, err := zw.CreateHeader(hdr); err != nil {
				return
			}
			continue
		}
		f, err := os.Open(filepath.Join(p, filepath.FromSlash(e.Rel)))
		if err != nil {
			continue // gesperrte Dateien überspringen
		}
		zf, err := zw.CreateHeader(hdr)
		if err == nil {
			_, err = io.Copy(zf, f)
		}
		f.Close()
		if err != nil {
			return
		}
	}
	_ = zw.Close()
}

// AttrHandler: POST {"path", "readonly"/"hidden"/"system"/"archive": true|false (Windows),
// "mode": "rwxr-xr-x" (Unix), "recursive"}.
func (h *Handler) AttrHandler(w http.ResponseWriter, r *http.Request) {
	var req AttrReq
	if err := json.NewDecoder(io.LimitReader(r.Body, 64<<10)).Decode(&req); err != nil {
		http.Error(w, "ungültige Anfrage", http.StatusBadRequest)
		return
	}
	p, err := Clean(req.Path)
	if err != nil || isRoot(p) {
		fail(w, ErrBadPath)
		return
	}
	apply := func(fp string) error { return setAttrs(fp, req) }
	if req.Recursive {
		err = filepath.WalkDir(p, func(fp string, d os.DirEntry, werr error) error {
			if werr != nil {
				return werr
			}
			if d.Type()&os.ModeSymlink != 0 {
				return nil
			}
			return apply(fp)
		})
	} else {
		err = apply(p)
	}
	if err != nil {
		fail(w, err)
		return
	}
	h.Audit(r, "files.attr", map[string]string{"path": p, "recursive": fmt.Sprint(req.Recursive)})
	writeJSON(w, map[string]string{"path": p})
}

// AttrReq: gewünschte Attribute; nil = nicht ändern.
type AttrReq struct {
	Path      string `json:"path"`
	ReadOnly  *bool  `json:"readonly"`
	Hidden    *bool  `json:"hidden"`
	System    *bool  `json:"system"`
	Archive   *bool  `json:"archive"`
	Mode      string `json:"mode"`
	Recursive bool   `json:"recursive"`
}

// parseMode: "rwxr-xr-x" → 0o755
func parseMode(s string) (os.FileMode, bool) {
	if len(s) != 9 {
		return 0, false
	}
	var m os.FileMode
	for i, c := range s {
		want := "rwx"[i%3]
		switch {
		case byte(c) == want:
			m |= 1 << (8 - i)
		case c != '-':
			return 0, false
		}
	}
	return m, true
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

// Ohne Größenlimit direkt aus dem Request streamen. Bei ausgeschöpftem
// positivem Limit darf auch beim Fortsetzen kein weiteres Byte folgen.
func uploadBody(w http.ResponseWriter, r *http.Request, limit, offset int64) io.Reader {
	if limit == 0 {
		return r.Body
	}
	return http.MaxBytesReader(w, r.Body, limit-offset)
}

// UploadHandler: POST ?dir=&name=[&overwrite=1], Body = Dateiinhalt. Wird erst in eine temporäre Datei
// im Zielordner geschrieben und danach umbenannt – kein halber Upload unter dem Zielnamen.
func (h *Handler) UploadHandler(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	dir, err := browserPath(q.Get("dir"))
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
	var mtime time.Time
	if ms, err := strconv.ParseInt(q.Get("mtime"), 10, 64); err == nil && ms > 0 {
		mtime = time.UnixMilli(ms)
	}
	if off := q.Get("offset"); off != "" {
		if r.URL.Query().Get("append") == "1" {
			h.appendTo(w, r, dst, off, mtime)
		} else {
			h.resume(w, r, dst, off, mtime)
		}
		return
	}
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
	// CreateTemp legt mit 0600 an: neue Dateien bekommen 0644, überschriebene behalten ihre Rechte
	mode := os.FileMode(0o644)
	if fi, err := os.Stat(dst); err == nil {
		mode = fi.Mode().Perm()
	}
	_ = tmp.Chmod(mode)
	body := uploadBody(w, r, h.maxUpload(), 0)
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
	if !mtime.IsZero() {
		_ = os.Chtimes(dst, mtime, mtime)
	}
	h.Audit(r, "files.upload", map[string]string{"path": dst, "bytes": fmt.Sprint(n)})
	writeJSON(w, map[string]any{"path": dst, "size": n})
}

// resume ersetzt das Ziel erst nach vollständiger Übertragung. Bei Fehler bleibt
// die ursprüngliche Datei erhalten. Das Limit gilt für die gesamte Zieldatei.
func (h *Handler) resume(w http.ResponseWriter, r *http.Request, dst, off string, mtime time.Time) {
	offset, err := strconv.ParseInt(off, 10, 64)
	if err != nil || offset < 0 {
		fail(w, ErrBadPath)
		return
	}
	fi, err := os.Lstat(dst)
	if err != nil || !fi.Mode().IsRegular() || fi.Size() != offset {
		http.Error(w, "Fortsetzen nicht möglich: Zieldatei hat sich geändert", http.StatusConflict)
		return
	}
	limit := h.maxUpload()
	if limit > 0 && offset > limit {
		http.Error(w, "Datei zu groß", http.StatusRequestEntityTooLarge)
		return
	}
	src, err := os.Open(dst)
	if err != nil {
		fail(w, err)
		return
	}
	tmp, err := os.CreateTemp(filepath.Dir(dst), ".oxygen-resume-*")
	if err != nil {
		src.Close()
		fail(w, err)
		return
	}
	defer os.Remove(tmp.Name())
	_, err = io.CopyN(tmp, src, offset)
	src.Close()
	var n int64
	if err == nil {
		n, err = io.Copy(tmp, uploadBody(w, r, limit, offset))
	}
	if err == nil {
		err = tmp.Chmod(fi.Mode().Perm())
	}
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = r.Context().Err()
	}
	if err != nil {
		fail(w, err)
		return
	}
	if !mtime.IsZero() {
		_ = os.Chtimes(tmp.Name(), mtime, mtime)
	}
	current, err := os.Lstat(dst)
	if err != nil || !os.SameFile(fi, current) || current.Size() != offset || !current.ModTime().Equal(fi.ModTime()) {
		http.Error(w, "Zieldatei hat sich geändert", http.StatusConflict)
		return
	}
	if err := os.Rename(tmp.Name(), dst); err != nil {
		fail(w, err)
		return
	}
	h.Audit(r, "files.upload", map[string]string{"path": dst, "bytes": fmt.Sprint(n), "resumed_at": off})
	writeJSON(w, map[string]any{"path": dst, "size": offset + n})
}

// appendTo hängt einen Abschnitt direkt an (Datenströme in Abschnitten, ohne die Datei jedes Mal zu kopieren).
// Die Datei muss genau offset Bytes groß sein; schlägt der Abschnitt fehl, wird sie auf offset zurückgekürzt.
func (h *Handler) appendTo(w http.ResponseWriter, r *http.Request, dst, off string, mtime time.Time) {
	offset, err := strconv.ParseInt(off, 10, 64)
	if err != nil || offset < 0 {
		fail(w, ErrBadPath)
		return
	}
	limit := h.maxUpload()
	if limit > 0 && offset > limit {
		http.Error(w, "Datei zu groß", http.StatusRequestEntityTooLarge)
		return
	}
	fi, err := os.Lstat(dst)
	if err != nil || !fi.Mode().IsRegular() || fi.Size() != offset {
		http.Error(w, "Anhängen nicht möglich: Zieldatei hat sich geändert", http.StatusConflict)
		return
	}
	f, err := os.OpenFile(dst, os.O_WRONLY, 0)
	if err != nil {
		fail(w, err)
		return
	}
	// dieselbe Datei wie geprüft (kein Austausch per Link dazwischen) und noch gleich groß
	if cur, err := f.Stat(); err != nil || !os.SameFile(fi, cur) || cur.Size() != offset {
		f.Close()
		http.Error(w, "Anhängen nicht möglich: Zieldatei hat sich geändert", http.StatusConflict)
		return
	}
	if _, err = f.Seek(offset, io.SeekStart); err != nil {
		f.Close()
		fail(w, err)
		return
	}
	n, err := io.Copy(f, uploadBody(w, r, limit, offset))
	if err == nil {
		err = r.Context().Err()
	}
	if err != nil {
		_ = f.Truncate(offset)
		f.Close()
		fail(w, err)
		return
	}
	if err = f.Close(); err != nil {
		fail(w, err)
		return
	}
	if !mtime.IsZero() {
		_ = os.Chtimes(dst, mtime, mtime)
	}
	if r.URL.Query().Get("final") == "1" { // ein Protokolleintrag je Datei, nicht je Abschnitt
		h.Audit(r, "files.upload", map[string]string{"path": dst, "bytes": fmt.Sprint(offset + n), "appended": "1"})
	}
	writeJSON(w, map[string]any{"path": dst, "size": offset + n})
}

type pathReq struct {
	Path      string `json:"path"`
	From      string `json:"from"`
	To        string `json:"to"`
	Recursive bool   `json:"recursive"`
	Trash     bool   `json:"trash"`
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
	if pr.Trash {
		err = moveToTrash(p) // Papierkorb: nicht leere Ordner landen ganz darin
	} else if fi.IsDir() && pr.Recursive {
		err = os.RemoveAll(p) // folgt keinen Verknüpfungen in Unterordner
	} else {
		err = os.Remove(p)
	}
	if err != nil {
		fail(w, err)
		return
	}
	h.Audit(r, "files.delete", map[string]string{"path": p, "recursive": fmt.Sprint(pr.Recursive && fi.IsDir()), "trash": fmt.Sprint(pr.Trash)})
	writeJSON(w, map[string]string{"deleted": p})
}
