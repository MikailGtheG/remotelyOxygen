package update

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

func TestMain(m *testing.M) {
	if os.Getenv("OXY_SWAP_CHILD") == "1" { // spielt den weiterlaufenden Helfer
		time.Sleep(time.Minute)
		os.Exit(0)
	}
	os.Exit(m.Run())
}

// Zwei Updates nacheinander, während der Helfer noch aus der ersten Programmdatei läuft.
func TestSwapWhileHelperRuns(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	exe := filepath.Join(dir, "oxygen-agent.exe")
	data, err := os.ReadFile(self)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(exe, data, 0o755); err != nil {
		t.Fatal(err)
	}
	child := exec.Command(exe)
	child.Env = append(os.Environ(), "OXY_SWAP_CHILD=1")
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	stop := func() { _ = child.Process.Kill(); _, _ = child.Process.Wait() }
	defer stop()
	for _, v := range []string{"zwei", "drei"} {
		src := filepath.Join(dir, "neu")
		if err := os.WriteFile(src, []byte(v), 0o600); err != nil {
			t.Fatal(err)
		}
		sum, _, _ := FileSHA256(src)
		if err := swap(exe, src, sum); err != nil {
			t.Fatalf("Update auf %s: %v", v, err)
		}
		if got, _ := os.ReadFile(exe); string(got) != v {
			t.Fatalf("Programmdatei: %.10q", got)
		}
	}
	if old, _ := os.ReadFile(exe + ".old"); string(old) != "zwei" {
		t.Fatalf("Rollback-Datei: %.10q", old)
	}
	stop()
	if runtime.GOOS == "windows" {
		time.Sleep(500 * time.Millisecond)
	}
	if err := clearOld(exe); err != nil {
		t.Fatal(err)
	}
	if list, _ := filepath.Glob(filepath.Join(dir, "*.old*")); len(list) != 0 {
		t.Fatalf("Reste: %v", list)
	}
}
