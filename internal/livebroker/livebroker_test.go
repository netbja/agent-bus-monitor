package livebroker

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func accountFolder(t *testing.T) string {
	t.Helper()
	d, err := account()
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// The account's folder is refused in a test, whatever the environment says.
func TestRefusesTheAccountsFolder(t *testing.T) {
	live := accountFolder(t)
	for _, env := range []string{"", "?", t.TempDir()} {
		t.Setenv(Env, env)
		t.Setenv("HOME", t.TempDir())
		for _, p := range []string{live, filepath.Join(live, "demo.db"), filepath.Join(live, "broker.sock"), live + "/../broker/x"} {
			if err := Refuse(p); !errors.Is(err, ErrLive) {
				t.Errorf("%s=%q %s: %v", Env, env, p, err)
			}
		}
	}
}

// So is the folder the run began with (an XDG_DATA_HOME of the person's), also through a link.
func TestRefusesTheFolderTheRunNames(t *testing.T) {
	live, other := t.TempDir(), t.TempDir()
	t.Setenv(Env, "/nowhere"+string(filepath.ListSeparator)+live)
	link := filepath.Join(other, "link")
	if err := os.Symlink(live, link); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{live, filepath.Join(live, "demo.db"), link, filepath.Join(link, "demo.db")} {
		if err := Refuse(p); !errors.Is(err, ErrLive) {
			t.Errorf("%s: %v", p, err)
		}
	}
	for _, p := range []string{other, filepath.Join(other, "demo.db"), live + "x"} {
		if err := Refuse(p); err != nil {
			t.Errorf("a test's own %s: %v", p, err)
		}
	}
}

func TestFolders(t *testing.T) {
	sep := string(filepath.ListSeparator)
	acc := accountFolder(t)
	for name, c := range map[string]struct {
		env    map[string]string
		inTest bool
		want   string
	}{
		"a data home":     {map[string]string{"HOME": "/h", "XDG_DATA_HOME": "/d"}, false, acc + sep + "/d/agentbus/broker"},
		"a home":          {map[string]string{"HOME": "/h"}, false, acc + sep + "/h/.local/share/agentbus/broker"},
		"no home":         {nil, false, acc},
		"a test's home":   {map[string]string{"HOME": "/h", "XDG_DATA_HOME": "/d"}, true, acc},
		"the outer run's": {map[string]string{"HOME": "/h", Env: "/first"}, false, "/first"},
	} {
		if got := Folders(func(k string) string { return c.env[k] }, c.inTest); got != c.want {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
}

// A program a test starts is refused too: by the variable it inherits, and with an
// environment of its own, by the test binary above it.
func TestRefusesWhatATestStarts(t *testing.T) {
	// A build of its own: testing.Testing() is true in this binary.
	src := filepath.Join(t.TempDir(), "probe")
	if out, err := exec.Command("go", "build", "-o", src, "./testdata/probe").CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	live := accountFolder(t)
	for name, c := range map[string]struct {
		env  []string
		via  []string
		skip bool
	}{
		"inherited":            {env: os.Environ()},
		"no environment":       {env: []string{"PATH=" + os.Getenv("PATH")}, skip: runtime.GOOS != "linux"},
		"none, behind a shell": {env: []string{"PATH=" + os.Getenv("PATH")}, via: []string{"sh", "-c", `"$0" "$1"; :`}, skip: runtime.GOOS != "linux"},
	} {
		t.Run(name, func(t *testing.T) {
			if c.skip {
				t.Skip("only Linux says which program started another")
			}
			argv := append(c.via, src, filepath.Join(live, "demo.db"))
			cmd := exec.Command(argv[0], argv[1:]...)
			cmd.Env = c.env
			out, err := cmd.CombinedOutput()
			if err != nil || !strings.Contains(string(out), ErrLive.Error()) {
				t.Errorf("%v %q", err, out)
			}
		})
	}
}
