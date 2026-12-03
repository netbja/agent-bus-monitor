package holder

import (
	"strings"
	"testing"

	"github.com/netbja/agent-bus-monitor/bus"
)

// concierge step 1 (spec §5.1): the concierge runs in its host project,
// concierge, alone. Another project's holder refuses to start it, and the
// host project's holder starts nothing else; neither launches anything.
func TestConciergeRunsOnlyInItsHostProject(t *testing.T) {
	launched := []string{}
	launch := func(s Start) (Command, error) {
		launched = append(launched, s.Role)
		return Command{Argv: []string{"/bin/sh", "-c", "exec sleep 60"}}, nil
	}
	_, sock := newTestHolderWith(t, func(c *Config) { c.Launch = launch })
	cl := dial(t, sock)
	if r, err := cl.Call(Start{Role: bus.ConciergeAgent, Cols: 80, Rows: 24}); err == nil || r.Term != nil || !strings.Contains(err.Error(), "host project") {
		t.Fatalf("the concierge in demo: %+v %v", r, err)
	}
	_, sock = newTestHolderWith(t, func(c *Config) { c.Project, c.Launch = bus.ConciergeProject, launch })
	cl = dial(t, sock)
	if r, err := cl.Call(Start{Role: "coder", Cols: 80, Rows: 24}); err == nil || r.Term != nil || !strings.Contains(err.Error(), "host project") {
		t.Fatalf("coder in the host project: %+v %v", r, err)
	}
	if len(launched) != 0 {
		t.Fatalf("launched %v before the refusal", launched)
	}
	if a := startRole(t, cl, bus.ConciergeAgent); a.Role != bus.ConciergeAgent || !a.Alive {
		t.Fatalf("the concierge in its host project: %+v", a)
	}
}
