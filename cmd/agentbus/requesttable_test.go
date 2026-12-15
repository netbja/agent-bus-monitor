package main

import (
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
)

// The bare request list is one line per open request (context-economy §9.1):
// task, target, state, age, and the thread every boot step reads the body
// from; the caller's own first; delivery and its deadline only when they
// ask something of the reader (skills/agent-bus/references/subscribe-json.md).
func TestRequestTable(t *testing.T) {
	now := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
	ms := func(d time.Duration) int64 { return now.Add(-d).UnixMilli() }
	reqs := map[string]bus.BoardEntry{
		"old-other": {State: "accepted", Request: &bus.RequestInfo{From: "master", Target: "foureyes", Thread: "1797000000000-0", CreatedAt: ms(3 * time.Hour)}},
		"mine":      {State: "requested", Request: &bus.RequestInfo{From: "master", Target: "coder", Thread: "1797000000001-0", CreatedAt: ms(5 * time.Minute), Delivery: "queued", ExpiresAt: now.Add(10 * time.Minute).UnixMilli()}},
		"dup":       {State: "requested", Request: &bus.RequestInfo{From: "coder2", Target: "security", Thread: "1797000000002-0", CreatedAt: ms(time.Hour), DuplicatePossible: true}},
	}
	got := requestTable(reqs, "coder", now)
	lines := strings.Split(strings.TrimRight(got, "\n"), "\n")
	if len(lines) != 4 || !strings.HasPrefix(lines[0], "TASK") {
		t.Fatalf("want a header and 3 lines:\n%s", got)
	}
	for i, want := range []string{"mine", "old-other", "dup"} { // the caller's first, then the oldest
		if !strings.HasPrefix(lines[i+1], want+" ") {
			t.Errorf("line %d: %q, want %s first", i+1, lines[i+1], want)
		}
	}
	for _, want := range []string{"coder", "requested", "5m", "thread=1797000000001-0", "from=master", "delivery=queued", "expires in 10m"} {
		if !strings.Contains(lines[1], want) {
			t.Errorf("the caller's line %q lacks %q", lines[1], want)
		}
	}
	if !strings.Contains(lines[2], "foureyes") || !strings.Contains(lines[2], "3h") || strings.Contains(lines[2], "delivery=") {
		t.Errorf("an accepted request %q", lines[2])
	}
	if !strings.Contains(lines[3], "duplicate-possible") {
		t.Errorf("a possible duplicate %q", lines[3])
	}
	if strings.Contains(got, "{") {
		t.Errorf("no JSON in the default:\n%s", got)
	}
	if requestTable(nil, "coder", now) != "no open request\n" {
		t.Errorf("empty: %q", requestTable(nil, "coder", now))
	}
}
