package audit

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRecentAndReload(t *testing.T) {
	p := filepath.Join(t.TempDir(), "audit.log")
	l, err := Open(p)
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range []string{"login.ok", "files.upload", "login.fail", "logout"} {
		l.Write(a, "u", "1.2.3.4", nil)
	}
	if r := l.Recent(2, ""); len(r) != 2 || r[0].Action != "logout" || r[1].Action != "login.fail" {
		t.Fatalf("Recent: %+v", r)
	}
	if r := l.Recent(10, "login."); len(r) != 2 || r[0].Action != "login.fail" {
		t.Fatalf("Filter: %+v", r)
	}
	// Neustart: die letzten Einträge kommen aus der Datei zurück
	l2, err := Open(p)
	if err != nil {
		t.Fatal(err)
	}
	if r := l2.Recent(10, ""); len(r) != 4 || r[3].Action != "login.ok" {
		t.Fatalf("nach Neustart: %+v", r)
	}
	if st, _ := os.Stat(p); st.Mode().Perm() != 0o600 {
		t.Fatalf("Rechte %v", st.Mode().Perm())
	}
}

func TestPrune(t *testing.T) {
	path := filepath.Join(t.TempDir(), "audit.log")
	old := `{"time":"2020-01-01T00:00:00Z","action":"login.ok"}` + "\n"
	os.WriteFile(path, []byte(old), 0o600)
	l, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	l.Write("login.fail", "x", "1.2.3.4", nil)
	n, err := l.Prune(30)
	if err != nil || n != 1 {
		t.Fatalf("entfernt %d, %v", n, err)
	}
	l.Write("logout", "x", "", nil)
	b, _ := os.ReadFile(path)
	if strings.Contains(string(b), "2020-01-01") || !strings.Contains(string(b), "login.fail") || !strings.Contains(string(b), "logout") {
		t.Fatalf("Inhalt nach Bereinigung: %s", b)
	}
}
