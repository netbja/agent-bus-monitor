package main

import (
	"errors"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
	guardian "github.com/netbja/agent-bus-monitor/health"
)

var errTestRead = errors.New("read failed")

// sinceLeftFixture holds one entry of each recap source after the last
// visit, and one before it.
func sinceLeftFixture() recapInput {
	now := time.UnixMilli(1_800_000_000_000)
	return recapInput{
		Now: now, Since: now.Add(-time.Hour), Human: "charlie",
		Agents: map[string]*agentState{"coder": {state: "working", registered: true}},
		Board:  map[string]bus.BoardEntry{"t1": {State: "open", Owner: "coder"}},
		Commands: []bus.Event{
			{ID: "1799990000000-0", Kind: "cmd", From: "dispatch", Target: "master", Type: bus.CmdComplete, Message: "before the visit"},
			{ID: "1799999992000-0", Kind: "cmd", From: "dispatch", Target: "master", Type: bus.CmdComplete, Message: "change integrated"},
			{ID: "1799999993000-0", Kind: "cmd", From: "dispatch", Target: "master", Type: bus.CmdDirective, Message: "Project resumed: team ready"},
			{ID: "1799999993500-0", Kind: "cmd", From: "master", Target: bus.PeopleTarget, Type: bus.CmdDirective, Message: "the release is ready"},
			{ID: "1799999993600-0", Kind: "cmd", From: "master", Target: "coder", Type: bus.CmdDirective, Message: "a directive to an agent"},
		},
		Reports: []bus.Event{{ID: "1799990000000-1", Kind: "report", Agent: "coder", Message: "an old report"},
			{ID: "1799999994000-0", Kind: "report", Agent: "coder", Message: "kanban-6 done\nmore"}, {ID: "1799999995000-0", Kind: "report", Agent: "docs", Message: "notes assembled"}},
		Verdicts: []bus.Verdict{{ID: "old", Subject: "pr:1", Author: "coder", Reviewer: "foureyes", Decision: "reject", TS: 1_799_990_000_000},
			{ID: "1799999996000-0", Subject: "pr:7", Author: "coder", Reviewer: "foureyes", Decision: "approve", TS: 1_799_999_996_000}},
		Swaps:    []bus.SwapEvent{{ID: "1799990000000-2", Role: "docs", Event: bus.SwapBegin}, {ID: "1799999997000-0", Role: "foureyes", Event: bus.SwapBack}},
		Services: map[string]bus.ServiceRecord{"dispatch": {State: "failed", Error: "exited", At: 1_799_999_998_000}, "missions": {State: "failed", Error: "an old failure", At: 1_799_990_000_000}},
		Pause:    &bus.PauseRecord{At: 1_799_999_998_500, By: "charlie", Reason: "lunch"},
		Health: []guardian.Transition{
			{ID: "old", Previous: "ok", Status: "fail", At: 1_799_990_000_000, StreamID: "1799990000000-0"},
			{ID: "redis", Previous: "ok", Status: "warn", At: 1_799_999_999_000, StreamID: "1799999999000-0"},
			{ID: "disk", Previous: "warn", Status: "ok", At: 1_799_999_999_100, StreamID: "1799999999100-0"},
		},
	}
}

// Spec §6: everything since the last visit, one event per line, newest on
// top, time · who · text, from the recap's sources; health lines dim except
// a transition to warn or fail; what is owed to the person, the agents and
// the board are not repeated.
func TestSinceLeftLines(t *testing.T) {
	s := buildSinceLeft(sinceLeftFixture())
	var got []string
	for i, l := range s.Lines {
		if i > 0 && l.At.After(s.Lines[i-1].At) {
			t.Errorf("line %d newer than the one above it", i)
		}
		got = append(got, l.Who+" | "+l.Text)
	}
	joined := strings.Join(got, "\n")
	for _, want := range []string{
		"dispatch | change completed " + GlyphNone + " master: change integrated",
		"dispatch | project resumed " + GlyphNone + " master: Project resumed: team ready",
		"master | the release is ready",
		"coder | kanban-6 done", "docs | notes assembled",
		"foureyes | APPROVE " + GlyphNone + " pr:7 (coder)",
		"foureyes | " + bus.SwapKindWord("") + " " + bus.SwapBack,
		"dispatch | service failure: exited",
		"charlie | project paused: lunch",
		"health | redis: ok → warn", "health | disk: warn → ok",
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("missing %q in\n%s", want, joined)
		}
	}
	for _, not := range []string{"before the visit", "a directive to an agent", "t1", "working", // before the visit, each source (foureyes r1)
		"an old report", "pr:1", "docs | swap", "an old failure", "old:"} {
		if strings.Contains(joined, not) {
			t.Errorf("%q shown in\n%s", not, joined)
		}
	}
	if len(s.Lines) != 11 || sinceEvents(s) != 11 {
		t.Errorf("%d lines, %d events, want 11", len(s.Lines), sinceEvents(s))
	}
	in := sinceLeftFixture()
	in.Pause.At = in.Since.UnixMilli() - 1 // a pause from before the visit
	for _, l := range buildSinceLeft(in).Lines {
		if strings.Contains(l.Text, "project paused") {
			t.Errorf("a pause before the visit listed: %q", l.Text)
		}
	}
	for _, l := range s.Lines {
		if l.Who == "health" && l.Dim != strings.HasSuffix(l.Text, "→ ok") {
			t.Errorf("health line %q dim=%v", l.Text, l.Dim)
		}
		if l.Who != "health" && l.Dim {
			t.Errorf("line %q dim", l.Text)
		}
	}
}

// No previous visit: nothing to list, and it says so.
func TestSinceLeftNoPreviousVisit(t *testing.T) {
	in := sinceLeftFixture()
	in.Since = time.Time{}
	s := buildSinceLeft(in)
	if len(s.Lines) != 0 || !strings.Contains(s.Empty, "no previous visit") {
		t.Fatalf("lines %d, empty %q", len(s.Lines), s.Empty)
	}
}

// A source that could not be read is a line, never silence.
func TestSinceLeftSourceUnavailable(t *testing.T) {
	in := sinceLeftFixture()
	in.Errors = map[string]error{"verdict": errTestRead, "Health": errTestRead}
	s := buildSinceLeft(in)
	for _, want := range []string{"verdict history unavailable: read failed", "health transitions unavailable"} {
		found := false
		for _, l := range s.Lines {
			found = found || l.Text == want
		}
		if !found {
			t.Errorf("no %q line: %+v", want, s.Lines)
		}
	}
	if n := sinceEvents(s); n != len(s.Lines)-2 {
		t.Errorf("events %d: the two unavailable lines are no events (%d lines)", n, len(s.Lines))
	}
}

// The summary line's status and disabled reasons (moved from the recap's
// tests): paused first, a target not registered, a held provider; the
// request's retained history; a cmd history not read.
func TestSinceLeftSummaryStatus(t *testing.T) {
	now := time.UnixMilli(1_800_000_000_000)
	in := recapInput{Now: now, Since: now.Add(-time.Hour), Human: "charlie",
		Agents: map[string]*agentState{"master": {registered: true, provider: "anthropic"}},
		Holds:  map[string]int64{"anthropic": now.Add(time.Hour).Unix()}, Pause: &bus.PauseRecord{},
		Errors: map[string]error{"cmd": errTestRead}}
	s := buildSinceLeft(in)
	if !strings.Contains(s.Summary.Text, "disabled: project is paused") || s.Summary.Row.Selectable {
		t.Fatalf("paused: %+v", s.Summary)
	}
	found := false
	for _, l := range s.Lines {
		found = found || strings.HasPrefix(l.Text, "cmd history unavailable")
	}
	if !found {
		t.Errorf("no cmd unavailable line: %+v", s.Lines)
	}
	in.Pause = nil
	if s = buildSinceLeft(in); !strings.Contains(s.Summary.Text, "disabled: escalation target's provider is held") {
		t.Errorf("held: %q", s.Summary.Text)
	}
	in.Agents = map[string]*agentState{}
	if s = buildSinceLeft(in); !strings.Contains(s.Summary.Text, "disabled: escalation target is not a registered agent") {
		t.Errorf("unregistered: %q", s.Summary.Text)
	}
	requestID := "1799999999000-0"
	base := recapInput{Now: now, Agents: map[string]*agentState{"master": {registered: true}},
		Commands: []bus.Event{{ID: requestID, Type: bus.CmdDirective, Human: true, Message: "Summarise where the project stands for me: latest", Target: "master"}}}
	if got := buildSinceLeft(base).Summary.Text; !strings.Contains(got, "awaiting reply") {
		t.Errorf("retained request status %q", got)
	}
	base.Commands = append(base.Commands, bus.Event{ID: "1799999999500-0", Type: bus.CmdReply, Ref: requestID})
	if got := buildSinceLeft(base).Summary.Text; !strings.Contains(got, "reply received") {
		t.Errorf("retained reply status %q", got)
	}
	base.Errors = map[string]error{"cmd": errTestRead}
	if got := buildSinceLeft(base).Summary.Text; !strings.Contains(got, "request status unavailable") {
		t.Errorf("failed history read status %q", got)
	}
}

// A swap line names its ledger entry's kind: a self-repair or a reload is
// never read as a profile swap (moved from the recap's tests).
func TestSinceLeftNamesTheLedgerEntrysKind(t *testing.T) {
	now := time.UnixMilli(1_800_000_000_000)
	at := strconv.FormatInt(now.Add(-time.Minute).UnixMilli(), 10)
	s := buildSinceLeft(recapInput{Now: now, Since: now.Add(-time.Hour), Human: "charlie", Swaps: []bus.SwapEvent{
		{ID: at + "-0", Role: "foureyes", Event: bus.SwapBegin, Kind: bus.SwapKindSelfRepair, By: "dispatch", Reason: "process gone 70s"},
		{ID: at + "-1", Role: "coder", Event: bus.SwapBegin, Kind: bus.SwapKindReload, By: "sentinel"},
		{ID: at + "-2", Role: "docs", Event: bus.SwapBegin, By: "master"},
	}})
	var text string
	for _, l := range s.Lines {
		text += l.Who + " " + l.Text + "\n"
	}
	for _, w := range []string{"foureyes self-repair begin", "coder reload begin", "docs swap begin"} {
		if !strings.Contains(text, w) {
			t.Errorf("no %q:\n%s", w, text)
		}
	}
}

// Y's text is what the list shows: the summary line too; with no previous
// visit, the no-visit text, never a zero date (reviewer-codex r1, foureyes r1).
func TestSinceTextIsTheList(t *testing.T) {
	in := sinceLeftFixture()
	in.Agents["master"] = &agentState{registered: true}
	text := sinceText(buildSinceLeft(in))
	if !strings.Contains(text, "ask master for a summary since you left") {
		t.Errorf("no summary line in:\n%s", text)
	}
	in.Since = time.Time{}
	text = sinceText(buildSinceLeft(in))
	if strings.Contains(text, "0001") || !strings.HasPrefix(text, "no previous visit recorded") || !strings.Contains(text, "ask master for a summary") {
		t.Errorf("no visit:\n%s", text)
	}
}
