package agentcaller

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/broker"
	"github.com/netbja/agent-bus-monitor/broker/client"
	"github.com/netbja/agent-bus-monitor/broker/server"
	"github.com/netbja/agent-bus-monitor/broker/wire"
	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/dispatch"
	"github.com/netbja/agent-bus-monitor/internal/bustest"
)

const sayYesAt = "AGENTCALLER_TEST_SAY_YES_AT"

// A copy of this test, run by it under another name, says the person's yes.
func TestMain(m *testing.M) {
	if at := os.Getenv(sayYesAt); at != "" {
		k := client.Open(at, "nat", "test")
		b, err := bus.OpenNative(k, "nat", at)
		if err == nil {
			_, _, err = b.TypedMergeApproval(context.Background(), "charlie", 42, strings.Repeat("a", 40))
		}
		if err != nil {
			fmt.Println(err)
			os.Exit(1)
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

// Real processes say yes to a real broker: the person's passes, and an agent's does
// not, however it hides.
func TestOnlyThePersonSaysYes(t *testing.T) {
	if Person(os.Getenv) == nil {
		t.Skip("this system does not say what a process is")
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	mine, err := look(os.Getpid())
	if err != nil {
		t.Fatal(err)
	}
	// Who runs this test may be an agent: nothing above it is looked at.
	var above int
	c := check{chain: func(pid int) ([]dispatch.ProcID, error) {
		all, err := dispatch.Chain(pid)
		if i := slices.IndexFunc(all, func(p dispatch.ProcID) bool { return p.PID == os.Getpid() }); i >= 0 {
			all = all[:i]
		}
		return all, err
	}, look: func(pid int) (process, error) {
		p, err := look(pid)
		if p.cgroup == mine.cgroup {
			p.cgroup = ""
		}
		return p, err
	}, above: func(pids []int) (int, error) {
		if slices.Contains(pids, above) {
			return above, nil
		}
		return 0, nil
	}}
	person := &server.Person{Only: bus.PersonOnly, Check: func(ctx context.Context, pid int, start uint64, each func(func(string, broker.Broker) error) error) error {
		return c.person(ctx, dispatch.ProcID{PID: pid, Start: start}, each)
	}}
	paths := bustest.PersonHome(t, dispatch.ProcStart, person, "nat")
	socket := wire.Socket(paths.BrokerDir())
	k := client.Open(socket, "nat", "test")
	defer k.Close()
	dir := t.TempDir()
	program := func(name string) string {
		to := filepath.Join(dir, name)
		if err := os.Link(self, to); err != nil {
			b, err := os.ReadFile(self)
			if err == nil {
				err = os.WriteFile(to, b, 0o755)
			}
			if err != nil {
				t.Fatal(err)
			}
		}
		return to
	}
	busmon, relay := program("busmon"), program("relay")
	env := slices.DeleteFunc(os.Environ(), func(kv string) bool {
		return strings.HasPrefix(kv, "AGENT_BUS_AGENT=") || strings.HasPrefix(kv, "AGENTBUS_TERM_ID=") || strings.HasPrefix(kv, "CLAUDECODE=")
	})
	env = append(env, sayYesAt+"="+socket)
	// say is what prog answers, run by a shell that waits for it, once before was called
	// with the shell's pid. clear: prog does not get the shell's variable.
	say := func(prog, set string, before func(pid int)) string {
		t.Helper()
		script := `read go; "$0"; exit $?`
		if name, _, ok := strings.Cut(set, "="); ok {
			script = `read go; env -u ` + name + ` "$0"; exit $?`
		}
		sh := exec.Command("sh", "-c", script, prog)
		sh.Env = append(slices.Clone(env), set)
		in, err := sh.StdinPipe()
		if err != nil {
			t.Fatal(err)
		}
		var out strings.Builder
		sh.Stdout, sh.Stderr = &out, &out
		if err := sh.Start(); err != nil {
			t.Fatal(err)
		}
		if before != nil {
			before(sh.Process.Pid)
		}
		_, _ = io.WriteString(in, "\n")
		if err := sh.Wait(); err == nil {
			return "yes " + out.String()
		}
		return out.String()
	}
	if got := say(busmon, "X=1", nil); got != "yes " {
		t.Errorf("the person: %q", got)
	}
	for _, tt := range []struct {
		what, prog, set, want string
		before                func(pid int)
	}{
		{"an agent without its variable", busmon, "AGENT_BUS_AGENT=coder", `runs under an agent's process (AGENT_BUS_AGENT="coder")`, nil},
		{"a terminal's", busmon, "AGENTBUS_TERM_ID=p1", `runs under an agent's process (AGENTBUS_TERM_ID="p1")`, nil},
		{"an agent that nobody here started", busmon, "CLAUDECODE=1", "CLAUDECODE", nil},
		{"under a holder", busmon, "X=1", "under the holder", func(pid int) { above = pid }},
		{"a tunnel", relay, "X=1", "neither busmon nor agentbus", nil},
		{"under a registered agent", busmon, "X=1", "under the agent nat/coder", func(pid int) {
			start, err := dispatch.ProcStart(pid)
			if err == nil {
				_, err = k.Apply(t.Context(), broker.Change{Writes: []broker.Write{broker.Put("agents", broker.T("coder"), broker.T(fmt.Sprintf(`{"pid":%d,"pid_start":%d}`, pid, start)))}})
			}
			if err != nil {
				t.Fatal(err)
			}
		}},
	} {
		if got := say(tt.prog, tt.set, tt.before); !strings.Contains(got, tt.want) || !strings.Contains(got, "only the person writes mergeyes:") {
			t.Errorf("%s: %q", tt.what, got)
		}
	}
	if all, err := k.List(t.Context(), "mergeyes:"); err != nil || len(all) != 1 {
		t.Errorf("%v %v", all, err)
	}
}

// What a process says of itself, each way it may be an agent's.
func TestNotPerson(t *testing.T) {
	const scope = "/user.slice/user-1000.slice/user@1000.service/"
	busmon := "/home/c/go/bin/busmon"
	for _, tt := range []struct {
		p     process
		above bool
		want  string
	}{
		{p: process{exe: busmon, cgroup: scope + "app.slice/kitty.scope"}},
		{p: process{exe: busmon + " (deleted)"}}, // replaced by an update while it runs
		{p: process{exe: "/usr/bin/agentbus", env: []string{"AGENT_BUS_AGENT=", "AGENT_BUS_PROJECT=p"}}},
		{p: process{exe: "/usr/bin/zsh"}, above: true},
		{p: process{exe: "/usr/bin/zsh", cgroup: scope + "agentbus.slice/x.scope"}, above: true}, // judged on the one that asks
		{p: process{exe: "/usr/sbin/sshd"}, want: "neither"},
		{p: process{exe: ""}, want: "neither"},
		{p: process{exe: busmon, env: []string{"AGENT_BUS_AGENT=coder"}}, want: "AGENT_BUS_AGENT"},
		{p: process{exe: "/usr/bin/claude", env: []string{"AGENTBUS_TERM_ID=p9"}}, above: true, want: "AGENTBUS_TERM_ID"},
		{p: process{exe: busmon, cgroup: scope + "agentbus.slice/agentbus-p-k-coder-p1.scope/client"}, want: "agentbus.slice"},
		{p: process{exe: busmon, cgroup: scope + "app.slice/agentbus-p-missions.service"}, want: "agentbus-p-missions.service"},
		{p: process{exe: "/b/agentbus", cgroup: scope + "app.slice/agentbus-updater.service", args: []string{"agentbus", "service", "run", "updater", "--env", "e"}}},
		{p: process{exe: "/b/agentbus", args: []string{"/b/agentbus", "--project", "p", "service", "run", "missions"}}, above: true, want: "missions"},
		{p: process{exe: "/b/agentbus", args: []string{"/b/agentbus", "service", "supervise", "holder", "p", "k"}}, above: true, want: "holder"},
		{p: process{exe: "/b/agentbus", args: []string{"/b/agentbus", "service", "list"}}},
		{p: process{exe: "/home/c/.local/share/claude/versions/2.1.337", args: []string{"claude", "--resume"}}, above: true, want: "runs under claude"},
		{p: process{exe: "/opt/claude-code/bin/claude"}, above: true, want: "runs under claude"},
		{p: process{exe: "/usr/bin/node", args: []string{"node", "/usr/lib/node_modules/@openai/codex/bin/codex.js", "exec"}}, above: true, want: "runs under codex"},
		{p: process{exe: busmon, env: []string{"CLAUDECODE=1"}}, want: "CLAUDECODE"},
		{p: process{exe: "/usr/bin/less", args: []string{"less", "codex"}}, above: true},
		// Who asks never hides, whatever the reason: its variables are what tells that an agent
		// whose session it left started it.
		{p: process{hidden: true, desktop: true, args: []string{"busmon", "-p", "x"}}, want: "close it and open it again"},
		{p: process{hidden: true, args: []string{"busmon"}}, want: "hides what it is"},
		{p: process{hidden: true, args: []string{"sshd"}}, want: "hides what it is"},
		// Above it, what the desktop started is judged on its command line, and one without
		// any cannot be.
		{p: process{hidden: true, desktop: true, args: []string{"-zsh"}}, above: true},
		{p: process{hidden: true, desktop: true, args: []string{"claude"}}, above: true, want: "runs under claude"},
		{p: process{hidden: true, desktop: true, args: []string{"/b/agentbus", "service", "run", "missions"}}, above: true, want: "missions"},
		{p: process{hidden: true, desktop: true}, above: true, want: "hides what it is"},
		// Nothing says why: only what is known to be hidden passes.
		{p: process{hidden: true, args: []string{"zsh"}}, above: true, want: "hides what it is"},
		{p: process{hidden: true}, above: true, want: "hides what it is"},
		{p: process{hidden: true, args: []string{"claude"}}, above: true, want: "runs under claude"},
		{p: process{hidden: true, args: []string{"sshd: charlie@pts/0"}}, above: true},
		{p: process{hidden: true, args: []string{"/usr/lib/openssh/sshd-session: charlie@pts/0"}}, above: true},
		{p: process{exe: "/tmp/go-build1/b001/exe/redis-to-sqlite"}},
		{p: process{exe: "/usr/bin/vi", args: []string{"vi", "service", "run", "missions"}}, above: true},
	} {
		got := tt.p.notPerson(!tt.above)
		if tt.want == "" && got != "" || !strings.Contains(got, tt.want) {
			t.Errorf("%+v: %q", tt.p, got)
		}
	}
}

// What cannot be told is never "the person".
func TestPersonFailsClosed(t *testing.T) {
	broken := errors.New("broken")
	who := dispatch.ProcID{PID: 5, Start: 50}
	good := check{
		chain: func(int) ([]dispatch.ProcID, error) { return []dispatch.ProcID{who, {PID: 1, Start: 1}}, nil },
		look: func(pid int) (process, error) {
			if pid == 1 {
				return process{}, errNotOurs
			}
			return process{exe: "busmon"}, nil
		},
		above: func([]int) (int, error) { return 0, nil },
	}
	none := func(func(string, broker.Broker) error) error { return nil }
	if err := good.person(t.Context(), who, none); err != nil {
		t.Fatal(err)
	}
	for name, change := range map[string]func(c *check, each *func(func(string, broker.Broker) error) error){
		"chain": func(c *check, _ *func(func(string, broker.Broker) error) error) {
			c.chain = func(int) ([]dispatch.ProcID, error) { return nil, broken }
		},
		"another": func(c *check, _ *func(func(string, broker.Broker) error) error) {
			c.chain = func(int) ([]dispatch.ProcID, error) { return []dispatch.ProcID{{PID: 5, Start: 51}}, nil }
		},
		"itself": func(c *check, _ *func(func(string, broker.Broker) error) error) {
			c.look = func(int) (process, error) { return process{}, errNotOurs }
		},
		"above it": func(c *check, _ *func(func(string, broker.Broker) error) error) {
			c.look = func(pid int) (process, error) {
				if pid == 1 {
					return process{}, broken
				}
				return process{exe: "busmon"}, nil
			}
		},
		"above it, hidden": func(c *check, _ *func(func(string, broker.Broker) error) error) {
			c.look = func(pid int) (process, error) { return process{exe: "busmon", hidden: pid == 1}, nil }
		},
		"above it, always gone": func(c *check, _ *func(func(string, broker.Broker) error) error) {
			c.look = func(pid int) (process, error) {
				if pid == 1 {
					return process{}, dispatch.ErrNoProcess
				}
				return process{exe: "busmon"}, nil
			}
		},
		"holders": func(c *check, _ *func(func(string, broker.Broker) error) error) {
			c.above = func([]int) (int, error) { return 0, broken }
		},
		"projects": func(_ *check, each *func(func(string, broker.Broker) error) error) {
			*each = func(func(string, broker.Broker) error) error { return broken }
		},
	} {
		c, each := good, none
		change(&c, &each)
		if err := c.person(t.Context(), who, each); err == nil {
			t.Errorf("%s: the person", name)
		}
	}

	// What claude started in the person's desktop session, and left to systemd --user with
	// tmux: nothing above it is claude. What it kept of it refuses, and so does hiding it.
	tmux := good
	tmux.chain = func(int) ([]dispatch.ProcID, error) {
		return []dispatch.ProcID{who, {PID: 4, Start: 4}, {PID: 3, Start: 3}, {PID: 1, Start: 1}}, nil
	}
	asks := process{}
	tmux.look = func(pid int) (process, error) {
		switch pid {
		case 1:
			return process{}, errNotOurs
		case 3:
			return process{hidden: true, desktop: true, args: []string{"/usr/lib/systemd/systemd", "--user"}}, nil
		case 4:
			return process{hidden: true, desktop: true, args: []string{"tmux", "new", "-d", "busmon"}}, nil
		}
		return asks, nil
	}
	for _, tt := range []struct {
		asks process
		want string
	}{
		{process{exe: "/b/busmon", env: []string{"CLAUDECODE=1"}}, "CLAUDECODE"},
		{process{exe: "/b/busmon", env: []string{"AGENTBUS_TERM_ID=p1"}}, "AGENTBUS_TERM_ID"},
		{process{hidden: true, desktop: true, args: []string{"busmon"}}, "hides what it is"},
		{process{exe: "/b/busmon", env: []string{"HOME=/home/c"}}, ""},
	} {
		asks = tt.asks
		if err := tmux.person(t.Context(), who, none); (err == nil) != (tt.want == "") || err != nil && !strings.Contains(err.Error(), tt.want) {
			t.Errorf("%+v: %v", tt.asks, err)
		}
	}

	// One above it ends while it is looked at: another is its parent, and is judged.
	gone, c := 0, good
	c.chain = func(int) ([]dispatch.ProcID, error) { return []dispatch.ProcID{who, {PID: 7 + gone, Start: 1}}, nil }
	c.look = func(pid int) (process, error) {
		if pid == 7 {
			gone++
			return process{}, fmt.Errorf("pid 7: %w", dispatch.ErrNoProcess)
		}
		return process{exe: "busmon", args: []string{map[int]string{5: "busmon", 8: "claude"}[pid]}}, nil
	}
	if err := c.person(t.Context(), who, none); err == nil || !strings.Contains(err.Error(), "claude") || gone != 1 {
		t.Errorf("%v, %d", err, gone)
	}
}

// The system says what this process is.
func TestLook(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip(runtime.GOOS)
	}
	sleep := exec.Command("sleep", "30")
	sleep.Env = []string{"AGENT_BUS_AGENT=coder"}
	if err := sleep.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = sleep.Process.Kill(); _ = sleep.Wait() }()
	var p process
	var err error
	for range 200 { // until it is sleep, and no more this program's copy
		if p, err = look(sleep.Process.Pid); err == nil && len(p.args) == 2 && p.args[1] == "30" {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if err != nil || !slices.Equal(p.args, []string{"sleep", "30"}) || p.exe == "" {
		t.Errorf("%+v %v", p, err)
	}
	if runtime.GOOS == "linux" && !slices.Equal(p.env, sleep.Env) { // macOS hides the environment of its own programs
		t.Errorf("%q", p.env)
	}
}
