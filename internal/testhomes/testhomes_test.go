package testhomes

import (
	"os"
	"path/filepath"
	"testing"
)

// go test removes the folder its binary is in when it ends: a folder there
// goes with it, whatever became of the process that made it.
func TestNewIsInGoTestsOwnFolder(t *testing.T) {
	t.Setenv("TMPDIR", t.TempDir())
	dir, remove, err := New("x-")
	if err != nil {
		t.Fatal(err)
	}
	exe, _ := os.Executable()
	if filepath.Dir(dir) != filepath.Dir(exe) {
		t.Errorf("made in %s, want beside the test binary %s", dir, exe)
	}
	if err := remove(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Errorf("%s is left: %v", dir, err)
	}
}

// A binary built with go test -c is in a folder of the caller's: nothing is
// made there.
func TestPlace(t *testing.T) {
	for exe, want := range map[string]string{
		"/tmp/go-build123/b001/agentbus.test":     "/tmp/go-build123/b001",
		"/var/tmp/x/go-build9/b1234/busmon.test":  "/var/tmp/x/go-build9/b1234",
		"/home/u/repo/agentbus.test":              "",
		"/home/u/go-build123/agentbus.test":       "",
		"/home/u/go-builder/b001/agentbus.test":   "",
		"/tmp/go-build123/b001/exe/agentbus.test": "",
		"": "",
	} {
		if got := place(exe); got != want {
			t.Errorf("%q: %q, want %q", exe, got, want)
		}
	}
}

// What a tool left read-only goes too; a link out of the folder is not followed.
func TestRemoveReadOnly(t *testing.T) {
	dir, remove, err := New("x-")
	if err != nil {
		t.Fatal(err)
	}
	deep := filepath.Join(dir, "a", "b")
	if err := os.MkdirAll(deep, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(deep, "f"), nil, 0o400); err != nil {
		t.Fatal(err)
	}
	out := t.TempDir()
	if err := os.Chmod(out, 0o500); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(out, filepath.Join(dir, "a", "link")); err != nil {
		t.Fatal(err)
	}
	for _, d := range []string{deep, filepath.Join(dir, "a")} {
		if err := os.Chmod(d, 0o500); err != nil {
			t.Fatal(err)
		}
	}
	if err := remove(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Errorf("%s is left: %v", dir, err)
	}
	if st, err := os.Stat(out); err != nil || st.Mode().Perm() != 0o500 {
		t.Errorf("a folder outside was changed: %v %v", st, err)
	}
}
