package agentcaller

import (
	"context"
	"os"
	"testing"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/dispatch"
	"github.com/netbja/agent-bus-monitor/internal/bustest"
)

// AncestorIn keeps the project of the registered ancestor, which Connect
// needs to select a reviewer's user only in its own project
// (reviewer-acl-cli 3a, security); AncestorOrNone keeps the name alone.
func TestAncestorInKeepsTheProject(t *testing.T) {
	b, _ := bustest.Open(t) // sets REDIS_URL to the disposable broker
	chain := dispatch.Ancestors(os.Getpid())
	if len(chain) == 0 {
		t.Skip("no process ancestry on this host")
	}
	parent := chain[0]
	if _, err := b.Status(context.Background(), "coder", "working", "", bus.AgentIdent{PID: parent.PID, PIDStart: parent.Start}); err != nil {
		t.Fatal(err)
	}
	t.Setenv("AGENT_BUS_AGENT", "")
	if got, err := AncestorIn(context.Background()); err != nil || got != b.Project()+"/coder" {
		t.Errorf("AncestorIn = %q, %v", got, err)
	}
	if got, err := AncestorOrNone(context.Background()); err != nil || got != "coder" {
		t.Errorf("AncestorOrNone = %q, %v", got, err)
	}
}
