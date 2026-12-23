package holderdrain

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/netbja/agent-bus-monitor/agentstate"
	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/dispatch"
	"github.com/netbja/agent-bus-monitor/termhost"
)

// holder-drain-ux, the person's directive: a header (the target build, how
// many agents), one row per agent (agent | moved or skipped | why in plain
// words | what to do next), rows grouped by reason, the build printed once,
// and --json with the same report. Two terminals under one name ("docs
// listed twice") are one row.
func TestDrainReport(t *testing.T) {
	w := newDrainWorld(t, "coder", "foureyes", "docs", "sentinel", "architect")
	// docs' leftover: a second old terminal under its name, holding no agent.
	// docs stays beside it: moved, it would be a second client (dev-review D.6)
	stray, err := w.h.Start(context.Background(), termhost.Spec{Project: "p", Name: "docs"})
	if err != nil {
		t.Fatal(err)
	}
	w.old[stray.ID] = true
	s := w.l.agents["coder"]
	s.State = "working"
	w.l.agents["coder"] = s
	w.looks["foureyes"] = idleLook(func(in *dispatch.Inspection) {
		j := (agentstate.Background{}).Judge(agentstate.Facts{}, w.clock) // its client gives no source
		in.Background = &j
	})
	w.looks["sentinel"] = idleLook(func(in *dispatch.Inspection) { in.Focused = true })
	w.build = "v0.37.0+new"
	d := w.deps()
	rep := Drain(context.Background(), d)
	if rep.Project != "p" || rep.Build != "v0.37.0+new" || rep.Agents != 5 || rep.Exit != Skipped {
		t.Fatalf("report %+v", rep)
	}
	got := map[string]Result{}
	for _, r := range rep.Results {
		if _, twice := got[r.Agent]; twice {
			t.Fatalf("%s listed twice: %+v", r.Agent, rep.Results)
		}
		got[r.Agent] = r
	}
	for _, c := range []struct{ agent, outcome, kind, why, next string }{
		{"coder", "skipped", KindWorking, "it declares working", "run holder drain again once it is idle"},
		{"foureyes", "skipped", KindBackgroundUnknown, "cannot inspect", "look at its terminal, then run agentbus holder drain p --unknown-background foureyes=" + string(w.ids["foureyes"])},
		{"sentinel", "skipped", KindPerson, "a person is active in its terminal", "leave its terminal"},
		{"docs", "skipped", KindOther, "1 more old terminal under its name holds no agent", "close that terminal by hand"},
		{"architect", "moved", KindMoved, "moved, to the current build", ""},
	} {
		r := got[c.agent]
		if r.Outcome != c.outcome || r.Kind != c.kind || !strings.Contains(r.Reason, c.why) || !strings.Contains(r.Next, c.next) {
			t.Errorf("%s: %+v, want %s %s %q %q", c.agent, r, c.outcome, c.kind, c.why, c.next)
		}
		if r.From == "" {
			t.Errorf("%s: no build it is on", c.agent)
		}
	}
	// the table: a header with the build once, one row per agent, grouped
	var out bytes.Buffer
	WriteTable(&out, rep)
	text := out.String()
	t.Logf("the table:\n%s", text)
	lines := strings.Split(strings.TrimSpace(text), "\n")
	if !strings.HasPrefix(lines[0], "holder drain p: to build v0.37.0+new, 5 agent(s) on an older build") {
		t.Fatalf("header %q", lines[0])
	}
	if strings.Count(text, "v0.37.0+new") != 1 || strings.Contains(text, "(build ") {
		t.Errorf("the build is printed more than once:\n%s", text)
	}
	for _, a := range []string{"coder", "foureyes", "docs", "sentinel", "architect"} {
		n := 0
		for _, l := range lines[1:] {
			if f := strings.Fields(l); len(f) > 0 && f[0] == a {
				n++
			}
		}
		if n != 1 {
			t.Errorf("%s has %d rows:\n%s", a, n, text)
		}
	}
	for _, h := range []string{"AGENT", "RESULT", "WHY", "NEXT", "skipped: working (1)", "skipped: background unknown (1)", "skipped: a person active (1)", "skipped: another terminal (1)", "moved (1)"} {
		if !strings.Contains(text, h) {
			t.Errorf("the table lacks %q:\n%s", h, text)
		}
	}
	if !strings.Contains(lines[len(lines)-1], "1 moved, 4 left on an older build") {
		t.Errorf("last line %q", lines[len(lines)-1])
	}
	// --json: the same report
	var js bytes.Buffer
	w2 := newDrainWorld(t, "coder")
	w2.build = "b2"
	d2 := w2.deps()
	if code := RunJSON(context.Background(), d2, &js); code != 0 {
		t.Fatalf("json exit %d: %s", code, js.String())
	}
	var back Report
	if err := json.Unmarshal(js.Bytes(), &back); err != nil || back.Build != "b2" || len(back.Results) != 1 || back.Results[0].Outcome != "moved" || back.Exit != 0 {
		t.Fatalf("json %s (%v)", js.String(), err)
	}
}

// A terminal that fails stops the drain: its row says failed with the
// error, the rows before it stay, and no row follows.
func TestDrainReportFailed(t *testing.T) {
	w := newDrainWorld(t, "coder", "foureyes")
	w.startErr = bus.ErrSwapInProgress // any start failure
	rep := Drain(context.Background(), w.deps())
	if rep.Exit != 1 || len(rep.Results) != 1 || rep.Results[0].Outcome != "failed" || !strings.Contains(rep.Results[0].Reason, "agentbus --project p pop coder") {
		t.Fatalf("report %+v", rep)
	}
	if !strings.Contains(rep.Summary, "stopped") {
		t.Fatalf("summary %q", rep.Summary)
	}
}

// An extra live terminal under an agent's name: the agent stays where it is
// (dev-review D.6: moved, it would be a second client beside that one),
// exit 3 (run it again), never the "still on an old build" failure, nothing
// gc'd, no drained event; the last line names the terminal left
// (foureyes' surviving M2).
func TestDrainReportOnlyExtrasLeft(t *testing.T) {
	w := newDrainWorld(t, "docs")
	stray, err := w.h.Start(context.Background(), termhost.Spec{Project: "p", Name: "docs"})
	if err != nil {
		t.Fatal(err)
	}
	w.old[stray.ID] = true
	rep := Drain(context.Background(), w.deps())
	if rep.Exit != Skipped || w.gcs != 0 || len(rep.Results) != 1 || rep.Results[0].Outcome != "skipped" || rep.Results[0].Kind != KindOther || len(w.ops) != 0 {
		t.Fatalf("report %+v gc %d", rep, w.gcs)
	}
	if !strings.Contains(rep.Summary, "1 old terminal under docs's name holds no agent") {
		t.Fatalf("summary %q", rep.Summary)
	}
	if n := rep.Results[0].Next; strings.Count(n, "close") != 1 || !strings.Contains(n, "run holder drain again") {
		t.Fatalf("next %q", n)
	}
	for _, e := range w.l.events {
		if e.Kind == bus.EventHolderDrained {
			t.Fatal("a drained event with a terminal left")
		}
	}
}
