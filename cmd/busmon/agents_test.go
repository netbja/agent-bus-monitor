package main

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
)

func TestParseCtx(t *testing.T) {
	ok := map[string]int64{"608k": 608000, "608k ctx": 608000, "194.5k": 194500, "1.2M": 1200000,
		"42000": 42000, "0": 0, "12K": 12000, " 50k ": 50000}
	for in, want := range ok {
		if got, good := parseCtx(in); !good || got != want {
			t.Errorf("parseCtx(%q) = %d,%v want %d", in, got, good, want)
		}
	}
	for _, in := range []string{"25%", "", "5h12m", "k", "-3k", "1.2.3k", "ctx", "inf", "Infinity", "NaN", "infk", "1e9"} {
		if _, good := parseCtx(in); good {
			t.Errorf("parseCtx(%q) accepted", in)
		}
	}
}

func TestFormatTokens(t *testing.T) {
	for n, want := range map[int64]string{0: "0", 999: "999", 1000: "1k", 194500: "195k", 608000: "608k",
		999499: "999k", 1200000: "1.2M", 15_000_000: "15.0M"} {
		if got := formatTokens(n); got != want {
			t.Errorf("formatTokens(%d) = %q, want %q", n, got, want)
		}
	}
}

func TestStateLook(t *testing.T) {
	cases := []struct {
		state, glyph, word string
		role               Role
		group              int
	}{
		{"blocked", GlyphBlocked, "blocked", RoleError, 1},
		{"working", GlyphWorking, "working", RoleOK, 3},
		{"idle", GlyphIdle, "idle", RoleMuted, 4},
		{"done", GlyphDone, "done", RoleDone, 5},
		{"review", GlyphIdle, "review", RoleMuted, 4},
		{"unknown-future", GlyphIdle, "unknown-future", RoleMuted, 4},
		{"", GlyphNone, GlyphDash, RoleMuted, 6},
	}
	for _, c := range cases {
		g, w, r, grp := stateLook(&agentState{state: c.state})
		if g != c.glyph || w != c.word || r != c.role || grp != c.group {
			t.Errorf("%q: %q %q %v %d", c.state, g, w, r, grp)
		}
	}
}

func flagWords(fs []agentFlag) string {
	var w []string
	for _, f := range fs {
		w = append(w, f.Word)
	}
	return strings.Join(w, ",")
}

func TestAgentFlagsTable(t *testing.T) {
	cases := []struct {
		name  string
		a     agentState
		pilot bool
		want  string
		role  Role
	}{
		{"escalated", agentState{wake: &bus.WakeRecord{Escalated: "true"}}, false, "escalated", RoleError},
		{"escalating", agentState{wake: &bus.WakeRecord{Escalated: "pending"}}, false, "escalating", RoleError},
		{"gate", agentState{gated: 2}, false, "gate 2", RoleError},
		{"deferred", agentState{wake: &bus.WakeRecord{State: "deferred"}}, false, "deferred", RoleAttention},
		{"unobserved", agentState{wake: &bus.WakeRecord{State: "unobserved"}}, false, "unobserved", RoleAttention},
		{"waking", agentState{wake: &bus.WakeRecord{State: "prompting"}}, false, "waking", RoleDispatch},
		{"woken", agentState{wake: &bus.WakeRecord{State: "prompted"}}, false, "woken", RoleDispatch},
		{"pilot", agentState{}, true, "pilot", RoleAccent},
		{"armed", agentState{armed: true}, false, "armed", RoleMuted},
		{"stale", agentState{stale: 3}, false, "stale 3", RoleMuted},
		{"unknown wake", agentState{wake: &bus.WakeRecord{State: "weird"}}, false, "wake:weird", RoleMuted},
		{"clear", agentState{wake: &bus.WakeRecord{State: "clear"}}, false, "", 0},
		// pop-auto-retire §7: retire --forget holds its intent; a pop the
		// dispatcher judged done waits for master's retire.
		{"retiring", agentState{retiring: true}, false, "retiring", RoleDispatch},
		{"pop done", agentState{popDoneAt: time.Unix(1000, 0), judgedAt: time.Unix(1000+18*60, 0)}, false, "done 18m", RoleMuted},
		{"empty", agentState{wake: &bus.WakeRecord{}}, false, "", 0},
	}
	for _, c := range cases {
		fs := agentFlags(&c.a, c.pilot)
		if flagWords(fs) != c.want {
			t.Errorf("%s: flags %q, want %q", c.name, flagWords(fs), c.want)
			continue
		}
		if len(fs) == 1 && fs[0].Role != c.role {
			t.Errorf("%s: role %v, want %v", c.name, fs[0].Role, c.role)
		}
	}
	multi := agentFlags(&agentState{armed: true, gated: 1, wake: &bus.WakeRecord{State: "deferred", Escalated: "true"}}, true)
	if got := flagWords(multi); got != "escalated,gate 1,deferred,pilot,armed" {
		t.Errorf("priority order %q", got)
	}
	// Escalation, wake and gate flags never change the declared state.
	a := &agentState{state: "working", wake: &bus.WakeRecord{Escalated: "true"}}
	if _, w, _, _ := stateLook(a); w != "working" {
		t.Errorf("flags changed the declared state to %q", w)
	}
}

func TestAgentOrder(t *testing.T) {
	m := map[string]*agentState{
		"z-blocked":  {state: "blocked"},
		"a-gated":    {state: "idle", gated: 1},
		"m-escal":    {state: "done", wake: &bus.WakeRecord{Escalated: "pending"}},
		"b-queued":   {state: "idle", queueKnown: true, waiting: 2},
		"c-deferred": {state: "working", wake: &bus.WakeRecord{State: "deferred"}},
		"d-working":  {state: "working"},
		"e-idle":     {state: "idle"},
		"f-review":   {state: "review"},
		"g-done":     {state: "done"},
		"h-none":     {},
		// An unmeasured or failed queue never moves an agent between groups.
		"i-unknownq": {state: "idle", waiting: 5},
		"j-failedq":  {state: "done", queueKnown: true, queueFailed: true, waiting: 4},
		"k-pilot":    {state: "idle"},
	}
	got := sortedAgentNames(m, "k-pilot")
	want := []string{"a-gated", "m-escal", "z-blocked", "b-queued", "c-deferred", "d-working",
		"e-idle", "f-review", "i-unknownq", "k-pilot", "g-done", "j-failedq", "h-none"}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("order\n got %v\nwant %v", got, want)
	}
}

func TestQueueCellStates(t *testing.T) {
	cases := []struct {
		a    agentState
		tier Tier
		text string
		role Role
	}{
		{agentState{}, TierWide, GlyphDash, RoleMuted},
		{agentState{queueKnown: true}, TierWide, GlyphNone, RoleDim},
		{agentState{queueKnown: true, waiting: 2}, TierWide, "2 msg", RoleAttention},
		{agentState{queueKnown: true, waiting: 2}, TierMedium, "2", RoleAttention},
		{agentState{queueKnown: true, queueFailed: true, waiting: 2}, TierWide, "2?", RoleMuted},
		{agentState{queueKnown: false, queueFailed: true}, TierWide, GlyphDash, RoleMuted},
	}
	for i, c := range cases {
		s := queueCell(&c.a, c.tier)
		if s.Text != c.text || s.Role != c.role {
			t.Errorf("case %d: %q %v, want %q %v", i, s.Text, s.Role, c.text, c.role)
		}
	}
}

func hostileAgent(now time.Time) *agentState {
	return &agentState{state: "blocked", message: "日本語👩‍💻\tneeds\nreview\x1b[31m [red]x[-]",
		stateAt: now.Add(-6 * time.Minute), queueKnown: true, waiting: 12, ctxRaw: "608k ctx",
		ctxFill: &bus.ContextFill{Pct: 99.6, Session: "s", ObservedAt: now.UnixMilli(), At: now.UnixMilli()},
		gated:   1, armed: true, wake: &bus.WakeRecord{State: "deferred"}}
}

func TestAgentRowWidth(t *testing.T) {
	now := time.Now()
	name := strings.Repeat("n", 32)
	for _, tier := range []Tier{TierWide, TierMedium, TierNarrow} {
		for w := 1; w <= 200; w++ {
			for _, a := range []*agentState{hostileAgent(now), {}} {
				if got := agentRow(iconsOff, name, a, true, tier, w, now).Width(); got != w {
					t.Fatalf("tier %d width %d: row %d cells", tier, w, got)
				}
			}
			if h := agentHeader(iconsOff, tier, w); h.Width() != w {
				t.Fatalf("tier %d header %d at %d", tier, h.Width(), w)
			}
		}
	}
	row := agentRow(iconsOff, "grok", hostileAgent(now), false, TierWide, 160, now).text()
	for _, want := range []string{"! grok", "held", "blocked: ", "6m", "12 msg", "100%", "gate 1", "deferred", "needs review"} {
		if !strings.Contains(row, want) {
			t.Errorf("wide row lacks %q: %q", want, row)
		}
	}
	for _, bad := range []string{"\t", "\n", "\x1b"} {
		if strings.Contains(row, bad) {
			t.Errorf("wide row keeps %q", bad)
		}
	}
	nar, _ := agentRowCell(iconsOff, "grok", hostileAgent(now), false, TierNarrow, 60, now, false)
	if s := nar.text(); !strings.Contains(s, "100% 6m") || strings.Contains(s, "gate 1") || !strings.Contains(s, "blocked: 日") {
		t.Errorf("narrow row without X: its figure, its age, then why, no flag: %q", s)
	}
	med := agentRow(iconsOff, "grok", hostileAgent(now), false, TierMedium, 100, now).text()
	if strings.Contains(med, "608k") || strings.Contains(med, GlyphDotFull) || !strings.Contains(med, "gate 1") || strings.Contains(med, "deferred") {
		t.Errorf("medium row must keep one flag: %q", med)
	}
}

// busmon-agy-p1 item 5 (the person, option A): the updated column is the
// age alone at every tier, no dot bar; amber once the declaration is stale
// (staleAfter); the name column is 15 cells wide (medium and wide).
func TestUpdatedAge(t *testing.T) {
	now := time.Now()
	for _, tier := range []Tier{TierWide, TierMedium, TierNarrow} {
		for _, c := range []struct {
			at   time.Time
			age  string
			role Role
		}{
			{now, "0s", RoleMuted},
			{now.Add(-5 * time.Minute), "5m", RoleMuted},
			{now.Add(-staleAfter + time.Second), "9m", RoleMuted},
			{now.Add(-staleAfter), "10m", RoleAttention},
			{now.Add(-3 * time.Hour), "3h", RoleAttention},
			{now.Add(time.Minute), "0s", RoleMuted}, // clock skew: a declaration in the future
		} {
			segs := sinceCell(&agentState{state: "idle", stateAt: c.at}, now)
			if text := Line(segs).text(); text != c.age || len(segs) != 1 || segs[0].Role != c.role {
				t.Errorf("tier %v at %v: %+v, want %q in %v", tier, now.Sub(c.at), segs, c.age, c.role)
			}
		}
		if none := Line(sinceCell(&agentState{}, now)).text(); none != GlyphDash {
			t.Errorf("tier %v, no declaration: %q", tier, none)
		}
	}
	for _, tier := range []Tier{TierWide, TierMedium} {
		if c := agentColsFor(tier); c.name != 15 || c.updated < 4 {
			t.Errorf("tier %v: name %d, updated %d", tier, c.name, c.updated)
		}
	}
}

func TestBusyFlagIsObservedNotDeclared(t *testing.T) {
	now := time.Now()
	has := func(a *agentState) bool {
		for _, f := range agentFlags(a, false) {
			if f.Word == "busy" {
				return true
			}
		}
		return false
	}
	idle := &agentState{state: "idle", obsBusy: true, obsAt: now.Add(-10 * time.Second)}
	if !has(idle) {
		t.Error("an idle agent seen busy has no busy flag")
	}
	if w := (&agentState{state: "working", obsBusy: true, obsAt: now}); has(w) {
		t.Error("a declared working agent repeats busy")
	}
	if old := (&agentState{state: "idle", obsBusy: true, obsAt: now.Add(-2 * observedFresh)}); has(old) {
		t.Error("an old observation still flags busy")
	}
	if quiet := (&agentState{state: "idle", obsAt: now}); has(quiet) {
		t.Error("a quiet pane flags busy")
	}
	if _, word, _, _ := stateLook(idle); word != "idle" {
		t.Errorf("the declared state became %q", word)
	}
}

// v0.15 §13, agent-screen-blocked §3: a tab whose client asks something
// reads blocked (one source, the observation; one word), counted and sorted
// like a person's decision; the declared state stays, and a declared blocked
// is not covered. No second flag says it.
func TestPromptInTheTabReadsBlocked(t *testing.T) {
	a := &agentState{state: "working", held: true, paused: true, registered: true, obsPrompt: true, obsAt: time.Now()}
	if g, w, r, grp := stateLook(a); w != "blocked" || grp != 0 || g != GlyphBlocked || r != RoleAttention {
		t.Fatalf("stateLook = %q %q %v group %d, want blocked, attention, group 0 (it beats quota and paused)", g, w, r, grp)
	}
	for _, f := range agentFlags(a, false) {
		if f.Word == "prompt" || f.Word == "blocked" {
			t.Fatalf("flags %+v repeat what the state column says", agentFlags(a, false))
		}
	}
	if a.state != "working" {
		t.Fatal("the declared state was rewritten")
	}
	if n := waitingQuestions(map[string]*agentState{"master": a}); n != 1 {
		t.Fatalf("waiting = %d, want 1", n)
	}
	if got := asksFor(map[string]*agentState{"master": a}); len(got) != 1 {
		t.Fatalf("asksFor = %v, want master (the bell)", got)
	}
	if _, w, _, _ := stateLook(&agentState{state: "idle", obsPrompt: true, openAsk: 1, obsAt: time.Now()}); w != "waiting" {
		t.Errorf("an open ask with a prompt reads %q, want waiting (its own question)", w)
	}
	if promptBlocked(&agentState{state: "blocked", obsPrompt: true, obsAt: time.Now()}) {
		t.Error("declared blocked is covered by prompt")
	}
	if !promptBlocked(&agentState{state: "waiting", obsPrompt: true, obsAt: time.Now()}) {
		t.Error("a declared wait hides the prompt (false-waiting)")
	}
	if promptBlocked(&agentState{state: "idle", obsPrompt: true, openAsk: 1, obsAt: time.Now()}) {
		t.Error("an open ask is covered by prompt")
	}
}

// A prompt read before the reads started failing ends with its reading's age.
func TestPromptAgesOutWithoutNewReads(t *testing.T) {
	old := &agentState{state: "idle", obsPrompt: true, obsAt: time.Now().Add(-3 * time.Minute)}
	if promptBlocked(old) {
		t.Fatal("a 3-minute-old blocked reading still reads waiting")
	}
}

// v0.15 §7: a swap in progress is flagged; a long quota pause points at
// Activity, a person's pause or a short one does not.
func TestSwappingFlagAndLongPauseHint(t *testing.T) {
	fs := agentFlags(&agentState{state: "idle", swapping: true}, false)
	if len(fs) == 0 || fs[0].Word != "swapping" {
		t.Fatalf("flags %+v", fs)
	}
	now := time.Now()
	long := &bus.PauseRecord{Until: now.Add(61 * time.Hour).UnixMilli(), Reason: "quota anthropic", By: "dispatch"}
	if got := pauseSeg(long, now)[0].Text; !strings.Contains(got, "long pause, see Activity") {
		t.Fatalf("long quota pause = %q", got)
	}
	for _, p := range []*bus.PauseRecord{
		{Until: now.Add(time.Hour).UnixMilli(), Reason: "quota anthropic", By: "dispatch"},
		{Until: now.Add(61 * time.Hour).UnixMilli(), Reason: "quota anthropic", By: "charlie"},
	} {
		if got := pauseSeg(p, now)[0].Text; strings.Contains(got, "long pause") {
			t.Fatalf("pause %+v = %q", p, got)
		}
	}
}

// done Nm shows only while the dispatcher's mark names the current episode
// (pop-auto-retire §7): a pop that declared again since shows nothing.
func TestPopDoneAt(t *testing.T) {
	s := bus.AgentSnapshot{TS: 1793647000000}
	if got := popDoneAt(map[string]string{"popdone:security": "1793647000000"}, "security", s); !got.Equal(time.UnixMilli(s.TS)) {
		t.Fatalf("same episode = %v", got)
	}
	for name, marks := range map[string]map[string]string{
		"another episode": {"popdone:security": "1793646000000"},
		"another agent":   {"popdone:docs": "1793647000000"},
		"no mark":         {},
	} {
		if got := popDoneAt(marks, "security", s); !got.IsZero() {
			t.Errorf("%s = %v", name, got)
		}
	}
}
