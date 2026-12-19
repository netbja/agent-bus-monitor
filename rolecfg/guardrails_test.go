package rolecfg

import (
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/netbja/agent-bus-monitor/config"
)

// claude-bp §2.4: the rules' forms, exactly: a name at any depth, an anchored
// glob under the folder and its worktrees, a secret ignored path only, the
// manifest; a negation and a comment give none.
func TestGuardrailDenies(t *testing.T) {
	got := guardrailDenies("/w/p", []string{"REVIEW.md", ".claude/**", "scripts/check.sh", "!docs/**", "# c", "", "ci/", ".github", "/docs"},
		[]string{".env", "build/", "keys/id_rsa", "node_modules/", "../x.pem", ""}, "/etc/roles.toml")
	want := []string{
		// a line without a trailing ** names a file or a directory: both
		"Edit(//w/p/**/REVIEW.md)", "Edit(//w/p/**/REVIEW.md/**)",
		"Edit(//w/p/.claude/**)", "Edit(//w/p/.worktrees/*/.claude/**)",
		"Edit(//w/p/scripts/check.sh)", "Edit(//w/p/.worktrees/*/scripts/check.sh)",
		"Edit(//w/p/scripts/check.sh/**)", "Edit(//w/p/.worktrees/*/scripts/check.sh/**)",
		// a directory line covers what is under it (foureyes F1)
		"Edit(//w/p/**/ci/**)",
		"Edit(//w/p/**/.github)", "Edit(//w/p/**/.github/**)",
		"Edit(//w/p/docs)", "Edit(//w/p/.worktrees/*/docs)", "Edit(//w/p/docs/**)", "Edit(//w/p/.worktrees/*/docs/**)",
		"Read(//w/p/.env)", "Read(//w/p/keys/id_rsa)",
		"Edit(//etc/roles.toml)",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("denies:\n%q\nwant\n%q", got, want)
	}
}

// guardWork makes the launch folder a repository whose main holds list as
// .agentbus/guardrails (none when ""), with an ignored .env and an ignored
// build/ folder.
func guardWork(t *testing.T, list string) string {
	t.Helper()
	dir, err := launchDir()
	if err != nil {
		t.Fatal(err)
	}
	git := func(args ...string) {
		t.Helper()
		c := exec.Command("git", append([]string{"-C", dir}, args...)...)
		c.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1",
			"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.invalid", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.invalid")
		if out, err := c.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	git("init", "-q", "-b", "main")
	must(t, os.WriteFile(filepath.Join(dir, ".gitignore"), []byte(".env\nbuild/\n"), 0o644))
	git("add", ".gitignore")
	if list != "" {
		must(t, os.MkdirAll(filepath.Join(dir, ".agentbus"), 0o755))
		must(t, os.WriteFile(filepath.Join(dir, ".agentbus", "guardrails"), []byte(list), 0o644))
		git("add", ".agentbus/guardrails")
	}
	git("commit", "-q", "-m", "base")
	must(t, os.WriteFile(filepath.Join(dir, ".env"), []byte("X=1\n"), 0o644))
	must(t, os.MkdirAll(filepath.Join(dir, "build"), 0o755))
	must(t, os.WriteFile(filepath.Join(dir, "build", "out"), []byte("x"), 0o644))
	// The worktree's own list, never read: only the base's.
	must(t, os.MkdirAll(filepath.Join(dir, ".agentbus"), 0o755))
	must(t, os.WriteFile(filepath.Join(dir, ".agentbus", "guardrails"), []byte("worktree-only/**\n"), 0o644))
	return dir
}

func gatedLaunchSettings(t *testing.T, f *launchFixture, roles string) (settings, stderr string) {
	t.Helper()
	m := f.config("claude-code", "", roles, "")
	_, e, err := f.launch(m, "coder")
	if err != nil {
		t.Fatal(err, e)
	}
	for i, a := range f.execed {
		if a == "--settings" {
			return f.execed[i+1], e
		}
	}
	t.Fatal("no --settings")
	return "", ""
}

// A gated role's launch carries the denies from the base's list and the
// floor, the secret ignored file's Read deny but not the build folder's, and
// the manifest's Edit deny; an ungated role's carries none.
func TestLaunchGuardrailDenies(t *testing.T) {
	f := newLaunchFixture(t)
	dir := guardWork(t, ".agentbus/**\ndocs/**\n")
	root := "/" + filepath.ToSlash(dir)
	settings, _ := gatedLaunchSettings(t, f, "")
	for _, want := range []string{
		`"Edit(` + root + `/docs/**)"`, `"Edit(` + root + `/.worktrees/*/docs/**)"`, // the base's list
		`"Edit(` + root + `/**/REVIEW.md)"`, `"Edit(` + root + `/scripts/check.sh)"`, // the floor
		`"Read(` + root + `/.env)"`,
		`"Edit(/` + filepath.ToSlash(f.manifest) + `)"`,
	} {
		if !strings.Contains(settings, want) {
			t.Errorf("gated launch lacks %s:\n%s", want, settings)
		}
	}
	for _, not := range []string{"worktree-only", root + "/build"} {
		if strings.Contains(settings, not) {
			t.Errorf("gated launch has %s:\n%s", not, settings)
		}
	}
	settings, _ = gatedLaunchSettings(t, f, "check_gate = false")
	if strings.Contains(settings, root) || strings.Contains(settings, f.manifest) {
		t.Errorf("an ungated launch has guardrail denies:\n%s", settings)
	}
}

// No list on the base: the floor's denies; a base that cannot be read: the
// floor's too, and a note says why; a launch folder that is no repository:
// none.
func TestLaunchGuardrailDeniesFloor(t *testing.T) {
	f := newLaunchFixture(t)
	dir, _ := launchDir()
	root := "/" + filepath.ToSlash(dir)
	settings, stderr := gatedLaunchSettings(t, f, "")
	if strings.Contains(settings, root) || strings.Contains(stderr, "guardrail") {
		t.Fatalf("no repository: settings\n%s\nstderr %q", settings, stderr)
	}
	guardWork(t, "")
	settings, stderr = gatedLaunchSettings(t, f, "")
	if !strings.Contains(settings, `"Edit(`+root+`/.claude/**)"`) || strings.Contains(stderr, "guardrail") {
		t.Fatalf("no list on the base: settings\n%s\nstderr %q", settings, stderr)
	}
	// The base named by the machine's setting does not exist here.
	f.env = append(f.env, config.EnvName("delivery.base")+"=nowhere")
	settings, stderr = gatedLaunchSettings(t, f, "")
	if !strings.Contains(settings, `"Edit(`+root+`/.claude/**)"`) || !strings.Contains(stderr, "the floor's paths only") {
		t.Fatalf("an unreadable base: settings\n%s\nstderr %q", settings, stderr)
	}
}
