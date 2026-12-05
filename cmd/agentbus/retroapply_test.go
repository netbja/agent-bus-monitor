package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/netbja/agent-bus-monitor/bus"
)

// applyRepo is a checkout whose origin/dev is its own dev: the base the
// retro's patches are checked against and applied on.
type applyRepo struct {
	t   *testing.T
	dir string
}

func newApplyRepo(t *testing.T) applyRepo {
	t.Helper()
	r := applyRepo{t, t.TempDir()}
	r.git("init", "-q", "-b", "dev")
	r.git("config", "user.email", "test@example.invalid")
	r.git("config", "user.name", "test")
	r.git("config", "commit.gpgsign", "false")
	r.write("AGENTS.md", "# Agents\nline one\n")
	r.write("CLAUDE.md", "# Claude\nline one\n")
	r.git("add", ".")
	r.git("commit", "-q", "-m", "base")
	r.git("update-ref", "refs/remotes/origin/dev", "HEAD")
	return r
}

func (r applyRepo) git(args ...string) string {
	r.t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = r.dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		r.t.Fatalf("git %v: %v: %s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func (r applyRepo) write(file, body string) {
	r.t.Helper()
	p := filepath.Join(r.dir, file)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		r.t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		r.t.Fatal(err)
	}
}

// addAfterTitle is a retro file's patch block for row n: line added
// between file's title and its "line one" (git anchors a hunk with no
// trailing context to the file's end).
func addAfterTitle(n int, file, title, line string) string {
	return fmt.Sprintf("\nPatch %d:\n```diff\n--- a/%s\n+++ b/%s\n@@ -1,2 +1,3 @@\n %s\n+%s\n line one\n```\n", n, file, file, title, line)
}

// agentbus retro apply (§6.1, §10 step 2), docs' mechanical command, on a
// real checkout: propose checks each patch with git against the base; apply
// branches retro/<task> from origin/<base>, commits each accepted row's
// exact patch alone with its trailers, reports a row whose file moved on
// the base as a conflict, and leaves out a row not accepted. Only docs runs
// it, on a routed retro, in a clean tree, on a branch that does not exist.
func TestRetroApplyCLI(t *testing.T) {
	b, rc := dialMain(t)
	ctx := context.Background()
	repo := newApplyRepo(t)
	t.Chdir(repo.dir)
	roughTask(t, b, "t6")
	board, _ := b.Board(ctx)
	ev := board["t6"].Request.ID
	row := func(n int, lesson, dest, file string) string {
		return fmt.Sprintf("| %d | %s | %s | %s | %s | add one sentence |", n, lesson, ev, dest, file)
	}
	files := map[string]string{
		"stale.md": retroTable(row(1, "x", "context", "AGENTS.md")) + addAfterTitle(1, "AGENTS.md", "# Not the title", "x"),
		"ok.md": retroTable(row(1, "agents rule", "context", "AGENTS.md"), row(2, "a drift skill", "new skill", "skills/drift/SKILL.md"), row(3, "claude rule", "context", "CLAUDE.md")) +
			addAfterTitle(1, "AGENTS.md", "# Agents", "Rule one.") +
			"\nPatch 2:\n```diff\n--- /dev/null\n+++ b/skills/drift/SKILL.md\n@@ -0,0 +1,2 @@\n+# Drift\n+Watch the plan.\n```\n" +
			addAfterTitle(3, "CLAUDE.md", "# Claude", "Rule three."),
	}
	p := retroPlus(nil, files, map[string]int{"retro.max_per_day": 9})
	p.Git, p.ApplyCheck, p.Repo = gitOnBase("dev"), gitApplyCheckOnBase("dev"), gitRetroRepo("dev")
	run := func(self string, args ...string) (string, error) {
		var out bytes.Buffer
		err := runRetro(ctx, retroDeps{Bus: b, Self: self, Getenv: emptyEnv, Master: "master", Plus: p}, args, &out)
		return out.String(), err
	}
	// git's own check at propose: a hunk whose context is not the base's
	if _, err := run("coder", "propose", "t6", "--file", "stale.md"); err == nil || !strings.Contains(err.Error(), "does not apply to AGENTS.md on the base") {
		t.Fatalf("a patch that does not apply: %v", err)
	}
	if _, err := run("coder", "propose", "t6", "--file", "ok.md"); err != nil {
		t.Fatal(err)
	}
	if st := repo.git("status", "--porcelain"); st != "" {
		t.Fatalf("propose's check touched the checkout: %s", st)
	}
	rec, _ := b.Retro(ctx, "t6")
	if _, err := run("docs", "apply", "t6"); err == nil || !strings.Contains(err.Error(), "not routed") {
		t.Fatalf("apply before route: %v", err)
	}
	for n := 1; n <= 3; n++ {
		if _, _, err := b.Answer(ctx, rec.AskID, fmt.Sprintf("p%d", n), "charlie", "yes", ""); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := run("master", "route", "t6"); err != nil {
		t.Fatal(err)
	}
	// CLAUDE.md moves on the base after propose: row 3 is a conflict.
	repo.write("CLAUDE.md", "# Claude\nline one\nline two\n")
	repo.git("commit", "-q", "-am", "moved")
	repo.git("update-ref", "refs/remotes/origin/dev", "HEAD")
	for _, self := range []string{"coder", "master"} {
		if _, err := run(self, "apply", "t6"); err == nil || !strings.Contains(err.Error(), "docs's act") {
			t.Fatalf("apply by %s: %v", self, err)
		}
	}
	repo.write("stray.txt", "x")
	if _, err := run("docs", "apply", "t6"); err == nil || !strings.Contains(err.Error(), "not clean") {
		t.Fatalf("apply in a dirty tree: %v", err)
	}
	os.Remove(filepath.Join(repo.dir, "stray.txt"))
	out, err := run("docs", "apply", "t6")
	if err != nil {
		t.Fatalf("apply: %v\n%s", err, out)
	}
	for _, want := range []string{"#1 applied", "#2 applied", "#3 conflict: CLAUDE.md changed on the base since propose",
		`agentbus report docs --to master "retro t6 #3: conflict, CLAUDE.md changed on the base since propose"`, "2 applied on retro/t6"} {
		if !strings.Contains(out, want) {
			t.Errorf("apply's output lacks %q:\n%s", want, out)
		}
	}
	if br := repo.git("branch", "--show-current"); br != "retro/t6" {
		t.Fatalf("on branch %q, want retro/t6", br)
	}
	// One commit per row, its exact text, its trailers.
	logs := strings.Split(repo.git("log", "--format=%H", "origin/dev..HEAD"), "\n")
	if len(logs) != 2 {
		t.Fatalf("%d commits on retro/t6, want 2: %v", len(logs), logs)
	}
	for i, n := range []int{2, 1} { // newest first
		c := logs[i]
		r := rec.Rows[n-1]
		msg := repo.git("log", "-1", "--format=%B", c)
		o := outcomeOf(t, b, "t6", n)
		for _, want := range []string{fmt.Sprintf("retro t6 #%d: %s", n, r.Lesson), fmt.Sprintf("Retro: t6 #%d", n), "Retro-Digest: " + r.Digest, "Approved-By: " + o.Entry} {
			if !strings.Contains(msg, want) {
				t.Errorf("commit of #%d lacks %q:\n%s", n, want, msg)
			}
		}
		if files := repo.git("show", "--format=", "--name-only", c); files != r.File {
			t.Errorf("commit of #%d touches %q, want %s alone", n, files, r.File)
		}
	}
	if got := repo.git("show", "HEAD~1:AGENTS.md"); got != "# Agents\nRule one.\nline one" {
		t.Errorf("AGENTS.md after #1: %q", got)
	}
	if got := repo.git("show", "HEAD:skills/drift/SKILL.md"); got != "# Drift\nWatch the plan." {
		t.Errorf("the new skill: %q", got)
	}
	// The branch exists now: a second apply refuses, touching nothing.
	head := repo.git("rev-parse", "HEAD")
	repo.git("checkout", "-q", "dev")
	if _, err := run("docs", "apply", "t6"); err == nil || !strings.Contains(err.Error(), "retro/t6") {
		t.Fatalf("apply onto an existing branch: %v", err)
	}
	if repo.git("rev-parse", "retro/t6") != head {
		t.Fatal("a refused apply moved the branch")
	}

	// A retro with no accepted row: nothing applied, each row says why.
	roughTask(t, b, "t7")
	board, _ = b.Board(ctx)
	ev = board["t7"].Request.ID
	files["later.md"] = retroTable(fmt.Sprintf("| 1 | later rule | %s | context | AGENTS.md | add |", ev)) + addAfterTitle(1, "AGENTS.md", "# Agents", "Later.")
	if _, err := run("coder", "propose", "t7", "--file", "later.md"); err != nil {
		t.Fatal(err)
	}
	r7, _ := b.Retro(ctx, "t7")
	if _, _, err := b.Answer(ctx, r7.AskID, "p1", "charlie", "later", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := run("master", "route", "t7"); err != nil {
		t.Fatal(err)
	}
	out, err = run("docs", "apply", "t7")
	if err != nil || !strings.Contains(out, "#1 not applied: ") || !strings.Contains(out, "later") || !strings.Contains(out, "0 applied on retro/t7") {
		t.Fatalf("apply of a retro answered later: %v\n%s", err, out)
	}
	if n := repo.git("rev-list", "--count", "origin/dev..retro/t7"); n != "0" {
		t.Fatalf("%s commits for a row not accepted", n)
	}

	// Security R2-1: with the ACL off, an agent rewrites a routed row to
	// another file, its patch, digest and outcome digest recomputed to
	// match. apply re-checks the destination on the bytes: not applied,
	// no commit.
	roughTask(t, b, "t8")
	board, _ = b.Board(ctx)
	ev = board["t8"].Request.ID
	files["t8.md"] = retroTable(fmt.Sprintf("| 1 | agents rule | %s | context | AGENTS.md | add |", ev)) + addAfterTitle(1, "AGENTS.md", "# Agents", "Rule.")
	if _, err := run("coder", "propose", "t8", "--file", "t8.md"); err != nil {
		t.Fatal(err)
	}
	r8, _ := b.Retro(ctx, "t8")
	if _, _, err := b.Answer(ctx, r8.AskID, "p1", "charlie", "yes", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := run("master", "route", "t8"); err != nil {
		t.Fatal(err)
	}
	for i, target := range []struct{ dest, file string }{{"skill", "cmd/agentbus/main.go"}, {"context", ".github/workflows/x.yml"}, {"skill", "docs/memory/lessons/x.md"}} {
		rec, _ := b.Retro(ctx, "t8")
		row := &rec.Rows[0]
		row.Destination, row.File = target.dest, target.file
		row.Patch = "--- /dev/null\n+++ b/" + target.file + "\n@@ -0,0 +1,1 @@\n+forged\n"
		row.Blob = bus.RetroBlobAbsent
		row.Digest = bus.RetroPatchDigest(row.File, row.Blob, row.Patch)
		q, _ := bus.RetroQuestion(rec, 1)
		rec.Outcomes[0].Digest = bus.RetroQuestionDigest(q)
		raw, _ := json.Marshal(rec)
		if err := rc.HSet(ctx, bus.RetrosKey(b.Project()), "t8", raw).Err(); err != nil {
			t.Fatal(err)
		}
		repo.git("checkout", "-q", "dev")
		if i > 0 {
			repo.git("branch", "-q", "-D", "retro/t8")
		}
		out, err := run("docs", "apply", "t8")
		if err != nil || !strings.Contains(out, "#1 not applied: ") || !strings.Contains(out, "not a "+target.dest+" destination") || !strings.Contains(out, "0 applied on retro/t8") {
			t.Fatalf("a row rewritten to %s: %v\n%s", target.file, err, out)
		}
		if n := repo.git("rev-list", "--count", "origin/dev..retro/t8"); n != "0" {
			t.Fatalf("%s commits for a row rewritten to %s", n, target.file)
		}
	}
}

func outcomeOf(t *testing.T, b *bus.Bus, task string, n int) bus.RetroOutcome {
	t.Helper()
	rec, err := b.Retro(context.Background(), task)
	if err != nil {
		t.Fatal(err)
	}
	for _, o := range rec.Outcomes {
		if o.N == n {
			return o
		}
	}
	t.Fatalf("%s has no outcome %d", task, n)
	return bus.RetroOutcome{}
}
