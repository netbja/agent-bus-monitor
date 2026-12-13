package main

import (
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
	guardian "github.com/netbja/agent-bus-monitor/health"
)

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
		Reports:  []bus.Event{{ID: "1799999994000-0", Kind: "report", Agent: "coder", Message: "kanban-6 done\nmore"}, {ID: "1799999995000-0", Kind: "report", Agent: "docs", Message: "notes assembled"}},
		Verdicts: []bus.Verdict{{ID: "1799999996000-0", Subject: "pr:7", Author: "coder", Reviewer: "foureyes", Decision: "approve", TS: 1_799_999_996_000}},
		Swaps:    []bus.SwapEvent{{ID: "1799999997000-0", Role: "foureyes", Event: bus.SwapBack}},
		Services: map[string]bus.ServiceRecord{"dispatch": {State: "failed", Error: "exited", At: 1_799_999_998_000}},
		Pause:    &bus.PauseRecord{At: 1_799_999_998_500, By: "charlie", Reason: "lunch"},
		Health: []guardian.Transition{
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
	for _, not := range []string{"before the visit", "a directive to an agent", "t1", "working"} {
		if strings.Contains(joined, not) {
			t.Errorf("%q shown in\n%s", not, joined)
		}
	}
	if len(s.Lines) != 11 {
		t.Errorf("%d lines, want 11", len(s.Lines))
	}
	for _, l := range s.Lines {
		if l.Who == "health" && l.Dim != strings.HasSuffix(l.Text, "→ ok") {
			t.Errorf("health line %q dim=%v", l.Text, l.Dim)
		}
		if l.Who != "health" && l.Dim {
			t.Errorf("line %q dim", l.Text)
		}
	}
	if len(s.Notes) == 0 || !strings.Contains(strings.Join(s.Notes, "\n"), "pause history is limited") {
		t.Errorf("history notes %v", s.Notes)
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
	in.Errors = map[string]error{"verdict": errTestRead}
	s := buildSinceLeft(in)
	found := false
	for _, l := range s.Lines {
		found = found || l.Text == "verdict history unavailable: read failed"
	}
	if !found {
		t.Fatalf("no unavailable line: %+v", s.Lines)
	}
}
