package rolecfg

import (
	"strings"
	"testing"
)

// nsw-api-error: Claude Code runs StopFailure instead of Stop when an API
// error ends the turn (its output and exit code ignored), so a launch
// registers it to `roles turn end`, gated or not: never `turn stop`, whose
// check gate cannot block a turn already failed.
func TestClaudeLaunchEndsTheTurnOnStopFailure(t *testing.T) {
	f := newLaunchFixture(t)
	for _, c := range []struct{ name, roles string }{
		{"gated by default", ""},
		{"check_gate = false", "check_gate = false"},
	} {
		t.Run(c.name, func(t *testing.T) {
			f.execed = nil
			m := f.config("claude-code", "", c.roles, "")
			if _, e, err := f.launch(m, "coder"); err != nil {
				t.Fatal(err, e)
			}
			settings := ""
			for i, a := range f.execed {
				if a == "--settings" {
					settings = f.execed[i+1]
				}
			}
			h := launchHooks(newEnv(f.env))
			want := `"StopFailure": [{"hooks": [{"type": "command", "command": "` + h.TurnEnd + `"}]}]`
			if strings.Count(settings, `"StopFailure"`) != 1 || !strings.Contains(settings, want) {
				t.Fatalf("StopFailure is not one turn end hook:\n%s", settings)
			}
		})
	}
}
