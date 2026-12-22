package backup

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/netbja/agent-bus-monitor/bus"
)

// project-lifecycle §2.5: a backup holds a project's own archive alone.

const (
	idA = "0123456789abcdef0123456789abcdef"
	idB = "fedcba9876543210fedcba9876543210"
)

// putFiles writes name -> text under dir.
func putFiles(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, c := range files {
		p := filepath.Join(dir, filepath.FromSlash(name))
		os.MkdirAll(filepath.Dir(p), 0o700)
		if err := os.WriteFile(p, []byte(c), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

// historyPlan is plan's with demo named id on the broker, its state under the
// directory returned.
func historyPlan(t *testing.T, id string) (Plan, string) {
	t.Helper()
	state := t.TempDir()
	p := plan(t, "demo", "quiet")
	dump := p.Dump
	p.Dump = func(ctx context.Context, project string) (bus.ProjectDump, error) {
		d, err := dump(ctx, project)
		if project == "demo" {
			d.ID = id
		}
		return d, err
	}
	p.StateDir = func(project string) string { return filepath.Join(state, project) }
	return p, filepath.Join(state, "demo", "history")
}

// historyOf runs p and gives the history members, name -> body, and what of
// the manifest's LeftOut is history.
func historyOf(t *testing.T, p Plan) (map[string]string, []LeftOut) {
	t.Helper()
	res, err := Run(context.Background(), t.TempDir(), p)
	if err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(res.Path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	m, err := Verify(f)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(res.Path)
	_, all := members(t, b)
	got := map[string]string{}
	for name, c := range all {
		if strings.HasPrefix(name, "state/") {
			got[name] = c
		}
	}
	var left []LeftOut
	for _, l := range m.LeftOut {
		if strings.HasPrefix(l.Path, "state/") {
			left = append(left, l)
		}
	}
	if !slices.Equal(left, res.Left) {
		t.Errorf("the manifest leaves out %v, the result says %v", left, res.Left)
	}
	if m.LeftOut[0].Path != "redis.env" {
		t.Errorf("the plan's own left out is lost: %v", m.LeftOut)
	}
	return got, left
}

func TestABackupTakesTheProjectsOwnArchiveAlone(t *testing.T) {
	p, root := historyPlan(t, idA)
	putFiles(t, root, map[string]string{
		"2026-11-01.jsonl": "set apart", "gaps.jsonl": "set apart", "cursor.json": "set apart", ".lock": "",
		idB + "/2026-11-02.jsonl": "another project's",
		idA + "/2026-11-03.jsonl": "its own", idA + "/cursor.json": "{}", idA + "/.lock": "",
	})
	got, left := historyOf(t, p)
	if len(got) != 2 || got["state/demo/history/"+idA+"/2026-11-03.jsonl"] != "its own" || got["state/demo/history/"+idA+"/cursor.json"] != "{}" {
		t.Errorf("members %v", got)
	}
	if len(left) != 0 {
		t.Errorf("left out %v", left)
	}
}

func TestABackupLeavesOutAnArchiveNobodyNames(t *testing.T) {
	older := map[string]string{"2026-11-01.jsonl": "whose?", "cursor.json": "{}"}
	for name, c := range map[string]struct {
		id    string
		files map[string]string
		left  bool
	}{
		"no id yet":                       {"", older, true},
		"no id, another project's":        {"", map[string]string{idB + "/2026-11-01.jsonl": "whose?"}, true},
		"an id, its archive not made yet": {idA, older, true},
		"no history":                      {"", nil, false},
		"no history under an id":          {idA, nil, false},
		"a lock alone":                    {"", map[string]string{".lock": ""}, false},
	} {
		t.Run(name, func(t *testing.T) {
			p, root := historyPlan(t, c.id)
			putFiles(t, root, c.files)
			got, left := historyOf(t, p)
			if len(got) != 0 {
				t.Errorf("members %v", got)
			}
			if c.left != (len(left) == 1) || c.left && (left[0].Path != "state/demo/history" || !strings.Contains(left[0].Why, "dispatcher")) {
				t.Errorf("left out %v", left)
			}
		})
	}
}

// A history that cannot be read fails the run (reviewer-codex): never an
// archive that silently lacks part of it. What is not the project's is not
// read at all.
func TestABackupFailsOnAnUnreadableHistory(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads a 0000 folder")
	}
	for name, c := range map[string]struct {
		id, closed string
		fails      bool
	}{
		"its own archive's folder":  {idA, idA + "/sub", true},
		"its own archive":           {idA, idA, true},
		"with no id, the whole":     {"", ".", true},
		"another project's archive": {idA, idB, false},
	} {
		t.Run(name, func(t *testing.T) {
			p, root := historyPlan(t, c.id)
			putFiles(t, root, map[string]string{idA + "/2026-11-03.jsonl": "its own", idA + "/sub/x.jsonl": "its own", idB + "/x.jsonl": "another's"})
			dir := filepath.Join(root, c.closed)
			os.Chmod(dir, 0o000)
			t.Cleanup(func() { os.Chmod(dir, 0o700) })
			out := t.TempDir()
			_, err := Run(context.Background(), out, p)
			if c.fails != (err != nil) || err != nil && !strings.Contains(err.Error(), "demo's history") {
				t.Fatalf("run: %v", err)
			}
			if es, _ := os.ReadDir(out); c.fails && len(es) != 0 {
				t.Fatalf("%d files left", len(es))
			}
		})
	}
}
