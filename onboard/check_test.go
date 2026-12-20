package onboard

import (
	"flag"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

var updateCheck = flag.Bool("update", false, "rewrite the rendered check.sh goldens")

// withVerify is sheet with its "How to verify" text replaced by body.
func withVerify(body string) string {
	return strings.Replace(sheet, "## How to verify\nscripts/check.sh\n", "## How to verify\n"+body+"\n", 1)
}

// claude-bp §1.3: the Verify block's lines are the check's commands, in order;
// no block is an empty list, no error.
func TestParseBuildVerifyBlock(t *testing.T) {
	for _, c := range []struct {
		name, body string
		want       []string
		warn       bool
		err        bool
	}{
		{"one block", "Run the checks:\n\n```sh\ngo build ./...\n\ngo vet ./...\ngo test ./... -count=1\n```", []string{"go build ./...", "go vet ./...", "go test ./... -count=1"}, false, false},
		{"no block", "scripts/check.sh", nil, false, false},
		{"another language's block is not it", "```bash\nmake\n```", nil, false, false},
		{"two blocks: the first wins, with a warning", "```sh\nnpm ci\nnpm test\n```\n\n```sh\nnpm run lint\n```", []string{"npm ci", "npm test"}, true, false},
		{"a NUL in a line", "```sh\ngo build\x00 ./...\n```", nil, false, true},
		{"a block never closed", "```sh\ngo build ./...", nil, false, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			b, err := ParseBuild([]byte(withVerify(c.body)))
			if (err != nil) != c.err {
				t.Fatalf("err %v, want error %v", err, c.err)
			}
			if c.err {
				return
			}
			if strings.Join(b.Verify, "\n") != strings.Join(c.want, "\n") || len(b.Verify) != len(c.want) {
				t.Errorf("Verify %q, want %q", b.Verify, c.want)
			}
			if (len(b.Warnings) > 0) != c.warn {
				t.Errorf("warnings %q, want some: %v", b.Warnings, c.warn)
			}
		})
	}
}

// §1.3: the rendered check.sh, for a Go and an npm BUILD.md (goldens).
func TestRenderCheckGoldens(t *testing.T) {
	for _, c := range []struct{ name, body string }{
		{"go", "```sh\ngo build ./...\ngo vet ./...\ngo test ./... -count=1\n```"},
		{"npm", "```sh\nnpm ci\nnpm test -- --watch=false\necho 'it'\"'\"'s done'\n```"},
		// claude-bp §4: the Verify block names the acceptance runner.
		{"go-acceptance", "```sh\ngo vet ./...\ngo test ./tests/acceptance/... -count=1\ngo test ./... -count=1\n```"},
	} {
		t.Run(c.name, func(t *testing.T) {
			b, err := ParseBuild([]byte(withVerify(c.body)))
			if err != nil {
				t.Fatal(err)
			}
			got := RenderCheck(b)
			path := filepath.Join("testdata", "check-"+c.name+".sh")
			if *updateCheck {
				if err := os.MkdirAll("testdata", 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, got, 0o644); err != nil {
					t.Fatal(err)
				}
			}
			want, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if string(got) != string(want) {
				t.Errorf("rendered check.sh differs from %s:\n%s", path, got)
			}
		})
	}
}

// §1.3: no Verify block, no file.
func TestRenderCheckWithoutAVerifyBlockIsNothing(t *testing.T) {
	b, err := ParseBuild([]byte(sheet))
	if err != nil {
		t.Fatal(err)
	}
	if got := RenderCheck(b); got != nil {
		t.Fatalf("rendered %q, want nothing", got)
	}
}

// §1.3, the skill's contract (exit 0/1/2): run for real in a scratch repo.
// all runs the block in order and stops at the first failure, naming it; a
// DoD item's part runs its check; the person's check and an unknown part are
// usage errors (2).
func TestRenderedCheckRuns(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("no bash")
	}
	dir := t.TempDir()
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	git("init", "-q")
	run := func(body string, args ...string) (int, string) {
		t.Helper()
		s := strings.Replace(sheet, "check: go test ./store/...", "check: echo dod1 > dod1.out", 1)
		s = strings.Replace(s, "## How to verify\nscripts/check.sh\n", "## How to verify\n"+body+"\n", 1)
		b, err := ParseBuild([]byte(s))
		if err != nil {
			t.Fatal(err)
		}
		script := filepath.Join(dir, "check.sh")
		if err := os.WriteFile(script, RenderCheck(b), 0o755); err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command("bash", append([]string{script}, args...)...)
		cmd.Dir = filepath.Join(dir) // the script moves to the top itself
		out, _ := cmd.CombinedOutput()
		return cmd.ProcessState.ExitCode(), string(out)
	}
	code, out := run("```sh\necho one > one.out\ntrue\n```")
	if code != 0 || !strings.Contains(out, "check.sh: all checks passed") {
		t.Fatalf("all passing: exit %d\n%s", code, out)
	}
	code, out = run("```sh\ntrue\nfalse\necho never > never.out\n```")
	if code != 1 || !strings.Contains(out, "check.sh: FAILED at: false") {
		t.Fatalf("a failing step: exit %d\n%s", code, out)
	}
	if _, err := os.Stat(filepath.Join(dir, "never.out")); err == nil {
		t.Fatalf("a step after the failure ran")
	}
	if code, out = run("```sh\ntrue\n```", "dod-1"); code != 0 {
		t.Fatalf("dod-1: exit %d\n%s", code, out)
	}
	if _, err := os.Stat(filepath.Join(dir, "dod1.out")); err != nil {
		t.Fatalf("dod-1's check did not run")
	}
	for _, part := range []string{"dod-2", "nope"} {
		if code, out = run("```sh\ntrue\n```", part); code != 2 {
			t.Fatalf("%s: exit %d, want 2\n%s", part, code, out)
		}
	}
}

func TestManifestsFromVerifyTools(t *testing.T) {
	got := Manifests([]string{"go vet ./...", "go test ./...", "npm test", "FOO=1 cargo test", "echo hi"})
	want := []string{"go.mod", "go.sum", "package.json", "package-lock.json", "npm-shrinkwrap.json", "Cargo.toml", "Cargo.lock"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("Manifests = %q, want %q", got, want)
	}
	if got := Manifests(nil); len(got) != 0 {
		t.Errorf("no Verify block: %q", got)
	}
}

// claude-bp §4.1: a Verify block that names the acceptance runner makes
// check.sh run the acceptance tests: in a scratch Go module, a failing test
// under tests/acceptance/ fails all at that line, exit 1, and the step after
// it never runs; once it passes, all passes.
func TestRenderedCheckRunsTheAcceptanceTests(t *testing.T) {
	for _, tool := range []string{"bash", "go"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skip("no " + tool)
		}
	}
	dir := t.TempDir()
	write := func(rel, body string) {
		t.Helper()
		p := filepath.Join(dir, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if out, err := exec.Command("git", "-C", dir, "init", "-q").CombinedOutput(); err != nil {
		t.Fatalf("git init: %v\n%s", err, out)
	}
	write("go.mod", "module example.com/acc\n\ngo 1.22\n")
	b, err := ParseBuild([]byte(withVerify("```sh\ngo test ./tests/acceptance/... -count=1\necho after > after.out\n```")))
	if err != nil {
		t.Fatal(err)
	}
	write("check.sh", string(RenderCheck(b)))
	run := func() (int, string) {
		t.Helper()
		cmd := exec.Command("bash", filepath.Join(dir, "check.sh"))
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "GOFLAGS=-mod=mod", "GOWORK=off", "GOTOOLCHAIN=local")
		out, _ := cmd.CombinedOutput()
		return cmd.ProcessState.ExitCode(), string(out)
	}
	write("tests/acceptance/acc_test.go", "package acceptance\n\nimport \"testing\"\n\nfunc TestOutsideIn(t *testing.T) { t.Fatal(\"acceptance red\") }\n")
	code, out := run()
	if code != 1 || !strings.Contains(out, "acceptance red") || !strings.Contains(out, "check.sh: FAILED at: go test ./tests/acceptance/... -count=1") {
		t.Fatalf("a failing acceptance test: exit %d, want 1 naming it\n%s", code, out)
	}
	if _, err := os.Stat(filepath.Join(dir, "after.out")); err == nil {
		t.Fatalf("the step after the failed acceptance run ran")
	}
	write("tests/acceptance/acc_test.go", "package acceptance\n\nimport \"testing\"\n\nfunc TestOutsideIn(t *testing.T) {}\n")
	if code, out = run(); code != 0 || !strings.Contains(out, "check.sh: all checks passed") {
		t.Fatalf("a passing acceptance test: exit %d, want 0\n%s", code, out)
	}
	if _, err := os.Stat(filepath.Join(dir, "after.out")); err != nil {
		t.Fatalf("the step after a passing acceptance run did not run")
	}
}
