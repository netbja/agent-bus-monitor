package main

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
)

// sinceFake reads the since-left sources: a report and a verdict after the
// last visit.
type sinceFake struct {
	*fakeWriter
	reports  []bus.Event
	cmds     []bus.Event
	verdicts []bus.Verdict
}

func (f *sinceFake) Recent(_ context.Context, streams []string, _ int) ([]bus.Event, map[string]string, error) {
	if len(streams) == 1 && streams[0] == "report" {
		return f.reports, nil, nil
	}
	return f.cmds, nil, nil
}
func (f *sinceFake) ServiceStates(context.Context) (*bus.ServicesInstall, map[string]bus.ServiceRecord, error) {
	return nil, nil, nil
}
func (f *sinceFake) Pause(context.Context) (*bus.PauseRecord, error)         { return nil, nil }
func (f *sinceFake) Verdicts(context.Context, string) ([]bus.Verdict, error) { return f.verdicts, nil }
func (f *sinceFake) SwapLog(context.Context, string, int) ([]bus.SwapEvent, error) {
	return nil, nil
}

func sinceShell(t *testing.T) (Model, *sinceFake) {
	t.Helper()
	pinLocal(t)
	rep := shellNow.Add(-30 * time.Minute).UnixMilli()
	fw := &sinceFake{fakeWriter: &fakeWriter{},
		reports:  []bus.Event{{ID: fmt.Sprintf("%d-0", rep), Kind: "report", Agent: "coder", Message: "kanban-6 done\nthe drawer is capped"}},
		verdicts: []bus.Verdict{{ID: "v1", Subject: "pr:7", Author: "coder", Reviewer: "foureyes", Decision: "approve", TS: shellNow.Add(-20 * time.Minute).UnixMilli()}}}
	fw.cmds = []bus.Event{{ID: fmt.Sprintf("%d-0", shellNow.Add(-2*time.Hour).UnixMilli()), Kind: "cmd", From: "dispatch", Target: "coder", Type: bus.CmdEscalation}} // the escalation target: coder
	st := &shared{agents: map[string]*agentState{"coder": {registered: true, state: "working"}}}
	return shellWith(t, 140, 40, shellConfig{w: fw, st: st, priorVisit: shellNow.Add(-time.Hour)}, false), fw
}

// Spec §6: R puts Activity on the since-left filter, its header line first
// (the For you count is the For you column's); R there goes back.
func TestSinceLeftR(t *testing.T) {
	m, _ := sinceShell(t)
	m, cmd := pressCmd(t, m, 'R')
	m = run(t, m, cmd)
	if m.ui.focus != PanelActivity {
		t.Fatalf("focus %v, want Activity", m.ui.focus)
	}
	screen := m.grid().plain()
	head := fmt.Sprintf("since you left %s → %s %s 2 events %s %d now wait for you → For you on tab 1",
		shellNow.Add(-time.Hour).Format("15:04"), shellNow.Format("15:04"), GlyphNone, GlyphNone, m.board.forYouCount())
	for _, want := range []string{head, "kanban-6 done", "APPROVE " + GlyphNone + " pr:7 (coder)", "filter: since-left"} {
		if !strings.Contains(screen, want) {
			t.Errorf("screen lacks %q:\n%s", want, screen)
		}
	}
	if m.board.forYouCount() == 0 {
		t.Error("the fixture has no For you card: the count proves nothing")
	}
	lines := strings.Split(screen, "\n") // the feed's column header is not since-left's: its first line follows the header
	for i, l := range lines {
		if strings.Contains(l, "since you left") && strings.Contains(l, "events") && (i+1 >= len(lines) || !strings.Contains(lines[i+1], "APPROVE")) {
			t.Errorf("under the header: %q", lines[i+1])
		}
	}
	m = keys(t, m, 'R')
	if screen = m.grid().plain(); strings.Contains(screen, "since you left") || strings.Contains(screen, "filter: since-left") {
		t.Errorf("R did not go back:\n%s", screen)
	}
}

// Enter on a since-left line opens what it names (the report's full text);
// Y copies the list as text.
func TestSinceLeftEnterAndY(t *testing.T) {
	m, _ := sinceShell(t)
	m, cmd := pressCmd(t, m, 'R')
	m = run(t, m, cmd)
	m, cmd = pressCmd(t, m, 'Y')
	if cmd == nil || !strings.Contains(m.ui.flash, "copied") {
		t.Fatalf("Y: flash %q", m.ui.flash)
	}
	clip := fmt.Sprint(cmd())
	if want := "since you left " + shellNow.Add(-time.Hour).Format("2006-01-02 15:04") + " → " + shellNow.Format("15:04") + "\n"; !strings.HasPrefix(clip, want) {
		t.Errorf("Y copied %q, want the since-left list headed %q", clip, want)
	}
	for _, want := range []string{"since you left", "foureyes", "APPROVE " + GlyphNone + " pr:7 (coder)", "coder", "kanban-6 done"} {
		if !strings.Contains(clip, want) {
			t.Errorf("copied text lacks %q:\n%s", want, clip)
		}
	}
	m = keys(t, m, kDown, kEnter) // the newest is the verdict; the report below it
	if p := m.rd.top(); p == nil || !strings.Contains(m.grid().plain(), "the drawer is capped") {
		t.Fatalf("Enter did not open the report:\n%s", m.grid().plain())
	}
}

// recap.auto_after: at start, after that long away, Activity is on the
// since-left filter by itself (no window); after a short absence it is not.
func TestSinceLeftAtStart(t *testing.T) {
	pinLocal(t)
	set := busmonSettings{AutoAfter: 8 * time.Hour}
	cache := &busmonCache{Project: "agent-bus-monitor"}
	m := shellWith(t, 140, 40, shellConfig{settings: set, priorVisit: shellNow.Add(-9 * time.Hour), cache: cache}, false)
	if m.rd.open() || !strings.Contains(m.grid().plain(), "since you left") {
		t.Fatalf("not on since-left after 9 h away:\n%s", m.grid().plain())
	}
	if cache.LastVisit != shellNow.UnixMilli() {
		t.Fatalf("the visit was not recorded: %d", cache.LastVisit)
	}
	recent := shellWith(t, 140, 40, shellConfig{settings: set, priorVisit: shellNow.Add(-time.Hour)}, false)
	if strings.Contains(recent.grid().plain(), "since you left") {
		t.Fatal("since-left after one hour away")
	}
}

// The recap's summary request moves to since-left's last line: Enter asks
// before it sends, n sends nothing, y sends the request to the escalation
// target (Q2, recommended).
func TestSinceLeftSummary(t *testing.T) {
	m, fw := sinceShell(t)
	m, cmd := pressCmd(t, m, 'R')
	m = run(t, m, cmd)
	if !strings.Contains(m.grid().plain(), "ask coder for a summary since you left") {
		t.Fatalf("no summary line:\n%s", m.grid().plain())
	}
	m = keys(t, m, kDown, kDown, kEnter) // under the verdict and the report
	if m.ui.dialog == nil || !strings.Contains(m.grid().plain(), "Send summary request?") {
		t.Fatalf("Enter on the summary line did not ask:\n%s", m.grid().plain())
	}
	if m = keys(t, m, 'n'); m.ui.dialog != nil || len(fw.sent) != 0 {
		t.Fatal("n sent or stayed")
	}
	m, cmd = pressCmd(t, keys(t, m, kEnter), 'y')
	m = run(t, m, cmd)
	if len(fw.sent) != 1 || !strings.HasPrefix(fw.sent[0], "cmd coder Summarise where the project stands") {
		t.Fatalf("y sent %q", fw.sent)
	}
}

// A paused project cannot be asked: the line says why and Enter asks nothing.
func TestSinceLeftSummaryDisabled(t *testing.T) {
	in := sinceLeftFixture()
	in.Agents["master"] = &agentState{registered: true}
	s := buildSinceLeft(in)
	if s.Summary.Row.Selectable || !strings.Contains(s.Summary.Text, "disabled: project is paused") {
		t.Fatalf("summary %+v", s.Summary)
	}
	in.Pause = nil
	if s = buildSinceLeft(in); !s.Summary.Row.Selectable {
		t.Fatalf("summary not selectable unpaused: %+v", s.Summary)
	}
}

// Spec §6: the history's limits are told once, in F1's help, not on every
// since-left read.
func TestSinceLeftHistoryNotesInHelp(t *testing.T) {
	help := plainOf(helpText())
	for _, want := range []string{"R since you left", "pause history is limited to the current record and retained resume directives",
		"service history is limited to each service's latest state", "about the last 1000 entries"} {
		if !strings.Contains(strings.Join(strings.Fields(help), " "), want) {
			t.Errorf("help lacks %q", want)
		}
	}
	for _, gone := range []string{"project recap", "the recap (R)", "a recap item"} { // the window; /recap stays, the palette's name for R
		if strings.Contains(help, gone) {
			t.Errorf("help still says %q", gone)
		}
	}
}

// A disabled summary line (its target not a registered agent) asks nothing
// on Enter: the list says why instead.
func TestSinceLeftSummaryDisabledAsksNothing(t *testing.T) {
	pinLocal(t)
	fw := &sinceFake{fakeWriter: &fakeWriter{}}
	st := &shared{agents: map[string]*agentState{}} // master, the target, not registered
	m := shellWith(t, 140, 40, shellConfig{w: fw, st: st, priorVisit: shellNow.Add(-time.Hour)}, false)
	m, cmd := pressCmd(t, m, 'R')
	m = run(t, m, cmd)
	if !strings.Contains(m.grid().plain(), "disabled: escalation target is not a registered agent") {
		t.Fatalf("no reason shown:\n%s", m.grid().plain())
	}
	if m = keys(t, m, kEnter); m.ui.dialog != nil || len(fw.sent) != 0 {
		t.Fatalf("Enter on a disabled summary asked: dialog %v, sent %q", m.ui.dialog != nil, fw.sent)
	}
}

// R again: the normal filter, live again: a new feed line shows (foureyes r1).
func TestSinceLeftRBackIsLive(t *testing.T) {
	m, _ := sinceShell(t)
	m, cmd := pressCmd(t, m, 'R')
	m = run(t, m, cmd)
	m = keys(t, m, 'R')
	ev := bus.Event{ID: fmt.Sprintf("%d-0", shellNow.Add(time.Second).UnixMilli()), Kind: "report", Agent: "coder", Message: "a line after the since-left view"}
	m = step(t, m, tailMsg{events: []bus.Event{ev}})
	if screen := m.grid().plain(); !strings.Contains(screen, "a line after the since-left view") || !strings.Contains(screen, "auto-scroll on") {
		t.Fatalf("not live after R, R:\n%s", screen)
	}
}

// R, then R before the read lands: the late read leaves the normal filter
// (foureyes r1).
func TestSinceLeftLateReadAfterRBack(t *testing.T) {
	m, _ := sinceShell(t)
	m, cmd := pressCmd(t, m, 'R')
	m = keys(t, m, 'R')
	m = run(t, m, cmd)
	if screen := m.grid().plain(); strings.Contains(screen, "filter: since-left") {
		t.Fatalf("the late read put since-left back:\n%s", screen)
	}
}
