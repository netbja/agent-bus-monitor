package rolecfg

import (
	"strings"
	"testing"

	"github.com/netbja/agent-bus-monitor/termhost"
)

// context-economy §8.1 (security's S5): for every role whose rules hold a
// drain, the command the wake line names runs without a prompt, as the
// launch gives the rules; the drain without --brief stays allowed for one
// release.
func TestWakeLineDrainIsAllowed(t *testing.T) {
	m, err := Load(repoPath(t, "roles.toml"))
	if err != nil {
		t.Fatal(err)
	}
	const project = "agent-bus-monitor"
	checked := 0
	for _, role := range m.RoleNames() {
		p := project
		if role == "concierge" { // the concierge's own project (roles/concierge.md)
			p = "concierge"
		}
		r, err := m.ProjectLaunchRules(role, p)
		if err != nil {
			continue
		}
		drain := false
		for _, a := range r.Allow {
			drain = drain || strings.Contains(a, "subscribe --drain")
		}
		if !drain {
			continue
		}
		checked++
		l, err := termhost.WakeLine(p, role, 1, "a1b2c3")
		if err != nil {
			t.Fatal(err)
		}
		_, cmd, ok := strings.Cut(l.Text(), "Run: ")
		if !ok || !strings.Contains(cmd, "--drain --brief "+role) {
			t.Fatalf("the wake line names %q", cmd)
		}
		if got := clientDecide(r, cmd); got != "allow" {
			t.Errorf("%s: the wake line's %q: %s, want allow", role, cmd, got)
		}
		if role != "concierge" {
			if old := "agentbus --project " + p + " subscribe --drain " + role; clientDecide(r, old) != "allow" {
				t.Errorf("%s: the old drain %q is no longer allowed", role, old)
			}
		}
	}
	if checked < 2 { // security and concierge at least
		t.Fatalf("%d roles with a drain rule", checked)
	}
}
