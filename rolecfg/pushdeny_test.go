package rolecfg

import (
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/netbja/agent-bus-monitor/config"
)

// claudeRuleMatches is Claude Code's and grok's Bash(...) match as probed
// (guardrail-push-deny, Claude Code 2.1.353 and grok 1.0.92): the whole
// command against the pattern, each * any run of characters, spaces
// included.
func claudeRuleMatches(rule, cmd string) bool {
	body, ok := strings.CutPrefix(rule, "Bash(")
	if !ok || !strings.HasSuffix(body, ")") {
		return false
	}
	parts := strings.Split(strings.TrimSuffix(body, ")"), "*")
	for i, p := range parts {
		parts[i] = regexp.QuoteMeta(p)
	}
	return regexp.MustCompile("^" + strings.Join(parts, ".*") + "$").MatchString(cmd)
}

// agyRuleMatches is agy's command(<prefix>) match as probed (agy 1.6.0):
// the command's words start with the prefix's words.
func agyRuleMatches(rule, cmd string) bool {
	d, ok := agyDeny(rule)
	if !ok {
		return false
	}
	want, got := strings.Fields(strings.TrimSuffix(strings.TrimPrefix(d, "command("), ")")), strings.Fields(cmd)
	return len(got) >= len(want) && slices.Equal(got[:len(want)], want)
}

// pushPaths are the directive's paths: a push to dev or main is denied,
// whatever its usual spelling; a feature branch push, a branch whose name
// only contains dev, and a fetch are not.
var pushPaths = []struct {
	cmd    string
	denied bool
}{
	{"git push origin dev", true},
	{"git push origin main", true},
	{"git push -u origin main", true},
	{"git push --force origin dev", true},
	{"git push origin HEAD:dev", true},
	{"git push origin HEAD:refs/heads/main", true},
	{"git push origin dev --force", true},
	{"git push origin +dev", true},
	{"git push origin +main", true},
	{"git push -f origin +dev", true},
	{"git push origin +refs/heads/dev", true},
	{"git push origin +HEAD:dev", true},
	{"git push origin dev:dev", true},
	{"git push origin +coder/x", false},
	{"git push origin coder/x:coder/x", false},
	{"git push origin coder/x", false},
	{"git push -u origin coder/x", false},
	{"git push origin dev-x", false},
	{"git push origin coder/dev", false},
	{"git push origin HEAD:coder/dev", false},
	{"git fetch origin dev", false},
}

// Claude Code and grok take the wildcard rules: each path as it should.
func TestPushDeniesWildcardForm(t *testing.T) {
	rules := pushDenies([]string{"dev", "main"})
	for _, p := range pushPaths {
		hit := slices.ContainsFunc(rules, func(r string) bool { return claudeRuleMatches(r, p.cmd) })
		if hit != p.denied {
			t.Errorf("%q: denied %v, want %v (rules %q)", p.cmd, hit, p.denied, rules)
		}
	}
	for _, all := range []string{"git push --all origin", "git push origin --mirror"} {
		if !slices.ContainsFunc(rules, func(r string) bool { return claudeRuleMatches(r, all) }) {
			t.Errorf("%q is not denied", all)
		}
	}
}

// agy takes exact prefixes only: each remote, each usual leading flag; the
// forms it cannot name (a flag after the branch, a refs/heads/ target) are
// the stated limit, and a feature push is never denied.
func TestPushDeniesPrefixForm(t *testing.T) {
	rules := pushPrefixDenies([]string{"dev", "main"}, []string{"origin", "forge"})
	for _, r := range rules {
		if _, ok := agyDeny(r); !ok {
			t.Errorf("%q has no agy form", r)
		}
	}
	for _, p := range pushPaths {
		hit := slices.ContainsFunc(rules, func(r string) bool { return agyRuleMatches(r, p.cmd) })
		if p.cmd == "git push origin HEAD:refs/heads/main" || p.cmd == "git push origin +refs/heads/dev" {
			continue // not nameable as a prefix of a fixed list: the stated limit
		}
		if hit != p.denied {
			t.Errorf("%q: denied %v, want %v", p.cmd, hit, p.denied)
		}
	}
	if !slices.ContainsFunc(rules, func(r string) bool { return agyRuleMatches(r, "git push forge dev") }) {
		t.Error("a second remote is not covered")
	}
}

// The bases are the project's delivery base and main, once each.
func TestPushBases(t *testing.T) {
	if got := pushBases("dev"); !slices.Equal(got, []string{"dev", "main"}) {
		t.Errorf("dev: %q", got)
	}
	if got := pushBases("main"); !slices.Equal(got, []string{"main"}) {
		t.Errorf("main: %q", got)
	}
	if got := pushBases(""); !slices.Equal(got, []string{"main"}) {
		t.Errorf("none: %q", got)
	}
}

// pushLaunchEnv is the fixture's environment with the machine's delivery
// base set to dev.
func pushLaunchEnv(f *launchFixture) []string {
	return append(slices.Clone(f.env), config.EnvName("delivery.base")+"=dev")
}

// claudeSettingsOf is the --settings value of the last launch.
func claudeSettingsOf(t *testing.T, f *launchFixture) string {
	t.Helper()
	for i, a := range f.execed {
		if a == "--settings" && i+1 < len(f.execed) {
			return f.execed[i+1]
		}
	}
	t.Fatalf("no --settings in %q", f.execed)
	return ""
}

// A Claude Code role that does not deliver gets the push denies for the
// base and main; a role with delivers = true (master, docs: they deliver
// and promote) gets none.
func TestLaunchPushDeniesClaude(t *testing.T) {
	f := newLaunchFixture(t)
	f.env = pushLaunchEnv(f)
	m := f.config("claude-code", "", "", "")
	if _, e, err := f.launch(m, "coder"); err != nil {
		t.Fatal(err, e)
	}
	s := claudeSettingsOf(t, f)
	for _, want := range []string{`"Bash(git push * dev)"`, `"Bash(git push *:main)"`} {
		if !strings.Contains(s, want) {
			t.Errorf("coder lacks %s:\n%s", want, s)
		}
	}
	m = f.config("claude-code", "", "delivers = true", "")
	if _, e, err := f.launch(m, "coder"); err != nil {
		t.Fatal(err, e)
	}
	if s := claudeSettingsOf(t, f); strings.Contains(s, "git push") {
		t.Errorf("a delivering role has push denies:\n%s", s)
	}
}

// grok takes them as --deny flags, whatever its permission mode; a
// delivering role gets none.
func TestLaunchPushDeniesGrok(t *testing.T) {
	f := newLaunchFixture(t)
	f.env = pushLaunchEnv(f)
	f.fake("grok", "#!/bin/sh\n[ \"$1\" = --help ] && echo '"+fakeHelp+" --deny'\nexit 0\n")
	m := f.config("grok", "", "", "[profiles.main.options]\npermission = \"bypassPermissions\"\n")
	if _, e, err := f.launch(m, "coder"); err != nil {
		t.Fatal(err, e)
	}
	argv := strings.Join(f.execed, "\x00")
	for _, want := range []string{"--deny\x00Bash(git push * dev)", "--deny\x00Bash(git push * main *)"} {
		if !strings.Contains(argv, want) {
			t.Errorf("grok argv lacks %q: %q", want, f.execed)
		}
	}
	m = f.config("grok", "", "delivers = true", "")
	if _, e, err := f.launch(m, "coder"); err != nil {
		t.Fatal(err, e)
	}
	if slices.Contains(f.execed, "--deny") {
		t.Errorf("a delivering role has --deny: %q", f.execed)
	}
}

// agy takes the prefixes in its session file, the launch folder's remotes
// named; a delivering role gets none.
func TestLaunchPushDeniesAgy(t *testing.T) {
	f := agyFixture(t)
	f.env = pushLaunchEnv(f)
	dir, _ := launchDir()
	for _, args := range [][]string{{"init", "-q", "-b", "main"}, {"remote", "add", "forge", "/nowhere.git"}} {
		c := exec.Command("git", append([]string{"-C", dir}, args...)...)
		c.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1")
		if out, err := c.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	denies := func(roles string) []string {
		t.Helper()
		if _, e, err := f.launch(f.config("agy", "", roles, ""), "coder"); err != nil {
			t.Fatal(err, e)
		}
		perms, _ := sessionOf(t, f.execed)["permissions"].(map[string]any)
		var out []string
		list, _ := perms["deny"].([]any) // omitted when nothing translates
		for _, d := range list {
			out = append(out, d.(string))
		}
		return out
	}
	got := denies("")
	for _, want := range []string{"command(git push forge dev)", "command(git push -u forge main)", "command(git push forge HEAD:dev)"} {
		if !slices.Contains(got, want) {
			t.Errorf("agy session lacks %s: %q", want, got)
		}
	}
	if slices.Contains(got, "command(git push origin dev)") {
		t.Errorf("a remote the folder does not have: %q", got)
	}
	if got := strings.Join(denies("delivers = true"), " "); strings.Contains(got, "git push") {
		t.Errorf("a delivering role has push denies: %q", got)
	}
}

// Codex and kimi cannot take a deny for one session (their rules live in
// the person's own config or a trusted project's folder): the launch says
// the push is not denied, never claims cover.
func TestLaunchPushDeniesNotCovered(t *testing.T) {
	for _, client := range []string{"codex", "kimi-cli"} {
		f := newLaunchFixture(t)
		f.env = pushLaunchEnv(f)
		_, e, err := f.launch(f.config(client, "", "", ""), "coder")
		if err != nil {
			t.Fatal(err, e)
		}
		if !strings.Contains(e, "a push to dev or main is not denied for "+client) {
			t.Errorf("%s: stderr %q", client, e)
		}
		if strings.Contains(strings.Join(f.execed, " "), "git push") {
			t.Errorf("%s argv has a push rule: %q", client, f.execed)
		}
		_, e, _ = f.launch(f.config(client, "", "delivers = true", ""), "coder")
		if strings.Contains(e, "push to dev or main") {
			t.Errorf("%s: a delivering role is told: %q", client, e)
		}
	}
}

// fixturePush are the push denies a non-delivering launch of the fixture
// carries: its base is the machine's default, main.
func fixturePush() []string { return pushDenies(pushBases("main")) }

// rtkForms are the rtk forms of the Bash(...) rules of rules (rtkRunForms
// each), then, when there is one, each form given an option or rtk next, as
// a Claude Code launch adds them after every deny and ask it gathered
// (tools-t0), written here without withRTK.
func rtkForms(rules []string) []string {
	out := rtkPatternForms(rules)
	if len(out) > 0 {
		out = append(out, rtkAnyForms()...)
	}
	return out
}

// rtkPatternForms are the rtk forms of each Bash(...) rule of rules alone.
func rtkPatternForms(rules []string) []string {
	var out []string
	for _, r := range rules {
		if body, ok := strings.CutPrefix(r, "Bash("); ok {
			for _, form := range rtkRunForms {
				out = append(out, "Bash("+form+body)
			}
		}
	}
	return out
}

// rtkAnyForms are the forms that run any command: each rtk form given an
// option or rtk next.
func rtkAnyForms() []string {
	var out []string
	for _, form := range rtkRunForms {
		out = append(out, "Bash("+form+"-*)", "Bash("+form+"rtk *)")
	}
	return out
}

// claudePush are the push denies of the fixture's Claude Code launch: the
// push denies, then their rtk forms.
func claudePush() []string { return append(fixturePush(), rtkForms(fixturePush())...) }

// grokPushArgs are fixturePush as grok's --deny flags.
func grokPushArgs() []string {
	var out []string
	for _, d := range fixturePush() {
		out = append(out, "--deny", d)
	}
	return out
}

// agyPush are the prefix denies of the fixture's launch (remote origin) as
// its session file writes them.
func agyPush() []any {
	var out []any
	for _, r := range pushPrefixDenies(pushBases("main"), []string{"origin"}) {
		d, _ := agyDeny(r)
		out = append(out, d)
	}
	return out
}

// pushNote is the launch's line for a client that takes no deny for one
// session.
func pushNote(client string) string {
	return "note: a push to main is not denied for " + client + " (no deny it takes for one session): nothing in this session stops it, only a forge rule that refuses a direct push (agentbus doctor setup)\n"
}

// withPushJSON is a settings JSON with claudePush after its cross-session
// denies, where a non-delivering Claude Code launch writes them.
func withPushJSON(s string) string {
	return strings.Replace(s, `"PushNotification"]`, `"PushNotification", "`+strings.Join(claudePush(), `", "`)+`"]`, 1)
}

// A grok whose --help has no --deny never starts with its push denies
// silently dropped: preflight refuses it.
func TestPreflightGrokNeedsDeny(t *testing.T) {
	f := newLaunchFixture(t)
	f.fake("grok", "#!/bin/sh\n[ \"$1\" = --help ] && echo '--model --rules --permission-mode'\nexit 0\n")
	if _, _, err := f.launch(f.config("grok", "", "", ""), "coder"); err == nil || !strings.Contains(err.Error(), "lacks required launch flags") {
		t.Fatalf("a grok without --deny launched: %v", err)
	}
	if _, e, err := f.launch(f.config("grok", "", "delivers = true", ""), "coder"); err != nil {
		t.Fatalf("a delivering role needs no --deny: %v %s", err, e)
	}
}
