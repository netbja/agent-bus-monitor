package rolecfg

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// demoBins is the agentbus a demo rules file allows.
var demoBins = []string{"/home/charlie/.local/bin/agentbus"}

// The file's exact text for a project (codex-auto-approve §6; onboarding-
// hardening §8.2 items 1 and 2). codex execpolicy is not run in the suite (no
// Codex in CI): the file's match / not_match lines are the test Codex runs
// when it loads it, and a contradicting example makes Codex refuse the file.
func TestCodexRulesText(t *testing.T) {
	want, err := os.ReadFile(filepath.Join("testdata", "codex-rules-demo.rules"))
	if err != nil {
		t.Fatal(err)
	}
	if got := CodexRulesText("demo", demoBins, []string{"reviewer-codex"}); got != string(want) {
		t.Errorf("text:\n%s\nwant:\n%s", got, want)
	}
}

// Two rules roles: each has its own five rules, pinned to its name; the read
// verbs, which name no author, come once.
func TestCodexRulesTextTwoRoles(t *testing.T) {
	text := CodexRulesText("demo", demoBins, []string{"reviewer-codex", "swapper"})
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
	want := CodexRulesText("demo", demoBins, []string{"reviewer-codex"})

	path, err := WriteCodexRules(getenv, "demo", demoBins, []string{"reviewer-codex"})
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
	if _, err := WriteCodexRules(getenv, "demo", demoBins, []string{"reviewer-codex"}); err != nil {
		t.Fatal(err)
	}
	check("second")
	// A symlink in its place: replaced, its target untouched.
	other := filepath.Join(home, "elsewhere")
	must(t, os.WriteFile(other, []byte("mine\n"), 0o644))
	must(t, os.Remove(path))
	must(t, os.Symlink(other, path))
	if _, err := WriteCodexRules(getenv, "demo", demoBins, []string{"reviewer-codex"}); err != nil {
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
	path, err = WriteCodexRules(getenv, "demo", demoBins, []string{"reviewer-codex"})
	if err != nil || path != filepath.Join(home, ".codex", "rules", "agentbus-demo.rules") {
		t.Fatalf("%s %v", path, err)
	}
	if fi, err := os.Stat(filepath.Dir(path)); err != nil || fi.Mode().Perm() != 0o700 {
		t.Errorf("rules folder: %v %v", fi.Mode(), err)
	}
	// Neither: an error, nothing written.
	if _, err := WriteCodexRules(func(string) string { return "" }, "demo", demoBins, []string{"reviewer-codex"}); err == nil {
		t.Error("no home: written")
	}
	// No role, or a name that is not one: nothing written.
	if _, err := WriteCodexRules(getenv, "demo", demoBins, nil); err == nil {
		t.Error("no role: written")
	}
	if _, err := WriteCodexRules(getenv, "demo", demoBins, []string{`x", "--host`}); err == nil {
		t.Error("an invalid role: written")
	}
	if _, err := WriteCodexRules(getenv, "../x", demoBins, []string{"reviewer-codex"}); err == nil {
		t.Error("an invalid project: written")
	}
	// An agentbus path that is not absolute, clean, plain and agentbus's:
	// nothing written (security on onboarding-4, S1).
	for _, bins := range [][]string{nil, {"agentbus"}, {"bin/agentbus"}, {"/usr/bin/sh"}, {"/a/../agentbus"},
		{`/a"b/agentbus`}, {`/a\b/agentbus`}, {"/a\nb/agentbus"}, {"/a\x00b/agentbus"}, {"/a\xffb/agentbus"}, {"/a/agentbus2"},
		{demoBins[0], "agentbus"}} {
		must(t, os.Remove(path))
		if _, err := WriteCodexRules(getenv, "demo", bins, []string{"reviewer-codex"}); err == nil {
			t.Errorf("%q: written", bins)
		}
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Errorf("%q: a file is there: %v", bins, err)
		}
		must(t, os.WriteFile(path, nil, 0o600))
	}
}

// The rules allow only the declared agentbus when Codex resolves host
// executables (security on onboarding-4, S1): another absolute path matches
// no rule, the declared one and a bare agentbus do. Run only where codex is
// installed; it also proves Codex loads the file (no contradicting example).
func TestCodexRulesPinTheBinary(t *testing.T) {
	if _, err := exec.LookPath("codex"); err != nil {
		t.Skip("codex not installed")
	}
	rules := filepath.Join(t.TempDir(), "agentbus-demo.rules")
	must(t, os.WriteFile(rules, []byte(CodexRulesText("demo", demoBins, []string{"reviewer-codex"})), 0o600))
	for bin, allowed := range map[string]bool{demoBins[0]: true, "agentbus": true, "/tmp/x/agentbus": false, "/home/charlie/go/bin/agentbus": false} {
		out, err := exec.Command("codex", "execpolicy", "check", "--rules", rules, "--resolve-host-executables", bin, "--project", "demo", "gate", "reviewer-codex").CombinedOutput()
		if err != nil {
			t.Fatalf("%s: %v %s", bin, err, out)
		}
		if got := strings.Contains(string(out), `"decision":"allow"`); got != allowed {
			t.Errorf("%s: allowed %v: %s", bin, got, out)
		}
	}
}

// The launch of a Codex profile with reviewer_rules = "on" writes the file
// and names it; without the option, or in a dry run, it writes nothing; a
// file it cannot write is a warning, and the role starts (asking, as today).
func TestLaunchWritesTheCodexRules(t *testing.T) {
	f := newLaunchFixture(t)
	path := filepath.Join(f.root, ".codex", "rules", "agentbus-demo.rules")
	on := f.config("codex", "", "", "[profiles.main.options]\nsandbox = \"read-only\"\nreviewer_rules = \"on\"")
	_, errOut, err := f.launch(on, "coder", "AGENTBUS_BIN="+demoBins[0])
	if err != nil {
		t.Fatalf("%v %s", err, errOut)
	}
	if b, err := os.ReadFile(path); err != nil || string(b) != CodexRulesText("demo", demoBins, []string{"coder"}) {
		t.Fatalf("file: %q %v", b, err)
	}
	if !strings.Contains(errOut, "notice: coder's bus calls run with no prompt through "+path) {
		t.Errorf("no notice naming the file: %s", errOut)
	}
	// The agentbus a launch allows is its own, as given and resolved.
	real := filepath.Join(f.root, "real", "agentbus")
	must(t, os.MkdirAll(filepath.Dir(real), 0o700))
	must(t, os.WriteFile(real, nil, 0o700))
	link := filepath.Join(f.root, "bin", "agentbus")
	must(t, os.MkdirAll(filepath.Dir(link), 0o700))
	must(t, os.Symlink(real, link))
	if _, errOut, err := f.launch(on, "coder", "AGENTBUS_BIN="+link); err != nil || strings.Contains(errOut, "warning") {
		t.Fatalf("%v %s", err, errOut)
	}
	rr, _ := filepath.EvalSymlinks(real)
	if b, _ := os.ReadFile(path); string(b) != CodexRulesText("demo", []string{link, rr}, []string{"coder"}) {
		t.Fatalf("a linked agentbus (%s, %s): %s", link, rr, b)
	}
	// A relative AGENTBUS_BIN pins nothing: no file, a warning, the role starts.
	must(t, os.Remove(path))
	if _, errOut, err := f.launch(on, "coder", "AGENTBUS_BIN=agentbus"); err != nil || !strings.Contains(errOut, "warning: the Codex rules file was not written") {
		t.Fatalf("relative: %v %s", err, errOut)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("relative: written: %v", err)
	}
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
	_, errOut, err = f.launch(on, "coder", "CODEX_HOME="+blocker, "AGENTBUS_BIN="+demoBins[0])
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

// A role that reaches a reviewer_rules profile only as a fallback (concierge
// on codex-review) is no rules role: the project's file never names it, its
// launch there writes no file and keeps its client's own approval, and the
// launch says so (concierge-rules-exclude).
func TestFallbackGetsNoCodexRules(t *testing.T) {
	f := newLaunchFixture(t)
	path := filepath.Join(f.root, ".codex", "rules", "agentbus-demo.rules")
	m := f.config("claude-code", "[profiles.cx]\nclient = \"codex\"\nprovider = \"openai\"\nmodel = \"test-model\"\n[profiles.cx.options]\nsandbox = \"read-only\"\nreviewer_rules = \"on\"", "[roles.rev]\nprofile = \"cx\"\ntier = \"pop\"\n[roles.fb]\ntier = \"pop\"\nfallback_profiles = [\"cx\"]\n", "")
	for _, r := range []string{"rev", "fb"} {
		must(t, os.WriteFile(filepath.Join(f.root, r+".md"), []byte("ROLE\n"), 0o644))
	}
	if got := m.RulesRoles(); !slices.Equal(got, []string{"rev"}) || m.IsRulesRole("fb") {
		t.Fatalf("rules roles %v", got)
	}
	_, errOut, err := f.launchProfile(m, "fb", "cx", "AGENTBUS_BIN="+demoBins[0])
	if err != nil || f.execed == nil {
		t.Fatalf("%v %s", err, errOut)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("a fallback launch wrote the rules file: %v", err)
	}
	if !strings.Contains(errOut, "notice: fb runs on cx as a fallback: no Codex rules file, its bus calls ask") {
		t.Errorf("no notice: %s", errOut)
	}
	if _, errOut, err := f.launch(m, "rev", "AGENTBUS_BIN="+demoBins[0]); err != nil {
		t.Fatalf("%v %s", err, errOut)
	}
	if b, err := os.ReadFile(path); err != nil || string(b) != CodexRulesText("demo", demoBins, []string{"rev"}) {
		t.Fatalf("file: %q %v", b, err)
	}
}

func (f *launchFixture) launchProfile(m *Manifest, role, profile string, extraEnv ...string) (string, string, error) {
	var out, errw bytes.Buffer
	f.execed = nil
	err := LaunchProfile(m, role, "demo", profile, append(append([]string{}, f.env...), extraEnv...), &out, &errw,
		func(argv0 string, argv, env []string) error {
			f.execed = append([]string{argv0}, argv...)
			return nil
		})
	return out.String(), errw.String(), err
}
