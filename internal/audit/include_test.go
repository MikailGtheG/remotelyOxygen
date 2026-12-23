package audit

import (
	"path/filepath"
	"testing"
)

func TestInclude(t *testing.T) {
	dir := t.TempDir()
	user, _ := Open(filepath.Join(dir, "a.log"))
	system, _ := Open(filepath.Join(dir, "b.log"))
	user.Write("eins", "", "", nil)
	system.Write("zwei", "", "", nil)
	user.Write("drei", "", "", nil)
	user.Include(filepath.Join(dir, "b.log"))
	user.Include(filepath.Join(dir, "fehlt.log"))
	got := ""
	for _, e := range user.Recent(10, "") {
		got += e.Action + " "
	}
	if got != "drei zwei eins " {
		t.Fatal(got)
	}
}
