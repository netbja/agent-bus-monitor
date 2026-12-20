package rolecfg

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

// rtkDeniedBy reports whether a rule of rules denies cmd as Claude Code
// matches it (claudeRuleMatches).
func rtkDeniedBy(rules []string, cmd string) bool {
	for _, r := range rules {
		if claudeRuleMatches(r, cmd) {
			return true
		}
	}
	return false
}

// tools-t0 (tools-token-study §4.1): rtk's hook rewrites a Bash command to
// "rtk <command>" before Claude Code matches its rules, so each role's deny
// must also deny the rewritten form. One case per denying role of this
// repository's manifest, on the rules the launch starts from.
func TestRTKDeniesEachRole(t *testing.T) {
	m, err := Load(repoPath(t, "roles.toml"))
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		role string
		cmds []string
	}{
		{"security", []string{"git push origin coder/x", "git commit -m x", "curl https://example.com", "wget https://example.com"}},
		{"concierge", []string{"git push origin coder/x", "git commit -m x"}},
		{"infra", []string{"ansible-vault view secrets.yml"}},
	} {
		r, err := m.LaunchRules(c.role)
		if err != nil {
			t.Fatal(err)
		}
		got := rtkDenies(r.Deny)
		for _, cmd := range c.cmds {
			if !rtkDeniedBy(r.Deny, cmd) {
				t.Fatalf("%s: the manifest no longer denies %q: the case is stale", c.role, cmd)
			}
			if !rtkDeniedBy(got, "rtk "+cmd) {
				t.Errorf("%s: rtk %s is not denied", c.role, cmd)
			}
			if !rtkDeniedBy(got, cmd) {
				t.Errorf("%s: %s is no longer denied", c.role, cmd)
			}
		}
	}
}

// Every role that does not deliver: its push to the base and main, rewritten.
func TestRTKDeniesPush(t *testing.T) {
	got := rtkDenies(pushDenies(pushBases("dev")))
	for _, p := range pushPaths {
		if d := rtkDeniedBy(got, "rtk "+p.cmd); d != p.denied {
			t.Errorf("rtk %s: denied %v, want %v", p.cmd, d, p.denied)
		}
	}
}

// Derived from the list, not a list of words: every Bash(...) deny, whatever
// its command, is doubled once; a deny of another tool, a bare Bash and an
// rtk form already there are not; the input keeps its order, then the
// doubles; applying it twice changes nothing.
func TestRTKDeniesDerived(t *testing.T) {
	in := []string{"Edit", "Read(**/.env)", "Bash", "Bash(zzfrob *)", "Bash(rtk git status)", "Bash(git push*)", "Bash(rtk git push*)"}
	got := rtkDenies(slices.Clone(in))
	want := append(slices.Clone(in), "Bash(rtk zzfrob *)")
	if !slices.Equal(got, want) {
		t.Fatalf("rtkDenies(%q) = %q, want %q", in, got, want)
	}
	if again := rtkDenies(slices.Clone(got)); !slices.Equal(again, got) {
		t.Errorf("not idempotent: %q", again)
	}
	if got := rtkDenies(nil); len(got) != 0 {
		t.Errorf("nil: %q", got)
	}
}

// A Claude Code launch carries the doubles of every deny it gathered, the
// role's own and the push denies built at launch; its allow list gains no
// rtk rule. grok, agy, Codex and kimi have no rtk hook: unchanged.
func TestLaunchRTKDenies(t *testing.T) {
	f := newLaunchFixture(t)
	f.env = pushLaunchEnv(f)
	roles := "[roles.coder.tool_rules]\nallow = [\"Bash(git status)\"]\ndeny = [\"Bash(curl*)\"]\n"
	if _, e, err := f.launch(f.config("claude-code", "", roles, ""), "coder"); err != nil {
		t.Fatal(err, e)
	}
	var s struct {
		Permissions struct{ Allow, Deny []string }
	}
	if err := json.Unmarshal([]byte(claudeSettingsOf(t, f)), &s); err != nil {
		t.Fatal(err)
	}
	for _, cmd := range []string{"rtk curl https://example.com", "rtk git push origin dev", "rtk git push origin HEAD:main"} {
		if !rtkDeniedBy(s.Permissions.Deny, cmd) {
			t.Errorf("claude launch does not deny %q", cmd)
		}
	}
	for _, a := range s.Permissions.Allow {
		if strings.Contains(a, "rtk") {
			t.Errorf("an rtk allow: %q", s.Permissions.Allow)
		}
	}
	f.fake("grok", "#!/bin/sh\n[ \"$1\" = --help ] && echo '"+fakeHelp+" --deny'\nexit 0\n")
	for _, client := range []string{"grok", "codex", "kimi-cli"} {
		if _, e, err := f.launch(f.config(client, "", roles, ""), "coder"); err != nil {
			t.Fatal(client, err, e)
		}
		if argv := strings.Join(f.execed, " "); strings.Contains(argv, "rtk") {
			t.Errorf("%s argv has an rtk rule: %q", client, f.execed)
		}
	}
	a := agyFixture(t)
	a.env = pushLaunchEnv(a)
	if _, e, err := a.launch(a.config("agy", "", roles, ""), "coder"); err != nil {
		t.Fatal(err, e)
	}
	if b, _ := json.Marshal(sessionOf(t, a.execed)); strings.Contains(string(b), "rtk") {
		t.Errorf("agy session has an rtk rule: %s", b)
	}
}
