package mergequeue

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/guardrail"
	"github.com/netbja/agent-bus-monitor/review"
)

// claude-bp-guardrails-plan §2.1-§2.3, §2.6: the conflict check classifies
// each judged head's changed paths against the base's guardrail list, in the
// same isolated repository; a path read that fails leaves the head
// unclassified (Classified false), which the queue treats as a guardrail
// change.

// guardWorld is a gitWorld whose main holds the default guardrail list,
// scripts/check.sh and an acceptance test, and one branch per case.
type guardWorld struct {
	gitWorld
	mainTip string
	heads   map[string]string
}

func newGuardWorld(t *testing.T, withList bool) guardWorld {
	t.Helper()
	w := guardWorld{gitWorld: newGitWorld(t), heads: map[string]string{}}
	p := w.pusher
	write := func(rel, body string) {
		os.MkdirAll(filepath.Dir(filepath.Join(p, rel)), 0o755)
		os.WriteFile(filepath.Join(p, rel), []byte(body), 0o644)
		git(t, w.env, p, "add", rel)
	}
	git(t, w.env, p, "switch", "-q", "main")
	if withList {
		write(guardrail.Path, string(guardrail.DefaultFile(nil)))
	}
	write("scripts/check.sh", "#!/bin/sh\nexit 0\n")
	write("tests/acceptance/a_test.go", "package a\n")
	git(t, w.env, p, "commit", "-q", "-m", "base")
	git(t, w.env, p, "push", "-q", "origin", "main")
	w.mainTip = git(t, w.env, p, "rev-parse", "HEAD")
	branch := func(name string, change func()) {
		git(t, w.env, p, "switch", "-q", "-c", name, "main")
		change()
		git(t, w.env, p, "commit", "-q", "-m", name)
		git(t, w.env, p, "push", "-q", "origin", name)
		w.heads[name] = git(t, w.env, p, "rev-parse", "HEAD")
	}
	branch("hooks", func() { write(".claude/hooks/x", "x\n") })
	branch("docs", func() { write("docs/a.md", "a\n") })
	branch("code", func() { write("cmd/busmon/x.go", "package main\n") })
	branch("proto", func() { write("bus/x.go", "package bus\n") })
	branch("rename", func() { git(t, w.env, p, "mv", "scripts/check.sh", "scripts/c2.sh") })
	branch("delete", func() { git(t, w.env, p, "rm", "-q", "tests/acceptance/a_test.go") })
	// claude-bp §4: a coder's edit of an acceptance test, and a new one
	branch("acceptance", func() {
		write("tests/acceptance/a_test.go", "package a\n\nfunc weakened() {}\n")
		write("tests/acceptance/api/b_test.go", "package api\n")
	})
	branch("list", func() {
		write(guardrail.Path, strings.ReplaceAll(string(guardrail.DefaultFile(nil)), ".github/**\n", ""))
		write(".github/x", "x\n")
	})
	branch("link", func() {
		os.Symlink("scripts/check.sh", filepath.Join(p, "x"))
		git(t, w.env, p, "add", "x")
	})
	git(t, w.env, p, "switch", "-q", "main")
	FetchBase(context.Background(), w.work, w.env, "main")
	return w
}

func (w guardWorld) cands(names ...string) []Candidate {
	var out []Candidate
	for _, n := range names {
		out = append(out, Candidate{Key: n, Branch: n, Head: w.heads[n]})
	}
	return out
}

func TestCheckConflictsClassifiesGuardrailPaths(t *testing.T) {
	w := newGuardWorld(t, true)
	got, why := CheckConflicts(context.Background(), ConflictCheck{Dir: w.work, Scratch: t.TempDir(), Env: w.env, Fetch: true}, w.mainTip,
		w.cands("hooks", "docs", "rename", "delete", "acceptance", "list", "link"))
	if why != "" {
		t.Fatalf("why %q", why)
	}
	want := map[string][]string{
		"hooks": {".claude/hooks/x"},
		"docs":  nil,
		// --no-renames lists both paths; the old one is guarded, so a
		// rename out of the list is flagged (scripts/c2.sh matches no glob)
		"rename":     {"scripts/check.sh"},
		"delete":     {"tests/acceptance/a_test.go"},
		"acceptance": {"tests/acceptance/a_test.go", "tests/acceptance/api/b_test.go"},
		// the head's list drops .github/**, but the list is the base's;
		// the list itself is under the floor
		"list": {".agentbus/guardrails", ".github/x"},
		// the documented limit: diff-tree names the link, not its target
		"link": nil,
	}
	if len(got) != len(want) {
		t.Fatalf("judged %d heads, want %d: %+v", len(got), len(want), got)
	}
	for name, paths := range want {
		j := got[name]
		if j.Why != "" || !j.Classified {
			t.Errorf("%s: not classified: %+v", name, j)
		}
		if !slices.Equal(j.Guardrail, paths) {
			t.Errorf("%s: guardrail %q, want %q", name, j.Guardrail, paths)
		}
		if !j.CheckOnBase {
			t.Errorf("%s: scripts/check.sh on the base not seen", name)
		}
	}
}

// claude-bp §3.2: each head's review class from the same paths and list:
// risky on a guardrail path or a never-small one (review.NeverSmall), docs-only
// on documentation alone, normal otherwise.
func TestCheckConflictsClassesByPaths(t *testing.T) {
	w := newGuardWorld(t, true)
	got, why := CheckConflicts(context.Background(), ConflictCheck{Dir: w.work, Scratch: t.TempDir(), Env: w.env, Fetch: true}, w.mainTip,
		w.cands("hooks", "docs", "code", "proto", "rename", "link"))
	if why != "" {
		t.Fatalf("why %q", why)
	}
	want := map[string]review.Class{"hooks": review.Risky, "docs": review.DocsOnly, "code": review.Normal, "proto": review.Risky,
		"rename": review.Risky, "link": review.Normal}
	if len(got) != len(want) {
		t.Fatalf("judged %d heads, want %d", len(got), len(want))
	}
	for name, class := range want {
		if j := got[name]; j.Class != class {
			t.Errorf("%s: class %q, want %q", name, j.Class, class)
		}
		if it := got[name].Apply(bus.MergeItem{}); it.Class != string(class) {
			t.Errorf("%s: Apply wrote class %q, want %q", name, it.Class, class)
		}
	}
}

// With no list on the base the floor still applies, and a base without
// scripts/check.sh is told apart.
func TestCheckConflictsFloorWithoutList(t *testing.T) {
	w := newGuardWorld(t, false)
	got, _ := CheckConflicts(context.Background(), ConflictCheck{Dir: w.work, Scratch: t.TempDir(), Env: w.env, Fetch: true}, w.mainTip,
		w.cands("hooks", "delete"))
	if j := got["hooks"]; !j.Classified || !slices.Equal(j.Guardrail, []string{".claude/hooks/x"}) {
		t.Errorf("hooks without a list: %+v", j)
	}
	// tests/acceptance/** is in the default file, not the floor
	if j := got["delete"]; !j.Classified || len(j.Guardrail) != 0 {
		t.Errorf("delete without a list: %+v", j)
	}

	git(t, w.env, w.pusher, "rm", "-q", "scripts/check.sh")
	git(t, w.env, w.pusher, "commit", "-q", "-m", "no check")
	git(t, w.env, w.pusher, "push", "-q", "origin", "main")
	tip := git(t, w.env, w.pusher, "rev-parse", "HEAD")
	FetchBase(context.Background(), w.work, w.env, "main")
	got, _ = CheckConflicts(context.Background(), ConflictCheck{Dir: w.work, Scratch: t.TempDir(), Env: w.env, Fetch: true}, tip, w.cands("docs"))
	if j := got["docs"]; j.CheckOnBase || !j.Classified {
		t.Errorf("no check.sh on the base: %+v", j)
	}
}

// Fail-closed (F4): a list that is not a readable blob leaves every head
// unclassified, never classified clean.
func TestCheckConflictsUnreadableListIsUnclassified(t *testing.T) {
	w := newGuardWorld(t, false)
	p := w.pusher
	os.MkdirAll(filepath.Join(p, guardrail.Path), 0o755) // a directory, not a file
	os.WriteFile(filepath.Join(p, guardrail.Path, "x"), []byte("docs/**\n"), 0o644)
	git(t, w.env, p, "add", guardrail.Path)
	git(t, w.env, p, "commit", "-q", "-m", "list as a dir")
	git(t, w.env, p, "push", "-q", "origin", "main")
	tip := git(t, w.env, p, "rev-parse", "HEAD")
	FetchBase(context.Background(), w.work, w.env, "main")
	got, why := CheckConflicts(context.Background(), ConflictCheck{Dir: w.work, Scratch: t.TempDir(), Env: w.env, Fetch: true}, tip, w.cands("docs", "hooks"))
	if why != "" {
		t.Fatalf("why %q", why)
	}
	for _, n := range []string{"docs", "hooks"} {
		if j := got[n]; j.Classified || j.Why != "" || j.Class != review.Risky {
			t.Errorf("%s with an unreadable list: %+v (want unclassified and risky)", n, j)
		}
	}
}

// Fail-closed (F4): a diff-tree that exits non-zero leaves the head
// unclassified; the conflict judgement itself still stands.
func TestCheckConflictsDiffTreeFailureIsUnclassified(t *testing.T) {
	w := newGuardWorld(t, true)
	real, err := lookIn(w.env, "git")
	if err != nil {
		t.Fatal(err)
	}
	fake := t.TempDir()
	script := "#!/bin/sh\ncase \"$*\" in\n*diff-tree*) echo boom >&2; exit 128;;\nesac\nexec " + real + " \"$@\"\n"
	os.WriteFile(filepath.Join(fake, "git"), []byte(script), 0o755)
	env := append(slices.DeleteFunc(slices.Clone(w.env), func(kv string) bool { return strings.HasPrefix(kv, "PATH=") }), "PATH="+fake+":"+os.Getenv("PATH"))
	got, why := CheckConflicts(context.Background(), ConflictCheck{Dir: w.work, Scratch: t.TempDir(), Env: env, Fetch: true}, w.mainTip, w.cands("docs"))
	if why != "" {
		t.Fatalf("why %q", why)
	}
	if j := got["docs"]; j.Classified || j.Why != "" || j.Conflict {
		t.Errorf("diff-tree failed: %+v", j)
	}
}

// The isolated repository runs no program from the services' checkout: a
// core.fsmonitor set there never runs.
func TestCheckConflictsRunsNoFsmonitor(t *testing.T) {
	w := newGuardWorld(t, true)
	marker := filepath.Join(t.TempDir(), "fsmonitor-ran")
	hook := filepath.Join(t.TempDir(), "fsmon.sh")
	os.WriteFile(hook, []byte("#!/bin/sh\necho \"$PWD $* $(ps -o args= $PPID)\" >> "+marker+"\n"), 0o755)
	git(t, w.env, w.work, "config", "core.fsmonitor", hook)
	got, _ := CheckConflicts(context.Background(), ConflictCheck{Dir: w.work, Scratch: t.TempDir(), Env: w.env, Fetch: true}, w.mainTip, w.cands("hooks"))
	if j := got["hooks"]; !j.Classified {
		t.Fatalf("hooks: %+v", j)
	}
	if _, err := os.Stat(marker); err == nil {
		b, _ := os.ReadFile(marker)
		t.Fatalf("core.fsmonitor of the services checkout ran: %s", b)
	}
}

// Apply copies a judgement's classification onto its row: NoCheckRun only
// with check.sh on the base and no CI on the head (§1.5).
func TestJudgedApply(t *testing.T) {
	j := Judged{Guardrail: []string{"scripts/check.sh"}, Classified: true, CheckOnBase: true}
	for _, c := range []struct {
		ci         string
		checkOn    bool
		noCheckRun bool
	}{{CINone, true, true}, {CIGreen, true, false}, {CIRed, true, false}, {CIUnread, true, false}, {CINone, false, false}} {
		j.CheckOnBase = c.checkOn
		got := j.Apply(bus.MergeItem{Number: 1, CI: c.ci})
		if got.NoCheckRun != c.noCheckRun || !got.Classified || !slices.Equal(got.Guardrail, j.Guardrail) || got.Number != 1 {
			t.Errorf("CI %s, check.sh on the base %v: %+v", c.ci, c.checkOn, got)
		}
	}
	if got := (Judged{}).Apply(bus.MergeItem{CI: CINone}); got.Classified || got.GuardrailChange() == false {
		t.Errorf("an unclassified judgement: %+v", got)
	}
}
