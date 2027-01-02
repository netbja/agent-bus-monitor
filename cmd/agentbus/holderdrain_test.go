package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/holderdrain"
	"github.com/netbja/agent-bus-monitor/termhost"
)

// holder drain is the person's command: a shell that carries an agent's
// identity is refused before anything is read or done, with or without
// --ignore-background (reviewer-codex).
func TestHolderDrainRefusesAnAgent(t *testing.T) {
	for _, env := range []map[string]string{
		{"AGENT_BUS_AGENT": "coder"},
		{"AGENTBUS_TERM_ID": "t3"},
	} {
		for _, args := range [][]string{{"demo"}, {"demo", "--ignore-background"}, {"--ignore-background", "demo"}} {
			var out, errw bytes.Buffer
			// An unreachable broker: a refusal must come before any connection.
			code := runHolderDrain("", "unix:///nonexistent/redis.sock", args, func(k string) string { return env[k] }, &out, &errw)
			if code != 2 || !strings.Contains(errw.String(), "the person's command") || out.Len() != 0 {
				t.Fatalf("env %v args %v: exit %d out %q err %q", env, args, code, out.String(), errw.String())
			}
		}
	}
	var out, errw bytes.Buffer
	if code := runHolderDrain("demo", "", []string{"other"}, func(string) string { return "" }, &out, &errw); code != 2 || !strings.Contains(errw.String(), "differ") {
		t.Fatalf("project mismatch: exit %d %q", code, errw.String())
	}
}

// dev-review D.7: the person's yes names an agent and its terminal; anything
// else is refused before anything is read, as is either with the updater's
// forms.
func TestHolderDrainYesFlags(t *testing.T) {
	w := newDrainCmdWorld(t)
	if code, _, errw := w.run("--unknown-background", "coder=v0.37.0-abc1/t2,docs=old.1/t3", "--new-conversation", "docs=old.1/t3"); code != 0 || len(w.ran) != 1 {
		t.Fatalf("exit %d %q", code, errw)
	}
	a := w.ran[0]
	if !maps.Equal(a.UnknownBackground, map[string]termhost.TermID{"coder": "v0.37.0-abc1/t2", "docs": "old.1/t3"}) ||
		!maps.Equal(a.NewConversation, map[string]termhost.TermID{"docs": "old.1/t3"}) || a.IgnoreBackground || a.IgnoreUnknownBackground {
		t.Fatalf("%+v", a.Deps)
	}
	w = newDrainCmdWorld(t)
	for _, args := range [][]string{
		{"--unknown-background"}, {"--unknown-background", ""}, {"--unknown-background", "coder"}, {"--unknown-background", "coder="},
		{"--unknown-background", "coder=t1"}, {"--unknown-background", "coder=k/t"}, {"--unknown-background", "coder=k/t1;x"},
		{"--unknown-background", "coder=../k/t1"}, {"--unknown-background", "Coder=k/t1"}, {"--unknown-background", "coder=k/t1,"},
		{"--unknown-background", "coder=k/t1,coder=k/t2"}, {"--new-conversation", "coder=k/t1 docs=k/t2"}, {"--new-conversation", "--once"},
		{"--approved", "1-0", "--unknown-background", "coder=k/t1"}, {"--approved", "1-0", "--new-conversation", "coder=k/t1"},
		{"--ask", "--unknown-background", "coder=k/t1"}, {"--ask", "--new-conversation", "coder=k/t1"}, {"--ask", "--once"},
		{"--onse"},
	} {
		if code, out, errw := w.run(args...); code != 2 || out != "" || errw == "" || w.opened+w.asked+len(w.ran) != 0 {
			t.Errorf("%q: exit %d %q %q", args, code, out, errw)
		} else if len(args) == 4 && !strings.Contains(errw, "the person's own yes") { // --approved: not for want of a typed yes
			t.Errorf("%q: %q", args, errw)
		}
	}
}

// Which form does what: a person's waits and asks, --once is one pass; the
// updater's is one pass, only checks the holder and the dispatcher, asks nobody
// and is not the caller test's (its yes is the person's typed one).
func TestHolderDrainForms(t *testing.T) {
	for _, c := range []struct {
		args         []string
		once, remedy bool
		asks         bool // the last question may be asked
		caller       int
	}{
		{nil, false, true, true, 1},
		{[]string{"--once"}, true, true, true, 1}, // one pass asks nothing: TestDrainOnceAsksNothing
		{[]string{"--json"}, false, true, false, 1},
		{[]string{"--approved"}, true, false, false, 0},
	} {
		w := newDrainCmdWorld(t)
		w.in = strings.NewReader("y\n")
		args := c.args
		if len(args) == 1 && args[0] == "--approved" {
			id, qid := w.open(t)
			w.yes(t, id, qid, bus.DrainYes)
			args = append(slices.Clone(args), id)
		}
		if code, _, errw := w.run(args...); code != 0 || len(w.ran) != 1 {
			t.Fatalf("%v: exit %d %q", c.args, code, errw)
		}
		if a := w.ran[0]; a.Once != c.once || !slices.Equal(w.ready, []bool{c.remedy}) || (a.In != nil) != c.asks || (a.Flush != nil) != c.asks || w.asked != c.caller || a.Stop == nil {
			t.Errorf("%v: once %v, remedies %v, asks %v, caller asked %d", c.args, a.Once, w.ready, a.In != nil, w.asked)
		}
	}
}

// Nothing is looked at for an agent, and nothing moved when the holder or the
// dispatcher is not ready: exit 1, with who was lost in the report.
func TestHolderDrainEndsBeforeItMoves(t *testing.T) {
	w := newDrainCmdWorld(t)
	w.caller = "this runs in an agent's terminal"
	if code, out, errw := w.run(); code != 2 || out != "" || !strings.Contains(errw, "refused: it is the person's command: this runs in an agent's terminal") || w.opened != 0 {
		t.Fatalf("exit %d %q %q", code, out, errw)
	}
	w = newDrainCmdWorld(t)
	not := notReadyDo("agentbus --project p service start dispatch", "the dispatcher is down")
	not.Lost = []holderdrain.Result{{Agent: "docs", Command: "agentbus x"}}
	w.notOK = not
	if code, out, _ := w.run(); code != 1 || len(w.ran) != 0 || !strings.HasSuffix(out, "holder drain: the dispatcher is down: agentbus --project p service start dispatch; nothing was closed\n") {
		t.Fatalf("exit %d ran %d %q", code, len(w.ran), out)
	}
	if b, _ := os.ReadFile(filepath.Join(w.dir, "drain.ndjson")); !strings.Contains(string(b), `"text":"holder drain: the dispatcher is down; nothing was closed"`) {
		t.Fatalf("the record: %s", b)
	}

	var rep holderdrain.Report
	if code, out, _ := w.run("--json"); code != 1 || json.Unmarshal([]byte(out), &rep) != nil || len(rep.Results) != 1 || rep.Results[0].Command != "agentbus x" {
		t.Fatalf("exit %d %q", code, out)
	}
}

// dev-review D.7: busmon has the record alone. The agents that ended while the
// dispatcher restarted are each in it, with what brings them back and no
// command, and its last line says why the drain ended.
func TestHolderDrainRecordsTheLostAgents(t *testing.T) {
	r := newReadyWorld()
	r.old()
	r.restarts()
	restart := r.onRestart
	r.onRestart = func() int { r.terms = nil; return restart() }
	w := newDrainCmdWorld(t)
	w.notOK = r.run(true)
	const ended = "holder drain: 2 agent(s) ended while the dispatcher restarted (coder, docs)"
	if code, out, _ := w.run(); code != 1 || len(w.ran) != 0 || !strings.HasSuffix(out, ended+": bring them back, then run the drain again; nothing was closed\n") {
		t.Fatalf("exit %d ran %d %q", code, len(w.ran), out)
	}
	b, err := os.ReadFile(filepath.Join(w.dir, "drain.ndjson"))
	if err != nil || strings.Contains(string(b), "agentbus") {
		t.Fatalf("%v, the record: %s", err, b)
	}
	var got []holderdrain.Line
	for raw := range strings.Lines(string(b)) {
		var l holderdrain.Line
		if err := json.Unmarshal([]byte(raw), &l); err != nil {
			t.Fatalf("%q: %v", raw, err)
		}
		l.At = 0
		got = append(got, l)
	}
	const why = "failed: its terminal ended while the dispatcher restarted"
	if want := []holderdrain.Line{
		{State: holderdrain.StateStarted, PID: os.Getpid()},
		{Role: "coder", State: holderdrain.StateFailed, Kind: holderdrain.KindTerminalEnded, Text: why, Session: "s-coder"},
		{Role: "docs", State: holderdrain.StateFailed, Kind: holderdrain.KindTerminalEnded, Text: why, Profile: "claude-fable", Session: "s-docs"},
		{State: holderdrain.StateEnded, Kind: holderdrain.EndFailed, Text: ended + "; nothing was closed"},
	}; !slices.Equal(got, want) {
		t.Fatalf("the record:\n%s\nwant %+v", b, want)
	}
}

// A second drain of the project ends at once, naming the first: a person's is
// refused, the updater's is a pass that moved nobody, for it comes again.
func TestHolderDrainOnePerProject(t *testing.T) {
	w := newDrainCmdWorld(t)
	unlock, err := lockDrain(w.dir)
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	pid := fmt.Sprintf("a drain is already running (pid %d)", os.Getpid())
	if code, _, errw := w.run(); code != 2 || !strings.Contains(errw, pid) {
		t.Fatalf("exit %d %q", code, errw)
	}
	id, qid := w.open(t)
	w.yes(t, id, qid, bus.DrainYes)
	var rep holderdrain.Report
	if code, out, _ := w.run("--approved", id, "--json"); code != holderdrain.Skipped || json.Unmarshal([]byte(out), &rep) != nil || !strings.Contains(rep.Summary, pid) {
		t.Fatalf("--approved: exit %d %q", code, out)
	}
	if len(w.ran)+len(w.ready) != 0 {
		t.Fatal("it ran beside the first")
	}
}

// On a terminal the lines are drawn over what it held; piped, and in JSON, no
// escape.
func TestHolderDrainOnATerminal(t *testing.T) {
	for _, c := range []struct {
		tty  bool
		args []string
		want bool
	}{{true, nil, true}, {false, nil, false}, {true, []string{"--json"}, false}} {
		w := newDrainCmdWorld(t)
		w.tty = c.tty
		w.rep.Summary = "done"
		if _, out, _ := w.run(c.args...); strings.Contains(out, "\x1b[K") != c.want || strings.HasSuffix(out, "\x1b[J") != c.want {
			t.Errorf("tty %v %v: %q", c.tty, c.args, out)
		}
	}
}

// The service manager that is gone by the end of a drain is an error of the gc.
func TestGCWithNoServiceManager(t *testing.T) {
	var out bytes.Buffer
	if code := gcHolderCmd(serviceCmdDeps{}, "p", &out, &out); code != 1 || !strings.Contains(out.String(), "cannot be reached") {
		t.Fatalf("exit %d: %s", code, out.String())
	}
}
