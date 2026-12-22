package holder

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/cgroot"
)

// dev-review D.4 step 5: the Check frame proves that a start would work,
// through start's own path, and starts no terminal.

func checkErr(t *testing.T, sock string, c Check) string {
	t.Helper()
	if _, err := dial(t, sock).Call(c); err != nil {
		return err.Error()
	}
	return ""
}

func listed(t *testing.T, cl *Client) []TermInfo {
	t.Helper()
	r, err := cl.Call(List{})
	if err != nil {
		t.Fatal(err)
	}
	return r.Terms
}

func TestCheckRunsAndLeavesNothing(t *testing.T) {
	s, sock := newTestHolder(t)
	if e := checkErr(t, sock, Check{Role: "echoer"}); e != "" {
		t.Fatal(e)
	}
	cl := dial(t, sock)
	if l := listed(t, cl); len(l) != 0 {
		t.Fatalf("a check left %+v", l)
	}
	s.mu.Lock()
	n := len(s.terms) + len(s.order)
	s.mu.Unlock()
	if n != 0 {
		t.Fatalf("%d registered", n)
	}
	if a := startRole(t, cl, "echoer"); !a.Alive {
		t.Fatalf("a start after it: %+v", a)
	}
}

// Each thing a start needs, missing: refused, by name, and nothing run.
func TestCheckRefuses(t *testing.T) {
	dir := t.TempDir()
	plain, launcher := filepath.Join(dir, "plain"), filepath.Join(dir, "launch")
	for p, mode := range map[string]os.FileMode{plain: 0o644, launcher: 0o755} {
		if err := os.WriteFile(p, []byte("#!/bin/sh\n"), mode); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range []struct {
		name, role, launcher, dir, want string
	}{
		{"the launch is refused", "no-such-role", launcher, dir, "no-such-role"},
		{"another project's role", "concierge", launcher, dir, "host project"},
		{"the launcher is not there", "coder", filepath.Join(dir, "gone"), dir, "gone"},
		{"the launcher is not executable", "coder", plain, dir, "plain"},
		{"the directory is not there", "coder", launcher, filepath.Join(dir, "nowhere"), "nowhere"},
		{"the directory is a file", "coder", launcher, plain, "plain"},
		{"all is there", "coder", launcher, dir, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := &fakeScopes{}
			_, sock := newTestHolderWith(t, func(cfg *Config) {
				roles := testRoles(t)
				cfg.Scopes = f.scopes(t)
				cfg.Launch = func(s Start) (Command, error) {
					if s.Role == "coder" {
						return Command{Argv: []string{"env", c.launcher, "coder"}, Launcher: c.launcher, Dir: c.dir}, nil
					}
					return roles(s)
				}
			})
			got := checkErr(t, sock, Check{Role: c.role})
			if (c.want == "") != (got == "") || !strings.Contains(got, c.want) {
				t.Fatalf("answered %q, want %q", got, c.want)
			}
			if ran, _ := os.ReadFile(f.rec); (c.want == "") != (len(ran) > 0) {
				t.Fatalf("programs run: %q", ran)
			}
		})
	}
}

// The scope a start would use is used, and stopped after; the program is
// told no terminal, and holds no scope at a terminal's name.
func TestCheckThroughTheScope(t *testing.T) {
	f := &fakeScopes{}
	env := filepath.Join(t.TempDir(), "env")
	_, sock := newTestHolderWith(t, func(c *Config) {
		c.Scopes = f.scopes(t)
		argv := c.Scopes.Argv
		c.Scopes.Argv = func(unit string, a []string) []string {
			return append([]string{"/bin/sh", "-c", `printf '%s|%s' "$AGENTBUS_TERM_ID" "$*" > ` + env + `; exec "$0" "$@"`}, argv(unit, a)...)
		}
	})
	if e := checkErr(t, sock, Check{Role: "echoer"}); e != "" {
		t.Fatal(e)
	}
	rec, _ := os.ReadFile(f.rec)
	unit := strings.TrimSpace(string(rec))
	if p, key, role, _, ok := cgroot.ParseScopeUnit(unit); !ok || p != "demo" || key != cgroot.ScopeKey(testKey) || role != "echoer" {
		t.Fatalf("unit %q: the sweep would not know it", unit)
	}
	f.waitStopped(t, unit)
	if b, _ := os.ReadFile(env); !strings.HasPrefix(string(b), "|") || !strings.HasSuffix(string(b), " env true") {
		t.Fatalf("ran %q, want `env true` and no terminal id", b)
	}
	// The next terminal's scope never has the check's name.
	if a := startRole(t, dial(t, sock), "echoer"); unitOf("echoer", a.ID) == unit {
		t.Fatalf("terminal %s reuses the check's scope", a.ID)
	}
}

// A delegated holder's own cgroup: made, killed and removed; refused when it
// cannot be made, as a start is.
func TestCheckThroughTheCgroup(t *testing.T) {
	f := &fakeTree{}
	set, _ := withCgroups(t, f, new(bytes.Buffer), nil)
	s, sock := newTestHolderWith(t, set)
	if e := checkErr(t, sock, Check{Role: "echoer"}); e != "" {
		t.Fatal(e)
	}
	s.scopeStops.Wait()
	asked, removed, killed := f.snapshot()
	if len(asked) != 1 || !strings.HasPrefix(asked[0], "demo.echoer.") || len(removed) != 1 || !slices.Equal(removed, killed) {
		t.Fatalf("asked %q removed %q killed %q", asked, removed, killed)
	}
	f.mu.Lock()
	f.fail = map[string]bool{"demo.echoer.t2": true}
	f.mu.Unlock()
	if e := checkErr(t, sock, Check{Role: "echoer"}); !strings.Contains(e, "permission denied") {
		t.Fatalf("no cgroup: %q", e)
	}
}

// A program that fails, and one that never ends: refused, the second within
// the wait, killed; List answers meanwhile (the server's lock is free).
func TestCheckFailsOrHangs(t *testing.T) {
	for _, c := range []struct{ name, tail, want string }{
		{"it exits 3", "exit 3", "3"},
		{"it never ends", "echo $$ > PIDFILE; exec sleep 60", "within"},
		{"its scope never answers", "exec sleep 60", "within"},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := &fakeScopes{}
			pidfile := filepath.Join(t.TempDir(), "pid")
			_, sock := newTestHolderWith(t, func(cfg *Config) {
				cfg.checkWait = 1500 * time.Millisecond
				cfg.Scopes = f.scopes(t)
				script := "printf y >&3; exec 3>&-; "
				if strings.HasPrefix(c.name, "its scope") {
					script, cfg.Scopes.EnterWait = "", time.Second
				}
				cfg.Scopes.Argv = func(string, []string) []string {
					return []string{"/bin/sh", "-c", script + strings.ReplaceAll(c.tail, "PIDFILE", pidfile)}
				}
			})
			cl, done, from := dial(t, sock), make(chan string, 1), time.Now()
			go func() {
				_, err := cl.Call(Check{Role: "echoer"})
				if err == nil {
					done <- ""
					return
				}
				done <- err.Error()
			}()
			if c.want == "within" {
				time.Sleep(200 * time.Millisecond)
				asked := time.Now()
				if l := listed(t, dial(t, sock)); len(l) != 0 || time.Since(asked) > 500*time.Millisecond {
					t.Fatalf("List took %v during a check: %+v", time.Since(asked), l)
				}
			}
			select {
			case got := <-done:
				if !strings.Contains(got, c.want) {
					t.Fatalf("answered %q, want %q", got, c.want)
				}
			case <-time.After(10 * time.Second):
				t.Fatal("no answer")
			}
			if took := time.Since(from); took > 5*time.Second {
				t.Fatalf("answered after %v", took)
			}
			if b, err := os.ReadFile(pidfile); err == nil {
				if pid, err := strconv.Atoi(strings.TrimSpace(string(b))); err != nil || !waitGone(t, pid) {
					t.Fatalf("the check's program %q still runs (%v)", b, err)
				}
			}
		})
	}
}
