package rolecfg

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The file's exact text for a project (codex-auto-approve §6; onboarding-
// hardening §8.2 items 1 and 2). codex execpolicy is not run in the suite (no
// Codex in CI): the file's match / not_match lines are the test Codex runs
// when it loads it, and a contradicting example makes Codex refuse the file.
func TestCodexRulesText(t *testing.T) {
	want, err := os.ReadFile(filepath.Join("testdata", "codex-rules-demo.rules"))
	if err != nil {
		t.Fatal(err)
	}
	if got := CodexRulesText("demo", []string{"reviewer-codex"}); got != string(want) {
		t.Errorf("text:\n%s\nwant:\n%s", got, want)
	}
}

// Two rules roles: each has its own five rules, pinned to its name; the read
// verbs, which name no author, come once.
func TestCodexRulesTextTwoRoles(t *testing.T) {
	text := CodexRulesText("demo", []string{"reviewer-codex", "swapper"})
	if n := strings.Count(text, "prefix_rule("); n != 11 {
		t.Fatalf("%d rules:\n%s", n, text)
	}
	for _, role := range []string{"reviewer-codex", "swapper"} {
		for _, pinned := range []string{
			`"verdict", "--as", "` + role + `"]`,
			`["report", "status"], "` + role + `"]`,
			`"subscribe", "--drain", "` + role + `"]`,
			`"subscribe", "--drain", "--brief", "` + role + `"]`,
			`"gate", "` + role + `"]`,
		} {
			if strings.Count(text, "pattern = [\"agentbus\", \"--project\", \"demo\", "+pinned) != 1 {
				t.Errorf("%s: no rule %s", role, pinned)
			}
		}
	}
	if strings.Count(text, `["reports", "thread"]]`) != 1 {
		t.Error("the read verbs are not one rule")
	}
}

// The file is $CODEX_HOME/rules/agentbus-<p>.rules (~/.codex without it),
// replaced whole and byte for byte at every write, mode 0600; a symlink in
// its place is replaced, never followed; default.rules is never touched.
func TestWriteCodexRules(t *testing.T) {
	home := t.TempDir()
	codex := filepath.Join(home, "codex-home")
	env := map[string]string{"HOME": home, "CODEX_HOME": codex}
	getenv := func(k string) string { return env[k] }
	rules := filepath.Join(codex, "rules")
	must(t, os.MkdirAll(rules, 0o700))
	def := filepath.Join(rules, "default.rules")
	must(t, os.WriteFile(def, []byte("prefix_rule(pattern = [\"agentbus\"], decision = \"allow\")\n"), 0o600))
	want := CodexRulesText("demo", []string{"reviewer-codex"})

	path, err := WriteCodexRules(getenv, "demo", []string{"reviewer-codex"})
	if err != nil || path != filepath.Join(rules, "agentbus-demo.rules") {
		t.Fatalf("%s %v", path, err)
	}
	check := func(step string) {
		t.Helper()
		b, err := os.ReadFile(path)
		if err != nil || string(b) != want {
			t.Fatalf("%s: %q %v", step, b, err)
		}
		fi, err := os.Lstat(path)
		if err != nil || !fi.Mode().IsRegular() || fi.Mode().Perm() != 0o600 {
			t.Fatalf("%s: mode %v %v", step, fi.Mode(), err)
		}
	}
	check("first")
	// Edited and opened up between two launches: the next write restores it.
	must(t, os.WriteFile(path, []byte("prefix_rule(pattern = [\"agentbus\"], decision = \"allow\")\n"), 0o644))
	must(t, os.Chmod(path, 0o644))
	if _, err := WriteCodexRules(getenv, "demo", []string{"reviewer-codex"}); err != nil {
		t.Fatal(err)
	}
	check("second")
	// A symlink in its place: replaced, its target untouched.
	other := filepath.Join(home, "elsewhere")
	must(t, os.WriteFile(other, []byte("mine\n"), 0o644))
	must(t, os.Remove(path))
	must(t, os.Symlink(other, path))
	if _, err := WriteCodexRules(getenv, "demo", []string{"reviewer-codex"}); err != nil {
		t.Fatal(err)
	}
	check("over a symlink")
	if b, _ := os.ReadFile(other); string(b) != "mine\n" {
		t.Errorf("the symlink's target was written: %q", b)
	}
	if b, _ := os.ReadFile(def); string(b) != "prefix_rule(pattern = [\"agentbus\"], decision = \"allow\")\n" {
		t.Errorf("default.rules changed: %q", b)
	}
	if left, _ := filepath.Glob(filepath.Join(rules, ".agentbus-*")); len(left) != 0 {
		t.Errorf("temporary files left: %v", left)
	}

	// No CODEX_HOME: ~/.codex, its rules folder made 0700.
	delete(env, "CODEX_HOME")
	path, err = WriteCodexRules(getenv, "demo", []string{"reviewer-codex"})
	if err != nil || path != filepath.Join(home, ".codex", "rules", "agentbus-demo.rules") {
		t.Fatalf("%s %v", path, err)
	}
	if fi, err := os.Stat(filepath.Dir(path)); err != nil || fi.Mode().Perm() != 0o700 {
		t.Errorf("rules folder: %v %v", fi.Mode(), err)
	}
	// Neither: an error, nothing written.
	if _, err := WriteCodexRules(func(string) string { return "" }, "demo", []string{"reviewer-codex"}); err == nil {
		t.Error("no home: written")
	}
	// No role, or a name that is not one: nothing written.
	if _, err := WriteCodexRules(getenv, "demo", nil); err == nil {
		t.Error("no role: written")
	}
	if _, err := WriteCodexRules(getenv, "demo", []string{`x", "--host`}); err == nil {
		t.Error("an invalid role: written")
	}
	if _, err := WriteCodexRules(getenv, "../x", []string{"reviewer-codex"}); err == nil {
		t.Error("an invalid project: written")
	}
}

// The launch of a Codex profile with reviewer_rules = "on" writes the file
// and names it; without the option, or in a dry run, it writes nothing; a
// file it cannot write is a warning, and the role starts (asking, as today).
func TestLaunchWritesTheCodexRules(t *testing.T) {
	f := newLaunchFixture(t)
	path := filepath.Join(f.root, ".codex", "rules", "agentbus-demo.rules")
	on := f.config("codex", "", "", "[profiles.main.options]\nsandbox = \"read-only\"\nreviewer_rules = \"on\"")
	_, errOut, err := f.launch(on, "coder")
	if err != nil {
		t.Fatalf("%v %s", err, errOut)
	}
	if b, err := os.ReadFile(path); err != nil || string(b) != CodexRulesText("demo", []string{"coder"}) {
		t.Fatalf("file: %q %v", b, err)
	}
	if !strings.Contains(errOut, "notice: coder's bus calls run with no prompt through "+path) {
		t.Errorf("no notice naming the file: %s", errOut)
	}
	must(t, os.Remove(path))
	if _, _, err := f.launch(on, "coder", "AGENT_LAUNCH_DRYRUN=1"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Errorf("a dry run wrote the file: %v", err)
	}
	for _, opts := range []string{"", "[profiles.main.options]\nreviewer_rules = \"off\""} {
		if _, _, err := f.launch(f.config("codex", "", "", opts), "coder"); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Errorf("%q: written: %v", opts, err)
		}
	}
	// CODEX_HOME is a file: no rules folder can be made; the role starts.
	blocker := filepath.Join(f.root, "not-a-dir")
	must(t, os.WriteFile(blocker, nil, 0o600))
	_, errOut, err = f.launch(on, "coder", "CODEX_HOME="+blocker)
	if err != nil || f.execed == nil {
		t.Fatalf("a failed write stopped the launch: %v", err)
	}
	if !strings.Contains(errOut, "warning: the Codex rules file was not written") || !strings.Contains(errOut, "coder's bus calls will ask") {
		t.Errorf("no warning: %s", errOut)
	}
}

// A rules role cannot be named like a gate sub-verb: `gate <role>` would
// then allow `gate close …` (onboarding-hardening §8.2 item 2).
func TestRulesRoleNamedCloseRefused(t *testing.T) {
	text := strings.Replace(reviewerRulesBase, "[roles.reviewer-codex]", "[roles.close]", 1)
	if _, err := loadManifestText(t, text); err == nil || !strings.Contains(err.Error(), `"close"`) {
		t.Fatalf("loaded: %v", err)
	}
	// A role named close on a profile without the option is not a rules role.
	text = strings.Replace(reviewerRulesBase, "[roles.plain-codex]", "[roles.close]", 1)
	if _, err := loadManifestText(t, text); err != nil {
		t.Fatalf("not a rules role: %v", err)
	}
}
