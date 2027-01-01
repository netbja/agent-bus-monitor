package busmon

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/mergequeue"
)

// mb1 (§3): what the dispatcher's conflict check finds, on a real repository, as the
// row's JSON.

type gitRepo struct {
	t   *testing.T
	dir string
}

func (g gitRepo) git(args ...string) string {
	g.t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = g.dir
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1", "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
	out, err := cmd.CombinedOutput()
	if err != nil {
		g.t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func (g gitRepo) put(path, text string) {
	g.t.Helper()
	p := filepath.Join(g.dir, path)
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		g.t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(text), 0o600); err != nil {
		g.t.Fatal(err)
	}
}

func (g gitRepo) commit(msg string) string {
	g.git("add", "-A")
	g.git("commit", "-q", "--allow-empty", "-m", msg)
	return g.git("rev-parse", "HEAD")
}

func TestMb1TheTwoFacts(t *testing.T) {
	forPR(t, "mb1")
	g := gitRepo{t, t.TempDir()}
	g.git("init", "-q", "-b", "dev")
	g.put("a.go", "one\ntwo\nthree\n")
	g.put("old.go", "x\ny\n")
	g.put("kept.go", "k\n")
	first := g.commit("first")
	branch := func(name string) { g.git("checkout", "-q", "-b", name, first) }

	branch("same")
	g.put("b.go", "b\n")
	same := g.commit("b, here under another id")
	branch("empty")
	empty := g.commit("nothing")
	branch("one-more")
	g.put("b.go", "b\n")
	g.put("c.go", "c\n")
	oneMore := g.commit("b and c")
	branch("one-less")
	g.put("b.go", "b\n")
	g.git("rm", "-q", "kept.go")
	oneLess := g.commit("b, without kept")
	branch("sizes")
	g.put("a.go", "one\n2\nthree\nfour\n")         // +2 -1
	g.git("rm", "-q", "old.go")                    // -2
	g.put("pic.bin", "\x00\x01\x02")               // a file with no lines
	g.put("dir/a name\twith\nboth.go", "z\n")      // +1: git quotes it but for -z
	g.put("cmd/testdata/one.golden", "g\ng\n")     // test data
	g.put("testdata/deep/two.golden", "g\n")       // test data
	g.put("cmd/testdata_test.go", "package x\n\n") // +2: no folder testdata
	g.git("mv", "kept.go", "moved.go")             // two files, +1 -1
	sizes := g.commit("sizes")
	branch("conflict")
	g.put("b.go", "another b\n")
	conflict := g.commit("b, otherwise")

	g.git("checkout", "-q", "dev")
	g.put("b.go", "b\n")
	tip := g.commit("b")

	heads := map[string]string{"same": same, "empty": empty, "one-more": oneMore, "one-less": oneLess, "sizes": sizes, "conflict": conflict}
	var cands []mergequeue.Candidate
	for k, h := range heads {
		cands = append(cands, mergequeue.Candidate{Key: k, Branch: k, Head: h})
	}
	got, why := mergequeue.CheckConflicts(context.Background(), mergequeue.ConflictCheck{Dir: g.dir, Scratch: t.TempDir(), Env: os.Environ(), Call: 20 * time.Second}, tip, cands)
	if why != "" {
		t.Fatalf("setup: nothing is judged: %s", why)
	}
	if !got["conflict"].Conflict {
		t.Fatalf("setup: no conflict: %+v", got["conflict"])
	}
	n := func(files, added, deleted, data float64) map[string]any {
		return map[string]any{"files": files, "added": added, "deleted": deleted, "test_data": data}
	}
	for k, want := range map[string]struct {
		adds bool
		size map[string]any
	}{
		"same":     {true, n(1, 1, 0, 0)},
		"empty":    {true, n(0, 0, 0, 0)},
		"one-more": {false, n(2, 2, 0, 0)},
		"one-less": {false, n(2, 1, 1, 0)},
		"sizes":    {false, n(7, 6, 4, 2)},
		"conflict": {false, n(1, 1, 0, 0)},
	} {
		if got[k].Why != "" {
			t.Fatalf("setup: %s is not judged: %s", k, got[k].Why)
		}
		raw, err := json.Marshal(got[k].Apply(bus.MergeItem{Number: 1, Head: heads[k]}))
		if err != nil {
			t.Fatal(err)
		}
		row := map[string]any{}
		if err := json.Unmarshal(raw, &row); err != nil {
			t.Fatal(err)
		}
		if _, there := row["adds_nothing"]; there != want.adds || there && row["adds_nothing"] != true {
			t.Errorf("%s: adds_nothing is %v (there: %v), want %v", k, row["adds_nothing"], there, want.adds)
		}
		if !reflect.DeepEqual(row["size"], want.size) {
			t.Errorf("%s: its size is %v, want %v", k, row["size"], want.size)
		}
	}
}

// A head with no common ancestor has no merge base: its size cannot be told, and a
// size that is not known is left out.
func TestMb1AFactThatCannotBeReadIsLeftOut(t *testing.T) {
	forPR(t, "mb1")
	g := gitRepo{t, t.TempDir()}
	g.git("init", "-q", "-b", "dev")
	g.put("a.go", "a\n")
	tip := g.commit("first")
	g.git("checkout", "-q", "--orphan", "other")
	g.put("b.go", "b\n")
	head := g.commit("no parent in common")
	got, why := mergequeue.CheckConflicts(context.Background(), mergequeue.ConflictCheck{Dir: g.dir, Scratch: t.TempDir(), Env: os.Environ(), Call: 20 * time.Second}, tip,
		[]mergequeue.Candidate{{Key: "1", Branch: "other", Head: head}})
	if why != "" {
		t.Fatalf("setup: nothing is judged: %s", why)
	}
	raw, err := json.Marshal(got["1"].Apply(bus.MergeItem{Number: 1, Head: head}))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), `"size"`) || strings.Contains(string(raw), "adds_nothing") {
		t.Errorf("a size that cannot be told is given: %s", raw)
	}
}
