package backup

import (
	"context"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/netbja/agent-bus-monitor/bus"
)

// project-lifecycle §2.5: where a restore puts a history, and of which.

// diskOf is every file under dir, name -> body, dot ones too.
func diskOf(t *testing.T, dir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := os.ReadFile(p)
		rel, _ := filepath.Rel(dir, p)
		out[filepath.ToSlash(rel)] = string(b)
		return err
	})
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return out
}

var (
	withID     = map[string]string{"board": "B", "project-id": idA}
	withoutID  = map[string]string{"board": "B"}
	olderFiles = map[string]string{"2026-11-03.jsonl": "older", "gaps.jsonl": "gap", "cursor.json": "{}"}
	// A backup of between the project ids and the rule: all of history/.
	mixed = map[string]string{idA + "/2026-11-03.jsonl": "its own", idB + "/2026-11-02.jsonl": "another's", "2026-11-01.jsonl": "set apart", "gaps.jsonl": "set apart"}
)

func TestRestoreAndTheProjectsHistory(t *testing.T) {
	apart := map[string]string{"2026-11-03.jsonl": "another project's leftover", ".restore/2026-01-01.jsonl": "one a crash left"}
	own := map[string]string{idA + "/2026-11-03.jsonl": "its own"}
	for name, c := range map[string]struct {
		records, hist map[string]string
		o             RestoreOptions
		writes        map[string]string // under history/, besides what was there
		imports       map[string]string // the files Import is given
		says          string            // once
		refused       int
	}{
		"its own archive":               {records: withID, hist: own, writes: own},
		"its own, files alone":          {records: withID, hist: own, o: RestoreOptions{FilesOnly: true}, writes: own},
		"its own, keys alone":           {records: withID, hist: own, o: RestoreOptions{RedisOnly: true}},
		"its own among others":          {records: withID, hist: mixed, writes: own, says: "set apart in the backup"},
		"the name's alone, under an id": {records: withID, hist: olderFiles, says: "set apart in the backup"},
		"of before ids":                 {records: withoutID, hist: olderFiles, imports: olderFiles, says: "history: 7 entries copied to "},
		"of before ids, files alone":    {records: withoutID, hist: olderFiles, o: RestoreOptions{FilesOnly: true}, says: "its history is left out: the backup is from before"},
		"of before ids, keys alone":     {records: withoutID, hist: olderFiles, o: RestoreOptions{RedisOnly: true}},
		"of before ids, no key":         {records: nil, hist: olderFiles, says: "its history is left out: no key"},
		"of before ids, dry run":        {records: withoutID, hist: olderFiles, o: RestoreOptions{DryRun: true}, says: "would be copied"},
		"no key, dry run":               {records: nil, hist: olderFiles, o: RestoreOptions{DryRun: true}, says: "its history is left out: no key"},
		"another's, no id in the keys":  {records: withoutID, hist: map[string]string{idB + "/2026-11-02.jsonl": "another's"}, says: "set apart in the backup"},
		"a malformed id in a path":      {records: withID, hist: map[string]string{strings.ToUpper(idB) + "/2026-11-02.jsonl": "whose?"}, says: "not a project's archive"},
		"a malformed id in a path, files alone": {records: withID, hist: map[string]string{"x/2026-11-02.jsonl": "whose?"},
			o: RestoreOptions{FilesOnly: true}, says: "not a project's archive"},
		"a malformed id in the keys": {records: map[string]string{"board": "B", "project-id": "../" + idA[3:]}, hist: olderFiles, says: "project id is malformed", refused: 1},
	} {
		t.Run(name, func(t *testing.T) {
			w := newRestoreWorldWith(t, "", c.records, c.hist)
			root := filepath.Join(w.loc.StateDir("demo"), "history")
			putFiles(t, root, apart)
			rep, out, err := w.run(c.o)
			if err != nil || rep.Refused != c.refused {
				t.Fatalf("%+v %v\n%s", rep, err, out)
			}
			want := maps.Clone(c.writes)
			if want == nil {
				want = map[string]string{}
			}
			want["2026-11-03.jsonl"] = apart["2026-11-03.jsonl"]
			got := diskOf(t, root)
			if c.imports == nil { // what a crash left goes with the next one unpacked
				want[".restore/2026-01-01.jsonl"] = apart[".restore/2026-01-01.jsonl"]
			}
			if !maps.Equal(got, want) {
				t.Errorf("history/ holds %v, want %v", got, want)
			}
			if c.says != "" && strings.Count(out, c.says) != 1 {
				t.Errorf("%q is not said once:\n%s", c.says, out)
			}
			id := w.broker.keys["demo"]["demo:project-id"]
			if c.imports == nil {
				if len(w.broker.imports) != 0 || c.records["project-id"] == "" && id != "" {
					t.Errorf("imports %v, id %q", w.broker.imports, id)
				}
				return
			}
			if len(w.broker.imports) != 1 {
				t.Fatalf("imports %v\n%s", w.broker.imports, out)
			}
			i := w.broker.imports[0]
			if i.project != "demo" || i.root != root || !bus.ValidProjectID(i.id) || i.id != id || !maps.Equal(i.files, c.imports) {
				t.Errorf("imported %+v, the project's id is %q", i, id)
			}
			if strings.Contains(out, "written meanwhile") {
				t.Errorf("the id it drew is said to be another's:\n%s", out)
			}
		})
	}
}

// Two restores of a backup of before ids are two projects.
func TestRestoreDrawsAnIDEachTime(t *testing.T) {
	var ids []string
	for range 2 {
		w := newRestoreWorldWith(t, "", withoutID, olderFiles)
		if _, out, err := w.run(RestoreOptions{}); err != nil || len(w.broker.imports) != 1 {
			t.Fatalf("%v\n%s", err, out)
		}
		ids = append(ids, w.broker.imports[0].id)
	}
	if ids[0] == ids[1] {
		t.Fatalf("the same id twice: %s", ids[0])
	}
}

func TestRestoreSaysWhatItLeftBehind(t *testing.T) {
	w := newRestoreWorldWith(t, "", withoutID, olderFiles)
	w.broker.left = 3
	if rep, out, err := w.run(RestoreOptions{}); err != nil || rep.Refused != 0 || !strings.Contains(out, "3 entries stay in the backup alone") {
		t.Fatalf("%+v %v\n%s", rep, err, out)
	}
}

// A history that could not be copied is counted refused, and nothing of it
// stays on this host: the keys and the other files are restored.
func TestRestoreSaysAHistoryItCouldNotCopy(t *testing.T) {
	for name, arrange := range map[string]func(w *restoreWorld){
		"the copy fails": func(w *restoreWorld) { w.broker.noImport = errors.New("the lease is held") },
		"the files cannot be unpacked": func(w *restoreWorld) {
			dir := w.loc.StateDir("demo")
			os.MkdirAll(filepath.Dir(dir), 0o700)
			os.WriteFile(dir, nil, 0o600) // a file where its state goes
		},
	} {
		t.Run(name, func(t *testing.T) {
			w := newRestoreWorldWith(t, "", withoutID, olderFiles)
			arrange(w)
			rep, out, err := w.run(RestoreOptions{})
			if err != nil || rep.Refused != 1 || strings.Join(rep.Restored, ",") != "demo,quiet" || strings.Count(out, "its history was not restored") != 1 {
				t.Fatalf("%+v %v\n%s", rep, err, out)
			}
			if name != "the copy fails" {
				if len(w.broker.imports) != 0 {
					t.Errorf("imported %v", w.broker.imports)
				}
			} else if got := diskOf(t, filepath.Join(w.loc.StateDir("demo"), "history")); len(got) != 0 {
				t.Errorf("left %v", got)
			}
			if read(t, filepath.Join(w.loc.ProjectsDir, "demo.toml")) == "" {
				t.Error("the template was not restored")
			}
		})
	}
}

// An interrupted restore begins nothing more: no other project, no file. What
// it had unpacked is removed.
func TestAnInterruptedRestoreStopsThere(t *testing.T) {
	for name, c := range map[string]struct {
		at      string
		o       RestoreOptions
		imports int
		files   bool
	}{
		"while the first project's keys are written": {at: "restore demo"},
		"while the only one's are":                   {at: "restore demo", o: RestoreOptions{Projects: []string{"demo"}}},
		"while its last keys are, keys alone":        {at: "restore demo", o: RestoreOptions{RedisOnly: true, Projects: []string{"demo"}}},
		"while the history is copied":                {at: "import", imports: 1, files: true},
	} {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			w := newRestoreWorldWith(t, "", withoutID, olderFiles)
			w.broker.during = func(step string) {
				if step == c.at {
					cancel()
				}
			}
			rep, out, err := w.runUntil(ctx, c.o)
			if !errors.Is(err, context.Canceled) || len(rep.Restored) != 0 || strings.Contains(out, "agentbus up") {
				t.Fatalf("%+v %v\n%s", rep, err, out)
			}
			if !strings.Contains(out, "demo: 1 key restored") || len(w.broker.imports) != c.imports || strings.Contains(out, "quiet:") != c.files {
				t.Errorf("imports %v\n%s", w.broker.imports, out)
			}
			if _, err := os.Stat(filepath.Join(w.loc.ProjectsDir, "demo.toml")); (err == nil) != c.files {
				t.Errorf("the template: %v", err)
			}
			if got := diskOf(t, filepath.Join(w.loc.StateDir("demo"), "history")); len(got) != 0 {
				t.Errorf("left %v", got)
			}
		})
	}
}
