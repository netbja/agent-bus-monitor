package main

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/config"
	"github.com/netbja/agent-bus-monitor/internal/caprun"
	"github.com/netbja/agent-bus-monitor/internal/hostsize"
	"github.com/netbja/agent-bus-monitor/internal/runslot"
)

// run --cap is recognised on the raw argv, before any parser of agentbus's
// own reads a word of the command (agent-resource-limits §6): its -p, --help
// or --project belong to the command.
func TestCapRequestRaw(t *testing.T) {
	for _, c := range []struct {
		args []string
		want bool
	}{
		{[]string{"run", "--cap", "--", "go", "test", "-p", "2", "--help"}, true},
		{[]string{"run", "--cap", "--mem", "4G", "--", "true"}, true},
		{[]string{"run"}, false},
		{[]string{"run", "reset"}, false},
		{[]string{"-p", "demo", "run", "--cap", "--", "true"}, false},
		{[]string{"report", "coder", "run", "--cap"}, false},
	} {
		if got := isCapRun(c.args); got != c.want {
			t.Errorf("isCapRun(%q) = %v", c.args, got)
		}
	}
}

func limitsEnv(t *testing.T, file string) func(string) string {
	t.Helper()
	cfg := t.TempDir()
	if file != "" {
		if err := os.MkdirAll(filepath.Join(cfg, "agentbus"), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(cfg, "agentbus", "config.toml"), []byte(file), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return func(k string) string {
		if k == "XDG_CONFIG_HOME" {
			return cfg
		}
		return ""
	}
}

// stateEnv gives this process a machine of its own: file as its config.toml,
// a state folder, and no run around it.
func stateEnv(t *testing.T, file string) {
	t.Helper()
	t.Setenv("XDG_CONFIG_HOME", limitsEnv(t, file)("XDG_CONFIG_HOME"))
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	t.Setenv(runslot.Env, "")
}

func machine(t *testing.T, a hostsize.Auto, s hostsize.Size) {
	t.Helper()
	old := autoSize
	autoSize = func(config.Resolver) (hostsize.Auto, hostsize.Size) { return a, s }
	t.Cleanup(func() { autoSize = old })
}

// Under auto, --mem above the machine's value is lowered to it and said, not
// refused; RLIMIT_AS keeps at least 8 GiB; --mem off stays refused; a value
// the person set refuses a larger flag, as before (remote-nodes §3.1).
func TestCapLimitsAuto(t *testing.T) {
	const m30, big = 30 * time.Minute, 14 << 30
	small := int64(2457 << 20)
	for _, c := range []struct {
		mem  int64
		file string
		args []string
		want caprun.Limits
		err  string
	}{
		{small, "", []string{"--", "true"}, caprun.Limits{Mem: small, MemText: "2457M", Soft: 8 << 30, Time: m30}, ""},
		{small, "", []string{"--mem", "4G", "--", "true"}, caprun.Limits{Mem: small, MemText: "2457M", Soft: 4 << 30, Asked: 4 << 30, AskedText: "4G", Time: m30}, ""},
		{small, "", []string{"--mem", "1G", "--", "true"}, caprun.Limits{Mem: 1 << 30, MemText: "1G", Soft: 1 << 30, Time: m30}, ""},
		{small, "", []string{"--mem", "off", "--", "true"}, caprun.Limits{}, "limits.command_memory"},
		{big, "", []string{"--mem", "4G", "--", "true"}, caprun.Limits{Mem: 4 << 30, MemText: "4G", Soft: 4 << 30, Time: m30}, ""},
		{big, "", []string{"--mem", "64G", "--", "true"}, caprun.Limits{Mem: big, MemText: "14G", Soft: big, Asked: 64 << 30, AskedText: "64G", Time: m30}, ""},
		{0, "", []string{"--", "true"}, caprun.Limits{Mem: 8 << 30, MemText: "8G", Soft: 8 << 30, Time: m30}, ""}, // unknown memory
		{small, "[limits]\ncommand_memory = \"2G\"\n", []string{"--mem", "4G", "--", "true"}, caprun.Limits{}, "above limits.command_memory (2G)"},
	} {
		machine(t, hostsize.Auto{Slots: 1, Mem: c.mem}, hostsize.Size{})
		l, _, err := capLimits(c.args, limitsEnv(t, c.file))
		if c.err != "" {
			if err == nil || !strings.Contains(err.Error(), c.err) {
				t.Errorf("%q: err %v, want %q", c.args, err, c.err)
			}
			continue
		}
		if err != nil || l != c.want {
			t.Errorf("%d %q: %+v %v, want %+v", c.mem, c.args, l, err, c.want)
		}
	}
}

// A CPU quota found above agentbus is the command's, unless a key or a flag
// gives one.
func TestCapLimitsTakeTheQuota(t *testing.T) {
	machine(t, hostsize.Auto{Slots: 1, Mem: 1 << 30}, hostsize.Size{Quota: 2.5})
	for _, c := range []struct {
		file string
		args []string
		cpu  int
	}{{"", []string{"--", "true"}, 250}, {"", []string{"--cpu", "100", "--", "true"}, 100}, {"[limits]\ncommand_cpu = 300\n", []string{"--", "true"}, 300}} {
		if l, _, err := capLimits(c.args, limitsEnv(t, c.file)); err != nil || l.CPU != c.cpu {
			t.Errorf("%q %q: %+v %v, want %d", c.file, c.args, l, err, c.cpu)
		}
	}
}

// The slots are the key's, or the machine's under auto; none when off, inside
// a run, or with no usable state folder, which never refuses a run.
func TestTakeRunSlot(t *testing.T) {
	ctx := context.Background()
	machine(t, hostsize.Auto{Slots: 2}, hostsize.Size{})
	for _, c := range []struct {
		file string
		want int // the most at once, 0 no limit
	}{{"", 2}, {"[limits]\ncommand_slots = 3\n", 3}, {"[limits]\ncommand_slots = \"off\"\n", 0}} {
		stateEnv(t, c.file)
		var held []heldSlot
		for range 4 {
			os.Setenv(runslot.Env, "")
			var errw strings.Builder
			s, err := takeRunSlot(ctx, os.Getenv, 0, &errw)
			if err == nil && s.s == nil && c.want != 0 {
				t.Fatalf("%q: no slot and no error: %s", c.file, errw.String())
			}
			if err != nil {
				if !strings.Contains(err.Error(), "limits.command_slots") {
					t.Errorf("%q: %v", c.file, err)
				}
				continue
			}
			if s.s != nil && os.Getenv(runslot.Env) == "" {
				t.Errorf("%q: the command would not see the mark", c.file)
			}
			held = append(held, s)
		}
		if want := c.want; want != 0 && len(held) != want || want == 0 && len(held) != 4 {
			t.Errorf("%q: %d at once, want %d", c.file, len(held), want)
		}
		os.Setenv(runslot.Env, "1")
		if s, err := takeRunSlot(ctx, os.Getenv, 0, io.Discard); err != nil || s.s != nil {
			t.Errorf("%q: a run inside a run: %+v %v", c.file, s, err)
		}
		for _, s := range held {
			s.release()
		}
	}
	stateEnv(t, "")
	file := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_STATE_HOME", file) // no folder can be made in a file
	var errw strings.Builder
	if s, err := takeRunSlot(ctx, os.Getenv, 0, &errw); err != nil || s.s != nil || !strings.Contains(errw.String(), "no limit of runs at once") {
		t.Errorf("no state folder: %+v %v %q", s, err, errw.String())
	}
}

// run --cap with every slot taken runs nothing and exits 75, which no test
// failure is; with one free, the command sees the mark.
func TestRunCapExitsNoSlot(t *testing.T) {
	stateEnv(t, "[limits]\ncommand_slots = 1\ncommand_wait = \"0\"\n")
	held, err := takeRunSlot(context.Background(), os.Getenv, 0, io.Discard)
	if err != nil || held.s == nil {
		t.Fatal(held, err)
	}
	os.Setenv(runslot.Env, "")
	ran := filepath.Join(t.TempDir(), "ran")
	argv := []string{"--", "sh", "-c", `echo "$` + runslot.Env + `" > ` + ran}
	var out, errw strings.Builder
	if code := runCap(argv, os.Getenv, strings.NewReader(""), &out, &errw); code != 75 || !strings.Contains(errw.String(), "not run") {
		t.Fatalf("exit %d, %q", code, errw.String())
	}
	if _, err := os.Stat(ran); err == nil {
		t.Fatal("the command ran without a slot")
	}
	held.release()
	if code := runCap(argv, os.Getenv, strings.NewReader(""), &out, &errw); code != 0 {
		t.Fatalf("exit %d, %q", code, errw.String())
	}
	if b, _ := os.ReadFile(ran); strings.TrimSpace(string(b)) != "1" {
		t.Fatalf("the mark in the command: %q", b)
	}
}

// Both callers give the command the slot's lock, as its fd 3: a killed runner
// then frees nothing its command still uses.
func TestTheCommandHoldsTheSlot(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("reads /proc/self/fd")
	}
	const script = "readlink /proc/self/fd/3\n"
	slotFile := func() string {
		stateEnv(t, "[limits]\ncommand_slots = 1\n")
		return filepath.Join(os.Getenv("XDG_STATE_HOME"), "agentbus", "slots", "0")
	}
	t.Run("run --cap", func(t *testing.T) {
		want := slotFile()
		var out, errw strings.Builder
		if code := runCap([]string{"--", "sh", "-c", script}, os.Getenv, strings.NewReader(""), &out, &errw); code != 0 || strings.TrimSpace(out.String()) != want {
			t.Fatalf("exit %d, fd 3 is %q, want %s (%s)", code, out.String(), want, errw.String())
		}
	})
	t.Run("the check gate", func(t *testing.T) {
		want := slotFile()
		slot, err := gateSlot(0, io.Discard)(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		defer slot.release()
		dir := t.TempDir()
		file := filepath.Join(dir, "check.sh")
		if err := os.WriteFile(file, []byte(script), 0o600); err != nil {
			t.Fatal(err)
		}
		if got := cappedCheck(context.Background(), dir, file, time.Minute, slot.file()); got.code != 0 || strings.TrimSpace(got.out) != want {
			t.Fatalf("%+v, want fd 3 on %s", got, want)
		}
	})
}

// A cold Go build passes at the value of the smallest machine of the spec's
// table, where RLIMIT_AS is the only cap: it counts address space, and at
// 1.2 GiB no Go build starts. Through the check gate's runner too.
func TestAutoLetsAColdGoBuildPass(t *testing.T) {
	stateEnv(t, "")
	machine(t, hostsize.Auto{Slots: 1, Mem: 1228 << 20}, hostsize.Size{})
	dir := t.TempDir()
	for name, text := range map[string]string{"go.mod": "module x\n", "main.go": "package main\n\nfunc main() {}\n",
		"check.sh": "GOCACHE=\"$PWD/cache\" go build -o out .\n"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if got := cappedCheck(context.Background(), dir, filepath.Join(dir, "check.sh"), 5*time.Minute, nil); got.code != 0 {
		t.Fatalf("%+v", got)
	}
}

// The person's own values: a flag may only narrow them, since an agent
// cannot raise its own cap, and a refusal names the key.
func TestCapLimits(t *testing.T) {
	machine(t, hostsize.Auto{Slots: 1, Mem: 1 << 30}, hostsize.Size{}) // no quota of the test's machine
	const set = "[limits]\ncommand_memory = \"8G\"\n"
	for _, c := range []struct {
		file string
		args []string
		want caprun.Limits
		argv []string
		err  string
	}{
		{set, []string{"--", "go", "test", "./..."}, caprun.Limits{Mem: 8 << 30, MemText: "8G", Time: 30 * time.Minute}, []string{"go", "test", "./..."}, ""},
		{set, []string{"--mem", "4G", "--time", "5m", "--", "sh", "mutant.sh"}, caprun.Limits{Mem: 4 << 30, MemText: "4G", Time: 5 * time.Minute}, []string{"sh", "mutant.sh"}, ""},
		{set, []string{"--cpu", "200", "--", "true"}, caprun.Limits{Mem: 8 << 30, MemText: "8G", Time: 30 * time.Minute, CPU: 200}, []string{"true"}, ""},
		{set, []string{"--", "go", "test", "--mem", "16G"}, caprun.Limits{Mem: 8 << 30, MemText: "8G", Time: 30 * time.Minute}, []string{"go", "test", "--mem", "16G"}, ""},
		{set, []string{"--mem", "16G", "--", "true"}, caprun.Limits{}, nil, "above limits.command_memory (8G)"},
		{set, []string{"--mem", "off", "--", "true"}, caprun.Limits{}, nil, "limits.command_memory"},
		{set, []string{"--time", "1h", "--", "true"}, caprun.Limits{}, nil, "above limits.command_time (30m0s)"},
		{set, []string{"--time", "0", "--", "true"}, caprun.Limits{}, nil, "--time"},
		{set, []string{"--mem", "70%", "--", "true"}, caprun.Limits{}, nil, "--mem"},
		{set, []string{"--", "true", "x"}, caprun.Limits{Mem: 8 << 30, MemText: "8G", Time: 30 * time.Minute}, []string{"true", "x"}, ""},
		{set, []string{"true"}, caprun.Limits{}, nil, "usage"},
		{set, []string{"--"}, caprun.Limits{}, nil, "usage"},
		{set, []string{"--bogus", "--", "true"}, caprun.Limits{}, nil, "usage"},
		{"[limits]\ncommand_memory = \"off\"\ncommand_time = \"0\"\ncommand_cpu = 100\n", []string{"--", "true"}, caprun.Limits{CPU: 100}, []string{"true"}, ""},
		{"[limits]\ncommand_memory = \"off\"\n", []string{"--mem", "off", "--", "go", "test", "-race"}, caprun.Limits{Time: 30 * time.Minute}, []string{"go", "test", "-race"}, ""},
		{"[limits]\ncommand_memory = \"off\"\ncommand_time = \"0\"\n", []string{"--mem", "64G", "--time", "2h", "--", "true"}, caprun.Limits{Mem: 64 << 30, MemText: "64G", Time: 2 * time.Hour}, []string{"true"}, ""},
		{"[limits]\ncommand_cpu = 100\n", []string{"--cpu", "200", "--", "true"}, caprun.Limits{}, nil, "above limits.command_cpu (100)"},
	} {
		l, argv, err := capLimits(c.args, limitsEnv(t, c.file))
		if c.err != "" {
			if err == nil || !strings.Contains(err.Error(), c.err) {
				t.Errorf("%q: err %v, want %q", c.args, err, c.err)
			}
			continue
		}
		if err != nil || l != c.want || !slices.Equal(argv, c.argv) {
			t.Errorf("%q: %+v %q %v, want %+v %q", c.args, l, argv, err, c.want, c.argv)
		}
	}
}
