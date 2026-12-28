package main

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
)

// busmon-quota-hold-mark (the person, 2026-12-15): the header says when the
// team is held or drained by a quota, beside the gauges, with the provider,
// its use and the reset, so a quota pause is never read as idle agents.

func markWorld(t *testing.T, width int, holds map[string]int64, drain string, budgets map[string]bus.BudgetSnapshot) Model {
	t.Helper()
	st := newShared("charlie", busmonSettings{})
	st.budgets, st.holds, st.quotaDrain = budgets, holds, drain
	return step(t, fixtureShell(t, width, 40), pollMsg{snap: takeSnapshot(st, shellNow), at: shellNow})
}

func shellHeaderText(m Model) string {
	rows := strings.Split(m.grid().plain(), "\n")
	return strings.Join(rows[:m.layout.Header.H], "\n")
}

func oneWindow(pct float64, reset time.Time) bus.BudgetSnapshot {
	return bus.BudgetSnapshot{TS: shellNow.Unix(), Windows: []bus.BudgetWindow{
		{Name: "session", Minutes: 300, UsedPct: pct, ResetsAt: reset.Unix(), ObservedAt: shellNow.UnixMilli()}}}
}

func TestQuotaHoldMark(t *testing.T) {
	pinLocal(t)
	reset := shellNow.Add(40 * time.Minute)
	stamp := reset.Local().Format("15:04")
	for _, w := range []int{190, 120, 80} {
		m := markWorld(t, w, map[string]int64{"anthropic": reset.Unix()}, "",
			map[string]bus.BudgetSnapshot{"anthropic": oneWindow(96, reset)})
		h := shellHeaderText(m)
		want := "96% back " + stamp // ui-state-line: on the gauge, never lost
		if strings.Count(h, want) != 1 {
			t.Errorf("width %d: header lacks %q once:\n%s", w, want, h)
		}
		if strings.Count(h, stamp) != 1 {
			t.Errorf("width %d: the hold said twice:\n%s", w, h)
		}
	}
}

func TestQuotaDrainMark(t *testing.T) {
	pinLocal(t)
	reset := shellNow.Add(2 * time.Hour)
	m := markWorld(t, 190, nil, "anthropic", map[string]bus.BudgetSnapshot{"anthropic": oneWindow(91, reset)})
	want := GlyphPause + " drained by quota claude 91% " + GlyphNone + " resets " + reset.Local().Format("15:04") + " (no new task)"
	if h := shellHeaderText(m); strings.Count(h, want) != 1 || strings.Contains(h, "held by quota") {
		t.Errorf("header lacks %q once:\n%s", want, h)
	}
	// a drain with no reading of its provider still names it
	m = markWorld(t, 190, nil, "openai", nil)
	if h := shellHeaderText(m); !strings.Contains(h, GlyphPause+" drained by quota codex (no new task)") {
		t.Errorf("drain without a reading:\n%s", h)
	}
	// a provider both held and drained says held, once
	m = markWorld(t, 190, map[string]int64{"anthropic": reset.Unix()}, "anthropic", map[string]bus.BudgetSnapshot{"anthropic": oneWindow(96, reset)})
	if h := shellHeaderText(m); strings.Contains(h, "by quota") || !strings.Contains(h, "96% back ") {
		t.Errorf("held and drained:\n%s", h)
	}
}

func TestQuotaMarkAbsent(t *testing.T) {
	pinLocal(t)
	reset := shellNow.Add(40 * time.Minute)
	for name, m := range map[string]Model{
		"nothing held": markWorld(t, 190, nil, "", map[string]bus.BudgetSnapshot{"anthropic": oneWindow(96, reset)}),
		"hold passed": markWorld(t, 190, map[string]int64{"anthropic": shellNow.Add(-time.Minute).Unix()}, "",
			map[string]bus.BudgetSnapshot{"anthropic": oneWindow(96, reset)}),
	} {
		if h := shellHeaderText(m); strings.Contains(h, "by quota") || strings.Contains(h, "back ") {
			t.Errorf("%s: a mark:\n%s", name, h)
		}
	}
}

// The poller reads the run: a drain for a quota names its provider; a drain
// for another reason, a running run or no run names none; a failed read keeps
// what was known.
func TestPollReadsQuotaDrain(t *testing.T) {
	poll := func(f *fakeReader, st *shared) {
		pollOnce(context.Background(), f, st, 1) // a dispatcher-facts tick
	}
	newSt := func() *shared {
		return &shared{agents: map[string]*agentState{}, budgets: map[string]bus.BudgetSnapshot{}, board: map[string]bus.BoardEntry{}, health: health{ok: true}}
	}
	for name, c := range map[string]struct {
		run  *bus.RunRecord
		want string
	}{
		"quota drain":  {&bus.RunRecord{State: bus.RunDraining, Why: bus.RunWhyQuota("anthropic")}, "anthropic"},
		"other drain":  {&bus.RunRecord{State: bus.RunDraining, Why: bus.RunWhyDuration}, ""},
		"running":      {&bus.RunRecord{State: bus.RunRunning, Why: bus.RunWhyQuota("anthropic")}, ""},
		"no run":       {nil, ""},
		"bad provider": {&bus.RunRecord{State: bus.RunDraining, Why: "quota:"}, ""},
	} {
		f := &fakeReader{calls: map[string]int{}, run: c.run}
		st := newSt()
		st.quotaDrain = "stale"
		poll(f, st)
		if st.quotaDrain != c.want || f.calls["Run"] != 1 {
			t.Errorf("%s: quotaDrain %q (want %q), Run read %d times", name, st.quotaDrain, c.want, f.calls["Run"])
		}
	}
	f := &fakeReader{calls: map[string]int{}, runErr: errors.New("broker gone")}
	st := newSt()
	st.quotaDrain = "anthropic"
	poll(f, st)
	if st.quotaDrain != "anthropic" {
		t.Errorf("a failed read changed the drain: %q", st.quotaDrain)
	}
}
