package main

import (
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
)

// A waiting agent's page gives its last report whole, near the top, as its
// report and not as a decision of the person's (false-waiting).
func TestWaitingAgentDetailShowsItsLastReport(t *testing.T) {
	now := time.Now()
	a := &agentState{state: "waiting", message: "DCA act 4 approved: opening date... see my last report", stateAt: now.Add(-time.Minute)}
	feed := []feedLine{
		{ev: bus.Event{Kind: "report", Agent: "master", Message: "older"}, at: now.Add(-time.Hour)},
		{ev: bus.Event{Kind: "report", Agent: "coder", Message: "not master's"}, at: now.Add(-30 * time.Minute)},
		{ev: bus.Event{Kind: "report", Agent: "master", Message: "preview", Full: "Decision needed:\n1. opening date T\n2. budget cap"}, at: now.Add(-2 * time.Minute)},
	}
	_, lines := agentDetail("master", a, true, nil, feed, now)
	body := plainOf(lines)
	status := strings.Index(body, "Status message")
	need := strings.Index(body, "Last report")
	if status < 0 || need < status || !strings.Contains(body, "1. opening date T") || !strings.Contains(body, "Reply: i (to @master, its first lines quoted)") || strings.Contains(body, "needs from you") {
		t.Fatalf("body:\n%s", body)
	}
	section := body[need:]
	section = section[:strings.Index(section, "\n\n")]
	if strings.Contains(section, "older") || strings.Contains(section, "not master's") {
		t.Fatalf("the wrong report was shown:\n%s", section)
	}
	a.state = "working"
	if _, lines = agentDetail("master", a, true, nil, feed, now); !strings.Contains(plainOf(lines), "Last report") || strings.Contains(plainOf(lines), "Reply:") {
		t.Fatalf("a working agent's detail:\n%s", plainOf(lines))
	}
}
