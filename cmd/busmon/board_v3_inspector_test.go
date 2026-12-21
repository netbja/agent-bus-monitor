package main

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
)

// board-v3-plan §3.3, step B2: the detail pane is the Task inspector.

// inspectorText is the pane's lines as plain text.
func inspectorText(m Model) []string {
	var out []string
	for _, l := range m.boardV.pane {
		out = append(out, plainOf(l))
	}
	return out
}

// inspectorField is the value after label on the pane's line that holds
// it, "" and false when no line holds the label.
func inspectorField(m Model, label string) (string, bool) {
	for _, l := range inspectorText(m) {
		if _, v, ok := strings.Cut(l, label+":"); ok {
			return strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(v), glyphVertical)), true
		}
	}
	return "", false
}

// A card's inspector: its title "Task inspector", then a rounded box whose
// first line is the task, and its labelled fields read from the row's
// request record: who asked and when (Started is the record's At, the
// request's creation, §3.3), then its age.
// Every line between the box's top and bottom is inside its two sides.
func TestInspectorIsABoxWithLabelledFields(t *testing.T) {
	pinLocal(t)
	m, _ := boardShell(t, 160, 45, nil)
	if !m.selectCardKey("task:busmon-charm-b") {
		t.Fatal("no busmon-charm-b card")
	}
	text := inspectorText(m)
	if len(text) < 4 || strings.TrimSpace(text[0]) != "Task inspector" {
		t.Fatalf("the pane's first line is not the inspector's title:\n%s", strings.Join(text, "\n"))
	}
	if !strings.HasPrefix(text[1], glyphTopLeft) || !strings.HasSuffix(text[1], glyphTopRight) {
		t.Fatalf("no rounded top border under the title: %q", text[1])
	}
	if !strings.Contains(text[2], "busmon-charm-b") {
		t.Errorf("the box's first line is %q, want the task", text[2])
	}
	last := text[len(text)-1]
	if !strings.HasPrefix(last, glyphBottomLeft) || !strings.HasSuffix(last, glyphBottomRight) {
		t.Errorf("no rounded bottom border last: %q", last)
	}
	for i, l := range text[2 : len(text)-1] {
		if !strings.HasPrefix(l, glyphVertical) || !strings.HasSuffix(l, glyphVertical) {
			t.Errorf("line %d is not inside the box's sides: %q", i+2, l)
		}
	}
	created := shellNow.Add(-time.Hour) // accepted 20m ago: Started is not the acceptance
	for label, want := range map[string]string{
		"Owner":        "coder",
		"Requested by": "master",
		"Started":      startClock(created, shellNow),
		"Age":          "1h",
	} {
		if got, ok := inspectorField(m, label); !ok || got != want {
			t.Errorf("%s: %q (shown %v), want %q", label, got, ok, want)
		}
	}
}

// reviewer-codex r1 (dnolg0yy8bbl): Started is the request record's At,
// its creation, never its acceptance: a request created 4h ago and accepted
// 3h ago started 4h ago.
func TestInspectorStartedIsTheRequestRecordsTime(t *testing.T) {
	pinLocal(t)
	created, accepted := shellNow.Add(-4*time.Hour), shellNow.Add(-3*time.Hour)
	m, _ := boardShell(t, 160, 45, func(s *snapshot) {
		s.board["four-three"] = bus.BoardEntry{Owner: "coder", State: "accepted", Updated: accepted.Unix(),
			Request: &bus.RequestInfo{ID: msID(created), From: "architect", Target: "coder", CreatedAt: created.UnixMilli(), AcceptedAt: accepted.UnixMilli()}}
	})
	if !m.selectCardKey("task:four-three") {
		t.Fatal("no four-three card")
	}
	if got, ok := inspectorField(m, "Started"); !ok || got != startClock(created, shellNow) {
		t.Errorf("Started: %q (shown %v), want %q, the creation (not %q, the acceptance)", got, ok, startClock(created, shellNow), startClock(accepted, shellNow))
	}
	if got, _ := inspectorField(m, "Requested by"); got != "architect" {
		t.Errorf("Requested by: %q, want architect", got)
	}
}

// A field with no source draws no line (board-v3-plan §7 B2, B§1.7 "only
// display actual available information"): a card with no request record
// has no "Requested by" and no "Started", even with another record that
// has a sender (an ask from master on it); a request not yet accepted has
// both, read from its record.
func TestInspectorFieldWithNoSourceDrawsNoLine(t *testing.T) {
	pinLocal(t)
	m, _ := boardShell(t, 160, 45, func(s *snapshot) {
		s.board["loose-end"] = bus.BoardEntry{Owner: "docs", State: "blocked", Updated: shellNow.Add(-5 * time.Minute).Unix()}
		s.asks = append(s.asks, bus.Ask{ID: "a7", From: "master", Title: "keep it?", State: "open", Task: "loose-end", Questions: []bus.AskQuestionState{{}}})
	})
	if !m.selectCardKey("task:loose-end") {
		t.Fatal("no loose-end card")
	}
	if r, _ := m.nowRowByKey("task:loose-end"); !slices.ContainsFunc(r.Records, func(rec nowRecord) bool { return rec.From != "" }) ||
		slices.ContainsFunc(r.Records, func(rec nowRecord) bool { return rec.Kind == "request" }) {
		t.Fatalf("fixture: want a record with a sender and no request record: %+v", r.Records)
	}
	if got, ok := inspectorField(m, "Owner"); !ok || got != "docs" {
		t.Errorf("Owner: %q (shown %v), want docs", got, ok)
	}
	for _, label := range []string{"Requested by", "Started"} {
		if got, ok := inspectorField(m, label); ok {
			t.Errorf("an untracked card shows %s: %q", label, got)
		}
	}
	if !m.selectCardKey("task:quota-fix") { // requested, blocked, never accepted
		t.Fatal("no quota-fix card")
	}
	if got, ok := inspectorField(m, "Requested by"); !ok || got != "master" {
		t.Errorf("Requested by: %q (shown %v), want master", got, ok)
	}
	if got, ok := inspectorField(m, "Started"); !ok || got != startClock(shellNow.Add(-40*time.Minute), shellNow) {
		t.Errorf("a request never accepted: Started %q (shown %v), want its record's time", got, ok)
	}
}

// A pane too short for the drawer's least lines (drawerMax): the keys stay
// in the box (What to do, on top since board-plan-chat-r3 §1.2) and the cut
// is said, nothing drawn past the box.
func TestInspectorShortPaneKeepsTheKeys(t *testing.T) {
	pinLocal(t)
	huge := strings.Repeat("a long report line that goes on; ", 200)
	m := drawerShell(t, 120, 24, func(s *snapshot) { s.cmdHistory = append(s.cmdHistory, threadReply(time.Minute, huge)) })
	inside := len(m.boardV.pane) - 3 // the title, the top and the bottom border
	d := drawerText(m)
	if inside >= drawerMax+6 || len(d) > inside {
		t.Fatalf("fixture: %d rows inside the box, %d drawer lines: want a pane shorter than the drawer", inside, len(d))
	}
	all := strings.Join(d, "\n")
	if !strings.Contains(todoOf(d), "v page") || !strings.Contains(all, "more lines: v reads them") { // the keys in What to do, on top (board-plan-chat-r3 §1.2)
		t.Fatalf("the keys are not last, or the cut is not said:\n%s", all)
	}
}
