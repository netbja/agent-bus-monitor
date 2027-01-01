package livebroker

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
)

func accountFolder(t *testing.T) string {
	t.Helper()
	d, err := account()
	if err != nil {
		t.Fatal(err)
	}
	return d[0]
}

// The account's folder is refused in a test, whatever the environment says.
func TestRefusesTheAccountsFolder(t *testing.T) {
	live := accountFolder(t)
	for _, env := range []string{"", Value(), Value(t.TempDir())} {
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
	t.Setenv(Env, Value("/nowhere", live))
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

// What cannot be read is not "nothing is live": all is refused.
func TestRefusesAllWhenTheLiveOnesAreUnknown(t *testing.T) {
	for _, v := range []string{"?", "/a:/b", `["here"]`} {
		t.Setenv(Env, v)
		if err := Refuse(t.TempDir()); err == nil {
			t.Errorf("%q: not refused", v)
		}
	}
}

// Any one of the paths is enough, wherever it stands.
func TestRefusesAnyOfThem(t *testing.T) {
	live, mine := t.TempDir(), t.TempDir()
	t.Setenv(Env, Value(live))
	for _, ps := range [][]string{{live, mine}, {mine, live}} {
		if err := Refuse(ps...); !errors.Is(err, ErrLive) {
			t.Errorf("%v: %v", ps, err)
		}
	}
	if err := Refuse(mine, mine); err != nil {
		t.Error(err)
	}
}

// alone is this process with nothing of a test run above it.
func alone(t *testing.T, r run) {
	old := above
	t.Cleanup(func() { above = old })
	above = func() run { return r }
}

func TestPaths(t *testing.T) {
	acc, err := account()
	if err != nil {
		t.Fatal(err)
	}
	all := func(data, config, state, home string) []string {
		return []string{data + "/agentbus/broker", config + "/systemd/user/agentbus-broker.service", state + "/agentbus/broker-supervisor.lock", home + "/Library/LaunchAgents/dev.agentbus.broker.plist"}
	}
	odd := "/d:e\n\"f" // a folder's name may have any of these
	for name, c := range map[string]struct {
		env    map[string]string
		inTest bool
		up     run
		want   []string
	}{
		"homes of their own": {env: map[string]string{"HOME": "/h", "XDG_DATA_HOME": odd, "XDG_CONFIG_HOME": "/c", "XDG_STATE_HOME": "/s"}, want: append(acc[:4:4], all(odd, "/c", "/s", "/h")...)},
		"a home":             {env: map[string]string{"HOME": "/h"}, want: append(acc[:4:4], all("/h/.local/share", "/h/.config", "/h/.local/state", "/h")...)},
		"no home":            {want: acc},
		"a test's home":      {env: map[string]string{"HOME": "/h"}, inTest: true, want: acc},
		"in another run":     {inTest: true, up: run{test: true, live: []string{"/up"}}, want: append([]string{"/up"}, acc...)},
		"marked":             {env: map[string]string{"HOME": "/h", Env: Value("/first")}, want: []string{"/first"}},
	} {
		alone(t, c.up)
		got, err := paths(Paths(func(k string) string { return c.env[k] }, c.inTest))
		if err != nil || !slices.Equal(got, c.want) {
			t.Errorf("%s: %q %v, want %q", name, got, err, c.want)
		}
	}
	alone(t, run{test: true, err: errors.New("unread")})
	if _, err := paths(Paths(func(string) string { return "" }, true)); err == nil {
		t.Error("an unknown run was passed on as a known one")
	}
}

// A program whose test gave it an environment of its own finds what was live in the one
// that the processes above it were started with.
func TestLineage(t *testing.T) {
	type proc struct {
		exe string
		env []string // nil: unreadable
	}
	sh := proc{"/bin/sh", []string{"HOME=/mine"}}
	test := func(env ...string) proc { return proc{"/tmp/b001/x.test", env} }
	at := func(data string) []string {
		return of(func(k string) string { return map[string]string{"HOME": "/p", "XDG_DATA_HOME": data}[k] })
	}
	for name, c := range map[string]struct {
		up   []proc // the parent first
		want run
	}{
		"no test":                       {[]proc{sh, {"/bin/login", nil}}, run{}},
		"a test, behind a shell":        {[]proc{sh, test("HOME=/p", "XDG_DATA_HOME=/custom"), sh}, run{test: true, live: at("/custom")}},
		"a test of a test":              {[]proc{test("HOME=/mine"), test("HOME=/p", "XDG_DATA_HOME=/custom")}, run{test: true, live: at("/custom")}},
		"a marked shell":                {[]proc{sh, {"/bin/sh", []string{Env + "=" + Value("/live")}}}, run{test: true, live: []string{"/live"}}},
		"a test's home in a marked run": {[]proc{test("HOME=/mine"), {"/bin/sh", []string{Env + "=" + Value("/live")}}}, run{test: true, live: []string{"/live"}}},
		"a mark below a test":           {[]proc{{"/bin/sh", []string{Env + "=" + Value("/live")}}, test("HOME=/p", "XDG_DATA_HOME=/custom")}, run{test: true, live: append([]string{"/live"}, at("/custom")...)}},
		"a test that cannot be read":    {[]proc{{"/tmp/x.test", nil}}, run{test: true, err: os.ErrNotExist}},
		"a mark that cannot be read":    {[]proc{{"/bin/sh", []string{Env + "=?"}}}, run{test: true, err: errors.New("any")}},
	} {
		dir := t.TempDir()
		for i, p := range c.up {
			d := filepath.Join(dir, strconv.Itoa(10+i))
			parent := 11 + i
			if i == len(c.up)-1 {
				parent = 1
			}
			err := errors.Join(os.Mkdir(d, 0o700), os.Symlink(p.exe, filepath.Join(d, "exe")),
				os.WriteFile(filepath.Join(d, "stat"), []byte(fmt.Sprintf("%d (a) b) S %d 0", 10+i, parent)), 0o600))
			if p.env != nil {
				err = errors.Join(err, os.WriteFile(filepath.Join(d, "environ"), []byte(strings.Join(p.env, "\x00")+"\x00"), 0o600))
			}
			if err != nil {
				t.Fatal(err)
			}
		}
		got := lineage(dir, 10)
		if got.test != c.want.test || (got.err == nil) != (c.want.err == nil) || c.want.err == nil && !slices.Equal(got.live, c.want.live) {
			t.Errorf("%s: %+v, want %+v", name, got, c.want)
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

// What a service of a test run is started with says so, also when the process that
// starts it knows it by those above it alone. Outside a test run there is no mark.
func TestMark(t *testing.T) {
	t.Setenv(Env, Value("/live"))
	if got := Mark(); !slices.Equal(got, []string{Env + "=" + Value("/live")}) {
		t.Errorf("marked: %q", got)
	}
	t.Setenv(Env, "")
	alone(t, run{})
	if got := Mark(); got != nil {
		t.Errorf("no test run: %q", got)
	}
	alone(t, run{test: true, live: []string{"/up"}})
	if got := Mark(); len(got) != 1 || !strings.Contains(got[0], `"/up"`) {
		t.Errorf("by those above: %q", got)
	}
}
