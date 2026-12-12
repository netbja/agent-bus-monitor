package rolecfg

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

// holder-drain-auto §3.1 D: every Claude Code launch closes the turn sources
// that need no terminal input, as defence in depth (no proof rests on it):
// Remote Control off and cross-session messages refused in --settings, and
// none of the flags that open another input (--channels, --input-format,
// --sdk-url), with or without tool rules.
func TestLaunchClosesOtherTurnSources(t *testing.T) {
	f := newLaunchFixture(t)
	for _, roles := range []string{"", popsRoles} {
		m := f.config("claude-code", "", roles, "")
		if _, e, err := f.launch(m, "coder"); err != nil {
			t.Fatal(err, e)
		}
		args := f.execed[1:]
		i := indexOf(args, "--settings")
		if i < 0 || i+1 >= len(args) {
			t.Fatalf("no --settings (rules %q): %q", roles, args)
		}
		var s map[string]any
		if err := json.Unmarshal([]byte(args[i+1]), &s); err != nil {
			t.Fatalf("--settings is not JSON (rules %q): %v", roles, err)
		}
		if s["disableRemoteControl"] != true {
			t.Errorf("rules %q: disableRemoteControl = %v, want true", roles, s["disableRemoteControl"])
		}
		if s["crossSessionInbound"] != "refuse" {
			t.Errorf("rules %q: crossSessionInbound = %v, want refuse", roles, s["crossSessionInbound"])
		}
		if s["hooks"] == nil {
			t.Errorf("rules %q: the hooks were lost", roles)
		}
		for _, a := range args {
			for _, flag := range []string{"--channels", "--input-format", "--sdk-url"} {
				if a == flag || strings.HasPrefix(a, flag+"=") {
					t.Errorf("rules %q: the launch passes %s: %q", roles, flag, args)
				}
			}
		}
		if slices.Contains(args, "--remote-control") {
			t.Errorf("rules %q: the launch opens Remote Control: %q", roles, args)
		}
	}
}
