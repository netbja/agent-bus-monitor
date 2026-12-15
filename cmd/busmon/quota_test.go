package main

import (
	"context"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
)

func TestQuotaGauges(t *testing.T) {
	now := time.Now()
	reset := now.Add(2 * time.Hour).Unix()
	fresh := bus.BudgetSnapshot{ObservedAt: now.UnixMilli(), Windows: []bus.BudgetWindow{
		{Name: "5h", UsedPct: 82, ResetsAt: reset}, {Name: "7d", UsedPct: 40, ResetsAt: now.Add(72 * time.Hour).Unix()},
		{Name: "old", UsedPct: 99, ResetsAt: now.Add(-time.Minute).Unix()}}}
	if got := quotaSeg("anthropic", fresh, time.Time{}, false, map[string]string{quotaWindowKey("anthropic", fresh.Windows[0]): "~25m"}, now, TierMedium, barView{}).text(); got != "claude 5h 82% ~25m │ 7d 40%" {
		t.Fatalf("fresh %q", got)
	}
	// held: the held window's figure in the error colour; the words are the
	// header's quota mark (quotaMarks), never the gauge's
	heldSeg := quotaSeg("openai", fresh, time.Unix(reset, 0), true, nil, now, TierMedium, barView{})
	if got := heldSeg.text(); got != "codex 5h 82% │ 7d 40%" {
		t.Fatalf("held %q", got)
	}
	for _, s := range heldSeg {
		if s.Text == "82%" && s.Role != RoleError {
			t.Fatalf("held figure role %v, want the error colour", s.Role)
		}
	}
	aged := fresh
	aged.ObservedAt = now.Add(-time.Hour).UnixMilli()
	// usage-bars: an aged reading keeps its level colour and says its age.
	agedLine := quotaSeg("xai", aged, time.Time{}, false, nil, now, TierNarrow, barView{})
	if got := agedLine.text(); got != "grok 5h 82% "+GlyphNone+" 1h" {
		t.Fatalf("aged %q", got)
	}
	for _, s := range agedLine {
		if s.Text == "82%" && s.Role != budgetRole(82) {
			t.Fatalf("aged figure role %v, want its level", s.Role)
		}
	}
	if got := quotaSeg("moonshot", bus.BudgetSnapshot{Unknown: true}, time.Time{}, false, nil, now, TierNarrow, barView{}).text(); got != "kimi ?" {
		t.Fatalf("unknown %q", got)
	}
	if quotaSeg("local", bus.BudgetSnapshot{Unlimited: true}, time.Time{}, false, nil, now, TierNarrow, barView{}) != nil {
		t.Fatal("an unlimited provider has a gauge")
	}
}

func TestQuotaShowsBothWindowsByTierAndAttachesMarkers(t *testing.T) {
	now := time.Now()
	short := bus.BudgetWindow{Name: "5h", UsedPct: 88, ResetsAt: now.Add(time.Hour).Unix(), Minutes: 300, ObservedAt: now.UnixMilli()}
	long := bus.BudgetWindow{Name: "7d", UsedPct: 96, ResetsAt: now.Add(48 * time.Hour).Unix(), Minutes: 10080, ObservedAt: now.Add(-time.Hour).UnixMilli()}
	b := bus.BudgetSnapshot{Windows: []bus.BudgetWindow{long, short}, ObservedAt: now.UnixMilli()}
	medium := quotaSeg("anthropic", b, time.Time{}, false, nil, now, TierMedium, barView{})
	if got, want := medium.text(), "claude 5h 88% │ 7d 96% "+GlyphNone+" 1h"; got != want {
		t.Fatalf("medium %q want %q", got, want)
	}
	if medium[0].Role != RoleProvAnthropic || medium[3].Role != RoleAttention || medium[6].Role != RoleError { // the label in the provider's colour, then each window's, aged or not
		t.Fatalf("medium colours not attached to each window: %+v", medium)
	}
	wide := quotaSeg("anthropic", b, time.Time{}, false, nil, now, TierWide, barView{})
	// The thin line (usage-bars): 88 % fills 4 of 5 cells, and 4 of the 5 hours
	// are gone, so the pace mark takes the fifth.
	if got := wide.text(); !strings.HasPrefix(got, "claude 5h "+strings.Repeat(GlyphThinBar, 4)+glyphVertical+" 88% │ 7d ") || !strings.Contains(got, "96% "+GlyphNone+" 1h") {
		t.Fatalf("wide %q", got)
	}
	// The light track without true colour: 96 % fills 9 cells, 5 of the 7 days are gone, so the mark crosses the fill.
	withPalette(t, "dark", false, 16)
	if got := quotaSeg("anthropic", b, time.Time{}, false, nil, now, TierWide, barView{}).text(); !strings.Contains(got, " 7d "+strings.Repeat(GlyphThinBar, 7)+GlyphThinMark+GlyphThinBar+glyphHorizontal) {
		t.Fatalf("wide, 16 colours %q", got)
	}
	// the hold's words are the header's mark, on the window that set it: its
	// 88 %, not the tighter 96 % of the week
	if strings.Contains(quotaSeg("anthropic", b, time.Unix(short.ResetsAt, 0), true, nil, now, TierMedium, barView{}).text(), "held") {
		t.Fatal("the gauge says held: the mark's word")
	}
	marks := quotaMarks(map[string]int64{"anthropic": short.ResetsAt}, "", map[string]bus.BudgetSnapshot{"anthropic": b}, now)
	if len(marks) != 1 || !strings.HasPrefix(marks[0].text(), GlyphPause+" held by quota claude 88% "+GlyphNone+" resets ") {
		t.Fatalf("hold mark on the wrong window: %v", marks)
	}
}

func TestPaceIsAnEstimateFromWhatBusmonSaw(t *testing.T) {
	now := time.Now()
	reset := now.Add(4 * time.Hour).Unix()
	snap := func(pct float64, at time.Time) map[string]bus.BudgetSnapshot {
		return map[string]bus.BudgetSnapshot{"anthropic": {ObservedAt: at.UnixMilli(), Windows: []bus.BudgetWindow{{Name: "5h", UsedPct: pct, ResetsAt: reset, Minutes: 300}}}}
	}
	var p paceTracker
	p.observe(snap(50, now), now)
	p.observe(snap(60, now.Add(10*time.Minute)), now.Add(10*time.Minute)) // 1 %/min → 40 min left
	key := quotaWindowKey("anthropic", bus.BudgetWindow{Name: "5h", ResetsAt: reset})
	if got := p.last[key]; got != "~40m" {
		t.Fatalf("pace %q", got)
	}
	p.observe(snap(10, now.Add(11*time.Minute)), now.Add(11*time.Minute)) // a drop: start over, no estimate
	if _, ok := p.last[key]; ok {
		t.Fatal("estimate kept after a drop")
	}
}

func TestHeldAgentsAreFlagged(t *testing.T) {
	reset := time.Now().Add(time.Hour).Unix()
	f := &fakeReader{calls: map[string]int{}, marks: map[string]string{"hold:openai": strconv.FormatInt(reset, 10)},
		snaps: map[string]bus.AgentSnapshot{"coder": {State: "idle", TS: 1, Provider: "openai"}, "master": {State: "idle", TS: 1, Provider: "anthropic"}}}
	st := &shared{agents: map[string]*agentState{}, budgets: map[string]bus.BudgetSnapshot{}, board: map[string]bus.BoardEntry{}, health: health{ok: true}}
	pollOnce(context.Background(), f, st, 1)
	pollOnce(context.Background(), f, st, 1)
	if !st.agents["coder"].held || st.agents["master"].held {
		t.Fatalf("held: coder %v master %v", st.agents["coder"].held, st.agents["master"].held)
	}
	// An idle (or working) agent held by its quota reads "quota" in the
	// state column, and the flag would only repeat it.
	if _, word, _, _ := stateLook(st.agents["coder"]); word != "quota" {
		t.Fatalf("held idle agent shows %q, want quota", word)
	}
	for _, f := range agentFlags(st.agents["coder"], false) {
		if f.Word == "held" {
			t.Fatalf("held flag repeats the quota state: %+v", f)
		}
	}
	// A blocked agent keeps its state; held is then a flag.
	blocked := &agentState{state: "blocked", held: true}
	if _, word, _, _ := stateLook(blocked); word != "blocked" {
		t.Fatalf("blocked held agent shows %q", word)
	}
	if fs := agentFlags(blocked, false); len(fs) == 0 || fs[0].Word != "held" {
		t.Fatalf("blocked held agent flags %+v", fs)
	}
}

func TestPausedProjectShowsInTheStateColumn(t *testing.T) {
	until := time.Now().Add(time.Hour).UnixMilli()
	f := &fakeReader{calls: map[string]int{}, pause: &bus.PauseRecord{Until: until, Reason: "quota anthropic", By: "dispatch", Notify: "master"},
		snaps: map[string]bus.AgentSnapshot{"master": {State: "working", TS: 1}, "foureyes": {State: "waiting", TS: 1}, "coder": {State: "done", TS: 1}}}
	st := &shared{agents: map[string]*agentState{}, budgets: map[string]bus.BudgetSnapshot{}, board: map[string]bus.BoardEntry{}, health: health{ok: true}}
	pollOnce(context.Background(), f, st, 1)
	pollOnce(context.Background(), f, st, 1)
	for name, want := range map[string]string{"master": "paused", "foureyes": "waiting", "coder": "done"} {
		if _, word, _, _ := stateLook(st.agents[name]); word != want {
			t.Errorf("%s shows %q while paused, want %q", name, word, want)
		}
	}
	_, body := agentDetail("master", st.agents["master"], false, nil, nil, time.Now())
	if !strings.Contains(plainOf(body), "working") || !strings.Contains(plainOf(body), "shown as paused") || !strings.Contains(plainOf(body), "the project is paused") {
		t.Errorf("detail lost the declared state or the reason:\n%s", plainOf(body))
	}
	f.pause = nil
	pollOnce(context.Background(), f, st, 1)
	if _, word, _, _ := stateLook(st.agents["master"]); word != "working" {
		t.Errorf("after the resume master shows %q, want working", word)
	}
}

func TestAgentDetailNamesItsQuota(t *testing.T) {
	now := time.Now()
	b := bus.BudgetSnapshot{Source: "codex app-server", Windows: []bus.BudgetWindow{
		{Name: "5h", UsedPct: 96, ResetsAt: now.Add(time.Hour).Unix(), Minutes: 300, ObservedAt: now.Add(-time.Minute).UnixMilli()},
		{Name: "7d", UsedPct: 76, ResetsAt: now.Add(72 * time.Hour).Unix(), Minutes: 10080, ObservedAt: now.Add(-time.Minute).UnixMilli()},
	}}
	got := quotaDetail("openai", b, true, now.Add(time.Hour), true, now)
	for _, want := range []string{"Quota", "Account  codex: 5h 96%", "resets ", "shared by every agent", "source: codex app-server", "held by the dispatcher"} {
		if !strings.Contains(plainOf(got), want) {
			t.Fatalf("missing %q in:\n%s", want, plainOf(got))
		}
	}
	if got := quotaDetail("", b, false, time.Time{}, false, now); !strings.Contains(plainOf(got), "never held") {
		t.Fatalf("no provider: %s", plainOf(got))
	}
}

func TestHeaderPrefersFreshWindowsAndShowsAStickyHold(t *testing.T) {
	now := time.Now()
	b := bus.BudgetSnapshot{Windows: []bus.BudgetWindow{
		{Name: "7d", UsedPct: 97, ResetsAt: now.Add(72 * time.Hour).Unix(), ObservedAt: now.Add(-5 * time.Hour).UnixMilli()},
		{Name: "5h", UsedPct: 10, ResetsAt: now.Add(time.Hour).Unix(), ObservedAt: now.UnixMilli()}}}
	if got := quotaSeg("anthropic", b, time.Time{}, false, nil, now, TierMedium, barView{}).text(); got != "claude 5h 10% │ 7d 97% "+GlyphNone+" 5h" { // usage-bars: the aged reading says its age
		t.Fatalf("header %q: fresh/stale windows not independently displayed", got)
	}
	unknown := bus.BudgetSnapshot{Unknown: true}
	if got := quotaSeg("openai", unknown, now.Add(time.Hour), true, nil, now, TierNarrow, barView{}).text(); got != "codex ?" {
		t.Fatalf("sticky hold gauge %q", got)
	}
	// the hold with no reading: the header's mark names it and its reset, no use
	marks := quotaMarks(map[string]int64{"openai": now.Add(time.Hour).Unix()}, "", map[string]bus.BudgetSnapshot{"openai": unknown}, now)
	if want := GlyphPause + " held by quota codex " + GlyphNone + " resets " + now.Add(time.Hour).Local().Format("15:04"); len(marks) != 1 || marks[0].text() != want {
		t.Fatalf("sticky hold mark %v, want %q", marks, want)
	}
	if got := quotaDetail("openai", unknown, true, now.Add(time.Hour), true, now); !strings.Contains(plainOf(got), "still held by the dispatcher") || strings.Contains(plainOf(got), "never holds") {
		t.Fatalf("sticky hold detail:\n%s", plainOf(got))
	}
}

// v0.15 §13 through the poll: a blocked observation of the agent's own pid
// reads blocked (agent-screen-blocked §3); the detail keeps the declared state and names the tab; an
// observation of another pid is not its prompt.
func TestPromptThroughThePoll(t *testing.T) {
	now := time.Now().UnixMilli()
	f := &fakeReader{calls: map[string]int{},
		snaps:    map[string]bus.AgentSnapshot{"master": {State: "working", TS: 1, Pane: "w2:p2", PID: 4242, PIDStart: 7}},
		observed: map[string]bus.Observation{"master": {State: "blocked", At: now, Since: now - 60000, PID: 4242}}}
	st := &shared{agents: map[string]*agentState{}, budgets: map[string]bus.BudgetSnapshot{}, board: map[string]bus.BoardEntry{}, health: health{ok: true}}
	pollOnce(context.Background(), f, st, 1)
	pollOnce(context.Background(), f, st, 1)
	if _, word, _, _ := stateLook(st.agents["master"]); word != "blocked" {
		t.Fatalf("master shows %q, want blocked", word)
	}
	_, body := agentDetail("master", st.agents["master"], false, nil, nil, time.Now())
	if !strings.Contains(plainOf(body), "shown as blocked") || !strings.Contains(plainOf(body), "pane w2:p2") || !strings.Contains(plainOf(body), "Answer it there") {
		t.Errorf("detail:\n%s", plainOf(body))
	}
	f.observed = map[string]bus.Observation{"master": {State: "blocked", At: now, Since: now, PID: 999}}
	pollOnce(context.Background(), f, st, 1)
	if promptBlocked(st.agents["master"]) {
		t.Fatal("an observation of another process reads as master's prompt")
	}
}

func TestQuotaGaugeBar(t *testing.T) {
	now := time.Now()
	b := bus.BudgetSnapshot{ObservedAt: now.UnixMilli(), Windows: []bus.BudgetWindow{
		{Name: "5h", UsedPct: 80, ResetsAt: now.Add(time.Hour).Unix()}}}
	pace := map[string]string{quotaWindowKey("anthropic", b.Windows[0]): "~25m"}
	// The thin line (usage-bars): 80 % fills 4 of 5 cells, 4 of the 5 hours are
	// gone, so the pace mark takes the fifth.
	want := "claude 5h " + strings.Repeat(GlyphThinBar, 4) + glyphVertical + " 80% ~25m"
	if got := quotaSeg("anthropic", b, time.Time{}, false, pace, now, TierWide, barView{}).text(); got != want {
		t.Fatalf("bar %q, want %q", got, want)
	}
	withPalette(t, "dark", false, 16)
	want = "claude 5h " + strings.Repeat(GlyphThinBar, 4) + glyphVertical + " 80% ~25m" // the same cells, the light track unseen here
	if got := quotaSeg("anthropic", b, time.Time{}, false, pace, now, TierWide, barView{}).text(); got != want {
		t.Fatalf("bar, 16 colours %q, want %q", got, want)
	}
	if got := quotaSeg("anthropic", b, time.Time{}, false, nil, now, TierNarrow, barView{}).text(); got != "claude 5h 80%" {
		t.Fatalf("no bar in narrow: %q", got)
	}
}

// The hold recorded at R, the window read with its reset a second off: it is
// still the held window: its figure in the hold's colour in the gauge, its use
// in the header's quota mark, "held" in the detail (quota-repeat).
func TestHeldWindowUnderAJitteredReset(t *testing.T) {
	now := time.Now()
	R := now.Add(2 * time.Hour).Truncate(time.Second)
	b := bus.BudgetSnapshot{ObservedAt: now.UnixMilli(), Windows: []bus.BudgetWindow{
		{Name: "5h", UsedPct: 96, ResetsAt: R.Unix() + 1, Minutes: 300, ObservedAt: now.UnixMilli()},
		{Name: "7d", UsedPct: 40, ResetsAt: now.Add(72 * time.Hour).Unix(), Minutes: 10080, ObservedAt: now.UnixMilli()}}}
	got := quotaSeg("openai", b, R, true, nil, now, TierMedium, barView{})
	if got.text() != "codex 5h 96% │ 7d 40%" {
		t.Fatalf("gauge %q", got.text())
	}
	// the header's mark finds the held window under its jittered reset: its 96 %
	marks := quotaMarks(map[string]int64{"openai": R.Unix()}, "", map[string]bus.BudgetSnapshot{"openai": b}, now)
	if want := GlyphPause + " held by quota codex 96% " + GlyphNone + " resets " + R.Local().Format("15:04"); len(marks) != 1 || marks[0].text() != want {
		t.Fatalf("mark %v, want %q", marks, want)
	}
	for _, s := range got {
		if s.Text == "96%" && s.Role != RoleError {
			t.Fatalf("the held window's figure is %v, not the hold's colour", s.Role)
		}
	}
	if d := plainOf(quotaDetail("openai", b, true, R, true, now)); !strings.Contains(d, "5h 96% (resets") || !strings.Contains(d, ") held") {
		t.Fatalf("detail does not mark the held window:\n%s", d)
	}
}

// The pace estimate survives a reset read a second off: it is the same window.
func TestPaceSurvivesAJitteredReset(t *testing.T) {
	now := time.Now()
	reset := now.Add(4 * time.Hour).Unix()
	snap := func(pct float64, at time.Time, r int64) map[string]bus.BudgetSnapshot {
		return map[string]bus.BudgetSnapshot{"anthropic": {ObservedAt: at.UnixMilli(), Windows: []bus.BudgetWindow{{Name: "5h", UsedPct: pct, ResetsAt: r, Minutes: 300}}}}
	}
	var p paceTracker
	p.observe(snap(50, now, reset), now)
	later := now.Add(10 * time.Minute)
	w := bus.BudgetWindow{Name: "5h", ResetsAt: reset + 1}
	p.observe(snap(60, later, reset+1), later)
	if got := p.last[quotaWindowKey("anthropic", w)]; got != "~40m" {
		t.Fatalf("pace %q after a reset read a second off", got)
	}
	// The next window (its reset hours later) starts over, even read higher.
	next := later.Add(time.Minute)
	p.observe(snap(70, next, reset+5*3600), next)
	if got, ok := p.last[quotaWindowKey("anthropic", w)]; ok {
		t.Fatalf("pace %q carried into the next window", got)
	}
}

// The header shows both windows per provider while they fit; when they do
// not, each provider keeps only its busiest window, never a cut gauge
// (usage-cards, the person's choice).
func TestHeaderKeepsTheBusiestWindowWhenBothDoNotFit(t *testing.T) {
	now := shellNow
	win := func(n string, pct float64, h time.Duration, minutes int) bus.BudgetWindow {
		return bus.BudgetWindow{Name: n, UsedPct: pct, ResetsAt: now.Add(h).Unix(), Minutes: minutes, ObservedAt: now.UnixMilli()}
	}
	sawBoth, sawOne := false, false
	for width := 80; width <= 240; width++ {
		d := fullHeader()
		d.now = now
		d.budgets = map[string]bus.BudgetSnapshot{
			"anthropic": {ObservedAt: now.UnixMilli(), Windows: []bus.BudgetWindow{win("5h", 13, 2*time.Hour, 300), win("7d", 86, 12*time.Hour, 10080)}},
			"openai":    {ObservedAt: now.UnixMilli(), Windows: []bus.BudgetWindow{win("5h", 3, 4*time.Hour, 300), win("7d", 45, 60*time.Hour, 10080)}},
		}
		tier := TierMedium
		if width >= 120 {
			tier = TierWide
		}
		var text string
		for _, l := range headerLines(d, width, tier) {
			text += l.text() + "\n"
		}
		for _, p := range []string{"claude", "codex"} {
			i := strings.Index(text, p+" ")
			if i < 0 {
				continue
			}
			seg := text[i:]
			if j := strings.Index(seg, "  "); j > 0 {
				seg = seg[:j]
			}
			switch {
			case strings.Contains(seg, GlyphEllipsis):
				t.Errorf("%d: %s's gauge is cut: %q", width, p, seg)
			case strings.HasPrefix(seg, p+" 5h") && strings.Contains(seg, glyphVertical+" 7d"):
				sawBoth = true
			case strings.HasPrefix(seg, p+" 7d") && !strings.Contains(seg, "5h"):
				sawOne = true
			default:
				t.Errorf("%d: %s shows neither both windows nor its busiest: %q", width, p, seg)
			}
		}
	}
	if !sawBoth || !sawOne {
		t.Errorf("both %v, busiest only %v: the range should show each", sawBoth, sawOne)
	}
}

// busmon-agy-p1 item 5 (the person, option A; his screenshot at about 190
// cells: "claude 5h 7% │ 7d 19% │ 7d-fable 0%"): a header narrower than
// quotaRoomyWidth leaves out a provider's 0% window that is not its first;
// wider, the header shows it; the first window stays even at 0%, and a
// window with no reading ("?") is not a 0% one. The U page keeps them all.
func TestHeaderHidesZeroSecondaryWindowsWhenTight(t *testing.T) {
	now := shellNow
	win := func(n string, pct float64, h time.Duration, minutes int) bus.BudgetWindow {
		return bus.BudgetWindow{Name: n, UsedPct: pct, ResetsAt: now.Add(h).Unix(), Minutes: minutes, ObservedAt: now.UnixMilli()}
	}
	text := func(width int) string {
		d := fullHeader()
		d.now = now
		d.budgets = map[string]bus.BudgetSnapshot{
			"anthropic": {ObservedAt: now.UnixMilli(), Windows: []bus.BudgetWindow{win("5h", 7, 2*time.Hour, 300), win("7d", 19, 12*time.Hour, 10080), win("7d-fable", 0, 12*time.Hour, 10080)}},
			"openai":    {ObservedAt: now.UnixMilli(), Windows: []bus.BudgetWindow{win("5h", 0, 4*time.Hour, 300), win("7d", 32, 60*time.Hour, 10080)}},
		}
		var s string
		for _, l := range headerLines(d, width, TierWide) {
			s += l.text() + "\n"
		}
		return s
	}
	tight := text(quotaRoomyWidth - 1)
	if strings.Contains(tight, "7d-fable") || !strings.Contains(tight, "claude 5h") || !strings.Contains(tight, "19%") {
		t.Errorf("tight: the 0%% secondary window shows, or a real one went:\n%s", tight)
	}
	if !strings.Contains(tight, "codex 5h") || !strings.Contains(tight, "32%") { // codex's first window stays at 0%
		t.Errorf("tight: codex lost its first window or its 7d:\n%s", tight)
	}
	if roomy := text(quotaRoomyWidth + 40); !strings.Contains(roomy, "7d-fable") {
		t.Errorf("roomy: the 0%% secondary window is hidden:\n%s", roomy)
	}
	// withoutZeroSecondary keeps an unread window and every one that prints at least 1%
	b := bus.BudgetSnapshot{Windows: []bus.BudgetWindow{win("5h", 0, time.Hour, 300), win("7d", 0, 2*time.Hour, 10080), {Name: "7d-x", ResetsAt: now.Add(3 * time.Hour).Unix(), Minutes: 10080}, win("7d-y", 4, 4*time.Hour, 10080),
		win("7d-u", 0.3, 5*time.Hour, 10080), win("7d-v", 0.5, 5*time.Hour, 10080), win("7d-w", 0.51, 6*time.Hour, 10080)}} // foureyes r1: 0.3 and 0.5 print 0% (%.0f rounds half to even), hidden; 0.51 prints 1%, kept
	var names []string
	for _, w := range withoutZeroSecondary(b, now).Windows {
		names = append(names, w.Name)
	}
	if strings.Join(names, ",") != "5h,7d-x,7d-y,7d-w" {
		t.Errorf("windows kept: %v, want 5h,7d-x,7d-y,7d-w", names)
	}
}
