package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// plan draft --from <file> is <file>@HEAD (plan-lifecycle §A4, the person's
// follow-up): refused while the file has uncommitted changes, naming it;
// accepted on any branch, pushed or not, recording path, full commit and
// blob; and the draft it records loads once approved.
func TestPlanLoadOfADraftFromAFile(t *testing.T) {
	b := draftBus(t)
	ctx := context.Background()
	repo := newDraftRepo(t)
	repo.commit(map[string]string{"docs/plans/v0.json": draftPlanV0, "BUILD.md": draftBuildMD})
	repo.git("checkout", "-qb", "plan/v1") // a local branch, never pushed: no remote at all
	sha := repo.commit(map[string]string{"docs/plans/v0.json": strings.Replace(draftPlanV0, "Store", "Storage", 1)})
	file := filepath.Join(repo.dir, "docs/plans/v0.json")
	committed, _ := os.ReadFile(file)

	for name, dirty := range map[string]func(){
		"modified": func() { os.WriteFile(file, append(committed, ' '), 0o644) },
		"staged":   func() { os.WriteFile(file, append(committed, ' '), 0o644); repo.git("add", "docs/plans/v0.json") },
		"untracked": func() {
			os.WriteFile(filepath.Join(repo.dir, "docs/plans/v9.json"), committed, 0o644)
			file = filepath.Join(repo.dir, "docs/plans/v9.json")
		},
	} {
		dirty()
		path := strings.TrimPrefix(file, repo.dir+"/")
		code, _, errw := planAs(t, b, repo.dir, "architect", "draft", "--from", path)
		if code == 0 || !strings.Contains(errw, path+" has uncommitted changes: commit it on any branch, then run plan draft again") {
			t.Errorf("%s: %d %q", name, code, errw)
		}
		if _, ok, _ := b.PlanDraft(ctx); ok {
			t.Fatalf("%s: a draft was recorded", name)
		}
		repo.git("reset", "-q", "--hard")
		os.Remove(filepath.Join(repo.dir, "docs/plans/v9.json"))
		file = filepath.Join(repo.dir, "docs/plans/v0.json")
	}
	for _, bad := range [][]string{{"draft", "--from", "docs/plans/v0.json@HEAD"}, {"draft", "--from", "docs/plans/v0.json", "docs/plans/v0.json@HEAD"}} {
		if code, _, _ := planAs(t, b, repo.dir, "architect", bad...); code == 0 {
			t.Errorf("%v accepted", bad)
		}
	}

	d := mustDraft(t, b, repo.dir, "architect", "--from", "docs/plans/v0.json")
	rec, ok, err := b.PlanDraft(ctx)
	blob := repo.git("rev-parse", sha+":docs/plans/v0.json")
	if err != nil || !ok || rec.Path != "docs/plans/v0.json" || rec.Commit != sha || rec.Blob != blob || rec.QID != d.QID {
		t.Fatalf("the record: %+v %v (want commit %s blob %s)", rec, err, sha, blob)
	}
	if _, _, err := b.Answer(ctx, d.Ask, d.QID, "charlie", "yes", ""); err != nil {
		t.Fatal(err)
	}
	if code, out, errw := planAs(t, b, repo.dir, "master", "load"); code != 0 || !strings.Contains(out, "from docs/plans/v0.json@"+sha[:7]+", the draft the person approved") {
		t.Fatalf("load: %d %q %q", code, out, errw)
	}
}

// The task's check (plan v0.36, plan-lifecycle-3): plan load without an
// approved draft is refused, and writes nothing. With no draft, with a
// draft not yet approved (and the asker's own yes), and by the old
// <path>@<commit> form, which is refused even once the draft is approved;
// then the approved draft loads (plan-lifecycle §A4, Q2).
func TestPlanLoadRefusedWithoutAnApprovedDraft(t *testing.T) {
	b := draftBus(t)
	ctx := context.Background()
	repo := newDraftRepo(t)
	sha := repo.commit(map[string]string{"docs/plans/v0.json": draftPlanV0, "BUILD.md": draftBuildMD})
	ref := "docs/plans/v0.json@" + sha
	refused := func(why string, args []string, want string) {
		t.Helper()
		code, out, errw := planAs(t, b, repo.dir, "master", append([]string{"load"}, args...)...)
		if code == 0 || !strings.Contains(errw, want) {
			t.Fatalf("%s: %d %q %q, want %q", why, code, out, errw, want)
		}
		if _, ok, _ := b.Plan(ctx); ok {
			t.Fatalf("%s: a refused load wrote the plan", why)
		}
	}
	refused("no draft", nil, "no draft is recorded")
	refused("no draft, the old form", []string{ref}, "plans are adopted through a draft and the person's yes")
	d := mustDraft(t, b, repo.dir, "architect", "--from", "docs/plans/v0.json")
	refused("not approved", nil, "awaits the person's yes")
	refused("not approved, by qid", []string{d.QID}, "awaits the person's yes")
	if _, _, err := b.Answer(ctx, d.Ask, d.QID, "architect", "yes", ""); err != nil {
		t.Fatal(err)
	}
	if code, _, errw := planAs(t, b, repo.dir, "master", "load"); code == 0 {
		t.Fatalf("the asker's own yes loaded: %s", errw)
	}
	d = mustDraft(t, b, repo.dir, "architect", "--from", "docs/plans/v0.json")
	if _, _, err := b.Answer(ctx, d.Ask, d.QID, "charlie", "yes", ""); err != nil {
		t.Fatal(err)
	}
	refused("approved, the old form", []string{ref}, "plans are adopted through a draft and the person's yes")
	if code, out, errw := planAs(t, b, repo.dir, "master", "load"); code != 0 || !strings.Contains(out, "the draft the person approved") {
		t.Fatalf("the approved draft: %d %q %q", code, out, errw)
	}
}
