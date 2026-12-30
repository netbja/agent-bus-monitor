package cli

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
)

// These hold on every build: C1 adds to the command line and takes nothing
// from it (CLI-T01, T02, T04, T10, T12).

// Every way to name the project gives the same answer, and the command line
// wins over the environment.
func TestTodayTheProjectsForms(t *testing.T) {
	w := NewWorld(t, "")
	p, other := w.Project, w.Other()
	w.Seed(p)
	w.Seed(other)
	want := w.OK(w.Agentbus(w.Real(), "--project", p, "board", "--json")).Out
	if !strings.Contains(want, "task-of-"+p) || strings.Contains(want, "task-of-"+other) {
		t.Fatalf("setup: %s's board is %s", p, want)
	}
	for _, args := range [][]string{
		{"-p", p, "board", "--json"},
		{"--project=" + p, "board", "--json"},
		{"board", "--json", "--project", p},
	} {
		for _, env := range []string{"AGENT_BUS_PROJECT=", "AGENT_BUS_PROJECT=" + other} {
			if r := w.OK(w.Agentbus(append(w.Real(), env), args...)); r.Out != want {
				t.Errorf("%s with %s: %s\nwant %s", r.Line, env, r.Out, want)
			}
		}
	}
	if r := w.OK(w.Agentbus(append(w.Real(), "AGENT_BUS_PROJECT="+p), "board", "--json")); r.Out != want {
		t.Errorf("AGENT_BUS_PROJECT alone: %s\nwant %s", r.Out, want)
	}
}

// A short global is read before the command and never after it (§7.1): there it
// is a word the command does not know, and changes neither project nor broker.
func TestTodayAShortGlobalStaysBeforeTheCommand(t *testing.T) {
	w := NewWorld(t, "")
	w.Seed(w.Project)
	w.Seed(w.Other())
	for _, words := range [][]string{{"-p", w.Other()}, {"-H", "h"}, {"-u", w.Trap.URL()}, {"-V"}} {
		r := w.Agentbus(append(w.Real(), "AGENT_BUS_PROJECT="+w.Project), append([]string{"board"}, words...)...)
		if r.Code == 0 || r.Out != "" || strings.Contains(r.Err, "REDIS_URL") {
			t.Errorf("%s: exit %d, want board to refuse the word\nstdout: %s\nstderr: %s", r.Line, r.Code, r.Out, r.Err)
		}
	}
	if n := w.Trap.Calls(); n != 0 {
		t.Errorf("-u after the command named the broker")
	}
}

// The words of a message stay a message, whatever they look like. A report that
// names its project on the line is one that a Codex rules file may allow, so its
// separate words are guarded there (auditRulesCall): notify is not.
func TestTodayAMessageKeepsItsWords(t *testing.T) {
	w := NewWorld(t, "")
	words := []string{"use", "--project", "other", "--project=other", "-p", "x", "--host", "h", "-H", "h",
		"--url", w.Trap.URL(), "--url=" + w.Trap.URL(), "-u", "x", "-V", "--version", "-v", "--bogus", "--", "end"}
	want := strings.Join(words, " ")
	w.OK(w.Agentbus(append(w.Real(), "AGENT_BUS_PROJECT="+w.Project), append([]string{"report", "zoe"}, words...)...))
	if got := w.last("report"); got != want {
		t.Errorf("the report says\n%q\nwant\n%q", got, want)
	}
	w.OK(w.Agentbus(w.Real(), append([]string{"-p", w.Project, "notify"}, words...)...))
	if got := w.last("notify"); got != want {
		t.Errorf("the notice says\n%q\nwant\n%q", got, want)
	}
	w.OK(w.Agentbus(w.Real(), "-p", w.Project, "report", "zoe", want))
	if got := w.last("report"); got != want {
		t.Errorf("the report in one word says\n%q\nwant\n%q", got, want)
	}
	if n := w.Trap.Calls(); n != 0 {
		t.Errorf("a word of a message was read as a broker")
	}
}

// The words after -- are the command's own.
func TestTodayRunKeepsItsCommandsWords(t *testing.T) {
	w := NewWorld(t, "")
	r := w.Agentbus(nil, "run", "--cap", "--", "printf", "%s|", "-u", "x", "-p", "a", "--project=b", "--url", "y", "-V", "--host=h")
	if want := "-u|x|-p|a|--project=b|--url|y|-V|--host=h|"; r.Code != 0 || r.Out != want {
		t.Errorf("%s: exit %d, %q, want %q\n%s", r.Line, r.Code, r.Out, want, r.Err)
	}
}

// Backup and restore take several projects, and mem person recall has a --project
// of its own: two names are no contradiction there.
func TestTodaySomeCommandsTakeSeveralProjects(t *testing.T) {
	w := NewWorld(t, "")
	w.Seed(w.Project)
	w.Seed(w.Other())
	for _, args := range [][]string{
		{"backup", "--dry-run", "--project", w.Project, "--project", w.Other()},
		{"-p", w.Project, "backup", "--dry-run", "--project", w.Other()},
	} {
		r := w.Agentbus(append(w.Real(), "AGENT_BUS_AGENT=", "AGENT_BUS_HUMAN=pat"), args...) // the person's act
		if r.Code != 0 || !strings.Contains(r.Out, w.Project+": 1 key") || !strings.Contains(r.Out, w.Other()+": 1 key") {
			t.Errorf("%s: exit %d, want both projects\nstdout: %s\nstderr: %s", r.Line, r.Code, r.Out, r.Err)
		}
	}
	env := append(w.Real(), "AGENT_BUS_AGENT=", "AGENT_BUS_HUMAN=pat")
	dir := filepath.Join(w.Home, "backups")
	if r := w.Agentbus(env, "backup", "--project", w.Project, "--project", w.Other(), "--dir", dir); r.Code != 0 {
		t.Fatalf("setup: %s: exit %d\n%s%s", r.Line, r.Code, r.Out, r.Err)
	}
	archives, _ := filepath.Glob(filepath.Join(dir, "*.tar.zst"))
	if len(archives) != 1 {
		t.Fatalf("setup: the archives are %q", archives)
	}
	for _, args := range [][]string{
		{"restore", archives[0], "--dry-run", "--project", w.Project, "--project", w.Other()},
		{"-p", w.Project, "restore", archives[0], "--dry-run", "--project", w.Other()},
	} {
		// Its answer is a line for each project; the exit depends on this host's
		// service manager.
		r := w.Agentbus(env, args...)
		if r.Code == 2 || !strings.Contains(r.Out, w.Project+": ") || !strings.Contains(r.Out, w.Other()+": ") {
			t.Errorf("%s: exit %d, want both projects\nstdout: %s\nstderr: %s", r.Line, r.Code, r.Out, r.Err)
		}
	}
	w.OK(w.Agentbus(env, "-p", w.Project, "mem", "person", "recall", "x", "--project", w.Other()))
}

// The version and the help need no project and no broker, whatever names one.
func TestTodayTheVersionAndTheHelpNeedNothing(t *testing.T) {
	w := NewWorld(t, "")
	version := w.OK(w.Agentbus(nil, "version")).Out
	for _, args := range [][]string{{"--version"}, {"-v"}, {"-p", w.Project, "--version"}, {"-H", "h", "version"}} {
		if r := w.OK(w.Agentbus(nil, args...)); r.Out != version {
			t.Errorf("%s: %q, want %q", r.Line, r.Out, version)
		}
	}
	index := w.OK(w.Agentbus(nil, "--help")).Out
	board := w.OK(w.Agentbus(nil, "help", "board")).Out
	for _, args := range [][]string{{"-h"}, {"help"}, {"-p", w.Project, "-h"}, {"-H", "h", "--help"}} {
		if r := w.OK(w.Agentbus(nil, args...)); r.Out != index {
			t.Errorf("%s is not the index:\n%s", r.Line, r.Out)
		}
	}
	for _, args := range [][]string{{"board", "-h"}, {"board", "--help"}, {"-p", w.Project, "board", "-h"}} {
		if r := w.OK(w.Agentbus(nil, args...)); r.Out != board {
			t.Errorf("%s is not board's help:\n%s", r.Line, r.Out)
		}
	}
	busmon := w.OK(w.Busmon(nil, "-V")).Out
	if r := w.OK(w.Busmon(nil, "--version")); r.Out != busmon || !strings.HasPrefix(busmon, "busmon version ") {
		t.Errorf("busmon -V says %q, --version %q", busmon, r.Out)
	}
	if n := w.Trap.Calls(); n != 0 {
		t.Errorf("a version or a help called a broker")
	}
}

// The line a unit runs starts the dispatcher, as an installed service does.
func TestTodayAUnitsLineStartsTheDispatcher(t *testing.T) {
	w := NewWorld(t, "")
	w.Seed(w.Project)
	b, err := bus.Open(bus.OnRedis(w.R), w.Project)
	if err != nil {
		t.Fatal(err)
	}
	if err := b.MarkServicesInstalled(context.Background(), bus.ServicesInstall{}); err != nil {
		t.Fatal(err)
	}
	settings := filepath.Join(w.Home, ".config", "agentbus", "services", w.Project+".env") // what agentbus up writes
	if err := os.MkdirAll(filepath.Dir(settings), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(settings, []byte("REDIS_URL=\""+w.URL+"\"\nAGENT_BUS_BROKER_ACL=\"off\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	c := exec.CommandContext(ctx, filepath.Join(built.dir, "agentbus"), "--project", w.Project, "service", "run", "dispatch")
	c.Env, c.Dir = w.Env("AGENT_BUS_AGENT="), w.Home
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	dispatchLog := func() string {
		b, _ := os.ReadFile(filepath.Join(w.Home, ".local", "state", "agentbus", w.Project, "dispatch.log"))
		return string(b)
	}
	ended := make(chan error, 1)
	go func() { ended <- c.Wait() }()
	for end := time.Now().Add(30 * time.Second); ; time.Sleep(100 * time.Millisecond) {
		if held, err := w.R.Exists(ctx, w.Project+":dispatch").Result(); err == nil && held == 1 {
			break
		}
		select {
		case err := <-ended:
			t.Fatalf("the unit's line ended before it held the lease: %v\n%s", err, dispatchLog())
		default:
		}
		if time.Now().After(end) {
			cancel()
			<-ended
			t.Fatalf("the unit's line holds no lease after 30 s\n%s", dispatchLog())
		}
	}
	_ = c.Process.Signal(syscall.SIGTERM)
	select {
	case <-ended:
	case <-time.After(20 * time.Second):
		cancel()
		<-ended
		t.Error("the unit's line did not stop on SIGTERM")
	}
}
