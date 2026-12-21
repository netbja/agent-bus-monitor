package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// claude-bp §7: agentbus doctor permissions lists each worktree's
// .claude/settings.local.json allows and each role's launch rules, flags the
// dangerous ones and those on a guardrail path, a gated Claude role launched
// without auto mode, proposes the sandbox, reads only those files, changes
// nothing; --prune prints the jq line for the person.

type permWorld struct {
	dirs  []string
	files error // the repository's file list: unreadable when set
	read  []string
	roles []permRole
	guard error
}

func newPermWorld(t *testing.T) *permWorld {
	t.Helper()
	w := &permWorld{}
	a, b := t.TempDir(), t.TempDir()
	for dir, body := range map[string]string{
		a: `{"permissions":{"allow":["Bash(go test *)","Bash(git push *)","Edit(.claude/**)","Bash(agentbus deliver *)"],"deny":["Bash(rm -rf *)"]}}`,
		b: `{"permissions":{"allow":["Bash(gh pr merge:*)","Read(**)"]}}`,
	} {
		if err := os.MkdirAll(filepath.Join(dir, ".claude"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, ".claude", "settings.local.json"), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		// Secrets beside it: never opened.
		if err := os.WriteFile(filepath.Join(dir, ".env"), []byte("TOKEN=x"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, ".claude", ".env"), []byte("TOKEN=x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	c := t.TempDir() // a worktree with no settings file: nothing to say
	w.dirs = []string{a, b, c}
	w.roles = []permRole{
		{Name: "coder", Client: "claude-code", Profile: "opus", Permission: "auto", Gated: true, Allow: []string{"Bash(agentbus deliver *)", "Bash(go vet *)"}},
		// A role that delivers (delivers = true, decision 2026-11-02): its own
		// deliver allow is not flagged, a broader agentbus allow still is.
		{Name: "master", Client: "claude-code", Profile: "opus", Permission: "auto", Gated: true, Delivers: true, Allow: []string{"Bash(agentbus deliver *)", "Bash(agentbus *)"}},
		{Name: "foureyes", Client: "claude-code", Profile: "opus", Permission: "acceptEdits", Gated: true},
		{Name: "docs", Client: "claude-code", Profile: "opus", Permission: "acceptEdits"},
		{Name: "sentinel", Client: "claude-code", Profile: "haiku", Permission: "auto"},
		{Name: "architect", Client: "claude-code", Profile: "sonnet", Permission: "auto", Sandbox: true}, // proposed nowhere
		{Name: "reviewer-codex", Client: "codex", Profile: "codex", Allow: nil},
	}
	return w
}

func (w *permWorld) deps() permDeps {
	return permDeps{
		Worktrees: func(context.Context) ([]string, error) { return w.dirs, nil },
		ReadFile: func(path string) ([]byte, error) {
			w.read = append(w.read, path)
			return os.ReadFile(path)
		},
		Guardrails: func(context.Context) ([]string, error) {
			if w.guard != nil {
				return nil, w.guard
			}
			return []string{".agentbus/**", ".claude/**", "scripts/check.sh", "REVIEW.md"}, nil
		},
		Roles: func() ([]permRole, error) { return w.roles, nil },
		Files: func(context.Context) ([]string, error) {
			if w.files != nil {
				return nil, w.files
			}
			return []string{"README.md", "src/main.go", "REVIEW.md", "scripts/check.sh"}, nil
		},
	}
}

func runPerm(t *testing.T, d permDeps, args ...string) (string, string, int) {
	t.Helper()
	var out, errw bytes.Buffer
	code := runDoctorPermissions(context.Background(), d, args, &out, &errw)
	return out.String(), errw.String(), code
}

func TestDoctorPermissionsFlags(t *testing.T) {
	w := newPermWorld(t)
	out, errw, code := runPerm(t, w.deps())
	if code != 1 {
		t.Fatalf("exit %d, want 1 (flags found): %s %s", code, out, errw)
	}
	a := filepath.Join(w.dirs[0], ".claude", "settings.local.json")
	b := filepath.Join(w.dirs[1], ".claude", "settings.local.json")
	for _, want := range []string{
		a + `: allow "Bash(git push *)": covers git push`,
		a + `: allow "Edit(.claude/**)": a guardrail path (.claude/**, REVIEW.md)`, // .claude/REVIEW.md
		b + `: allow "Bash(gh pr merge:*)": covers gh pr merge`,
		`role coder (launch tool_rules): allow "Bash(agentbus deliver *)": covers agentbus deliver`,
		`role master (launch tool_rules): allow "Bash(agentbus *)": covers agentbus promote`,
		a + `: allow "Bash(agentbus deliver *)": covers agentbus deliver`, // a saved rule: flagged whoever saved it
		`role foureyes: gated, launched with permission "acceptEdits", not auto`,
		`proposal: sandbox = true in the Claude profiles opus, haiku (roles.toml [profiles.<p>.options]): ` +
			"Bash runs in Claude Code's sandbox, never outside it",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
	// Benign rules, denies, a non-gated role's mode and a Codex role: never flagged.
	for _, not := range []string{`role master (launch tool_rules): allow "Bash(agentbus deliver *)"`, "go test", "go vet", "Read(**)", "rm -rf", "role docs", "reviewer-codex", "jq"} {
		if strings.Contains(out, not) {
			t.Errorf("output has %q:\n%s", not, out)
		}
	}
	if n := strings.Count(out, "✗ "); n != 7 {
		t.Errorf("%d flags, want exactly 7:\n%s", n, out)
	}
	if n := strings.Count(out, "proposal: "); n != 1 {
		t.Errorf("%d proposals, want 1 (one per project):\n%s", n, out)
	}
}

// It reads the settings files only: never a .env, never anything else; and
// it writes nothing (the files are unchanged).
func TestDoctorPermissionsReadsOnlyTheSettingsFiles(t *testing.T) {
	w := newPermWorld(t)
	before, _ := os.ReadFile(filepath.Join(w.dirs[0], ".claude", "settings.local.json"))
	runPerm(t, w.deps(), "--prune")
	if len(w.read) != 3 {
		t.Fatalf("read %q, want the 3 worktrees' settings paths", w.read)
	}
	for _, p := range w.read {
		if filepath.Base(p) != "settings.local.json" || filepath.Base(filepath.Dir(p)) != ".claude" {
			t.Fatalf("read %q", p)
		}
	}
	after, _ := os.ReadFile(filepath.Join(w.dirs[0], ".claude", "settings.local.json"))
	if !bytes.Equal(before, after) {
		t.Fatal("--prune changed the file")
	}
}

func TestDoctorPermissionsPrunePrintsJq(t *testing.T) {
	w := newPermWorld(t)
	out, _, _ := runPerm(t, w.deps(), "--prune")
	a := filepath.Join(w.dirs[0], ".claude", "settings.local.json")
	want := `jq '.permissions.allow -= ["Bash(git push *)"]' '` + a + `' > '` + a + `.new' && mv '` + a + `.new' '` + a + `'`
	if !strings.Contains(out, want) {
		t.Fatalf("output lacks %q:\n%s", want, out)
	}
	if n := strings.Count(out, "jq '"); n != 4 {
		t.Fatalf("%d jq lines, want 4 (one per flagged settings rule, none for launch rules):\n%s", n, out)
	}
	if _, _, code := runPerm(t, w.deps(), "--bogus"); code != 2 {
		t.Fatalf("a bad flag: exit %d", code)
	}
}

func TestDoctorPermissionsCleanSaysSo(t *testing.T) {
	w := newPermWorld(t)
	w.dirs = w.dirs[2:]
	w.roles = []permRole{{Name: "coder", Client: "claude-code", Profile: "opus", Permission: "auto", Gated: true, Sandbox: true}}
	out, _, code := runPerm(t, w.deps())
	if code != 0 || !strings.Contains(out, "no dangerous allow") {
		t.Fatalf("exit %d:\n%s", code, out)
	}
}

// A file it cannot read, or that is not JSON, is unknown: said, exit 1,
// never clean. A guardrail list it cannot read falls back to the floor,
// said.
func TestDoctorPermissionsFailsClosed(t *testing.T) {
	w := newPermWorld(t)
	if err := os.WriteFile(filepath.Join(w.dirs[1], ".claude", "settings.local.json"), []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	w.dirs = w.dirs[1:]
	w.roles = nil
	out, _, code := runPerm(t, w.deps())
	if code != 1 || !strings.Contains(out, "? "+filepath.Join(w.dirs[0], ".claude", "settings.local.json")+": not readable as JSON") {
		t.Fatalf("exit %d:\n%s", code, out)
	}
	w2 := newPermWorld(t)
	w2.guard = errors.New("no base")
	out, _, code = runPerm(t, w2.deps())
	if code != 1 || !strings.Contains(out, "guardrail list unreadable (no base): the floor only") || !strings.Contains(out, `"Edit(.claude/**)": a guardrail path`) {
		t.Fatalf("guard fallback: exit %d:\n%s", code, out)
	}
	// A settings path that exists but cannot be read (a directory): unknown.
	wd := newPermWorld(t)
	dir := filepath.Join(wd.dirs[2], ".claude", "settings.local.json")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	wd.dirs, wd.roles = wd.dirs[2:], nil
	out, _, code = runPerm(t, wd.deps())
	if code != 1 || !strings.Contains(out, "? "+dir+": unreadable") {
		t.Fatalf("a directory: exit %d:\n%s", code, out)
	}
	// The guardrail list unreadable with nothing flagged: still exit 1.
	wg := newPermWorld(t)
	wg.dirs, wg.roles, wg.guard = wg.dirs[2:], nil, errors.New("no base")
	if out, _, code = runPerm(t, wg.deps()); code != 1 || strings.Contains(out, "no dangerous allow") {
		t.Fatalf("guard unreadable, nothing else: exit %d:\n%s", code, out)
	}
	// The repository's files unreadable: unknown, every path may be a directory.
	wf := newPermWorld(t)
	wf.dirs, wf.roles, wf.files = wf.dirs[2:], nil, errors.New("no base")
	if out, _, code = runPerm(t, wf.deps()); code != 1 || !strings.Contains(out, "? the repository's files at the base unreadable (no base)") {
		t.Fatalf("files unreadable: exit %d:\n%s", code, out)
	}
	w3 := newPermWorld(t)
	d := w3.deps()
	d.Worktrees = func(context.Context) ([]string, error) { return nil, errors.New("git broke") }
	if _, errw, code := runPerm(t, d); code != 1 || !strings.Contains(errw, "worktrees") {
		t.Fatalf("worktrees: exit %d %q", code, errw)
	}
	d = w3.deps()
	d.Roles = func() ([]permRole, error) { return nil, errors.New("roles.toml broke") }
	if _, errw, code := runPerm(t, d); code != 1 || !strings.Contains(errw, "roles") {
		t.Fatalf("roles: exit %d %q", code, errw)
	}
}

// The real roles reader maps the manifest: client, profile, permission,
// check_gate, sandbox, delivers and the launch allows, per role.
func TestDoctorPermissionsReadsTheManifest(t *testing.T) {
	path := filepath.Join(t.TempDir(), "roles.toml")
	body := "schema_version = 2\n[defaults]\nprofile = \"opus\"\n" +
		"[profiles.opus]\nclient = \"claude-code\"\nprovider = \"anthropic\"\nmodel = \"opus\"\noptions = { permission = \"auto\" }\n" +
		"[profiles.boxed]\nclient = \"claude-code\"\nprovider = \"anthropic\"\nmodel = \"sonnet\"\noptions = { permission = \"acceptEdits\", sandbox = true }\n" +
		"[roles.master]\ntier = \"boot\"\nskills = []\ndelivers = true\ncheck_gate = true\n[roles.master.tool_rules]\nallow = [\"Bash(agentbus deliver *)\"]\n" +
		"[roles.coder]\ntier = \"boot\"\nskills = []\nprofile = \"boxed\"\n"
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ROLES_TOML", path)
	t.Setenv("AGENTBUS_ROLES_TOML", "")
	roles, err := realPermDeps(t.TempDir(), "dev").Roles()
	if err != nil {
		t.Fatal(err)
	}
	if len(roles) != 2 {
		t.Fatalf("%+v", roles)
	}
	byName := map[string]permRole{}
	for _, r := range roles {
		byName[r.Name] = r
	}
	m, c := byName["master"], byName["coder"]
	if m.Client != "claude-code" || m.Profile != "opus" || m.Permission != "auto" || !m.Gated || !m.Delivers || m.Sandbox || !slices.Contains(m.Allow, "Bash(agentbus deliver *)") {
		t.Errorf("master %+v", m)
	}
	if c.Profile != "boxed" || c.Permission != "acceptEdits" || !c.Gated || c.Delivers || !c.Sandbox { // coder: gated by default (checkGateDefault)
		t.Errorf("coder %+v", c)
	}
}
