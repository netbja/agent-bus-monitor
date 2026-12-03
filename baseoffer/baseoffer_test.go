package baseoffer

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
)

// repo is a git repository whose origin refs are set by hand: refs maps a
// remote branch to how many commits it has past the root (all on one line).
func repo(t *testing.T, refs map[string]int) string {
	t.Helper()
	dir := t.TempDir()
	git := func(args ...string) string {
		cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	git("init", "-q")
	most := 0
	for _, n := range refs {
		most = max(most, n)
	}
	var commits []string
	for i := 0; i <= most; i++ {
		git("commit", "-q", "--allow-empty", "-m", "c")
		commits = append(commits, git("rev-parse", "HEAD"))
	}
	for b, n := range refs {
		git("update-ref", "refs/remotes/origin/"+b, commits[n])
	}
	return dir
}

func env(t *testing.T, tpl string) (func(string) string, string) {
	t.Helper()
	dir := t.TempDir()
	e := map[string]string{"AGENTBUS_PROJECTS_DIR": dir, "XDG_CONFIG_HOME": t.TempDir(), "HOME": t.TempDir()}
	if tpl != "" {
		if err := os.WriteFile(filepath.Join(dir, "demo.toml"), []byte(tpl), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return func(k string) string { return e[k] }, dir
}

func tplIn(dir string) string {
	return "name = \"demo\"\nworking_dir = \"" + dir + "\"\n\n[[tabs]]\nname = \"coder\"\ncommand = \"x\"\n"
}

// §4 (b): each of dev, develop and development alone, ahead of the base,
// is offered; one equal to the base, one not ahead, or absent is not.
func TestAheadIn(t *testing.T) {
	ctx := context.Background()
	for _, c := range []string{"dev", "develop", "development"} {
		got, err := AheadIn(ctx, repo(t, map[string]int{"main": 1, c: 4}), "main")
		if err != nil || !reflect.DeepEqual(got, []Ahead{{c, 3}}) {
			t.Errorf("%s alone: %+v %v", c, got, err)
		}
	}
	got, err := AheadIn(ctx, repo(t, map[string]int{"main": 2, "develop": 6, "dev": 9, "development": 1}), "main")
	if err != nil || !reflect.DeepEqual(got, []Ahead{{"dev", 7}, {"develop", 4}}) {
		t.Errorf("several, in candidate order, the one behind left out: %+v %v", got, err)
	}
	if got, err := AheadIn(ctx, repo(t, map[string]int{"dev": 3, "develop": 5}), "dev"); err != nil || !reflect.DeepEqual(got, []Ahead{{"develop", 2}}) {
		t.Errorf("the base itself is never a candidate: %+v %v", got, err)
	}
	if got, err := AheadIn(ctx, repo(t, map[string]int{"dev": 3}), "main"); err != nil || got != nil {
		t.Errorf("no origin/<base>: no signal: %+v %v", got, err)
	}
}

// §4 (a): only a fresh record's pr_bases, all on one branch other than the
// base, names it.
func TestPRSignal(t *testing.T) {
	now := time.UnixMilli(50_000_000)
	fresh := func(b map[string]int) *bus.MergeQueueRecord {
		at := now.Add(-time.Minute).UnixMilli()
		return &bus.MergeQueueRecord{ItemsAt: at, AttemptedAt: at, PRBases: b}
	}
	for name, c := range map[string]struct {
		rec    *bus.MergeQueueRecord
		branch string
		n      int
	}{
		"all to dev":        {fresh(map[string]int{"dev": 3}), "dev", 3},
		"split":             {fresh(map[string]int{"dev": 3, "release": 1}), "", 0},
		"all to the base":   {fresh(map[string]int{"main": 3}), "", 0},
		"none open":         {fresh(map[string]int{}), "", 0},
		"no field":          {fresh(nil), "", 0},
		"no record":         {nil, "", 0},
		"a failed pass":     {&bus.MergeQueueRecord{ItemsAt: 1, AttemptedAt: now.UnixMilli(), Reason: "gh", PRBases: map[string]int{"dev": 3}}, "", 0},
		"stale":             {&bus.MergeQueueRecord{ItemsAt: now.Add(-11 * time.Minute).UnixMilli(), AttemptedAt: now.Add(-11 * time.Minute).UnixMilli(), PRBases: map[string]int{"dev": 3}}, "", 0},
		"a zero count":      {fresh(map[string]int{"dev": 0}), "", 0},
		"not a branch name": {fresh(map[string]int{"a..b": 2}), "", 0},
	} {
		if b, n := PRSignal(c.rec, now, "main"); b != c.branch || n != c.n {
			t.Errorf("%s: %q %d, want %q %d", name, b, n, c.branch, c.n)
		}
	}
}

// Compute: no offer without a template, or with a template that has a base;
// (a) names its branch whatever (b) finds; (b) alone names every candidate.
func TestCompute(t *testing.T) {
	ctx := context.Background()
	now := time.UnixMilli(50_000_000)
	at := now.Add(-time.Minute).UnixMilli()
	r := repo(t, map[string]int{"main": 1, "dev": 39, "develop": 5})
	e, _ := env(t, "")
	if _, ok, err := Compute(ctx, e, "demo", nil, now); ok || err != nil {
		t.Fatalf("no template: %v %v", ok, err)
	}
	e, _ = env(t, "name = \"demo\"\nworking_dir = \""+r+"\"\n\n[delivery]\nbase = \"main\"\n")
	if _, ok, err := Compute(ctx, e, "demo", nil, now); ok || err != nil {
		t.Fatalf("a base in the template: %v %v", ok, err)
	}
	e, _ = env(t, tplIn(r))
	o, ok, err := Compute(ctx, e, "demo", nil, now)
	if err != nil || !ok || o.Base != "main" || o.Source != "default" || !reflect.DeepEqual(o.Ahead, []Ahead{{"dev", 38}, {"develop", 4}}) || o.PRBranch != "" {
		t.Fatalf("(b): %+v %v %v", o, ok, err)
	}
	if !reflect.DeepEqual(o.Branches(), []string{"dev", "develop"}) || o.Key() != `demo:["dev","develop"]` {
		t.Fatalf("branches %v key %q", o.Branches(), o.Key())
	}
	if want := "demo delivers to main (default), but origin/dev is 38 commits ahead of main, origin/develop 4: deliver to which?"; o.Text() != want {
		t.Fatalf("text %q", o.Text())
	}
	rec := &bus.MergeQueueRecord{ItemsAt: at, AttemptedAt: at, PRBases: map[string]int{"release": 3}}
	o, ok, _ = Compute(ctx, e, "demo", rec, now)
	if !ok || o.PRBranch != "release" || !reflect.DeepEqual(o.Branches(), []string{"release"}) || o.Key() != `demo:["release"]` ||
		o.Text() != "demo delivers to main (default), but 3 open PRs target release: deliver to release?" {
		t.Fatalf("(a) over (b): %+v %q", o, o.Text())
	}
	one := repo(t, map[string]int{"main": 1, "dev": 39})
	e, _ = env(t, tplIn(one))
	o, ok, _ = Compute(ctx, e, "demo", nil, now)
	if !ok || o.Text() != "demo delivers to main (default), but origin/dev is 38 commits ahead of main: deliver to dev?" {
		t.Fatalf("one candidate: %q", o.Text())
	}
	none := repo(t, map[string]int{"main": 3, "dev": 3})
	e, _ = env(t, tplIn(none))
	if o, ok, err := Compute(ctx, e, "demo", nil, now); ok || err != nil {
		t.Fatalf("nothing ahead: %+v %v", o, err)
	}
}

// reviewer-codex on r2: a branch name may hold a comma, so the key tells a
// one-branch offer of "dev,develop" from the two-branch offer {dev, develop}.
func TestKeyIsUnambiguous(t *testing.T) {
	pr := Offer{Project: "demo", PRBranch: "dev,develop", PRCount: 1}
	two := Offer{Project: "demo", Ahead: []Ahead{{"develop", 1}, {"dev", 2}}}
	if pr.Key() == two.Key() {
		t.Fatalf("one key for both: %q", pr.Key())
	}
	if two.Key() != `demo:["dev","develop"]` || pr.Key() != `demo:["dev,develop"]` {
		t.Fatalf("keys %q %q", two.Key(), pr.Key())
	}
}
