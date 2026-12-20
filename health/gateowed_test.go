package health

import (
	"strings"
	"testing"
	"time"
)

// no-silent-wait S2 (gate-owed): one test per row of the plan's table, the
// ladder's timing, the stuck and prompt hand-overs, and S2a's words.

var goNow = time.Date(2026, 12, 20, 12, 0, 0, 0, time.Local)

const goP = 15 * time.Minute

// goIn is one gate of reviewer r, challenged age ago and delivered, the
// reviewer as given.
func goIn(r string, age time.Duration, rev GateReviewer) GateOwedInput {
	return GateOwedInput{Now: goNow, After: goP,
		Gates:     []OwedGate{{Reviewer: r, Ref: "ref1", Subject: "nsw-s2", Author: "coder2", At: goNow.Add(-age), ChallengeID: "1-0", Delivered: true}},
		Reviewers: map[string]GateReviewer{r: rev},
		Woke:      map[string]WokeMark{}}
}

// mark records rung m as sent for the input's episode at.
func goMark(in *GateOwedInput, m, r string, ago time.Duration) {
	in.Woke[m+r] = WokeMark{Episode: gateEpisode(*in, r), At: goNow.Add(-ago).UnixMilli()}
}

func wakeTo(ws []StallWake, target string) *StallWake {
	for i := range ws {
		if ws[i].Target == target {
			return &ws[i]
		}
	}
	return nil
}

func TestGateOwedOffUnknownAndNothing(t *testing.T) {
	idle := GateReviewer{Registered: true, State: "idle"}
	in := goIn("foureyes", time.Hour, idle)
	in.After = 0
	if o := EvaluateGateOwed(in); o.Status != Unknown || !strings.Contains(o.Detail, "off") {
		t.Errorf("off: %+v", o)
	}
	in = goIn("foureyes", time.Hour, idle)
	in.ReadErr = "gates unavailable"
	if o := EvaluateGateOwed(in); o.Status != Unknown || o.Detail != "gates unavailable" {
		t.Errorf("read error: %+v", o)
	}
	if w, n := GateOwedActs(in, "master"); len(w)+len(n) != 0 {
		t.Errorf("a failed read acts: %v %v", w, n)
	}
	// younger than one period: nothing
	in = goIn("foureyes", goP-time.Second, idle)
	if o := EvaluateGateOwed(in); o.Status != OK {
		t.Errorf("a young gate: %+v", o)
	}
}

// foureyes r1 F1: an unread challenge keeps the gate owed whatever the row;
// delivery gates only rung 1 of the idle row (the ordinary wake delivers an
// unread challenge to an idle reviewer: no directive, master at 2x if it
// never answers). Gone, held and working: their rows' rungs, unread or not.
func TestGateOwedUnreadChallenge(t *testing.T) {
	unread := func(age time.Duration, rev GateReviewer) GateOwedInput {
		in := goIn("foureyes", age, rev)
		in.Gates[0].Delivered = false
		return in
	}
	for _, c := range []struct {
		name  string
		rev   GateReviewer
		words string
	}{
		{"gone", GateReviewer{Registered: true, State: "idle", Gone: true}, "its pane is gone"},
		{"held", GateReviewer{Registered: true, State: "idle", Held: "quota held: anthropic"}, "quota held: anthropic"},
		{"working", GateReviewer{Registered: true, State: "working"}, "declares working"},
		{"idle", GateReviewer{Registered: true, State: "idle"}, "declared idle"},
	} {
		t.Run(c.name, func(t *testing.T) {
			in := unread(goP, c.rev)
			if o := EvaluateGateOwed(in); o.Status != Warn || !strings.Contains(o.Detail, c.words) {
				t.Fatalf("1x: %+v", o)
			}
			if w, n := GateOwedActs(in, "master"); len(w)+len(n) != 0 {
				t.Fatalf("1x acts (no directive to an unread reviewer): %+v %+v", w, n)
			}
			in = unread(2*goP, c.rev)
			w, n := GateOwedActs(in, "master")
			if len(w) != 1 || len(n) != 0 || w[0].Target != "master" || !strings.Contains(w[0].Text, c.words) {
				t.Fatalf("2x: %+v %+v", w, n)
			}
			goMark(&in, GateOwedMasterMark, "foureyes", goP)
			if w, n := GateOwedActs(in, "master"); len(w) != 0 || len(n) != 1 || n[0].Mark != GateOwedPersonMark+"foureyes" {
				t.Fatalf("3x: %+v %+v", w, n)
			}
		})
	}
	// Delivered later, still idle: rung 1 then fires once, its own episode
	// unchanged (the same gate).
	in := unread(2*goP, GateReviewer{Registered: true, State: "idle"})
	ep := gateEpisode(in, "foureyes")
	in.Gates[0].Delivered = true
	if gateEpisode(in, "foureyes") != ep {
		t.Fatal("delivery changed the episode")
	}
	if w, _ := GateOwedActs(in, "master"); wakeTo(w, "foureyes") == nil {
		t.Fatalf("delivered idle: no rung 1: %+v", w)
	}
}

// Row "registered, live, idle, not armed, the challenge delivered": a waking
// directive to the reviewer at 1x, master one period after it, the person one
// period after master, each once; the detail says "declared idle" (N2).
func TestGateOwedIdleReviewerLadder(t *testing.T) {
	declared := goNow.Add(-40 * time.Minute)
	rev := GateReviewer{Registered: true, State: "idle", DeclaredAt: declared, Doing: "foureyes: last tool Bash at 11:20; last output 9 min ago"}
	in := goIn("foureyes", goP, rev)
	o := EvaluateGateOwed(in)
	if o.Status != Warn || !strings.Contains(o.Detail, "foureyes owes nsw-s2 (15m)") || !strings.Contains(o.Detail, "declared idle since "+hhmm(declared)) {
		t.Fatalf("detail: %+v", o)
	}
	w, n := GateOwedActs(in, "master")
	if len(w) != 1 || len(n) != 0 || w[0].Target != "foureyes" || w[0].Mark != GateOwedAgentMark+"foureyes" {
		t.Fatalf("rung 1: %+v %+v", w, n)
	}
	want := "Stall guard: gate ref1 (nsw-s2, from coder2, open since " + hhmm(goNow.Add(-goP)) + ") is open: run agentbus gate foureyes, then verdict, or verdict inconclusive with why."
	if w[0].Text != want {
		t.Errorf("rung 1 text:\n%s\nwant\n%s", w[0].Text, want)
	}
	// rung 1 sent less than a period ago: nothing new
	goMark(&in, GateOwedAgentMark, "foureyes", goP-time.Second)
	if w, n := GateOwedActs(in, "master"); len(w)+len(n) != 0 {
		t.Errorf("before rung 2: %v %v", w, n)
	}
	goMark(&in, GateOwedAgentMark, "foureyes", goP)
	w, n = GateOwedActs(in, "master")
	if len(w) != 1 || len(n) != 0 || w[0].Target != "master" || w[0].Mark != GateOwedMasterMark+"foureyes" {
		t.Fatalf("rung 2: %+v %+v", w, n)
	}
	for _, s := range []string{"foureyes owes gate ref1 (nsw-s2, from coder2, open since", "declared idle", "was woken 15m ago", "agentbus screen foureyes", "agentbus gate close foureyes ref1", rev.Doing} {
		if !strings.Contains(w[0].Text, s) {
			t.Errorf("rung 2 lacks %q: %s", s, w[0].Text)
		}
	}
	goMark(&in, GateOwedMasterMark, "foureyes", goP-time.Second)
	if w, n := GateOwedActs(in, "master"); len(w)+len(n) != 0 {
		t.Errorf("before rung 3: %v %v", w, n)
	}
	goMark(&in, GateOwedMasterMark, "foureyes", goP)
	w, n = GateOwedActs(in, "master")
	if len(w) != 0 || len(n) != 1 || n[0].Mark != GateOwedPersonMark+"foureyes" {
		t.Fatalf("rung 3: %+v %+v", w, n)
	}
	for _, s := range []string{"foureyes owes gate ref1", "it and master were woken", "agentbus screen foureyes", rev.Doing} {
		if !strings.Contains(n[0].Text, s) {
			t.Errorf("rung 3 lacks %q: %s", s, n[0].Text)
		}
	}
	if n[0].Episode != gateEpisode(in, "foureyes") {
		t.Errorf("rung 3 episode %q", n[0].Episode)
	}
}

// Row "working (declared), or armed": never a directive to the reviewer;
// master at 2x and not before, the person one period after master (§6 D3).
// A reviewer declaring waiting or blocked is not nudged either.
func TestGateOwedWorkingReviewerIsNeverNudged(t *testing.T) {
	for _, rev := range []GateReviewer{
		{Registered: true, State: "working", Doing: "reviewer-codex: last tool unknown (no transcript for codex); output moving"},
		{Registered: true, State: "idle", Armed: true},
		{Registered: true, State: "waiting"},
		{Registered: true, State: "blocked"},
	} {
		in := goIn("reviewer-codex", 2*goP-time.Second, rev)
		if o := EvaluateGateOwed(in); o.Status != Warn {
			t.Errorf("%+v: not owed: %+v", rev, o)
		}
		if w, n := GateOwedActs(in, "master"); len(w)+len(n) != 0 {
			t.Errorf("%+v before 2x: %v %v", rev, w, n)
		}
		in = goIn("reviewer-codex", 2*goP, rev)
		w, n := GateOwedActs(in, "master")
		if len(w) != 1 || len(n) != 0 || w[0].Target != "master" {
			t.Fatalf("%+v at 2x: %+v %+v", rev, w, n)
		}
		if rev.Doing != "" && !strings.Contains(w[0].Text, rev.Doing) {
			t.Errorf("rung 2 lacks S2a's words: %s", w[0].Text)
		}
		goMark(&in, GateOwedMasterMark, "reviewer-codex", goP)
		w, n = GateOwedActs(in, "master")
		if len(w) != 0 || len(n) != 1 {
			t.Errorf("%+v at 3x: %+v %+v", rev, w, n)
		}
		if wakeTo(w, "reviewer-codex") != nil {
			t.Errorf("a working reviewer was nudged")
		}
	}
}

// A reviewer with no turn hook that declares working while its client reads
// ready: still no directive, and the words say so (S2a).
func TestGateOwedReadyClientDeclaringWorking(t *testing.T) {
	ready := goNow.Add(-20 * time.Minute)
	in := goIn("reviewer-codex", 2*goP, GateReviewer{Registered: true, State: "working", ReadySince: ready})
	w, _ := GateOwedActs(in, "master")
	if len(w) != 1 || w[0].Target != "master" || !strings.Contains(w[0].Text, "client ready since "+hhmm(ready)+", declares working") {
		t.Fatalf("rung 2: %+v", w)
	}
	in = goIn("reviewer-codex", goP, GateReviewer{Registered: true, State: "working", ReadySince: ready})
	if w, _ := GateOwedActs(in, "master"); len(w) != 0 {
		t.Errorf("nudged at 1x: %v", w)
	}
}

// Row "retired by the dispatcher as done, auto_pop = any": the start is the
// dispatch loop's (GateOwedStarts), from one period; a decline wakes master
// with agentbus pop and the reason; with no decline recorded, master at 2x.
func TestGateOwedDispatchRetiredReviewer(t *testing.T) {
	rev := GateReviewer{RetiredBy: "dispatch", AutoPopAny: true}
	in := goIn("reviewer-codex", goP-time.Second, rev)
	if s := GateOwedStarts(in); len(s) != 0 {
		t.Errorf("a start before one period: %v", s)
	}
	in = goIn("reviewer-codex", goP, rev)
	in.Gates[0].Delivered = false // retired: delivery does not matter
	s := GateOwedStarts(in)
	if len(s) != 1 || s["reviewer-codex"].ChallengeID != "1-0" || s["reviewer-codex"].Author != "coder2" {
		t.Fatalf("starts %+v", s)
	}
	if w, n := GateOwedActs(in, "master"); len(w)+len(n) != 0 {
		t.Errorf("rung 2 before a decline or 2x: %v %v", w, n)
	}
	// a decline recorded after the gate: master now, with the command and the reason
	declined := rev
	declined.AutoPopState, declined.AutoPopReason, declined.AutoPopAt = "declined", "quota hold: openai", goNow.Add(-time.Minute)
	in = goIn("reviewer-codex", goP, declined)
	w, _ := GateOwedActs(in, "master")
	if len(w) != 1 || w[0].Target != "master" || !strings.Contains(w[0].Text, "agentbus pop reviewer-codex") || !strings.Contains(w[0].Text, "quota hold: openai") {
		t.Fatalf("decline: %+v", w)
	}
	// a decline older than the gate is another episode's: not this one's
	old := declined
	old.AutoPopAt = goNow.Add(-goP - time.Minute)
	in = goIn("reviewer-codex", goP, old)
	if w, _ := GateOwedActs(in, "master"); len(w) != 0 {
		t.Errorf("an old decline woke master: %v", w)
	}
	// no decline, still not running at 2x: master, then the person
	in = goIn("reviewer-codex", 2*goP, rev)
	w, _ = GateOwedActs(in, "master")
	if len(w) != 1 || !strings.Contains(w[0].Text, "agentbus pop reviewer-codex") {
		t.Fatalf("2x: %+v", w)
	}
	goMark(&in, GateOwedMasterMark, "reviewer-codex", goP)
	if _, n := GateOwedActs(in, "master"); len(n) != 1 || !strings.Contains(n[0].Text, "agentbus pop reviewer-codex") {
		t.Errorf("rung 3: %+v", n)
	}
	// a challenge no longer retained cannot start it: master, at once, says why
	in = goIn("reviewer-codex", goP, rev)
	in.Gates[0].At, in.Gates[0].ChallengeID = time.Time{}, ""
	if s := GateOwedStarts(in); len(s) != 0 {
		t.Errorf("a start without a challenge id: %v", s)
	}
	w, _ = GateOwedActs(in, "master")
	if len(w) != 1 || !strings.Contains(w[0].Text, "no longer retained") {
		t.Errorf("trimmed: %+v", w)
	}
}

// Row "retired by master or the person, or auto_pop = off": never started;
// master at 2x with agentbus pop or gate close, then the person.
func TestGateOwedDepartedReviewer(t *testing.T) {
	for _, rev := range []GateReviewer{{RetiredBy: "other", AutoPopAny: true}, {RetiredBy: "dispatch"}, {}} {
		in := goIn("security", 2*goP, rev)
		if s := GateOwedStarts(in); len(s) != 0 {
			t.Errorf("%+v started: %v", rev, s)
		}
		w, _ := GateOwedActs(in, "master")
		if len(w) != 1 || w[0].Target != "master" || !strings.Contains(w[0].Text, "agentbus pop security") || !strings.Contains(w[0].Text, "agentbus gate close security ref1") {
			t.Errorf("%+v rung 2: %+v", rev, w)
		}
		in = goIn("security", 2*goP-time.Second, rev)
		if w, _ := GateOwedActs(in, "master"); len(w) != 0 {
			t.Errorf("%+v before 2x: %v", rev, w)
		}
	}
}

// Row "registered, pane dead": nothing at 1x (self-repair's or auto-pop's),
// master at 2x, the person after.
func TestGateOwedGonePane(t *testing.T) {
	in := goIn("foureyes", goP, GateReviewer{Registered: true, State: "idle", Gone: true})
	if w, _ := GateOwedActs(in, "master"); len(w) != 0 {
		t.Errorf("1x: %v", w)
	}
	in = goIn("foureyes", 2*goP, GateReviewer{Registered: true, State: "idle", Gone: true})
	w, _ := GateOwedActs(in, "master")
	if len(w) != 1 || w[0].Target != "master" || !strings.Contains(w[0].Text, "pane is gone") {
		t.Errorf("2x: %+v", w)
	}
}

// S2a's hand-overs: a stuck screen is the stuck rule's, a client prompt the
// prompt rule's; gate-owed sends no rung and says so. When the screen moves
// again the ladder resumes from its marks, no rung repeated.
func TestGateOwedHandsOverToStuckAndPromptRules(t *testing.T) {
	still := goNow.Add(-3 * time.Minute)
	in := goIn("foureyes", 3*goP, GateReviewer{Registered: true, State: "idle", Stuck: still})
	o := EvaluateGateOwed(in)
	if !strings.Contains(o.Detail, "foureyes: handed to the stuck rule (screen still since "+hhmm(still)+")") {
		t.Errorf("stuck detail: %+v", o)
	}
	if w, n := GateOwedActs(in, "master"); len(w)+len(n) != 0 {
		t.Errorf("stuck acts: %v %v", w, n)
	}
	in = goIn("foureyes", 3*goP, GateReviewer{Registered: true, State: "idle", Prompt: true})
	if o := EvaluateGateOwed(in); !strings.Contains(o.Detail, "handed to the prompt rule") {
		t.Errorf("prompt detail: %+v", o)
	}
	if w, n := GateOwedActs(in, "master"); len(w)+len(n) != 0 {
		t.Errorf("prompt acts: %v %v", w, n)
	}
	// the screen moved: rung 1 was sent long ago, rung 2 is next, once
	in = goIn("foureyes", 3*goP, GateReviewer{Registered: true, State: "idle"})
	goMark(&in, GateOwedAgentMark, "foureyes", 2*goP)
	w, n := GateOwedActs(in, "master")
	if len(w) != 1 || w[0].Target != "master" || len(n) != 0 {
		t.Errorf("after the stuck episode: %+v %+v", w, n)
	}
}

// No master to wake (none, or the reviewer is it): the person follows rung 1
// after two periods, or at 3x for a row with no rung 1.
func TestGateOwedNoMaster(t *testing.T) {
	in := goIn("foureyes", goP, GateReviewer{Registered: true, State: "idle"})
	goMark(&in, GateOwedAgentMark, "foureyes", 2*goP-time.Second)
	if w, n := GateOwedActs(in, ""); len(w)+len(n) != 0 {
		t.Errorf("early: %v %v", w, n)
	}
	goMark(&in, GateOwedAgentMark, "foureyes", 2*goP)
	if w, n := GateOwedActs(in, ""); len(w) != 0 || len(n) != 1 || !strings.Contains(n[0].Text, "it was woken") {
		t.Errorf("no master, rung 3: %+v %+v", w, n)
	}
	in = goIn("master", 3*goP-time.Second, GateReviewer{Registered: true, State: "working"})
	if w, n := GateOwedActs(in, "master"); len(w)+len(n) != 0 {
		t.Errorf("master owes, early: %v %v", w, n)
	}
	in = goIn("master", 3*goP, GateReviewer{Registered: true, State: "working"})
	if w, n := GateOwedActs(in, "master"); len(w) != 0 || len(n) != 1 {
		t.Errorf("master owes, 3x: %+v %+v", w, n)
	}
}

// The episode is the reviewer's owed set: a new gate restarts the ladder; a
// closed one (no longer listed) ends it. A gate whose challenge is no longer
// retained is older than the history: owed.
func TestGateOwedEpisode(t *testing.T) {
	in := goIn("foureyes", goP, GateReviewer{Registered: true, State: "idle"})
	ep1 := gateEpisode(in, "foureyes")
	in.Gates = append(in.Gates, OwedGate{Reviewer: "foureyes", Ref: "ref2", Subject: "x", Author: "coder", Delivered: true})
	if ep2 := gateEpisode(in, "foureyes"); ep2 == ep1 || ep2 == "" {
		t.Errorf("a new gate kept the episode: %q %q", ep1, ep2)
	}
	o := EvaluateGateOwed(in)
	if !strings.Contains(o.Detail, "x (no longer retained)") {
		t.Errorf("a trimmed challenge: %+v", o)
	}
	in.Gates = nil
	if o := EvaluateGateOwed(in); o.Status != OK {
		t.Errorf("no gate: %+v", o)
	}
	if w, n := GateOwedActs(in, "master"); len(w)+len(n) != 0 {
		t.Errorf("closed gates act: %v %v", w, n)
	}
}

// S2a's words, one per path.
func TestReviewerDoingWords(t *testing.T) {
	tool := goNow.Add(-5 * time.Minute)
	base := DoingFacts{Client: "claude-code", SessionProved: true, UsageRead: true, LastTool: "Bash", LastToolTS: tool.UnixMilli(),
		ObsFresh: true, OwnPID: true, ObsAt: goNow.UnixMilli(), ScreenSince: goNow.Add(-3 * time.Minute).UnixMilli()}
	for _, c := range []struct {
		name string
		f    func(*DoingFacts)
		want string
	}{
		{"a Claude reviewer", func(*DoingFacts) {}, "foureyes: last tool Bash at " + hhmm(tool) + "; last output 3m ago"},
		{"output moving", func(f *DoingFacts) { f.ScreenSince = 0 }, "foureyes: last tool Bash at " + hhmm(tool) + "; output moving"},
		{"a Codex reviewer", func(f *DoingFacts) { f.Client, f.SessionProved = "codex", false }, "foureyes: last tool unknown (no transcript for codex); last output 3m ago"},
		{"no client recorded", func(f *DoingFacts) { f.Client = "" }, "foureyes: last tool unknown (no transcript for an unknown client); last output 3m ago"},
		{"session not proved", func(f *DoingFacts) { f.SessionProved = false }, "foureyes: last tool unknown (session not proved); last output 3m ago"},
		{"no usage read", func(f *DoingFacts) { f.UsageRead = false }, "foureyes: last tool unknown (no usage read yet); last output 3m ago"},
		{"no tool in the tail", func(f *DoingFacts) { f.LastTool, f.LastToolTS = "", 0 }, "foureyes: last tool none in the transcript's tail; last output 3m ago"},
		{"an unreadable name", func(f *DoingFacts) { f.LastTool = "" }, "foureyes: last tool unknown (name not readable); last output 3m ago"},
		{"a name failing the pattern (written by an agent)", func(f *DoingFacts) { f.LastTool = "rm -rf /" }, "foureyes: last tool unknown (name not readable); last output 3m ago"},
		{"a stale observation", func(f *DoingFacts) { f.ObsFresh = false }, "foureyes: last tool Bash at " + hhmm(tool) + "; last output unknown (no fresh reading)"},
		{"another pid", func(f *DoingFacts) { f.OwnPID = false }, "foureyes: last tool Bash at " + hhmm(tool) + "; last output unknown (no fresh reading)"},
	} {
		f := base
		c.f(&f)
		if got := ReviewerDoing("foureyes", f); got != c.want {
			t.Errorf("%s:\n got %q\nwant %q", c.name, got, c.want)
		}
	}
}
