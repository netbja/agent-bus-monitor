package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/redis/go-redis/v9"

	"github.com/netbja/agent-bus-monitor/broker"
	"github.com/netbja/agent-bus-monitor/broker/client"
	"github.com/netbja/agent-bus-monitor/broker/server"
	"github.com/netbja/agent-bus-monitor/broker/wire"
	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/internal/agentcaller"
	"github.com/netbja/agent-bus-monitor/internal/bothbrokers"
	"github.com/netbja/agent-bus-monitor/internal/testredis"
	"github.com/netbja/agent-bus-monitor/service"
	"github.com/netbja/agent-bus-monitor/termhost"
)

// stopped is a machine of its own where the project is stopped.
func stopped(t *testing.T) (service.Paths, moveDeps) {
	t.Helper()
	home, err := os.MkdirTemp("", "ab") // short, for the socket
	must(t, err)
	t.Cleanup(func() { os.RemoveAll(home) })
	for _, k := range []string{"XDG_DATA_HOME", "XDG_STATE_HOME", "XDG_CONFIG_HOME", "XDG_CACHE_HOME"} {
		t.Setenv(k, "")
	}
	t.Setenv("HOME", home)
	t.Setenv("AGENTBUS_SERVICE_MANAGER", "none")
	paths, err := service.PathsFrom(os.Getenv)
	must(t, err)
	return paths, moveDeps{
		Caller:    func(context.Context) string { return "" },
		Installed: func(context.Context) error { return nil },
		Services:  func() (service.Manager, string) { return nil, "a test" },
		Terms:     func(string) ([]termhost.Term, error) { return nil, nil },
		ProcStart: func(int) (uint64, error) { return 1, nil },
		Lock:      func(string, bool) (func(), error) { return func() {}, nil },
	}
}

func onRedis(t *testing.T, r *redis.Client) bothbrokers.Project {
	t.Helper()
	p, err := bothbrokers.ReadRedis(ctx, r, demo)
	must(t, err)
	return p
}

// serving runs the machine's native broker, as its service does.
func serving(t *testing.T, paths service.Paths) {
	t.Helper()
	s, err := server.Listen(server.Config{Dir: paths.BrokerDir(), Build: "test", ValidProject: bus.ValidName,
		ProcStart: func(int) (uint64, error) { return 1, nil }, Log: t.Logf,
		// The real broker's rule looks at who runs the program too, and an agent may run
		// this test: here the program alone is judged, by the same function.
		Person: &server.Person{Only: bus.PersonOnly, Check: func(_ context.Context, pid int, _ uint64, _ func(func(string, broker.Broker) error) error) error {
			exe, err := os.Executable()
			if err == nil && (pid != os.Getpid() || !agentcaller.Ours(exe)) {
				err = fmt.Errorf("%s is not ours", exe)
			}
			return err
		}}})
	must(t, err)
	ctx, cancel := context.WithCancel(ctx)
	done := make(chan error, 1)
	go func() { done <- s.Serve(ctx) }()
	t.Cleanup(func() { cancel(); must(t, <-done) })
}

// A stopped project goes to the native broker whole, whether that broker runs or
// not, and agentbus opens it there. Redis keeps it.
func TestMove(t *testing.T) {
	for _, runs := range []bool{false, true} {
		r, _ := world(t)
		paths, d := stopped(t)
		if runs {
			serving(t, paths)
		}
		c, err := bus.Connect("")
		must(t, err)
		defer c.Close()
		before := onRedis(t, r)
		var out bytes.Buffer
		must(t, move(ctx, c, demo, t.TempDir(), false, d, &out))
		file := paths.BrokerFile(demo)
		for _, want := range []string{"migdemo: MOVED, 7 records, 1005 journal entries", file, "agentbus up migdemo", "agentbus down migdemo &&", "mv " + file + "* "} {
			if !strings.Contains(out.String(), want) {
				t.Errorf("no %q in %s", want, &out)
			}
		}
		moved, err := bothbrokers.ReadFile(ctx, file)
		must(t, err)
		if x, y := bothbrokers.Differences(before, moved), bothbrokers.Differences(before, onRedis(t, r)); len(x)+len(y) > 0 {
			t.Errorf("the file: %v, Redis: %v", x, y)
		}
		for path, mode := range map[string]os.FileMode{file: 0o600, paths.BrokerDir(): 0o700} {
			if st, err := os.Stat(path); err != nil || st.Mode().Perm() != mode {
				t.Errorf("%s: %v %v, want %o", path, st.Mode(), err, mode)
			}
		}
		if !runs {
			if _, err := os.Stat(wire.Socket(paths.BrokerDir())); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("the broker it started is still there: %v", err)
			}
			serving(t, paths) // agentbus up starts it
		}
		b, err := bus.Open(c, demo)
		must(t, err)
		must(t, r.Del(ctx, demo+":board").Err())
		if keys, err := b.Keys(ctx); err != nil || len(keys) != 7 {
			t.Errorf("agentbus sees %v %v", keys, err)
		}
		// Once is enough: a second time never replaces it.
		if err := move(ctx, c, demo, t.TempDir(), false, d, &out); err == nil || !strings.Contains(err.Error(), "is there already") {
			t.Errorf("again: %v", err)
		}
	}
}

// What stands in the way is said, and nothing is left on the native broker.
func TestMoveRefused(t *testing.T) {
	r, _ := world(t)
	c, err := bus.Connect("")
	must(t, err)
	defer c.Close()
	write := func() { must(t, r.HSet(ctx, demo+":board", "late", "x").Err()) }
	for name, x := range map[string]struct {
		set  func(*testing.T, *moveDeps)
		want string
	}{
		"an agent runs it": {func(_ *testing.T, d *moveDeps) {
			d.Caller = func(context.Context) string { return "this is the person's act" }
		}, "the person's act"},
		"an older agentbus": {func(_ *testing.T, d *moveDeps) {
			d.Installed = func(context.Context) error { return errors.New("too old") }
		}, "too old"},
		"broker.acl":       {func(t *testing.T, _ *moveDeps) { t.Setenv("AGENT_BUS_BROKER_ACL", "on") }, "--without-acl"},
		"services unknown": {func(t *testing.T, _ *moveDeps) { t.Setenv("AGENTBUS_SERVICE_MANAGER", "auto") }, "no service manager"},
		"an up at work": {func(_ *testing.T, d *moveDeps) {
			d.Lock = func(string, bool) (func(), error) { return nil, errors.New("another up") }
		}, "another up"},
		"a lease": {func(*testing.T, *moveDeps) { must(t, r.Set(ctx, demo+":dispatch", "tok", 0).Err()) }, "it is at work: migdemo:dispatch (a lease) is held"},
		"a terminal": {func(_ *testing.T, d *moveDeps) {
			d.Terms = func(string) ([]termhost.Term, error) { return []termhost.Term{{Name: "coder", Alive: true}}, nil }
		}, "runs coder's terminal"},
		"terminals unknown": {func(_ *testing.T, d *moveDeps) {
			d.Terms = func(string) ([]termhost.Term, error) { return nil, errors.New("no answer") }
		}, "whether it is stopped is unknown"},
		"started meanwhile": {func(_ *testing.T, d *moveDeps) {
			n := 0
			d.Terms = func(string) ([]termhost.Term, error) { n++; return []termhost.Term{{Name: "coder", Alive: n > 1}}, nil }
		}, "runs coder's terminal"},
		"written during the copy": {func(_ *testing.T, d *moveDeps) {
			n := 0
			d.Terms = func(string) ([]termhost.Term, error) {
				if n++; n > 1 {
					write()
				}
				return nil, nil
			}
		}, "something still writes to it on Redis (a busmon, a command, an agent): board"},
		"written as it moves": {func(_ *testing.T, d *moveDeps) { d.placed = write }, "It was taken back"},
	} {
		t.Run(name, func(t *testing.T) {
			must(t, r.Del(ctx, demo+":dispatch").Err())
			must(t, r.HDel(ctx, demo+":board", "late").Err())
			paths, d := stopped(t)
			x.set(t, &d)
			var out bytes.Buffer
			dir := t.TempDir()
			err := move(ctx, c, demo, dir, false, d, &out)
			if err == nil || !strings.Contains(err.Error(), x.want) || out.Len() > 0 || strings.Contains(err.Error(), "taken back") != (name == "written as it moves") {
				t.Errorf("%v %s, want %q", err, &out, x.want)
			}
			if ps, err := paths.BrokerProjects(); err != nil || len(ps) > 0 {
				t.Errorf("left %v %v", ps, err)
			}
			if left, _ := os.ReadDir(dir); len(left) > 0 {
				t.Errorf("left %v", left)
			}
		})
	}
	must(t, r.Del(ctx, demo+":dispatch").Err())
	_, d := stopped(t)
	t.Setenv("AGENT_BUS_BROKER_ACL", "on")
	must(t, move(ctx, c, demo, t.TempDir(), true, d, new(bytes.Buffer)))
}

// A project that someone uses on the native broker already is not deleted there.
func TestMoveKeepsWhatIsUsed(t *testing.T) {
	_, _ = world(t)
	paths, d := stopped(t)
	serving(t, paths)
	c, err := bus.Connect("")
	must(t, err)
	defer c.Close()
	d.placed = func() {
		k := client.Open(wire.Socket(paths.BrokerDir()), demo, "test")
		defer k.Close()
		_, err := k.Apply(ctx, broker.Change{Writes: []broker.Write{broker.Put("board", broker.T("new"), broker.T("work"))}})
		must(t, err)
	}
	err = move(ctx, c, demo, t.TempDir(), false, d, new(bytes.Buffer))
	if err == nil || !strings.Contains(err.Error(), "not as it was read: board. Nothing was deleted") {
		t.Error(err)
	}
	if p, err := bothbrokers.ReadFile(ctx, paths.BrokerFile(demo)); err != nil || len(p) != 7 {
		t.Errorf("%d records %v", len(p), err)
	}
}

// Nor is one that someone began to use after it was compared, when Redis changed too;
// nor one whose file cannot be read, as nobody can tell.
func TestMoveTakesNothingBackBlindly(t *testing.T) {
	for name, x := range map[string]struct {
		placed, checked func(paths service.Paths, r *redis.Client)
		want            []string
	}{
		"used": {checked: func(paths service.Paths, r *redis.Client) {
			must(t, r.HSet(ctx, demo+":board", "late", "x").Err())
			k := client.Open(wire.Socket(paths.BrokerDir()), demo, "test")
			defer k.Close()
			_, err := k.Apply(ctx, broker.Change{Writes: []broker.Write{broker.Put("board", broker.T("new"), broker.T("work"))}})
			must(t, err)
		}, want: []string{"something still writes to it on Redis", "not as it was read: board. Nothing was deleted"}},
		"unreadable": {placed: func(paths service.Paths, r *redis.Client) {
			must(t, os.WriteFile(paths.BrokerFile(demo), []byte("no database, whatever it says"), 0o600))
		}, want: []string{"its file could not be read", "Nothing was deleted"}},
	} {
		t.Run(name, func(t *testing.T) {
			r, _ := world(t)
			paths, d := stopped(t)
			serving(t, paths)
			c, err := bus.Connect("")
			must(t, err)
			defer c.Close()
			for _, h := range []struct {
				at *func()
				do func(service.Paths, *redis.Client)
			}{{&d.placed, x.placed}, {&d.checked, x.checked}} {
				if h.do != nil {
					*h.at = func() { h.do(paths, r) }
				}
			}
			var out bytes.Buffer
			err = move(ctx, c, demo, t.TempDir(), false, d, &out)
			for _, want := range x.want {
				if err == nil || !strings.Contains(err.Error(), want) || strings.Contains(err.Error(), "taken back") || out.Len() > 0 {
					t.Errorf("%v %s, want %q", err, &out, want)
				}
			}
			if _, err := os.Stat(paths.BrokerFile(demo)); err != nil {
				t.Error(err)
			}
		})
	}
}

// Once the broker has the file, a Ctrl-C no longer stops the move, and a temporary
// folder that stays is said without a word against it. An agentbus up is kept away
// from the first look to the end.
func TestMoveGoesToItsEnd(t *testing.T) {
	_, _ = world(t)
	_, d := stopped(t)
	c, err := bus.Connect("")
	must(t, err)
	defer c.Close()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	locked, looks := false, 0
	held := func(when string) {
		if looks++; !locked {
			t.Errorf("no lock %s", when)
		}
	}
	d.Lock = func(string, bool) (func(), error) { locked = true; return func() { locked = false }, nil }
	d.Terms = func(string) ([]termhost.Term, error) { held("as it looks for terminals"); return nil, nil }
	d.placed = func() { held("once it is placed"); cancel() }
	d.checked = func() { held("once it is compared") }
	removeAll = func(string) error { return errors.New("busy") }
	defer func() { removeAll = os.RemoveAll }()
	var out bytes.Buffer
	must(t, move(ctx, c, demo, t.TempDir(), false, d, &out))
	if s := out.String(); !strings.Contains(s, "migdemo: MOVED") || !strings.Contains(s, "  but:      ") || !strings.Contains(s, "busy") {
		t.Error(s)
	}
	if locked || looks != 4 {
		t.Errorf("locked %v, %d looks", locked, looks)
	}
}

// One that appears there during the copy is not replaced.
func TestMoveNeverReplaces(t *testing.T) {
	_, _ = world(t)
	paths, d := stopped(t)
	serving(t, paths)
	c, err := bus.Connect("")
	must(t, err)
	defer c.Close()
	n := 0
	d.Terms = func(string) ([]termhost.Term, error) {
		if n++; n > 1 {
			a := client.OpenAdmin(wire.Socket(paths.BrokerDir()), "test")
			defer a.Close()
			must(t, a.Create(ctx, demo, broker.Set("theirs", broker.T("x"), 0)))
		}
		return nil, nil
	}
	if err := move(ctx, c, demo, t.TempDir(), false, d, new(bytes.Buffer)); err == nil || !strings.Contains(err.Error(), "did not take it") {
		t.Error(err)
	}
	if p, err := bothbrokers.ReadFile(ctx, paths.BrokerFile(demo)); err != nil || len(p) != 1 {
		t.Errorf("%d records %v", len(p), err)
	}
}

// The agentbus of PATH is asked, and an older one is told from this one.
func TestInstalled(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PATH", dir+string(filepath.ListSeparator)+os.Getenv("PATH"))
	script := func(s string) { must(t, os.WriteFile(filepath.Join(dir, "agentbus"), []byte("#!/bin/sh\n"+s), 0o755)) }
	for _, does := range []string{"exit 0\n", "echo no broker answers >&2; exit 1\n"} {
		script(does)
		if err := installed(ctx); err == nil || !strings.Contains(err.Error(), "too old") {
			t.Errorf("an older one, %q: %v", does, err)
		}
	}
	testredis.Configure(t)
	must(t, os.Remove(filepath.Join(dir, "agentbus")))
	build := exec.Command("go", "build", "-o", filepath.Join(dir, "agentbus"), "./cmd/agentbus")
	build.Dir = "../.."
	if said, err := build.CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, said)
	}
	if err := installed(ctx); err != nil {
		t.Errorf("this one: %v", err)
	}
}
