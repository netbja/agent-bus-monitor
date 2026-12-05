package rolecfg

import (
	"strings"
	"testing"
)

// Every Claude Code launch denies the tools that reach past the team: other
// sessions of the machine, cloud agents, the account's phones (Timon
// evaluation §1.4). Nothing records such a message and no gate sees it, so
// no roles.toml can drop the deny: it holds with no tool_rules at all. Bare
// names: the probe on Claude Code 2.1.337 showed a bare name in
// permissions.deny keeps a deferred tool from loading at all.
func TestLaunchDeniesCrossSessionTools(t *testing.T) {
	f := newLaunchFixture(t)
	m := f.config("claude-code", "", "", "")
	if _, _, err := f.launch(m, "coder"); err != nil {
		t.Fatal(err)
	}
	args := strings.Join(f.execed, " ")
	for _, tool := range []string{"ListAgents", "SendMessage", "RemoteTrigger", "PushNotification", "SendToProject", "SendToProjectContext"} {
		if !strings.Contains(args, `"`+tool+`"`) {
			t.Errorf("launch lacks the deny of %s: %s", tool, args)
		}
	}
	// AskUserQuestion stays: the person may still talk in a pane (§1.4).
	if strings.Contains(args, `"AskUserQuestion"`) {
		t.Errorf("AskUserQuestion denied: %s", args)
	}
	// A Codex launch carries no Claude tool rule, and says nothing about it.
	_, errw, err := f.launch(f.config("codex", "", "", ""), "coder")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(strings.Join(f.execed, " "), "SendMessage") || strings.Contains(errw, "tool_rules not applied") {
		t.Errorf("codex: %q %s", f.execed, errw)
	}
}
