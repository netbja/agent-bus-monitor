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
// helper only when its executable is the holder's own agentbus and its
// whole argv, never cut, is exactly the relay's. argv[0] proves nothing.
func TestRelayHelperOfProof(t *testing.T) {
	const self = "/opt/bus/agentbus"
	if got := relayHelperOf(self, self, relayCmdline("/tmp/whatever")); !slices.Equal(got, []string{"codex"}) {
		t.Fatalf("the relay: %v", got)
	}
	long := "/" + strings.Repeat("é", 300) + "/agentbus" // multibyte, past the old 512-byte cut: read whole
	for name, c := range map[string]struct {
		exe, self string
		cmdline   []byte
	}{
		"a spoofed argv0, another executable": {"/tmp/agentbus", self, relayCmdline(self)},
		"its executable unread":               {"", self, relayCmdline(self)},
		"the holder's own unknown":            {self, "", relayCmdline(self)},
		"replaced since it started":           {self + " (deleted)", self, relayCmdline(self)},
		"an extra word":                       {self, self, append(relayCmdline(self), []byte("--x\x00")...)},
		"a multibyte name":                    {self, self, []byte(strings.Replace(string(relayCmdline(self)), "coder\x00", "cödér\x00", 1))},
		"its argv too long to be the relay":   {self, self, append(relayCmdline(self), []byte(strings.Repeat("x", relayArgsMax))...)},
		"no argv":                             {self, self, nil},
		"neither executable known":            {"", "", relayCmdline(self)},
		// The read stops at relayArgsMax+1: a cmdline past it is cut, and a
		// cut one is never the relay, whatever its last words.
		"past the read's bound, cut": {self, self, relayCmdline("/" + strings.Repeat("a", relayArgsMax))},
	} {
		if got := relayHelperOf(c.exe, c.self, c.cmdline); got != nil {
			t.Errorf("%s: %v", name, got)
		}
	}
	if got := relayHelperOf(self, self, relayCmdline(long)); !slices.Equal(got, []string{"codex"}) {
		t.Errorf("a long multibyte argv0, the executable proven: %v", got)
	}
}

// Live: processTree reads /proc/<pid>/exe and the whole cmdline. A process
// with the relay's argv is Codex's helper only when its executable is the
// holder's; the same argv from another executable (argv0 set to an
// agentbus path) is not.
func TestProcessTreeRelayHelper(t *testing.T) {
	sh, err := filepath.EvalSymlinks("/bin/sh")
	if err != nil {
		t.Skip("no /bin/sh")
	}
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
	helperOf := func() ([]string, bool) {
		for range 100 {
			for _, p := range processTree(os.Getpid()) {
				if p.PID == cmd.Process.Pid {
					if b, _ := os.ReadFile("/proc/" + strconv.Itoa(p.PID) + "/cmdline"); strings.Contains(string(b), "code-intel") {
						return p.HelperOf, true
					}
				}
			}
			time.Sleep(10 * time.Millisecond)
		}
		return nil, false
	}
	old := selfExe
	t.Cleanup(func() { selfExe = old })
	selfExe = func() string { return "/opt/bus/agentbus" }
	if got, ok := helperOf(); !ok || got != nil {
		t.Fatalf("argv0 /tmp/agentbus from %s, the holder another: %v %v", sh, got, ok)
	}
	selfExe = func() string { return sh }
	if got, ok := helperOf(); !ok || !slices.Equal(got, []string{"codex"}) {
		t.Fatalf("the holder's own executable: %v %v", got, ok)
	}
}
