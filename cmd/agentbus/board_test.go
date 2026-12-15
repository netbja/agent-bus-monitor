package main

import (
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
)

func TestBoardTable(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	m := map[string]bus.BoardEntry{
		"task-20": {Owner: "foureyes", State: "review", Branch: "foureyes/task-20", Updated: now.Add(-3 * time.Minute).Unix()},
		"task-21": {Owner: "coder", State: "working", Branch: "coder/task-21", Updated: now.Add(-30 * time.Second).Unix()},
	}
	out := boardTable(m, now)
	for _, want := range []string{"TASK", "OWNER", "STATE", "BRANCH", "AGE",
		"task-20", "foureyes", "review", "foureyes/task-20", "3m ago", "task-21", "30s ago"} {
		if !strings.Contains(out, want) {
			t.Fatalf("board table missing %q:\n%s", want, out)
		}
	}
	// Newest activity first: task-21 (30s) sorts above task-20 (3m).
	if strings.Index(out, "task-21") > strings.Index(out, "task-20") {
		t.Fatalf("rows not sorted newest-first:\n%s", out)
	}
}

func TestBoardTableEmpty(t *testing.T) {
	if out := boardTable(map[string]bus.BoardEntry{}, time.Now()); !strings.Contains(out, "empty") {
		t.Fatalf("empty board should say so, got %q", out)
	}
}

// status-summary §4.3: the board shows an own request's reason.
func TestBoardTableOwn(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	out := boardTable(map[string]bus.BoardEntry{
		"t1": {Owner: "coder", State: "requested", Updated: now.Unix(), Request: &bus.RequestInfo{Provenance: "own", Reason: "flaky test"}},
		"t2": {Owner: "coder", State: "requested", Updated: now.Unix(), Request: &bus.RequestInfo{Provenance: "ref:1-0"}},
	}, now)
	if !strings.Contains(out, "own: flaky test") || strings.Count(out, "own:") != 1 {
		t.Fatalf("%s", out)
	}
}

// The default board (context-economy §9.1): the rows not done, and the
// caller's own done rows of the last 24 hours; the rest counted, behind --all.
func TestBoardShown(t *testing.T) {
	now := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
	at := func(d time.Duration) int64 { return now.Add(-d).Unix() }
	m := map[string]bus.BoardEntry{
		"open":         {Owner: "foureyes", State: "accepted", Updated: at(40 * 24 * time.Hour)},
		"mine-recent":  {Owner: "coder", State: "done", Updated: at(2 * time.Hour)},
		"mine-old":     {Owner: "coder", State: "done", Updated: at(25 * time.Hour)},
		"other-recent": {Owner: "coder2", State: "done", Updated: at(time.Hour)},
		"mine-future":  {Owner: "coder", State: "done", Updated: at(-48 * time.Hour)}, // a clock ahead: outside [now-24h, now] (reviewer-codex)
	}
	shown, hidden := boardShown(m, "coder", now)
	if len(shown) != 2 || shown["open"].Owner == "" || shown["mine-recent"].Owner == "" || hidden != 3 {
		t.Errorf("shown %v, hidden %d", shown, hidden)
	}
	if out := boardText(m, "coder", now, false); !strings.Contains(out, "3 done row(s) not shown (--all)") || strings.Contains(out, "mine-old") {
		t.Errorf("the default:\n%s", out)
	}
	if out := boardText(m, "coder", now, true); !strings.Contains(out, "mine-old") || !strings.Contains(out, "other-recent") || strings.Contains(out, "not shown") {
		t.Errorf("--all:\n%s", out)
	}
}
