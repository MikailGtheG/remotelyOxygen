//go:build !windows

package files

import (
	"errors"
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

// Roots: unter Linux gibt es genau eine Wurzel.
func Roots() []Entry {
	e := Entry{Name: "/", Path: "/", Dir: true, Kind: "fixed", Label: "Dateisystem"}
	e.Total, e.Free = volumeSpace("/")
	return []Entry{e}
}

// Places: Persönlicher Ordner, Schreibtisch und Dokumente des Benutzers, unter dem der Agent läuft.
func Places() []Entry {
	home, err := os.UserHomeDir()
	if err != nil {
		return []Entry{}
	}
	out := []Entry{{Name: "Persönlicher Ordner", Path: home, Dir: true, Kind: "home"}}
	add := func(label, kind string, names ...string) {
		for _, n := range names {
			p := filepath.Join(home, n)
			if fi, err := os.Stat(p); err == nil && fi.IsDir() {
				out = append(out, Entry{Name: label, Path: p, Dir: true, Kind: kind})
				return
			}
		}
	}
	add("Desktop", "desktop", "Schreibtisch", "Desktop")
	add("Dokumente", "documents", "Dokumente", "Documents")
	add("Downloads", "downloads", "Downloads")
	return out
}

func volumeSpace(p string) (total, free uint64) {
	var st syscall.Statfs_t
	if syscall.Statfs(p, &st) != nil {
		return 0, 0
	}
	return st.Blocks * uint64(st.Bsize), st.Bavail * uint64(st.Bsize)
}

var (
	nameMu sync.Mutex
	names  = map[string]string{}
)

func lookup(kind string, id uint32) string {
	key := kind + strconv.Itoa(int(id))
	nameMu.Lock()
	defer nameMu.Unlock()
	if n, ok := names[key]; ok {
		return n
	}
	n := strconv.Itoa(int(id))
	if kind == "u" {
		if u, err := user.LookupId(n); err == nil {
			n = u.Username
		}
	} else if g, err := user.LookupGroupId(n); err == nil {
		n = g.Name
	}
	names[key] = n
	return n
}

func fillAttrs(e *Entry, fi os.FileInfo) {
	e.Hidden = strings.HasPrefix(e.Name, ".")
	e.Mode = fi.Mode().Perm().String()[1:]
	e.ReadOnly = fi.Mode().Perm()&0o222 == 0
	if st, ok := fi.Sys().(*syscall.Stat_t); ok {
		e.Owner, e.Group = lookup("u", st.Uid), lookup("g", st.Gid)
	}
}

func fileTimes(fi os.FileInfo) (created, accessed *time.Time) {
	if st, ok := fi.Sys().(*syscall.Stat_t); ok {
		a := time.Unix(int64(st.Atim.Sec), int64(st.Atim.Nsec))
		return nil, &a
	}
	return nil, nil
}

func setAttrs(p string, req AttrReq) error {
	if req.Mode == "" {
		return nil
	}
	m, ok := parseMode(req.Mode)
	if !ok {
		return ErrBadPath
	}
	return os.Chmod(p, m)
}

// moveToTrash verschiebt nach dem freedesktop.org-Papierkorb des Agent-Benutzers
// ($XDG_DATA_HOME/Trash bzw. ~/.local/share/Trash) – nur auf demselben Dateisystem.
func moveToTrash(p string) error {
	base := os.Getenv("XDG_DATA_HOME")
	if base == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return err
		}
		base = filepath.Join(home, ".local", "share")
	}
	trash := filepath.Join(base, "Trash")
	if err := os.MkdirAll(filepath.Join(trash, "files"), 0o700); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Join(trash, "info"), 0o700); err != nil {
		return err
	}
	name := filepath.Base(p)
	for i := 0; i < 1000; i++ {
		n := name
		if i > 0 {
			ext := filepath.Ext(name)
			n = fmt.Sprintf("%s.%d%s", strings.TrimSuffix(name, ext), i, ext)
		}
		info, err := os.OpenFile(filepath.Join(trash, "info", n+".trashinfo"), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if errors.Is(err, os.ErrExist) {
			continue
		}
		if err != nil {
			return err
		}
		_, err = fmt.Fprintf(info, "[Trash Info]\nPath=%s\nDeletionDate=%s\n", (&urlPath{p}).String(), time.Now().Format("2006-01-02T15:04:05"))
		info.Close()
		if err == nil {
			err = os.Rename(p, filepath.Join(trash, "files", n))
		}
		if err != nil {
			os.Remove(filepath.Join(trash, "info", n+".trashinfo"))
			var le *os.LinkError
			if errors.As(err, &le) && errors.Is(le.Err, syscall.EXDEV) {
				return errors.New("Papierkorb liegt auf einem anderen Datenträger")
			}
		}
		return err
	}
	return os.ErrExist
}

// urlPath kodiert einen Pfad wie in der Trash-Spezifikation verlangt (Prozentkodierung, "/" bleibt).
type urlPath struct{ p string }

func (u *urlPath) String() string {
	var b strings.Builder
	for i := 0; i < len(u.p); i++ {
		c := u.p[i]
		if c == '/' || c == '-' || c == '_' || c == '.' || c == '~' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') {
			b.WriteByte(c)
		} else {
			fmt.Fprintf(&b, "%%%02X", c)
		}
	}
	return b.String()
}
