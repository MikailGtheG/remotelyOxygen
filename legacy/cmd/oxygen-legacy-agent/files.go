package main

// Dateitransfer: dieselbe API wie internal/files des Agenten (Go-1.10-Fassung). Kein Größenlimit,
// Uploads erst in eine temporäre Datei, Download immer als Anhang, keine UNC-Pfade.

import (
	"archive/zip"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/ioutil"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"
)

type entry struct {
	Name     string    `json:"name"`
	Path     string    `json:"path"`
	Dir      bool      `json:"dir"`
	Size     int64     `json:"size"`
	MTime    time.Time `json:"mtime"`
	Hidden   bool      `json:"hidden,omitempty"`
	System   bool      `json:"system,omitempty"`
	ReadOnly bool      `json:"readonly,omitempty"`
	Archive  bool      `json:"archive,omitempty"`
	Kind     string    `json:"kind,omitempty"`
	Label    string    `json:"label,omitempty"`
	Total    uint64    `json:"total,omitempty"`
	Free     uint64    `json:"free,omitempty"`
}

type treeEntry struct {
	Rel   string    `json:"rel"`
	Dir   bool      `json:"dir"`
	Size  int64     `json:"size"`
	MTime time.Time `json:"mtime"`
}

type attrReq struct {
	Path      string `json:"path"`
	ReadOnly  *bool  `json:"readonly"`
	Hidden    *bool  `json:"hidden"`
	System    *bool  `json:"system"`
	Archive   *bool  `json:"archive"`
	Recursive bool   `json:"recursive"`
}

var errBadPath = errors.New("ungültiger Pfad")
var errStop = errors.New("stop")

const maxTree = 200000

func cleanPath(p string) (string, error) {
	if p == "" || strings.ContainsRune(p, 0) || len(p) > 4096 {
		return "", errBadPath
	}
	if runtime.GOOS == "windows" {
		if len(p) == 2 && p[1] == ':' {
			p += `\`
		}
		p = strings.Replace(p, "/", `\`, -1)
		if strings.HasPrefix(p, `\\`) || len(p) < 3 || p[1] != ':' || p[2] != '\\' ||
			!((p[0] >= 'A' && p[0] <= 'Z') || (p[0] >= 'a' && p[0] <= 'z')) {
			return "", errBadPath
		}
	} else if strings.HasPrefix(p, "//") || !strings.HasPrefix(p, "/") {
		return "", errBadPath
	}
	p = filepath.Clean(p)
	if !filepath.IsAbs(p) {
		return "", errBadPath
	}
	return p, nil
}

func isRoot(p string) bool { return filepath.Dir(p) == p }

func validName(n string) bool {
	if n == "" || n == "." || n == ".." || len(n) > 255 || strings.ContainsAny(n, "/\\\x00") {
		return false
	}
	if runtime.GOOS == "windows" {
		if strings.ContainsAny(n, `<>:"|?*`) || strings.HasSuffix(n, ".") || strings.HasSuffix(n, " ") {
			return false
		}
		switch strings.ToUpper(strings.SplitN(n, ".", 2)[0]) {
		case "CON", "PRN", "AUX", "NUL", "COM1", "COM2", "COM3", "COM4", "COM5", "COM6", "COM7", "COM8", "COM9",
			"LPT1", "LPT2", "LPT3", "LPT4", "LPT5", "LPT6", "LPT7", "LPT8", "LPT9":
			return false
		}
	}
	return true
}

func fill(e *entry, fi os.FileInfo) {
	e.Dir, e.Size, e.MTime = fi.IsDir(), fi.Size(), fi.ModTime()
	if e.Dir {
		e.Size = 0
	}
	fileAttrs(e, fi)
}

func listDir(dir string) ([]entry, error) {
	fis, err := ioutil.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	out := make([]entry, 0, len(fis))
	for _, fi := range fis {
		e := entry{Name: fi.Name(), Path: filepath.Join(dir, fi.Name())}
		fill(&e, fi)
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

func tree(root string) (out []treeEntry, skipped int, truncated bool, err error) {
	fi, err := os.Lstat(root)
	if err != nil {
		return nil, 0, false, err
	}
	if fi.Mode()&os.ModeSymlink != 0 {
		return nil, 0, false, errBadPath
	}
	if !fi.IsDir() {
		return []treeEntry{{Size: fi.Size(), MTime: fi.ModTime()}}, 0, false, nil
	}
	err = filepath.Walk(root, func(p string, info os.FileInfo, werr error) error {
		if werr != nil {
			if p == root {
				return werr
			}
			skipped++
			if info != nil && info.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if p == root {
			return nil
		}
		if info.Mode()&os.ModeSymlink != 0 || (!info.IsDir() && !info.Mode().IsRegular()) {
			skipped++
			return nil
		}
		if len(out) >= maxTree {
			truncated = true
			return errStop
		}
		rel, _ := filepath.Rel(root, p)
		te := treeEntry{Rel: filepath.ToSlash(rel), Dir: info.IsDir(), MTime: info.ModTime()}
		if !te.Dir {
			te.Size = info.Size()
		}
		out = append(out, te)
		return nil
	})
	if err == errStop {
		err = nil
	}
	return out, skipped, truncated, err
}

type filesHandler struct {
	audit func(r *http.Request, action string, d map[string]string)
}

func failFile(w http.ResponseWriter, err error) {
	code, msg := http.StatusBadRequest, "Aktion fehlgeschlagen"
	switch {
	case err == errBadPath:
		msg = errBadPath.Error()
	case os.IsNotExist(err):
		code, msg = http.StatusNotFound, "nicht gefunden"
	case os.IsPermission(err):
		code, msg = http.StatusForbidden, "keine Berechtigung"
	case os.IsExist(err):
		code, msg = http.StatusConflict, "existiert bereits"
	}
	http.Error(w, msg, code)
}

func onlyMethod(w http.ResponseWriter, r *http.Request, m string) bool {
	if r.Method != m && !(m == "GET" && r.Method == "HEAD") {
		http.Error(w, "Methode nicht erlaubt", http.StatusMethodNotAllowed)
		return false
	}
	return true
}

func (h *filesHandler) list(w http.ResponseWriter, r *http.Request) {
	if !onlyMethod(w, r, "GET") {
		return
	}
	raw := r.URL.Query().Get("path")
	if raw == "" {
		writeJSON(w, map[string]interface{}{"path": "", "parent": "", "entries": roots(), "places": places()})
		return
	}
	p, err := cleanPath(raw)
	if err != nil {
		failFile(w, err)
		return
	}
	es, err := listDir(p)
	if err != nil {
		failFile(w, err)
		return
	}
	parent := filepath.Dir(p)
	if isRoot(p) {
		parent = ""
	}
	total, free := volumeSpace(p)
	writeJSON(w, map[string]interface{}{"path": p, "parent": parent, "entries": es, "total": total, "free": free})
}

func (h *filesHandler) stat(w http.ResponseWriter, r *http.Request) {
	if !onlyMethod(w, r, "GET") {
		return
	}
	p, err := cleanPath(r.URL.Query().Get("path"))
	if err != nil {
		failFile(w, err)
		return
	}
	fi, err := os.Stat(p)
	if err != nil {
		failFile(w, err)
		return
	}
	e := entry{Name: filepath.Base(p), Path: p}
	fill(&e, fi)
	created, accessed := fileTimes(fi)
	writeJSON(w, map[string]interface{}{"entry": e, "created": created, "accessed": accessed})
}

func (h *filesHandler) tree(w http.ResponseWriter, r *http.Request) {
	if !onlyMethod(w, r, "GET") {
		return
	}
	p, err := cleanPath(r.URL.Query().Get("path"))
	if err != nil {
		failFile(w, err)
		return
	}
	es, skipped, truncated, err := tree(p)
	if err != nil {
		failFile(w, err)
		return
	}
	if es == nil {
		es = []treeEntry{}
	}
	writeJSON(w, map[string]interface{}{"root": p, "entries": es, "skipped": skipped, "truncated": truncated})
}

func (h *filesHandler) find(w http.ResponseWriter, r *http.Request) {
	if !onlyMethod(w, r, "GET") {
		return
	}
	p, err := cleanPath(r.URL.Query().Get("path"))
	q := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("q")))
	if err != nil || q == "" || len(q) > 255 {
		failFile(w, errBadPath)
		return
	}
	pattern := q
	if !strings.ContainsAny(q, "*?") {
		pattern = "*" + q + "*"
	}
	if _, err := filepath.Match(pattern, ""); err != nil {
		failFile(w, errBadPath)
		return
	}
	deadline := time.Now().Add(20 * time.Second)
	hits := []entry{}
	truncated := false
	filepath.Walk(p, func(fp string, info os.FileInfo, werr error) error {
		if werr != nil {
			if info != nil && info.IsDir() && fp != p {
				return filepath.SkipDir
			}
			return nil
		}
		if time.Now().After(deadline) || len(hits) >= 1000 {
			truncated = true
			return errStop
		}
		if fp == p {
			return nil
		}
		if ok, _ := filepath.Match(pattern, strings.ToLower(info.Name())); ok {
			e := entry{Name: info.Name(), Path: fp}
			fill(&e, info)
			hits = append(hits, e)
		}
		return nil
	})
	writeJSON(w, map[string]interface{}{"path": p, "entries": hits, "truncated": truncated})
}

func attachment(w http.ResponseWriter, name, ct string) {
	w.Header().Set("Content-Type", ct)
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name}))
	w.Header().Set("Content-Security-Policy", "sandbox; default-src 'none'")
	w.Header().Set("X-Content-Type-Options", "nosniff")
}

func (h *filesHandler) zip(w http.ResponseWriter, r *http.Request) {
	if !onlyMethod(w, r, "GET") {
		return
	}
	p, err := cleanPath(r.URL.Query().Get("path"))
	if err != nil {
		failFile(w, err)
		return
	}
	es, _, truncated, err := tree(p)
	if err != nil {
		failFile(w, err)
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
	h.audit(r, "files.download", map[string]string{"path": p, "zip": "1"})
	attachment(w, name+".zip", "application/zip")
	zw := zip.NewWriter(w)
	for _, e := range es {
		hdr := &zip.FileHeader{Name: name + "/" + e.Rel, Method: zip.Deflate}
		hdr.SetModTime(e.MTime)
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
			continue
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
	zw.Close()
}

func (h *filesHandler) attr(w http.ResponseWriter, r *http.Request) {
	if !onlyMethod(w, r, "POST") {
		return
	}
	var req attrReq
	if err := json.NewDecoder(io.LimitReader(r.Body, 64<<10)).Decode(&req); err != nil {
		http.Error(w, "ungültige Anfrage", http.StatusBadRequest)
		return
	}
	p, err := cleanPath(req.Path)
	if err != nil || isRoot(p) {
		failFile(w, errBadPath)
		return
	}
	if req.Recursive {
		err = filepath.Walk(p, func(fp string, info os.FileInfo, werr error) error {
			if werr != nil {
				return werr
			}
			if info.Mode()&os.ModeSymlink != 0 {
				return nil
			}
			return setAttrs(fp, req)
		})
	} else {
		err = setAttrs(p, req)
	}
	if err != nil {
		failFile(w, err)
		return
	}
	h.audit(r, "files.attr", map[string]string{"path": p, "recursive": fmt.Sprint(req.Recursive)})
	writeJSON(w, map[string]string{"path": p})
}

func (h *filesHandler) download(w http.ResponseWriter, r *http.Request) {
	if !onlyMethod(w, r, "GET") {
		return
	}
	p, err := cleanPath(r.URL.Query().Get("path"))
	if err != nil {
		failFile(w, err)
		return
	}
	f, err := os.Open(p)
	if err != nil {
		failFile(w, err)
		return
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil || fi.IsDir() {
		failFile(w, errBadPath)
		return
	}
	h.audit(r, "files.download", map[string]string{"path": p})
	attachment(w, filepath.Base(p), "application/octet-stream")
	http.ServeContent(w, r, "", fi.ModTime(), f)
}

// upload: POST ?dir=&name=[&overwrite=1][&offset=N[&append=1]][&mtime=ms] – ohne Größenlimit.
func (h *filesHandler) upload(w http.ResponseWriter, r *http.Request) {
	if !onlyMethod(w, r, "POST") {
		return
	}
	q := r.URL.Query()
	dir, err := cleanPath(q.Get("dir"))
	name := q.Get("name")
	if err != nil || !validName(name) {
		failFile(w, errBadPath)
		return
	}
	dst := filepath.Join(dir, name)
	var mtime time.Time
	if ms, err := strconv.ParseInt(q.Get("mtime"), 10, 64); err == nil && ms > 0 {
		mtime = time.Unix(ms/1000, (ms%1000)*int64(time.Millisecond))
	}
	if off := q.Get("offset"); off != "" {
		h.appendTo(w, r, dst, off, mtime, q.Get("append") == "1", q.Get("final") == "1")
		return
	}
	overwrite := q.Get("overwrite") == "1"
	if fi, err := os.Lstat(dst); err == nil && (!overwrite || fi.IsDir()) {
		failFile(w, os.ErrExist)
		return
	}
	tmp, err := ioutil.TempFile(dir, ".oxygen-upload-")
	if err != nil {
		failFile(w, err)
		return
	}
	n, err := io.Copy(tmp, r.Body)
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err == nil && !overwrite {
		if _, serr := os.Lstat(dst); serr == nil { // zwischenzeitlich angelegt
			err = os.ErrExist
		}
	}
	if err == nil {
		if overwrite {
			os.Remove(dst) // Windows XP: Rename ersetzt keine vorhandene Datei
		}
		err = os.Rename(tmp.Name(), dst)
	}
	if err != nil {
		os.Remove(tmp.Name())
		failFile(w, err)
		return
	}
	if !mtime.IsZero() {
		os.Chtimes(dst, mtime, mtime)
	}
	h.audit(r, "files.upload", map[string]string{"path": dst, "bytes": fmt.Sprint(n)})
	writeJSON(w, map[string]interface{}{"path": dst, "size": n})
}

// appendTo setzt fort bzw. hängt einen Abschnitt an; die Datei muss genau offset Bytes groß sein.
// Bei einem Fehler wird sie auf offset zurückgekürzt.
func (h *filesHandler) appendTo(w http.ResponseWriter, r *http.Request, dst, off string, mtime time.Time, appendMode, final bool) {
	offset, err := strconv.ParseInt(off, 10, 64)
	if err != nil || offset < 0 {
		failFile(w, errBadPath)
		return
	}
	fi, err := os.Lstat(dst)
	if err != nil || !fi.Mode().IsRegular() || fi.Size() != offset {
		http.Error(w, "Fortsetzen nicht möglich: Zieldatei hat sich geändert", http.StatusConflict)
		return
	}
	f, err := os.OpenFile(dst, os.O_WRONLY, 0)
	if err != nil {
		failFile(w, err)
		return
	}
	if cur, err := f.Stat(); err != nil || !os.SameFile(fi, cur) || cur.Size() != offset {
		f.Close()
		http.Error(w, "Fortsetzen nicht möglich: Zieldatei hat sich geändert", http.StatusConflict)
		return
	}
	if _, err = f.Seek(offset, io.SeekStart); err == nil {
		var n int64
		n, err = io.Copy(f, r.Body)
		if err == nil {
			err = f.Close()
			if err == nil {
				if !mtime.IsZero() {
					os.Chtimes(dst, mtime, mtime)
				}
				if final || !appendMode {
					h.audit(r, "files.upload", map[string]string{"path": dst, "bytes": fmt.Sprint(offset + n), "resumed_at": off})
				}
				writeJSON(w, map[string]interface{}{"path": dst, "size": offset + n})
				return
			}
		}
	}
	f.Truncate(offset)
	f.Close()
	failFile(w, err)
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
	if !onlyMethod(w, r, "POST") {
		return pr, false
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 64<<10)).Decode(&pr); err != nil {
		http.Error(w, "ungültige Anfrage", http.StatusBadRequest)
		return pr, false
	}
	return pr, true
}

func (h *filesHandler) mkdir(w http.ResponseWriter, r *http.Request) {
	pr, ok := readReq(w, r)
	if !ok {
		return
	}
	p, err := cleanPath(pr.Path)
	if err == nil && !validName(filepath.Base(p)) {
		err = errBadPath
	}
	if err == nil {
		err = os.Mkdir(p, 0755)
	}
	if err != nil {
		failFile(w, err)
		return
	}
	h.audit(r, "files.mkdir", map[string]string{"path": p})
	writeJSON(w, map[string]string{"path": p})
}

func (h *filesHandler) rename(w http.ResponseWriter, r *http.Request) {
	pr, ok := readReq(w, r)
	if !ok {
		return
	}
	from, err1 := cleanPath(pr.From)
	to, err2 := cleanPath(pr.To)
	if err1 != nil || err2 != nil || isRoot(from) || !validName(filepath.Base(to)) {
		failFile(w, errBadPath)
		return
	}
	if _, err := os.Lstat(to); err == nil {
		failFile(w, os.ErrExist)
		return
	}
	if err := os.Rename(from, to); err != nil {
		failFile(w, err)
		return
	}
	h.audit(r, "files.rename", map[string]string{"from": from, "to": to})
	writeJSON(w, map[string]string{"path": to})
}

// del löscht endgültig (unter XP ohne Papierkorb über diese Schnittstelle).
func (h *filesHandler) del(w http.ResponseWriter, r *http.Request) {
	pr, ok := readReq(w, r)
	if !ok {
		return
	}
	p, err := cleanPath(pr.Path)
	if err != nil || isRoot(p) {
		failFile(w, errBadPath)
		return
	}
	fi, err := os.Lstat(p)
	if err != nil {
		failFile(w, err)
		return
	}
	if pr.Trash {
		http.Error(w, "Papierkorb wird von remotelyOxygen Legacy nicht unterstützt – bitte „Löschen“ verwenden", http.StatusBadRequest)
		return
	}
	if fi.IsDir() && pr.Recursive {
		err = os.RemoveAll(p)
	} else {
		err = os.Remove(p)
	}
	if err != nil {
		failFile(w, err)
		return
	}
	h.audit(r, "files.delete", map[string]string{"path": p, "recursive": fmt.Sprint(pr.Recursive && fi.IsDir())})
	writeJSON(w, map[string]string{"deleted": p})
}
