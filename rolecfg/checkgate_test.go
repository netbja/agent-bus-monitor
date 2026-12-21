package rolecfg

import (
	"slices"
	"strings"
	"testing"
)

// claude-bp §1.1: check_gate is a role's boolean; absent, it is on for the
// roles that write code (coder, coder2) and off for every other.
func TestCheckGateField(t *testing.T) {
	m, err := Load(repoPath(t, "roles.toml"))
	if err != nil {
		t.Fatal(err)
	}
	for role, want := range map[string]bool{"coder": true, "coder2": true, "master": false, "foureyes": false, "reviewer-codex": false, "docs": false, "architect": false} {
		if got := m.CheckGate(role); got != want {
			t.Errorf("%s: check_gate %v, want %v", role, got, want)
		}
	}
	head := "[roles.master]\nmodel = \"sonnet\"\npermission = \"acceptEdits\"\ntier = \"boot\"\n"
	if _, err := Load(writeConfig(t, head+"check_gate = \"yes\"\n")); err == nil || !strings.Contains(err.Error(), "check_gate must be true or false") {
		t.Errorf("a string check_gate: err %v", err)
	}
	m, err = Load(writeConfig(t, head+"check_gate = true\n[roles.coder]\nmodel = \"sonnet\"\npermission = \"acceptEdits\"\ntier = \"boot\"\ncheck_gate = false\n"))
	if err != nil {
		t.Fatal(err)
	}
	if !m.CheckGate("master") || m.CheckGate("coder") {
		t.Errorf("explicit values: master %v (want true), coder %v (want false)", m.CheckGate("master"), m.CheckGate("coder"))
	}
	if m.CheckGate("nobody") {
		t.Errorf("a name that is no role is gated")
	}
}

// §1.1, foureyes r3 F1: a gated Claude Code role's Stop runs `roles turn
// stop`; SessionStart and SubagentStop keep `turn end`. A role without the
// gate launches exactly as before.
func TestCheckGateStopHook(t *testing.T) {
	f := newLaunchFixture(t)
	for _, c := range []struct {
		name, roles string
		gated       bool
	}{
		{"coder, gated by default", "", true},
		{"coder with check_gate = false", "check_gate = false", false},
	} {
		t.Run(c.name, func(t *testing.T) {
			m := f.config("claude-code", "", c.roles, "")
			if _, e, err := f.launch(m, "coder"); err != nil {
				t.Fatal(err, e)
			}
			h := launchHooks(newEnv(f.env))
			settings := ""
			for i, a := range f.execed {
				if a == "--settings" {
					settings = f.execed[i+1]
				}
			}
			stop := strings.Replace(h.TurnEnd, "turn end", "turn stop", 1)
			if c.gated {
				if !strings.Contains(settings, `"Stop": [{"hooks": [{"type": "command", "command": "`+stop+`"}]}]`) {
					t.Fatalf("gated Stop is not turn stop:\n%s", settings)
				}
				for _, ev := range []string{"SessionStart", "SubagentStop"} {
					i := strings.Index(settings, `"`+ev+`"`)
					if i < 0 || strings.Contains(settings[i:min(len(settings), i+400)], "turn stop") {
						t.Errorf("%s runs turn stop (or is missing):\n%s", ev, settings)
					}
				}
				if strings.Count(settings, "turn stop") != 1 {
					t.Errorf("%d turn stop hooks, want 1", strings.Count(settings, "turn stop"))
				}
				return
			}
			want, err := settingsJSON(ToolRules{Deny: append(slices.Clone(CrossSessionDenies), claudePush()...)}, launchHooks(newEnv(f.env)), false)
			if err != nil {
				t.Fatal(err)
			}
			if settings != want || strings.Contains(settings, "turn stop") {
				t.Fatalf("an ungated launch changed:\n%s\nwant\n%s", settings, want)
			}
		})
	}
}
