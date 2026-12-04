package main

import (
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
)

var boardNow = time.Date(2026, 10, 10, 18, 30, 0, 0, time.UTC)

// spec §3.5: a board state's colour, the word always shown too (Now's
// state word, the task page).
func TestBoardStateRole(t *testing.T) {
	roles := map[string]Role{"working": RoleOK, "requested": RoleAttention, "accepted": RoleAccent,
		"blocked": RoleError, "done": RoleDone, "weird": RoleMuted}
	for s, r := range roles {
		if got := boardStateRole(s); got != r {
			t.Errorf("state %s role %v, want %v", s, got, r)
		}
	}
}

// request-lost-body (foureyes): a request closed unaccepted (its body lost
// to retention, or expired) reads "closed … body missing", never plain done:
// nothing was delivered. Now's row says it too (TestNowSectionPrecedence).
func TestClosedUnacceptedRequestNextAction(t *testing.T) {
	m := map[string]bus.BoardEntry{"lost": {Owner: "coder", State: "done", Updated: boardNow.Unix(),
		Request: &bus.RequestInfo{ID: "1-0", Target: "coder", RespondedAt: boardNow.UnixMilli(), ResponseID: "2-0", ClosedUnaccepted: "body missing"}}}
	reqs := boardRequests(m)
	if text, _ := nextAction(reqs[0], boardNow); !strings.Contains(text, "closed unaccepted: body missing") || !strings.Contains(text, "nothing delivered") {
		t.Fatalf("next action: %q", text)
	}
}
