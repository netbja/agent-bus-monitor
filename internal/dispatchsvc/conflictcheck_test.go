package dispatchsvc

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/internal/bustest"
	"github.com/netbja/agent-bus-monitor/mergequeue"
	"github.com/netbja/agent-bus-monitor/review"
)

// conflict-owner §2 in the merge queue's pass (build PR A): the approved
// heads, and the PRs the forge flags, are judged by git; the record holds
// what git confirmed. Nothing is sent yet.

const mqBaseTip = "1111111111111111111111111111111111111111"

// judgeAs fakes the check: each key's outcome, the calls recorded.
type judgeCall struct {
	check   mergequeue.ConflictCheck
	baseTip string
	cands   []mergequeue.Candidate
}

func judgeAs(calls *[]judgeCall, out map[string]mergequeue.Judged, why string) func(context.Context, mergequeue.ConflictCheck, string, []mergequeue.Candidate) (map[string]mergequeue.Judged, string) {
	return func(_ context.Context, c mergequeue.ConflictCheck, tip string, cs []mergequeue.Candidate) (map[string]mergequeue.Judged, string) {
		*calls = append(*calls, judgeCall{c, tip, cs})
		return out, why
	}
}

func TestMergeQueueChoreConflictCheck(t *testing.T) {
	ctx := context.Background()
	scratch := t.TempDir()
	pass := func(c *mergeQueueChore, b *bus.Bus) bus.MergeQueueRecord {
		t.Helper()
		if err := c.pass(ctx, "mq"); err != nil {
			t.Fatal(err)
		}
		rec, _ := b.MergeQueue(ctx)
		return rec
	}

	// gh: the approved item conflicts by git: out of the items, recorded
	// with branch, head, base tip and files; the check got the candidate,
	// origin's base tip, and fetch on.
	c, b := mqChore(t, "git@github.com:netbja/agent-bus-monitor.git")
	c.scratch = scratch
	var calls []judgeCall
	c.conflicts = judgeAs(&calls, map[string]mergequeue.Judged{"#309": {Conflict: true, Files: []string{"bus/x.go"}}}, "")
	rec := pass(c, b)
	want := bus.MergeConflict{Number: 309, Base: "main", Branch: "feat/request-priority", Head: mqHead, BaseTip: mqBaseTip, Files: []string{"bus/x.go"}}
	if len(rec.Items) != 0 || len(rec.Conflicting) != 1 || !reflect.DeepEqual(rec.Conflicting[0], want) || rec.ConflictCheck != "" {
		t.Fatalf("an item git finds conflicting: %+v", rec)
	}
	if len(calls) != 1 || calls[0].baseTip != mqBaseTip || !calls[0].check.Fetch || calls[0].check.Scratch != scratch || calls[0].check.Dir != c.dir ||
		!reflect.DeepEqual(calls[0].cands, []mergequeue.Candidate{{Key: "#309", Branch: "feat/request-priority", Head: mqHead}}) {
		t.Fatalf("the check's call: %+v", calls)
	}

	// The forge flags it, git finds it clean: an item (forges' flags lag).
	c.github = func(context.Context, string, []string, bool) ([]mergequeue.PR, error) {
		return []mergequeue.PR{{Number: 309, Title: "request priority", Branch: "feat/request-priority", Head: mqHead, Base: "main", Conflicting: true}}, nil
	}
	c.conflicts = judgeAs(&calls, map[string]mergequeue.Judged{"#309": {}}, "")
	if rec = pass(c, b); len(rec.Items) != 1 || rec.Items[0].Number != 309 || len(rec.Conflicting) != 0 {
		t.Fatalf("flagged, clean by git: %+v", rec)
	}
	// Flagged and confirmed: the files added.
	c.conflicts = judgeAs(&calls, map[string]mergequeue.Judged{"#309": {Conflict: true, Files: []string{"f"}}}, "")
	if rec = pass(c, b); len(rec.Conflicting) != 1 || rec.Conflicting[0].Base != "main" || !reflect.DeepEqual(rec.Conflicting[0].Files, []string{"f"}) {
		t.Fatalf("flagged, confirmed: %+v", rec)
	}
	// Flagged, not judged (absent): the forge's word, the reason recorded.
	c.conflicts = judgeAs(&calls, map[string]mergequeue.Judged{"#309": {Why: "the head is absent here, even after a fetch"}}, "")
	rec = pass(c, b)
	if len(rec.Items) != 0 || len(rec.Conflicting) != 1 || rec.Conflicting[0].Files != nil || !strings.Contains(rec.ConflictCheck, "#309: the head is absent") {
		t.Fatalf("flagged, not judged: %+v", rec)
	}
	// The whole check could not run: the forge's view, the reason recorded.
	c.conflicts = judgeAs(&calls, nil, "git too old for the conflict check")
	if rec = pass(c, b); len(rec.Conflicting) != 1 || rec.ConflictCheck != "git too old for the conflict check" || rec.Reason != "" {
		t.Fatalf("no check: %+v", rec)
	}

	// An approved item git could not judge stays an item, never "clean" or
	// "conflicting" without git's word.
	c, b = mqChore(t, "git@github.com:netbja/agent-bus-monitor.git")
	c.scratch = scratch
	c.conflicts = judgeAs(&calls, map[string]mergequeue.Judged{"#309": {Why: "not checked this pass (time): next pass"}}, "")
	if rec = pass(c, b); len(rec.Items) != 1 || len(rec.Conflicting) != 0 || !strings.Contains(rec.ConflictCheck, "next pass") || rec.Reason != "" {
		t.Fatalf("an item not reached: %+v", rec)
	}

	// Local mode: keyed by branch, nothing fetched.
	c, b = mqChore(t, "/srv/git/r.git")
	c.scratch = scratch
	calls = nil
	c.conflicts = judgeAs(&calls, map[string]mergequeue.Judged{"feat/request-priority": {Conflict: true, Files: []string{"f"}}}, "")
	rec = pass(c, b)
	if len(calls) != 1 || calls[0].check.Fetch || calls[0].cands[0].Key != "feat/request-priority" || len(rec.Conflicting) != 1 || rec.Conflicting[0].Number != 0 || rec.Conflicting[0].Branch != "feat/request-priority" {
		t.Fatalf("local: %+v %+v", calls, rec)
	}
}

// claude-bp §2.3: the pass copies git's classification onto the row, clean
// or conflicting; a head git could not judge stays unclassified (a guardrail
// change, fail-closed).
func TestMergeQueueChoreGuardrailClassification(t *testing.T) {
	ctx := context.Background()
	var calls []judgeCall
	pass := func(c *mergeQueueChore, b *bus.Bus) bus.MergeQueueRecord {
		t.Helper()
		if err := c.pass(ctx, "mq"); err != nil {
			t.Fatal(err)
		}
		rec, _ := b.MergeQueue(ctx)
		return rec
	}
	c, b := mqChore(t, "git@github.com:netbja/agent-bus-monitor.git")
	c.scratch = t.TempDir()
	c.conflicts = judgeAs(&calls, map[string]mergequeue.Judged{"#309": {Guardrail: []string{".claude/hooks/x"}, Classified: true}}, "")
	rec := pass(c, b)
	if len(rec.Items) != 1 || !reflect.DeepEqual(rec.Items[0].Guardrail, []string{".claude/hooks/x"}) || !rec.Items[0].Classified || !rec.Items[0].GuardrailChange() {
		t.Fatalf("a clean guardrail head: %+v", rec.Items)
	}
	c.conflicts = judgeAs(&calls, map[string]mergequeue.Judged{"#309": {Classified: true}}, "")
	if rec = pass(c, b); len(rec.Items) != 1 || !rec.Items[0].Classified || rec.Items[0].GuardrailChange() {
		t.Fatalf("a clean ordinary head: %+v", rec.Items)
	}
	c.conflicts = judgeAs(&calls, map[string]mergequeue.Judged{"#309": {Conflict: true, Files: []string{"f"}, Guardrail: []string{"REVIEW.md"}, Classified: true}}, "")
	if rec = pass(c, b); len(rec.Blocked) != 1 || !reflect.DeepEqual(rec.Blocked[0].Guardrail, []string{"REVIEW.md"}) {
		t.Fatalf("a conflicting guardrail head: %+v", rec.Blocked)
	}
	c.conflicts = judgeAs(&calls, map[string]mergequeue.Judged{"#309": {Why: "not checked this pass (time): next pass"}}, "")
	if rec = pass(c, b); len(rec.Items) != 1 || rec.Items[0].Classified || !rec.Items[0].GuardrailChange() {
		t.Fatalf("a head not judged: %+v", rec.Items)
	}
}

// merge-box §3: the pass writes the two facts on the row, clean or
// conflicting, and none on a head git could not judge.
func TestMergeQueueChoreTwoFacts(t *testing.T) {
	ctx := context.Background()
	size := bus.MergeSize{Files: 2, Added: 3, Deleted: 1, TestData: 4}
	for name, tc := range map[string]struct {
		j               mergequeue.Judged
		items, blocked  int
		adds, withASize bool
	}{
		"clean":       {mergequeue.Judged{AddsNothing: true, Size: &size}, 1, 0, true, true},
		"conflicting": {mergequeue.Judged{Conflict: true, Files: []string{"f"}, Size: &size}, 0, 1, false, true},
		"not judged":  {mergequeue.Judged{Why: "not checked this pass (time): next pass"}, 1, 0, false, false},
	} {
		t.Run(name, func(t *testing.T) {
			c, b := mqChore(t, "git@github.com:netbja/agent-bus-monitor.git")
			c.scratch = t.TempDir()
			var calls []judgeCall
			c.conflicts = judgeAs(&calls, map[string]mergequeue.Judged{"#309": tc.j}, "")
			if err := c.pass(ctx, "mq"); err != nil {
				t.Fatal(err)
			}
			rec, _ := b.MergeQueue(ctx)
			if len(rec.Items) != tc.items || len(rec.Blocked) != tc.blocked {
				t.Fatalf("%d items and %d blocked: %+v", len(rec.Items), len(rec.Blocked), rec)
			}
			it := append(rec.Items, rec.Blocked...)[0]
			if it.AddsNothing != tc.adds || (it.Size != nil) != tc.withASize || it.Size != nil && *it.Size != size {
				t.Errorf("the row: adds nothing %v, size %+v", it.AddsNothing, it.Size)
			}
		})
	}
}

// claude-bp §3.2: the row carries git's class under the project's
// review.depth: paths (the default) keeps it, off writes none (two
// approvals as before), an unreadable config.toml writes risky, on a clean
// row and on a conflicting one.
func TestMergeQueueChoreClassUnderDepth(t *testing.T) {
	ctx := context.Background()
	var calls []judgeCall
	c, b := mqChore(t, "git@github.com:netbja/agent-bus-monitor.git")
	c.scratch = t.TempDir()
	xdg := t.TempDir()
	c.getenv = func(k string) string {
		if k == "XDG_CONFIG_HOME" {
			return xdg
		}
		return ""
	}
	cfg := func(body string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Join(xdg, "agentbus"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(xdg, "agentbus", "config.toml"), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	row := func(j mergequeue.Judged) bus.MergeItem {
		t.Helper()
		c.conflicts = judgeAs(&calls, map[string]mergequeue.Judged{"#309": j}, "")
		if err := c.pass(ctx, "mq"); err != nil {
			t.Fatal(err)
		}
		rec, _ := b.MergeQueue(ctx)
		rows := append(append([]bus.MergeItem{}, rec.Items...), rec.Blocked...)
		if len(rows) != 1 {
			t.Fatalf("%d rows, want 1: %+v", len(rows), rec)
		}
		return rows[0]
	}
	clean := mergequeue.Judged{Classified: true, Class: review.Normal}
	conflicting := mergequeue.Judged{Conflict: true, Files: []string{"f"}, Classified: true, Class: review.DocsOnly}
	for _, tc := range []struct {
		name, config string
		clean, conf  string
	}{
		{"no config.toml: paths", "", "normal", "docs-only"},
		{"paths", "[project." + b.Project() + ".review]\ndepth = \"paths\"\n", "normal", "docs-only"},
		{"off", "[project." + b.Project() + ".review]\ndepth = \"off\"\n", "", ""},
		{"machine off", "[review]\ndepth = \"off\"\n", "", ""},
		{"unreadable", "[review\n", "risky", "risky"},
	} {
		if tc.config != "" {
			cfg(tc.config)
		}
		if got := row(clean).Class; got != tc.clean {
			t.Errorf("%s, clean row: class %q, want %q", tc.name, got, tc.clean)
		}
		if got := row(conflicting).Class; got != tc.conf {
			t.Errorf("%s, conflicting row: class %q, want %q", tc.name, got, tc.conf)
		}
	}
}

// reviewer-codex: a PR onto another base than the queue's is never judged
// against the queue's base tip: it stays as the forge said (an approved one
// an item, a flagged one conflicting with its own base), the reason named.
func TestMergeQueueChoreConflictOtherBase(t *testing.T) {
	ctx := context.Background()
	c, b := mqChore(t, "git@github.com:netbja/agent-bus-monitor.git")
	c.scratch = t.TempDir()
	var calls []judgeCall
	c.conflicts = judgeAs(&calls, map[string]mergequeue.Judged{"#309": {Conflict: true, Files: []string{"f"}}}, "")
	c.github = func(context.Context, string, []string, bool) ([]mergequeue.PR, error) {
		return []mergequeue.PR{{Number: 309, Title: "request priority", Branch: "feat/request-priority", Head: mqHead, Base: "release"}}, nil
	}
	if err := c.pass(ctx, "mq"); err != nil {
		t.Fatal(err)
	}
	rec, _ := b.MergeQueue(ctx)
	if len(calls) != 0 || len(rec.Items) != 1 || len(rec.Conflicting) != 0 || !strings.Contains(rec.ConflictCheck, "#309 onto release: not checked against main") {
		t.Fatalf("an approved PR onto release: calls %+v, %+v", calls, rec)
	}
	c.github = func(context.Context, string, []string, bool) ([]mergequeue.PR, error) {
		return []mergequeue.PR{{Number: 309, Branch: "feat/request-priority", Head: mqHead, Base: "release", Conflicting: true}}, nil
	}
	if err := c.pass(ctx, "mq"); err != nil {
		t.Fatal(err)
	}
	rec, _ = b.MergeQueue(ctx)
	if len(calls) != 0 || len(rec.Items) != 0 || len(rec.Conflicting) != 1 || rec.Conflicting[0].Base != "release" || rec.Conflicting[0].BaseTip != "" ||
		!strings.Contains(rec.ConflictCheck, "onto release") {
		t.Fatalf("a flagged PR onto release: calls %+v, %+v", calls, rec)
	}
	// Onto the queue's base, named so: judged as before.
	c.github = func(context.Context, string, []string, bool) ([]mergequeue.PR, error) {
		return []mergequeue.PR{{Number: 309, Branch: "feat/request-priority", Head: mqHead, Base: "main"}}, nil
	}
	if err := c.pass(ctx, "mq"); err != nil {
		t.Fatal(err)
	}
	if rec, _ = b.MergeQueue(ctx); len(calls) != 1 || len(rec.Conflicting) != 1 || rec.Conflicting[0].BaseTip != mqBaseTip {
		t.Fatalf("onto main: %+v %+v", calls, rec)
	}
}

// The service's chore runs the real check in the project's state directory.
func TestServiceMergeQueueChoreChecksConflicts(t *testing.T) {
	b, _ := bustest.Open(t)
	state := t.TempDir()
	c := serviceMergeQueueChore(b, func(k string) string { return map[string]string{"XDG_STATE_HOME": state, "HOME": t.TempDir()}[k] })
	if c == nil || c.conflicts == nil || c.scratch != filepath.Join(state, "agentbus", b.Project()) {
		t.Fatalf("chore %+v", c)
	}
}

// End to end in local mode, with real git: an approved branch that conflicts
// with main is recorded with its file, a clean one stays an item.
func TestMergeQueueChoreConflictRealGit(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	dir := t.TempDir()
	env := []string{"PATH=" + os.Getenv("PATH"), "HOME=" + t.TempDir(), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null",
		"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.invalid", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.invalid", "LC_ALL=C"}
	g := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir, cmd.Env = dir, env
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	write := func(name, body string) { os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644) }
	g("init", "-q", "-b", "main")
	write("f", "1\n")
	g("add", "f")
	g("commit", "-q", "-m", "one")
	g("switch", "-q", "-c", "feat/clash")
	write("f", "clash\n")
	g("commit", "-q", "-am", "clash")
	clash := g("rev-parse", "HEAD")
	g("switch", "-q", "-c", "feat/clean", "main")
	write("c", "c\n")
	g("add", "c")
	g("commit", "-q", "-m", "clean")
	clean := g("rev-parse", "HEAD")
	g("switch", "-q", "main")
	write("f", "main moved\n")
	g("commit", "-q", "-am", "main moves")

	c, b := mqChore(t, "")
	ctx := context.Background()
	for subject, head := range map[string]string{"clash": clash, "clean": clean} {
		if _, err := b.AppendVerdict(ctx, bus.Verdict{Subject: subject, Author: "coder", Reviewer: "foureyes", Decision: "approve", Head: head, Message: "ok"}); err != nil {
			t.Fatal(err)
		}
	}
	c.dir, c.scratch = dir, t.TempDir()
	c.environ = func() []string { return env }
	c.localTips, c.inBase, c.conflicts = mergequeue.LocalTips, mergequeue.InBase, mergequeue.CheckConflicts
	if err := c.pass(ctx, "mq"); err != nil {
		t.Fatal(err)
	}
	rec, _ := b.MergeQueue(ctx)
	if rec.Reason != "" || rec.ConflictCheck != "" || len(rec.Conflicting) != 1 || rec.Conflicting[0].Branch != "feat/clash" || !reflect.DeepEqual(rec.Conflicting[0].Files, []string{"f"}) ||
		len(rec.Items) != 1 || rec.Items[0].Branch != "feat/clean" {
		t.Fatalf("%+v", rec)
	}
	if es, _ := os.ReadDir(c.scratch); len(es) != 0 {
		t.Fatalf("scratch left: %v", es)
	}
}
