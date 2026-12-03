package bus

import "testing"

// busmon-three-tabs §4.1, §4.2: an escalation carries the agent it is about
// in its additive field agent (FencedEscalation), never in ref; a parsed cmd
// entry keeps it, so a reader joins it to that agent's task without reading
// the text. Another cmd has none.
func TestParseEntryKeepsTheEscalationAgent(t *testing.T) {
	e := ParseEntry("p:cmd", "5-0", map[string]string{"from": "dispatch", "target": "master", "type": CmdEscalation, "ref": "", "command": "coder unread 40m", "agent": "coder"})
	if e.Agent != "coder" || e.Target != "master" || e.Type != CmdEscalation {
		t.Fatalf("escalation: agent %q target %q type %q", e.Agent, e.Target, e.Type)
	}
	if d := ParseEntry("p:cmd", "6-0", map[string]string{"from": "master", "target": "coder", "type": CmdDirective, "command": "go"}); d.Agent != "" {
		t.Fatalf("a directive's agent %q", d.Agent)
	}
}
