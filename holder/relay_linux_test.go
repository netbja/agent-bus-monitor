package holder

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

func relayCmdline(argv0 string) []byte {
	return []byte(strings.Join([]string{argv0, "code-intel", "mcp", "--project", "demo", "--agent", "coder", "--role", "coder"}, "\x00") + "\x00")
}

// code-intel §8 (reviewer-codex on code-intel-2 r3): the relay is Codex's
// helper only when its executable is agentbus, by the main package Go built
// into it, and its whole argv, never cut, is exactly the relay's. argv[0]
// proves nothing.
func TestRelayHelperOfProof(t *testing.T) {
	is := func(program string) func() string { return func() string { return program } }
	if got := relayHelperOf(is(agentbusMain), relayCmdline("/tmp/whatever")); !slices.Equal(got, []string{"codex"}) {
		t.Fatalf("the relay: %v", got)
	}
	long := "/" + strings.Repeat("é", 300) + "/agentbus" // multibyte, past the old 512-byte cut: read whole
	relay := relayCmdline("/opt/bus/agentbus")
	for name, c := range map[string]struct {
		program string
		cmdline []byte
	}{
		"another program":                   {"example.com/x/cmd/agentbus", relay},
		"another command of this module":    {"github.com/netbja/agent-bus-monitor/cmd/busmon", relay},
		"no Go program, or unread":          {"", relay},
		"an extra word":                     {agentbusMain, append(slices.Clone(relay), []byte("--x\x00")...)},
		"a multibyte name":                  {agentbusMain, []byte(strings.Replace(string(relay), "coder\x00", "cödér\x00", 1))},
		"its argv too long to be the relay": {agentbusMain, append(slices.Clone(relay), []byte(strings.Repeat("x", relayArgsMax))...)},
		"no argv":                           {agentbusMain, nil},
		// The read stops at relayArgsMax+1: a cmdline past it is cut, and a
		// cut one is never the relay, whatever its last words.
		"past the read's bound, cut": {agentbusMain, relayCmdline("/" + strings.Repeat("a", relayArgsMax))},
	} {
		if got := relayHelperOf(is(c.program), c.cmdline); got != nil {
			t.Errorf("%s: %v", name, got)
		}
	}
	if got := relayHelperOf(is(agentbusMain), relayCmdline(long)); !slices.Equal(got, []string{"codex"}) {
		t.Errorf("a long multibyte argv0, the program proven: %v", got)
	}
	relayHelperOf(func() string { t.Error("the program read for an argv that is not the relay's"); return "" }, []byte("sleep\x005\x00"))
}

// helperOfLive is what processTree says of pid, once its argv holds word and
// while it runs: an ended process has no argv, so it reads as work for nothing.
func helperOfLive(t *testing.T, pid int, word string) []string {
	t.Helper()
	runs := func() bool {
		b, _ := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/cmdline")
		return strings.Contains(string(b), word)
	}
	for range 200 {
		if runs() {
			for _, p := range processTree(os.Getpid()) {
				if p.PID == pid && runs() {
					return p.HelperOf
				}
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("process %d (%s) not running in the tree", pid, word)
	return nil
}

// Live, the shell with the relay's argv and an agentbus argv0: not a helper.
func TestProcessTreeSpoofedRelay(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "code-intel"), []byte("sleep 5; :\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("/bin/sh")
	cmd.Args = []string{"/tmp/agentbus", "code-intel", "mcp", "--project", "demo", "--agent", "coder", "--role", "coder"}
	cmd.Dir = dir
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cmd.Process.Kill(); cmd.Wait() })
	if got := helperOfLive(t, cmd.Process.Pid, "code-intel"); got != nil {
		t.Fatalf("a shell under the relay's argv: %v", got)
	}
}

// Live, the real relay as it runs in production (code-intel-bg-skip): the
// holder is another copy of agentbus (it runs from its own versioned
// directory; here the test binary), and an update replaces the relay's file
// while it runs. It is Codex's helper in both; agentbus running anything
// else is not.
func TestProcessTreeRealRelay(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "agentbus")
	if out, err := exec.Command("go", "build", "-o", bin, "../cmd/agentbus").CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	start := func(args ...string) int {
		cmd := exec.Command(bin, args...)
		// No broker, no person's settings: the process only has to run.
		cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + t.TempDir(), "REDIS_URL=redis://127.0.0.1:1/0"}
		in, err := cmd.StdinPipe() // held open: the relay serves stdio until it closes
		if err != nil {
			t.Fatal(err)
		}
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { in.Close(); cmd.Process.Kill(); cmd.Wait() })
		return cmd.Process.Pid
	}
	relay := start("code-intel", "mcp", "--project", "demo", "--agent", "coder", "--role", "coder")
	work := start("run", "--cap", "--", "sleep", "20")
	if got := helperOfLive(t, relay, "code-intel"); !slices.Equal(got, []string{"codex"}) {
		t.Errorf("the relay, from another copy than the holder's: %v", got)
	}
	if got := helperOfLive(t, work, "sleep"); got != nil {
		t.Errorf("agentbus run --cap -- sleep: %v, want work", got)
	}
	if err := os.Remove(bin); err != nil {
		t.Fatal(err)
	}
	if got := helperOfLive(t, relay, "code-intel"); !slices.Equal(got, []string{"codex"}) {
		t.Errorf("the relay, its file replaced since it started: %v", got)
	}
}
