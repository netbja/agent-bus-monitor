package cli

import (
	"encoding/json"
	"path"
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/rolecfg"
)

const c1 = "cliC1"

// --url, in each spelling, before the command or after it, is REDIS_URL given
// on the line: the same answer, and the environment's broker never called.
func TestC1TheURLNamesTheBroker(t *testing.T) {
	w := NewWorld(t, c1)
	p := w.Project
	w.Seed(p)
	want := w.OK(w.Agentbus(w.Real(), "-p", p, "board", "--json")).Out
	if !json.Valid([]byte(want)) || !strings.Contains(want, "task-of-"+p) {
		t.Fatalf("setup: the board is %s", want)
	}
	for _, args := range [][]string{
		{"-u", w.URL, "-p", p, "board", "--json"},
		{"-p", p, "-u", w.URL, "board", "--json"},
		{"--url", w.URL, "-p", p, "board", "--json"},
		{"--url=" + w.URL, "-p", p, "board", "--json"},
		{"-p", p, "board", "--json", "--url", w.URL},
		{"-p", p, "board", "--url=" + w.URL, "--json"},
	} {
		for _, env := range [][]string{nil, {"REDIS_URL=" + w.Trap.URL()}} { // the trap, by REDIS_HOST, then by REDIS_URL
			if r := w.OK(w.Agentbus(env, args...)); r.Out != want {
				t.Errorf("%s with %v: %s\nwant %s", r.Line, env, r.Out, want)
			}
		}
	}
	if n := w.Trap.Calls(); n != 0 {
		t.Errorf("the environment's broker was called %d times", n)
	}
}

// A write goes to the broker of --url too, and a message after it is a message.
func TestC1AWriteFollowsTheURL(t *testing.T) {
	w := NewWorld(t, c1)
	w.OK(w.Agentbus([]string{"AGENT_BUS_PROJECT=" + w.Project}, "-u", w.URL, "report", "zoe", "see", "-u", "x", "--url=y", "-V"))
	if got := w.last("report"); got != "see -u x --url=y -V" {
		t.Errorf("the report says %q", got)
	}
}

// CLI-T03: -u before the command is the broker, after it the command's own.
func TestC1TheTwoMeaningsOfU(t *testing.T) {
	w := NewWorld(t, c1)
	env := []string{"AGENT_BUS_PROJECT=" + w.Project}
	w.OK(w.Agentbus(w.Real(), "-p", w.Project, "report", "zoe", "only-now"))
	now := w.Agentbus(env, "-u", w.URL, "history", "--json")
	if now.Code != 0 || !strings.Contains(now.Out, "only-now") {
		t.Fatalf("%s: exit %d, no report in\n%s%s", now.Line, now.Code, now.Out, now.Err)
	}
	past := w.Agentbus(env, "-u", w.URL, "history", "--json", "-u", time.Now().AddDate(0, 0, -2).Format("2006-01-02"))
	if past.Code != 0 || strings.Contains(past.Out, "only-now") {
		t.Errorf("%s: exit %d, want nothing of today:\n%s%s", past.Line, past.Code, past.Out, past.Err)
	}
	w.OK(w.Agentbus(w.Real(), "-p", w.Other(), "report", "zoe", "not for a person"))
	r := w.Agentbus([]string{"AGENT_BUS_PROJECT=" + w.Other() + "x"}, "-u", w.URL, "reports", "-u")
	if r.Code != 64 { // reports --unread: none
		t.Errorf("%s: exit %d, want 64, nothing unread\n%s%s", r.Line, r.Code, r.Out, r.Err)
	}
	until := time.Now().Add(2 * time.Hour).Format("15:04")
	if r := w.Agentbus(append(env, "AGENT_BUS_AGENT=", "AGENT_BUS_HUMAN=pat"), "-u", w.URL, "pause", "-u", until); r.Code != 0 {
		t.Errorf("%s: exit %d\n%s%s", r.Line, r.Code, r.Out, r.Err)
	}
	if n := w.Trap.Calls(); n != 0 {
		t.Errorf("the environment's broker was called %d times", n)
	}
}

// CLI-T09: two brokers on one line are refused, and --host against REDIS_URL,
// which would be ignored. What needs no broker still answers.
func TestC1OneBroker(t *testing.T) {
	w := NewWorld(t, c1)
	p := w.Project
	for _, args := range [][]string{
		{"-H", "h", "-u", w.Trap.URL(), "-p", p, "board"},
		{"-u", w.Trap.URL(), "--host=h", "-p", p, "board"},
		{"-H", "h", "-p", p, "board", "--url", w.Trap.URL()},
		{"-p", p, "board", "--host", "h", "--url=" + w.Trap.URL()},
	} {
		w.Refused(w.Agentbus(nil, args...), "--host", "--url")
	}
	trap := []string{"REDIS_URL=" + w.Trap.URL()}
	w.Refused(w.Agentbus(trap, "-H", "h", "-p", p, "board"), "--host", "REDIS_URL")
	w.Refused(w.Agentbus(trap, "-p", p, "board", "--host=h"), "--host", "REDIS_URL")
	for _, args := range [][]string{{"-H", "h", "version"}, {"-H", "h", "-V"}, {"-H", "h", "help", "board"}, {"-H", "h", "board", "-h"}} {
		w.OK(w.Agentbus(trap, args...))
	}
}

// A URL that no broker can have is refused, and its password never printed.
func TestC1ABadURLKeepsItsPassword(t *testing.T) {
	w := NewWorld(t, c1)
	for _, url := range []string{"nonsense", "http://pat:hunter2@h:1", "redis://pat:hunter2@h:port", "redis://pat:hunter2@h:1/notadb", "redis://pat:hun%zzter2@h:1"} {
		for _, r := range []Run{
			w.Agentbus(nil, "-u", url, "-p", w.Project, "board"),
			w.Agentbus(nil, "-p", w.Project, "board", "--url="+url),
			w.Busmon(nil, "-u", url, "-l"),
		} {
			w.Refused(r, "--url")
			for _, secret := range []string{"hunter2", "hun%zzter2"} {
				if strings.Contains(r.Err, secret) {
					t.Errorf("%s: its error prints the password: %s", r.Line, r.Err)
				}
			}
		}
	}
}

// Two different projects on one line are refused, wherever each one is. The same
// name twice is one, and backup takes several (TestTodayABackupTakesSeveralProjects).
func TestC1OneProject(t *testing.T) {
	w := NewWorld(t, c1)
	p, o := w.Project, w.Other()
	for _, args := range [][]string{
		{"-p", p, "-p", o, "board"},
		{"-p", p, "--project", o, "board"},
		{"--project=" + p, "-p", o, "board"},
		{"-p", p, "board", "--project", o},
		{"-p", p, "board", "--project=" + o},
		{"board", "--project", p, "--project=" + o},
		{"-p", p, "suspend", "--dry-run", "--project", o},
		{"-p", p, "-p", o, "status", "zoe", "idle", "x"},
	} {
		w.Refused(w.Agentbus(nil, args...), p, o)
	}
	w.Refused(w.Busmon(nil, "-p", p, "--project", o, "-l"), p, o)
	w.Refused(w.Busmon(nil, "--project="+p, "-p", o), p, o)

	w.Seed(p)
	w.Seed(o)
	want := w.OK(w.Agentbus(w.Real(), "-p", p, "board", "--json")).Out
	for _, args := range [][]string{
		{"-p", p, "--project=" + p, "board", "--json"},
		{"-p", p, "board", "--project", p, "--json"},
		{"-p", p, "board", "--project=" + p, "--json"},
		{"board", "--project=" + p, "--json"},
	} {
		if r := w.OK(w.Agentbus(append(w.Real(), "AGENT_BUS_PROJECT="+o), args...)); r.Out != want {
			t.Errorf("%s: %s\nwant %s", r.Line, r.Out, want)
		}
	}
}

// A project or a URL given with no value is refused: it never falls back to the
// environment's, where a script's empty variable would run on another project.
func TestC1AnEmptyValueIsRefused(t *testing.T) {
	w := NewWorld(t, c1)
	env := []string{"AGENT_BUS_PROJECT=" + w.Other(), "REDIS_URL=" + w.Trap.URL()}
	for _, c := range []struct {
		says string
		args []string
	}{
		{"--project", []string{"-p", "", "board"}},
		{"--project", []string{"--project", "", "board"}},
		{"--project", []string{"--project=", "board"}},
		{"--project", []string{"board", "--project", ""}},
		{"--project", []string{"board", "--project="}},
		{"--project", []string{"board", "--project"}},
		{"--project", []string{"-p"}},
		{"--project", []string{"-p", "-u", w.Trap.URL(), "board"}},
		{"--project", []string{"-p", "--json", "board"}},
		{"--url", []string{"-u", "", "board"}},
		{"--url", []string{"--url=", "board"}},
		{"--url", []string{"board", "--url", ""}},
		{"--url", []string{"board", "--url"}},
	} {
		w.Refused(w.Agentbus(env, c.args...), c.says)
	}
}

// CLI-T08: an unknown option before the command, or an unknown command, is
// refused by its name, with a project or without one.
func TestC1AnUnknownWordIsNamed(t *testing.T) {
	w := NewWorld(t, c1)
	for _, args := range [][]string{
		{"--bogus", "board"},
		{"-p", w.Project, "--bogus", "board"},
		{"--bogus=1", "-p", w.Project, "board"},
		{"-p", w.Project, "-Z", "board"},
		{"boggus"},
		{"-p", w.Project, "boggus"},
		{"-p", w.Project, "boggus", "--json"},
	} {
		word := "bogus"
		for _, a := range args {
			if a == "-Z" || a == "boggus" {
				word = a
			}
		}
		w.Refused(w.Agentbus(nil, args...), word)
	}
}

// CLI-T07: -V is --version, in both binaries, with nothing to reach.
func TestC1TheVersionsShortForm(t *testing.T) {
	w := NewWorld(t, c1)
	want := w.OK(w.Agentbus(nil, "--version")).Out
	for _, args := range [][]string{{"-V"}, {"-p", w.Project, "-V"}, {"-u", w.Trap.URL(), "-V"}, {"-V", "-p", w.Project}, {"-u", w.Trap.URL(), "version"}} {
		if r := w.OK(w.Agentbus(nil, args...)); r.Out != want {
			t.Errorf("%s: %q, want %q", r.Line, r.Out, want)
		}
	}
	if n := w.Trap.Calls(); n != 0 {
		t.Errorf("a version called a broker")
	}
}

// CLI-T06: the index shows the four global options as the table of §7.1 does,
// and says where a password is safer.
func TestC1TheHelpShowsThem(t *testing.T) {
	w := NewWorld(t, c1)
	index := w.OK(w.Agentbus(nil, "-h")).Out
	for _, want := range []string{"-p, --project <project>", "-H, --host <host>", "-u, --url <url>", "-V, --version", "-h, --help"} {
		if !strings.Contains(index, want) {
			t.Errorf("the index has no %q:\n%s", want, index)
		}
	}
	for _, l := range strings.Split(index, "\n") {
		if strings.Contains(l, "--url <url>") && (!strings.Contains(l, "REDIS_URL") || !strings.Contains(l, "password")) {
			t.Errorf("--url's help does not say that a password is safer in REDIS_URL: %s", l)
		}
	}
	board := w.OK(w.Agentbus(nil, "help", "board")).Out
	if r := w.OK(w.Agentbus(nil, "-u", w.Trap.URL(), "board", "-h")); r.Out != board {
		t.Errorf("%s is not board's help:\n%s", r.Line, r.Out)
	}
}

// A call that a Codex rules file may allow runs outside its sandbox with no
// prompt: it must not pick another broker, by --url no more than by --host.
func TestC1AnAllowedCallPicksNoBroker(t *testing.T) {
	w := NewWorld(t, c1)
	p := w.Project
	for _, broker := range [][]string{{"--host", "h"}, {"--url", w.Trap.URL()}, {"--url=" + w.Trap.URL()}} {
		for _, call := range [][]string{{"subscribe", "--drain", "zoe"}, {"reports"}, {"gate", "zoe"}} {
			args := append(append([]string{"--project", p}, call...), broker...)
			says := strings.SplitN(broker[0], "=", 2)[0]
			w.Refused(w.Agentbus(nil, args...), says+" picks the broker")
		}
	}
}

// Only master and docs deliver. The denies written at each launch know every
// spelling that agentbus reads before a command: each one after the project's
// is denied with a URL as it is with a host.
func TestC1TheDeliverDenyKnowsTheURL(t *testing.T) {
	forStep(t, c1)
	denied := func(line string) bool {
		for _, d := range rolecfg.DeliverProjectDenies("demo") {
			pat := strings.TrimSuffix(strings.TrimPrefix(d, "Bash("), ")")
			if ok, err := path.Match(strings.ReplaceAll(pat, "/", "|"), strings.ReplaceAll(line, "/", "|")); err != nil {
				t.Fatal(err)
			} else if ok {
				return true
			}
		}
		return false
	}
	for _, project := range []string{"-p demo", "--project demo", "--project=demo"} {
		for _, broker := range []string{"", " -H h", " --host h", " --host=h", " -u redis://h:1", " --url redis://h:1", " --url=redis://h:1"} {
			if line := "agentbus " + project + broker + " deliver --task x"; !denied(line) {
				t.Errorf("no deny matches %s", line)
			}
		}
		if line := "agentbus " + project + " report zoe done"; denied(line) {
			t.Errorf("a deny matches %s", line)
		}
	}
}
