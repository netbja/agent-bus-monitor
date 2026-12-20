package rolecfg

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

// holder-drain-auto §3.1 D: every Claude Code launch closes the turn sources
// that need no terminal input, as defence in depth (no proof rests on it):
// Remote Control off and cross-session messages refused in --settings,
// session crons off (CLAUDE_CODE_DISABLE_CRON=1, master's decision), and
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
		if v, ok := envOf(f.execEnv, "CLAUDE_CODE_DISABLE_CRON"); !ok || v != "1" {
			t.Errorf("rules %q: session crons not disabled: CLAUDE_CODE_DISABLE_CRON=%q (%v)", roles, v, ok)
		}
	}
	// The launch's value wins over one inherited from the launching shell.
	m := f.config("claude-code", "", "", "")
	if _, e, err := f.launch(m, "coder", "CLAUDE_CODE_DISABLE_CRON=0"); err != nil {
		t.Fatal(err, e)
	}
	if v, _ := envOf(f.execEnv, "CLAUDE_CODE_DISABLE_CRON"); v != "1" {
		t.Errorf("an inherited CLAUDE_CODE_DISABLE_CRON=0 kept: %q", v)
	}
}

// The cron switch is Claude Code's own: another client's launch gains no
// such variable.
func TestLaunchDisablesCronOnlyForClaude(t *testing.T) {
	f := newLaunchFixture(t)
	m := f.config("codex", "", "", "")
	if _, e, err := f.launch(m, "coder"); err != nil {
		t.Fatal(err, e)
	}
	if _, ok := envOf(f.execEnv, "CLAUDE_CODE_DISABLE_CRON"); ok {
		t.Fatal("a Codex launch sets CLAUDE_CODE_DISABLE_CRON")
	}
}
