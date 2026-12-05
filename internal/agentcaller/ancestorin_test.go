package agentcaller

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/dispatch"
	"github.com/netbja/agent-bus-monitor/internal/bustest"
)

// AncestorIn keeps the project of the registered ancestor, which Connect
// needs to select a reviewer's user only in its own project
// (reviewer-acl-cli 3a, security); AncestorOrNone keeps the name alone.
// The registered ancestor is this test process, and the check runs in a
// child (this binary again): never a process other packages' tests share.
func TestAncestorInKeepsTheProject(t *testing.T) {
	if os.Getenv("AGENTCALLER_ANCESTOR_CHILD") == "1" {
		t.Skip("the child's run")
	}
	b, _ := bustest.Open(t) // sets REDIS_URL to the disposable broker
	start, err := dispatch.ProcStart(os.Getpid())
	if err != nil {
		t.Skip("no process start time on this host")
	}
	if _, err := b.Status(context.Background(), "coder", "working", "", bus.AgentIdent{PID: os.Getpid(), PIDStart: start}); err != nil {
		t.Fatal(err)
	}
	c := exec.Command(os.Args[0], "-test.run", "^TestAncestorInChild$", "-test.count=1")
	c.Env = append(os.Environ(), "AGENTCALLER_ANCESTOR_CHILD=1", "AGENT_BUS_AGENT=")
	out, err := c.CombinedOutput()
	if err != nil {
		t.Fatalf("child: %v %s", err, out)
	}
	if want := "in=" + b.Project() + "/coder none=coder"; !strings.Contains(string(out), want) {
		t.Errorf("child said %q, want %q", out, want)
	}
}

func TestAncestorInChild(t *testing.T) {
	if os.Getenv("AGENTCALLER_ANCESTOR_CHILD") != "1" {
		t.Skip("run by TestAncestorInKeepsTheProject")
	}
	in, err1 := AncestorIn(context.Background())
	none, err2 := AncestorOrNone(context.Background())
	fmt.Printf("in=%s none=%s %v %v\n", in, none, err1, err2)
}
