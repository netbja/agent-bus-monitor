package health

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

// no-silent-wait S3 (docs/superpowers/specs/2026-12-19-no-silent-wait-plan.md
// §2 S3, §6 D2): an implementer holding an accepted request, idle past
// idle_after, with no word of its own since the accept, gets the ladder: a
// waking directive at 1×, master at 2×, the person at 3×.

// accepted is the accept's board time (Updated, unix seconds): 40 minutes
// before iiNow.
var acceptedAt = iiNow.Add(-40 * time.Minute).Unix()

// acInput: coder idle 16m (the hook's flip after its last turn), holding
// nsw-s3 accepted 40m ago, its last declaration before the accept.
func acInput() IdleImplementerInput {
	in := iiInput(idleFor("coder", 16*time.Minute))
	in.Requested = nil
	in.Accepted = map[string][]AcceptedTask{"coder": {{Task: "nsw-s3", At: acceptedAt}}}
	in.LastWrite = map[string]int64{"coder": (acceptedAt - 120) * 1000}
	return in
}

func acEpisode(t *testing.T, in IdleImplementerInput) string {
	t.Helper()
	w, _ := AcceptedIdleActs(in, "master")
	if len(w) != 1 {
		t.Fatalf("no rung 1 to read the episode from: %+v", w)
	}
	return w[0].Episode
}

func hhmm(t time.Time) string { return t.Local().Format("15:04") }

// Rung 1: the warn names the task, and one waking directive goes to the
// agent itself, under its own mark, with the exact commands.
func TestAcceptedIdleRungOne(t *testing.T) {
	in := acInput()
	if out := EvaluateIdleImplementer(in); out.Status != Warn || out.Detail != "coder idle 16m; accepted, no word since: nsw-s3" {
		t.Fatalf("%+v", out)
	}
	w, n := AcceptedIdleActs(in, "master")
	want := fmt.Sprintf("Stall guard: you hold nsw-s3, accepted %s, idle since %s: continue it, agentbus request review nsw-s3, or agentbus request block nsw-s3 <reason>.",
		hhmm(time.Unix(acceptedAt, 0)), hhmm(iiNow.Add(-16*time.Minute)))
	if len(w) != 1 || len(n) != 0 || w[0].Target != "coder" || w[0].Mark != "stall-accepted:coder" || w[0].Episode == "" || w[0].Text != want {
		t.Fatalf("wakes %+v notices %+v", w, n)
	}
	// the requested path is not taken: no master wake for an accepted task
	if r := IdleImplementerWakes(in, "master"); len(r) != 0 {
		t.Fatalf("requested wakes for an accepted task: %+v", r)
	}
}

// A word of its own since the accept stops the ladder; an older one does
// not. The board's Updated is in seconds and DeclaredTS / stream ids in ms
// (foureyes' N1 on the plan): a write counts as since only in a later
// second than the accept's, so one in the accept's own second, which may
// precede it, never hides a silent agent.
func TestAcceptedIdleWordSinceTheAccept(t *testing.T) {
	for name, c := range map[string]struct {
		lastMS int64
		fires  bool
	}{
		"older declaration":      {(acceptedAt - 1) * 1000, true},
		"same second, before":    {acceptedAt * 1000, true},
		"same second, after":     {acceptedAt*1000 + 999, true},
		"next second":            {(acceptedAt + 1) * 1000, false},
		"a declaration at 10:05": {iiNow.Add(-20 * time.Minute).UnixMilli(), false},
		"never wrote":            {0, true},
	} {
		in := acInput()
		in.LastWrite["coder"] = c.lastMS
		w, n := AcceptedIdleActs(in, "master")
		if got := len(w) == 1 && len(n) == 0; got != c.fires || (!c.fires && (len(w) != 0 || len(n) != 0)) {
			t.Errorf("%s: wakes %+v notices %+v, want fires=%v", name, w, n, c.fires)
		}
		out := EvaluateIdleImplementer(in)
		if c.fires != (out.Status == Warn) {
			t.Errorf("%s: %+v", name, out)
		}
		if !c.fires && out.Detail != "coder spoke since accepting nsw-s3" {
			t.Errorf("%s: detail %q", name, out.Detail)
		}
	}
}

// Every way out of the rule: nothing (each with its reason).
func TestAcceptedIdleNothing(t *testing.T) {
	for name, c := range map[string]struct {
		edit func(*IdleImplementerInput)
		want string
	}{
		"idle only 6m": {func(in *IdleImplementerInput) { in.Agents[0].DeclaredAt = iiNow.Add(-6 * time.Minute) }, "coder idle only 6m"},
		"working":      {func(in *IdleImplementerInput) { in.Agents[0].State = "working" }, "coder working"},
		"waiting":      {func(in *IdleImplementerInput) { in.Agents[0].State = "waiting" }, "coder waiting"},
		"busy pane":    {func(in *IdleImplementerInput) { in.Agents[0].Pane = PaneBusy }, "coder busy (not declared)"},
		"quota-held":   {func(in *IdleImplementerInput) { in.Held["coder"] = "quota" }, "coder held by its quota"},
		"armed":        {func(in *IdleImplementerInput) { in.Aside = map[string]string{"coder": "armed"} }, "coder armed"},
		"hand-off":     {func(in *IdleImplementerInput) { in.Aside = map[string]string{"coder": "hand-off declared"} }, "coder hand-off declared"},
		"parked":       {func(in *IdleImplementerInput) { in.Aside = map[string]string{"coder": "parked"} }, "coder parked"},
		"another's":    {func(in *IdleImplementerInput) { in.Accepted = map[string][]AcceptedTask{"coder2": {{"x", acceptedAt}}} }, "nothing requested for coder"},
		"history does not reach the accept": {func(in *IdleImplementerInput) { in.HistoryFrom = (acceptedAt + 60) * 1000 },
			"coder: history does not reach nsw-s3's accept"},
	} {
		in := acInput()
		c.edit(&in)
		out := EvaluateIdleImplementer(in)
		w, n := AcceptedIdleActs(in, "master")
		if out.Status != OK || out.Detail != c.want || len(w) != 0 || len(n) != 0 {
			t.Errorf("%s: %+v wakes %+v notices %+v, want OK %q", name, out, w, n, c.want)
		}
	}
	// history from within the accept's second reaches it; from the next
	// second it does not
	for ms, fires := range map[int64]bool{acceptedAt * 1000: true, acceptedAt*1000 + 999: true, (acceptedAt + 1) * 1000: false} {
		in := acInput()
		in.HistoryFrom = ms
		if w, _ := AcceptedIdleActs(in, "master"); (len(w) == 1) != fires {
			t.Errorf("history from %d: %+v, want fires=%v", ms, w, fires)
		}
	}
}

// Rung 2 one period after rung 1, rung 3 one period after rung 2; each once
// per episode (the marks of the episode hold), never before its time.
func TestAcceptedIdleLadder(t *testing.T) {
	in := acInput()
	ep := acEpisode(t, in)
	after := in.After
	// rung 1 sent less than a period ago: nothing
	in.Woke = map[string]WokeMark{"stall-accepted:coder": {ep, iiNow.Add(-after + time.Minute).UnixMilli()}}
	if w, n := AcceptedIdleActs(in, "master"); len(w) != 0 || len(n) != 0 {
		t.Fatalf("before 2x: %+v %+v", w, n)
	}
	// a period after rung 1: master, once
	r1 := iiNow.Add(-after)
	in.Woke["stall-accepted:coder"] = WokeMark{ep, r1.UnixMilli()}
	w, n := AcceptedIdleActs(in, "master")
	want := "Stall guard: coder holds nsw-s3, accepted " + hhmm(time.Unix(acceptedAt, 0)) +
		", was woken 15m ago and is idle again with no word since: look at its pane (agentbus screen coder), then re-dispatch the task or ask the person."
	if len(w) != 1 || len(n) != 0 || w[0].Target != "master" || w[0].Mark != "stall-accepted-master:coder" || w[0].Episode != ep || w[0].Text != want {
		t.Fatalf("rung 2: %+v %+v", w, n)
	}
	// master woken less than a period ago: nothing
	in.Woke["stall-accepted-master:coder"] = WokeMark{ep, iiNow.Add(-after + time.Minute).UnixMilli()}
	if w, n := AcceptedIdleActs(in, "master"); len(w) != 0 || len(n) != 0 {
		t.Fatalf("before 3x: %+v %+v", w, n)
	}
	// a period after rung 2: the person, once
	in.Woke["stall-accepted-master:coder"] = WokeMark{ep, iiNow.Add(-after).UnixMilli()}
	w, n = AcceptedIdleActs(in, "master")
	wantP := "Stall guard: coder holds nsw-s3, accepted " + hhmm(time.Unix(acceptedAt, 0)) +
		", and has said nothing since; it and master were woken and nothing moved. Look at its pane: agentbus screen coder."
	if len(w) != 0 || len(n) != 1 || n[0].Mark != "stall-accepted-person:coder" || n[0].Episode != ep || n[0].Text != wantP {
		t.Fatalf("rung 3: %+v %+v", w, n)
	}
	// the person told (its mark holds the episode): still one notice per
	// pass, the bus script keeps it to once; nothing else
	in.Woke["stall-accepted-person:coder"] = WokeMark{ep, 0}
	if w, n := AcceptedIdleActs(in, "master"); len(w) != 0 || len(n) != 1 {
		t.Fatalf("after 3x: %+v %+v", w, n)
	}
	// marks of an older episode: a new episode starts at rung 1
	in.Woke = map[string]WokeMark{"stall-accepted:coder": {"old", r1.UnixMilli()}, "stall-accepted-master:coder": {"old", r1.UnixMilli()}}
	if w, n := AcceptedIdleActs(in, "master"); len(w) != 1 || w[0].Target != "coder" || len(n) != 0 {
		t.Fatalf("new episode: %+v %+v", w, n)
	}
}

// The episode is the agent and its accepted tasks with their accept times:
// the same facts on a later pass are the same episode; a re-accept (a new
// Updated, as a --more step's merge sends the request back) is a new one.
func TestAcceptedIdleEpisode(t *testing.T) {
	in := acInput()
	ep := acEpisode(t, in)
	in.Agents[0].DeclaredAt = iiNow.Add(-30 * time.Minute)
	if acEpisode(t, in) != ep {
		t.Fatal("the same facts are a new episode")
	}
	in.Accepted["coder"][0].At += 60
	in.LastWrite["coder"] = 0
	if acEpisode(t, in) == ep {
		t.Fatal("a re-accept is the same episode")
	}
}

// No master to wake (none, or the agent is master's own target): rung 3
// follows rung 1 after two periods.
func TestAcceptedIdleNoMaster(t *testing.T) {
	for _, master := range []string{"", "coder"} {
		in := acInput()
		ep := acEpisode(t, in)
		in.Woke = map[string]WokeMark{"stall-accepted:coder": {ep, iiNow.Add(-2*in.After + time.Minute).UnixMilli()}}
		if w, n := AcceptedIdleActs(in, master); len(w) != 0 || len(n) != 0 {
			t.Fatalf("%q before: %+v %+v", master, w, n)
		}
		in.Woke["stall-accepted:coder"] = WokeMark{ep, iiNow.Add(-2 * in.After).UnixMilli()}
		w, n := AcceptedIdleActs(in, master)
		if len(w) != 0 || len(n) != 1 || !strings.Contains(n[0].Text, "it was woken and nothing moved") {
			t.Fatalf("%q: %+v %+v", master, w, n)
		}
	}
}

// Requested and accepted together: both named, and each path acts.
func TestAcceptedIdleBesideRequested(t *testing.T) {
	in := acInput()
	in.Requested = map[string][]string{"coder": {"next"}}
	if out := EvaluateIdleImplementer(in); out.Status != Warn || out.Detail != "coder idle 16m; requested: next; accepted, no word since: nsw-s3" {
		t.Fatalf("%+v", out)
	}
	if r := IdleImplementerWakes(in, "master"); len(r) != 1 || r[0].Mark != "stall-implementer:coder" {
		t.Fatalf("requested wake: %+v", r)
	}
	if w, _ := AcceptedIdleActs(in, "master"); len(w) != 1 || w[0].Mark != "stall-accepted:coder" {
		t.Fatalf("accepted wake: %+v", w)
	}
}

// Off, or a failed read: no act, whatever the facts.
func TestAcceptedIdleOffOrUnread(t *testing.T) {
	in := acInput()
	in.After = 0
	if w, n := AcceptedIdleActs(in, "master"); len(w) != 0 || len(n) != 0 {
		t.Errorf("off: %+v %+v", w, n)
	}
	in = acInput()
	in.ReadErr = "cmd history unavailable"
	if w, n := AcceptedIdleActs(in, "master"); len(w) != 0 || len(n) != 0 {
		t.Errorf("unread: %+v %+v", w, n)
	}
}
