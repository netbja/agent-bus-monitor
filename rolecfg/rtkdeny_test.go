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

// rtkRunForms are the forms rtk runs a command in, written here without
// rtkRunners: the hook's rewrite (rtk <command>) and the passthrough runners
// it leaves as they are (security review S1, r2).
var rtkRunForms = []string{"rtk ", "rtk bypass ", "rtk proxy ", "rtk run ", "rtk err ", "rtk summary ", "rtk test "}

// tools-t0 (tools-token-study §4.1): rtk's hook rewrites a Bash command to
// "rtk <command>" before Claude Code matches its rules, and rtk's runners
// (rtk bypass <command>...) run one unchanged, so each role's deny and ask
// must also match those forms (an ask that stops matching lets the command
// run unasked). One case per denying or asking role of this repository's
// manifest, on the rules the launch starts from.
func TestRTKRulesEachRole(t *testing.T) {
	m, err := Load(repoPath(t, "roles.toml"))
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		role       string
		deny, asks []string
	}{
		{"security", []string{"git push origin coder/x", "git commit -m x", "curl https://example.com", "wget https://example.com"}, nil},
		{"concierge", []string{"git push origin coder/x", "git commit -m x"}, nil},
		{"infra", []string{"ansible-vault view secrets.yml"}, []string{"ansible-playbook site.yml", "ansible-playbook --check site.yml"}},
	} {
		r, err := m.LaunchRules(c.role)
		if err != nil {
			t.Fatal(err)
		}
		for _, l := range []struct {
			kind  string
			rules []string
			cmds  []string
		}{{"deny", r.Deny, c.deny}, {"ask", r.Ask, c.asks}} {
			got := withRTK(l.rules)
			for _, cmd := range l.cmds {
				if !rtkDeniedBy(l.rules, cmd) {
					t.Fatalf("%s: the manifest's %s no longer matches %q: the case is stale", c.role, l.kind, cmd)
				}
				for _, form := range rtkRunForms {
					if !rtkDeniedBy(got, form+cmd) {
						t.Errorf("%s: %s does not match %s%s", c.role, l.kind, form, cmd)
					}
				}
				if !rtkDeniedBy(got, cmd) {
					t.Errorf("%s: %s no longer matches %s", c.role, l.kind, cmd)
				}
			}
		}
	}
}

// Every role that does not deliver: its push to the base and main, in each
// form rtk runs it.
func TestRTKDeniesPush(t *testing.T) {
	got := withRTK(pushDenies(pushBases("dev")))
	for _, p := range pushPaths {
		for _, form := range rtkRunForms {
			if d := rtkDeniedBy(got, form+p.cmd); d != p.denied {
				t.Errorf("%s%s: denied %v, want %v", form, p.cmd, d, p.denied)
			}
		}
	}
}

// Derived from the list, not a list of words: every Bash(...) rule, whatever
// its command, gets its rtk forms once; a rule of another tool, a bare Bash
// and a pattern already starting with rtk do not; a form already there is
// not repeated; the input keeps its order, then the forms; applying it
// twice changes nothing.
func TestRTKDeniesDerived(t *testing.T) {
	in := []string{"Edit", "Read(**/.env)", "Bash", "Bash(zzfrob *)", "Bash(rtk git status)", "Bash(git push*)", "Bash(rtk git push*)"}
	got := withRTK(slices.Clone(in))
	want := append(slices.Clone(in),
		"Bash(rtk zzfrob *)", "Bash(rtk bypass zzfrob *)", "Bash(rtk proxy zzfrob *)", "Bash(rtk run zzfrob *)",
		"Bash(rtk err zzfrob *)", "Bash(rtk summary zzfrob *)", "Bash(rtk test zzfrob *)",
		"Bash(rtk bypass git push*)", "Bash(rtk proxy git push*)", "Bash(rtk run git push*)",
		"Bash(rtk err git push*)", "Bash(rtk summary git push*)", "Bash(rtk test git push*)")
	if !slices.Equal(got, want) {
		t.Fatalf("withRTK(%q) = %q, want %q", in, got, want)
	}
	if again := withRTK(slices.Clone(got)); !slices.Equal(again, got) {
		t.Errorf("not idempotent: %q", again)
	}
	if got := withRTK(nil); len(got) != 0 {
		t.Errorf("nil: %q", got)
	}
}

// A Claude Code launch carries the rtk forms of every deny it gathered (the
// role's own and the push denies built at launch) and of every ask; its
// allow list is left single, no rtk rule in it (rtk bypass git status
// stays unallowed). grok, agy, Codex and kimi have no rtk hook: unchanged.
func TestLaunchRTKDenies(t *testing.T) {
	f := newLaunchFixture(t)
	f.env = pushLaunchEnv(f)
	roles := "[roles.coder.tool_rules]\nallow = [\"Bash(git status)\"]\nask = [\"Bash(git reset*)\"]\ndeny = [\"Bash(curl*)\"]\n"
	if _, e, err := f.launch(f.config("claude-code", "", roles, ""), "coder"); err != nil {
		t.Fatal(err, e)
	}
	var s struct {
		Permissions struct{ Allow, Ask, Deny []string }
	}
	if err := json.Unmarshal([]byte(claudeSettingsOf(t, f)), &s); err != nil {
		t.Fatal(err)
	}
	for _, cmd := range []string{"rtk curl https://example.com", "rtk git push origin dev", "rtk git push origin HEAD:main",
		"rtk bypass git push origin dev", "rtk run curl https://example.com", "rtk proxy git push origin HEAD:main"} {
		if !rtkDeniedBy(s.Permissions.Deny, cmd) {
			t.Errorf("claude launch does not deny %q", cmd)
		}
	}
	if !rtkDeniedBy(s.Permissions.Ask, "rtk git reset --hard") || !rtkDeniedBy(s.Permissions.Ask, "rtk test git reset --hard") || !rtkDeniedBy(s.Permissions.Ask, "git reset --hard") {
		t.Errorf("claude launch ask %q lacks git reset or its rtk form", s.Permissions.Ask)
	}
	if !slices.Contains(s.Permissions.Allow, "Bash(git status)") || rtkDeniedBy(s.Permissions.Allow, "rtk git status") || rtkDeniedBy(s.Permissions.Allow, "rtk bypass git status") {
		t.Errorf("the allow is not left single: %q", s.Permissions.Allow)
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
