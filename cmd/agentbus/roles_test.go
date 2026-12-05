package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/netbja/agent-bus-monitor/buildinfo"
	"github.com/netbja/agent-bus-monitor/rolecfg"
)

// rolesFixture writes a schema-2 manifest with a boot and a pop role and
// returns an environment pointing ROLES_TOML at it.
func rolesFixture(t *testing.T) (string, []string) {
	t.Helper()
	dir := t.TempDir()
	manifest := filepath.Join(dir, "roles.toml")
	body := "schema_version = 2\n[defaults]\nprofile = \"main\"\n[profiles.main]\nclient = \"codex\"\nprovider = \"openai\"\nmodel = \"m1\"\n" +
		"[profiles.main.options]\nsandbox = \"workspace-write\"\n" +
		"[roles.coder]\ntier = \"boot\"\nskills = [\"a\", \"b\"]\n[roles.architect]\ntier = \"pop\"\n[roles.master]\ntier = \"boot\"\n"
	if err := os.WriteFile(manifest, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return manifest, []string{"ROLES_TOML=" + manifest, "AGENTBUS_REPO=" + dir}
}

func roles(env []string, args ...string) (int, string, string) {
	var out, errw bytes.Buffer
	code := runRoles(args, env, &out, &errw)
	return code, out.String(), errw.String()
}

func TestRolesQueries(t *testing.T) {
	_, env := rolesFixture(t)
	if code, out, _ := roles(env, "tier", "boot"); code != 0 || out != "coder\nmaster\n" {
		t.Fatalf("tier boot = %d %q, want manifest order", code, out)
	}
	if code, _, _ := roles(env, "exists", "coder"); code != 0 {
		t.Fatalf("exists coder = %d", code)
	}
	if code, _, _ := roles(env, "exists", "nobody"); code != 3 {
		t.Fatalf("exists nobody = %d, want 3", code)
	}
	for field, want := range map[string]string{"model": "m1\n", "skills": "a\nb\n", "sandbox": "workspace-write\n", "tier": "boot\n", "fallback": ""} {
		if code, out, _ := roles(env, "field", "coder", field); code != 0 || out != want {
			t.Fatalf("field %s = %d %q, want %q", field, code, out, want)
		}
	}
	if code, _, _ := roles(env, "field", "nobody", "model"); code != 3 {
		t.Fatalf("field of a missing role = %d, want 3", code)
	}
	if code, _, _ := roles(env, "validate"); code != 0 {
		t.Fatalf("validate = %d", code)
	}
}

func TestRolesErrors(t *testing.T) {
	manifest, env := rolesFixture(t)
	if err := os.WriteFile(manifest, []byte("schema_version = 3\n[roles.x]\ntier = \"boot\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if code, _, errOut := roles(env, "validate"); code != 1 || errOut != "agent roles: unsupported schema_version (expected 1 or 2)\n" {
		t.Fatalf("validate = %d %q", code, errOut)
	}
	if code, _, errOut := roles(env, "bogus"); code != 1 || !strings.HasPrefix(errOut, "agent roles: ") {
		t.Fatalf("unknown action = %d %q", code, errOut)
	}
	if code, _, errOut := roles(env); code != 1 || errOut != "agent roles: expected action: launch, install, validate, exists, tier, field, template, check-toml\n" {
		t.Fatalf("no action = %d %q", code, errOut)
	}
}

func TestRolesLaunchResumeRoutesToClaudeLauncher(t *testing.T) {
	manifest, env := rolesFixture(t)
	repo := strings.TrimPrefix(env[1], "AGENTBUS_REPO=")
	if err := os.MkdirAll(filepath.Join(repo, "roles"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "roles", "coder.md"), []byte("coder prompt"), 0o644); err != nil {
		t.Fatal(err)
	}
	body := `schema_version = 2
[defaults]
profile = "main"
[profiles.main]
client = "claude-code"
provider = "anthropic"
model = "sonnet"
options = { permission = "bypassPermissions" }
[tool_rules]
deny = ["Read(**/.env)"]
[roles.coder]
tier = "boot"
`
	if err := os.WriteFile(manifest, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	env = append(env, "AGENT_LAUNCH_DRYRUN=1")
	code, out, errOut := roles(env, "launch", "coder", "demo", "--resume", "session-123")
	if code != 0 {
		t.Fatalf("launch resume = %d: %s", code, errOut)
	}
	for _, want := range []string{"claude --model sonnet --resume session-123", "--permission-mode bypassPermissions", "--settings", "Read(**/.env)"} {
		if !strings.Contains(out, want) {
			t.Fatalf("resume dry run lacks %q: %s", want, out)
		}
	}
	code, _, errOut = roles(env, "launch", "coder", "demo", "--resume")
	if code != 1 || !strings.Contains(errOut, "usage: agent-launch") {
		t.Fatalf("missing resume id = %d %q", code, errOut)
	}
	code, _, errOut = roles(env, "launch", "coder", "demo", "--resume", "")
	if code != 1 || !strings.Contains(errOut, "resume session id is required") {
		t.Fatalf("empty resume id = %d %q", code, errOut)
	}
}

func TestRolesTemplateAndCheckToml(t *testing.T) {
	manifest, env := rolesFixture(t)
	code, out, errOut := roles(env, "template", "demo", "/work dir", "/repo/scripts", "/repo", "1", "0")
	if code != 0 {
		t.Fatalf("template = %d %s", code, errOut)
	}
	for _, want := range []string{`name = "demo"`, `working_dir = "/work dir"`, `name = "coder"`, `name = "master"`, `"env ROLES_TOML=` + manifest, `name = "dispatch"`} {
		if !strings.Contains(out, want) {
			t.Fatalf("template lacks %s:\n%s", want, out)
		}
	}
	if strings.Contains(out, `name = "architect"`) || strings.Contains(out, `name = "missions"`) {
		t.Fatalf("template has a pop role or missions:\n%s", out)
	}
	tpl := filepath.Join(t.TempDir(), "t.toml")
	if err := os.WriteFile(tpl, []byte(out), 0o644); err != nil {
		t.Fatal(err)
	}
	if code, _, errOut := roles(env, "check-toml", tpl); code != 0 {
		t.Fatalf("check-toml of the template = %d %s", code, errOut)
	}
	if err := os.WriteFile(tpl, []byte("name = \n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if code, _, _ := roles(env, "check-toml", tpl); code != 1 {
		t.Fatalf("check-toml of broken TOML = %d, want 1", code)
	}
}

func TestRolesManifestDefaultsToRepo(t *testing.T) {
	manifest, _ := rolesFixture(t)
	env := []string{"AGENTBUS_REPO=" + filepath.Dir(manifest)}
	if code, out, errOut := roles(env, "tier", "pop"); code != 0 || out != "architect\n" {
		t.Fatalf("tier pop with <repo>/roles.toml = %d %q %s", code, out, errOut)
	}
}

// An installed agentbus (in ~/.local/bin, no roles.toml beside it) finds the
// manifest in the checkout setup.sh stamped, as up finds scripts/bootstrap:
// reload, swap and doctor run with no ROLES_TOML in a person's shell.
func TestManifestPathFollowsTheStampedRepo(t *testing.T) {
	manifest, _ := rolesFixture(t)
	old := buildinfo.Repo
	buildinfo.Repo = filepath.Dir(manifest)
	t.Cleanup(func() { buildinfo.Repo = old })
	got, err := manifestPath(nil)
	if err != nil || got != manifest {
		t.Fatalf("manifestPath with only buildinfo.Repo = %q, %v; want %q", got, err, manifest)
	}
	// An explicit AGENTBUS_REPO still wins, as in repoDir.
	other := t.TempDir()
	if got, _ := manifestPath([]string{"AGENTBUS_REPO=" + other}); got != filepath.Join(other, "roles.toml") {
		t.Fatalf("AGENTBUS_REPO lost to buildinfo.Repo: %q", got)
	}
	// A stamped checkout without roles.toml is skipped, not chosen.
	buildinfo.Repo = t.TempDir()
	if got, _ := manifestPath(nil); got == filepath.Join(buildinfo.Repo, "roles.toml") {
		t.Fatalf("a stamped repo with no roles.toml was chosen: %q", got)
	}
}

func TestRolesProjectsDirNeedsNoManifest(t *testing.T) {
	dir := t.TempDir()
	env := []string{"ROLES_TOML=" + filepath.Join(dir, "missing.toml"), "AGENTBUS_PROJECTS_DIR=" + filepath.Join(dir, "p")}
	code, out, errw := roles(env, "projects-dir")
	if code != 0 || out != filepath.Join(dir, "p")+"\n" {
		t.Fatalf("exit %d, out %q, err %q", code, out, errw)
	}
}

// roles template --roles <team> writes only that team; an invalid team is
// refused and nothing is printed (agentbus-start part 2).
func TestRolesTemplateTeam(t *testing.T) {
	_, env := rolesFixture(t)
	code, out, errOut := roles(env, "template", "demo", "/work", "/repo/scripts", "/repo", "0", "0", "--roles", "master")
	if code != 0 || strings.Contains(out, `name = "coder"`) || !strings.Contains(out, `name = "master"`) {
		t.Fatalf("template --roles master = %d %s\n%s", code, errOut, out)
	}
	code, out, errOut = roles(env, "template", "demo", "/work", "/repo/scripts", "/repo", "0", "0", "charlie", "--roles", "master,ghost")
	if code == 0 || out != "" || !strings.Contains(errOut, "ghost is not a role of roles.toml") {
		t.Fatalf("an invalid team = %d %q %q", code, out, errOut)
	}
	// bootstrap's rewrite (--write) and --keep-base keep the template's
	// [start] (onboarding-hardening §3.1), as they keep its base.
	file := filepath.Join(t.TempDir(), "demo.toml")
	if err := os.WriteFile(file, []byte("name = \"demo\"\n\n[start]\nauto = false\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if code, _, errOut := roles(env, "template", "demo", "/work", "/repo/scripts", "/repo", "0", "0", "--write", file, "--roles", "master"); code != 0 {
		t.Fatalf("--write: %d %s", code, errOut)
	}
	if got, _ := os.ReadFile(file); !strings.Contains(string(got), "\n[start]\nauto = false\n") || !strings.Contains(string(got), `name = "master"`) {
		t.Fatalf("--write dropped [start]:\n%s", got)
	}
	if code, out, errOut := roles(env, "template", "demo", "/work", "/repo/scripts", "/repo", "0", "0", "--keep-base", file); code != 0 || !strings.Contains(out, "\n[start]\nauto = false\n") {
		t.Fatalf("--keep-base dropped [start]: %d %s\n%s", code, errOut, out)
	}
}

// roles skill-plan --json prints the manifest's skill directories and links,
// the plan agentbus update asks the release's own binary for
// (update-old-binary); links that cannot be planned yet are named, the
// directories still printed.
func TestRolesSkillPlan(t *testing.T) {
	_, env := rolesFixture(t)
	home := t.TempDir()
	env = append(env, "HOME="+home)
	repo := ""
	for _, kv := range env {
		if v, ok := strings.CutPrefix(kv, "AGENTBUS_REPO="); ok {
			repo = v
		}
	}
	code, out, errOut := roles(env, "skill-plan", "--json")
	if code != 0 {
		t.Fatalf("skill-plan = %d %q", code, errOut)
	}
	var p rolecfg.SkillPlan
	if err := json.Unmarshal([]byte(out), &p); err != nil {
		t.Fatalf("%v: %q", err, out)
	}
	if len(p.Dirs) != 1 || !strings.HasPrefix(p.Dirs[0], home) || p.LinksError == "" || len(p.Links) != 0 {
		t.Fatalf("no skills on disk: %+v", p)
	}
	for _, s := range []string{"a", "b"} {
		if err := os.MkdirAll(filepath.Join(repo, "skills", s), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(repo, "skills", s, "SKILL.md"), []byte("# "+s+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	_, out, _ = roles(env, "skill-plan", "--json")
	p = rolecfg.SkillPlan{}
	if err := json.Unmarshal([]byte(out), &p); err != nil || p.LinksError != "" || len(p.Links) != 2 ||
		p.Links[0].Source != filepath.Join(repo, "skills", "a") || filepath.Dir(p.Links[0].Link) != p.Dirs[0] {
		t.Fatalf("plan %+v %v", p, err)
	}
	empty := filepath.Join(t.TempDir(), "roles.toml")
	if err := os.WriteFile(empty, []byte("schema_version = 2\n[defaults]\nprofile = \"main\"\n[profiles.main]\nclient = \"codex\"\nprovider = \"openai\"\nmodel = \"m1\"\n[roles]\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, out, errOut := roles(append(env, "ROLES_TOML="+empty), "skill-plan", "--json"); strings.TrimSpace(out) != `{"dirs":[],"links":[]}` {
		t.Errorf("no roles: %q %q", out, errOut)
	}
	if code, _, errOut := roles(env, "skill-plan"); code != 1 || !strings.Contains(errOut, "--json") {
		t.Errorf("without --json = %d %q", code, errOut)
	}
}

// delivery-base-ui §3: roles template --keep-base <file> keeps the base that
// file names; a file with none, or absent, renders no table; a file that
// does not decode is refused, nothing printed (bootstrap new then stops).
func TestRolesTemplateKeepBase(t *testing.T) {
	_, env := rolesFixture(t)
	dir := t.TempDir()
	with := filepath.Join(dir, "with.toml")
	without := filepath.Join(dir, "without.toml")
	bad := filepath.Join(dir, "bad.toml")
	for p, body := range map[string]string{with: "name = \"demo\"\n\n[delivery]\nbase = \"dev\"\n", without: "name = \"demo\"\n", bad: "name = \n"} {
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	code, out, errOut := roles(env, "template", "demo", "/work", "/repo/scripts", "/repo", "0", "0", "--keep-base", with, "--roles", "master")
	if code != 0 || !strings.Contains(out, "working_dir = \"/work\"\n\n[delivery]\nbase = \"dev\"\n\n[[tabs]]") || !strings.Contains(out, `name = "master"`) {
		t.Fatalf("--keep-base with a base = %d %s\n%s", code, errOut, out)
	}
	for _, p := range []string{without, filepath.Join(dir, "absent.toml")} {
		code, out, errOut = roles(env, "template", "demo", "/work", "/repo/scripts", "/repo", "0", "0", "charlie", "--keep-base", p)
		if code != 0 || strings.Contains(out, "[delivery]") || !strings.Contains(out, "--as charlie") {
			t.Fatalf("--keep-base %s = %d %s\n%s", p, code, errOut, out)
		}
	}
	code, out, errOut = roles(env, "template", "demo", "/work", "/repo/scripts", "/repo", "0", "0", "--keep-base", bad)
	if code == 0 || out != "" || !strings.Contains(errOut, "bad.toml") {
		t.Fatalf("an undecodable file = %d %q %q", code, out, errOut)
	}
	if code, _, _ := roles(env, "template", "demo", "/work", "/repo/scripts", "/repo", "0", "0", "--keep-base"); code == 0 {
		t.Fatal("--keep-base without a file")
	}
}

// delivery-base-ui-build r2 (reviewer-codex): roles template --write <file>
// writes the template under the projects dir's lock, the base it held kept,
// printing nothing; a file that does not decode is refused and left as it
// was; --keep-base beside it is refused.
func TestRolesTemplateWrite(t *testing.T) {
	_, env := rolesFixture(t)
	dir := t.TempDir()
	p := filepath.Join(dir, "demo.toml")
	code, out, errOut := roles(env, "template", "demo", "/work", "/repo/scripts", "/repo", "0", "0", "--write", p, "--roles", "master")
	if code != 0 || out != "" {
		t.Fatalf("a new template = %d %q %s", code, out, errOut)
	}
	b, _ := os.ReadFile(p)
	if !strings.Contains(string(b), `name = "master"`) || strings.Contains(string(b), "[delivery]") {
		t.Fatalf("written:\n%s", b)
	}
	if err := os.WriteFile(p, []byte(strings.Replace(string(b), "\n\n[[tabs]]", "\n\n[delivery]\nbase = \"dev\"\n\n[[tabs]]", 1)), 0o644); err != nil {
		t.Fatal(err)
	}
	if code, _, errOut = roles(env, "template", "demo", "/work", "/repo/scripts", "/repo", "0", "0", "charlie", "--write", p); code != 0 {
		t.Fatalf("a rewrite = %d %s", code, errOut)
	}
	b, _ = os.ReadFile(p)
	if !strings.Contains(string(b), "working_dir = \"/work\"\n\n[delivery]\nbase = \"dev\"\n\n[[tabs]]") || !strings.Contains(string(b), "--as charlie") {
		t.Fatalf("the base kept:\n%s", b)
	}
	if err := os.WriteFile(p, []byte("name = \n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if code, _, errOut = roles(env, "template", "demo", "/work", "/repo/scripts", "/repo", "0", "0", "--write", p); code == 0 || !strings.Contains(errOut, "demo.toml") {
		t.Fatalf("an undecodable file = %d %q", code, errOut)
	}
	if b, _ = os.ReadFile(p); string(b) != "name = \n" {
		t.Fatalf("changed: %q", b)
	}
	if code, _, _ = roles(env, "template", "demo", "/work", "/repo/scripts", "/repo", "0", "0", "--keep-base", p, "--write", p); code == 0 {
		t.Fatal("--keep-base beside --write")
	}
}
