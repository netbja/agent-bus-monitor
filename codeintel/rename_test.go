package codeintel

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// renameWorld is an lspWorld whose a.go, b.go and c.go hold Foo, and whose
// server answers prepareRename at a.go's Foo; outside is a file in no
// worktree, nested a worktree inside the caller's.
type renameWorld struct {
	*lspWorld
	outside, nested string
	trees           Trees
}

const fooGo = "package a\n\nfunc Foo() {}\n"

func newRenameWorld(t *testing.T) *renameWorld {
	t.Helper()
	l := newLSPWorld(t)
	for _, f := range []string{"a.go", "b.go", "c.go"} {
		os.WriteFile(l.file(f), []byte(fooGo), 0o644)
	}
	os.Chmod(l.file("b.go"), 0o640)
	nested := l.file("nest") // a worktree inside the caller's, which git does not ignore here
	os.MkdirAll(nested, 0o755)
	os.WriteFile(filepath.Join(nested, "n.go"), []byte(fooGo), 0o644)
	os.MkdirAll(l.file("sub"), 0o755)
	os.WriteFile(l.file("sub/.git"), []byte("gitdir: /elsewhere\n\nfunc Foo() {}\n"), 0o644)
	os.MkdirAll(l.file("gen"), 0o755)
	os.WriteFile(l.file("gen/g.go"), []byte(fooGo), 0o644)
	outDir := resolve(t, t.TempDir())
	outside := filepath.Join(outDir, "o.go")
	os.WriteFile(outside, []byte(fooGo), 0o644)
	os.Symlink(outside, l.file("link.go")) // a file reaching outside
	os.Symlink(outDir, l.file("linkdir"))  // a directory reaching outside
	l.g.git("add", "a.go", "b.go", "c.go", "link.go", "linkdir")
	l.g.git("commit", "-qm", "foo")
	w := &renameWorld{lspWorld: l, outside: outside, nested: nested,
		trees: Trees{Project: "demo", List: []Worktree{l.w, {Path: nested, Branch: "n"}}}}
	return w
}

// snapshot is every file under the worktree and outside, with its content
// and mode.
func (w *renameWorld) snapshot() map[string]string {
	out := map[string]string{}
	for _, root := range []string{w.w.Path, filepath.Dir(w.outside)} {
		filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() && p == filepath.Join(w.w.Path, ".git") {
				return filepath.SkipDir // git's own files come and go: config alone is kept, below
			}
			if d.Type().IsRegular() {
				out[p] = fileState(p)
			}
			return nil
		})
	}
	cfg := filepath.Join(w.w.Path, ".git", "config")
	out[cfg] = fileState(cfg)
	return out
}

// fileState is a file's mode and content, or that it cannot be read.
func fileState(p string) string {
	fi, err := os.Stat(p)
	if err != nil {
		return "unreadable: " + err.Error()
	}
	b, _ := os.ReadFile(p)
	return fi.Mode().String() + " " + string(b)
}

// edit is one TextEdit renaming Foo (line 2, characters 5-8) to Bar.
const fooEdit = `{"range":{"start":{"line":2,"character":5},"end":{"line":2,"character":8}},"newText":"Bar"}`

func docEdit(path, version string, edits ...string) string {
	if len(edits) == 0 {
		edits = []string{fooEdit}
	}
	return `{"textDocument":{"uri":"` + fileURI(path) + `","version":` + version + `},"edits":[` + strings.Join(edits, ",") + `]}`
}

func changes(paths ...string) string {
	var es []string
	for _, p := range paths {
		es = append(es, `"`+fileURI(p)+`":[`+fooEdit+`]`)
	}
	return `{"changes":{` + strings.Join(es, ",") + `}}`
}

func documentChanges(entries ...string) string {
	return `{"documentChanges":[` + strings.Join(entries, ",") + `]}`
}

// rename asks the pool to rename a.go's Foo, the server answering edit.
func (w *renameWorld) rename(edit string) result {
	w.answer(map[string]string{"textDocument/prepareRename": lspRange(2, 5, 2, 8), "textDocument/rename": edit})
	c := atPos(w.file("a.go"), 3, 6)
	c.NewName, c.Trees = str("Bar"), &w.trees
	return w.p.Call(context.Background(), w.w, "rename", c)
}

// An edit wholly inside the caller's own task worktree is applied, each
// file's mode kept, the answer listing the files; a cross-file rename as
// gopls sends it, the opened file at version 1 and two unopened at 0 (r14),
// is applied; null versions too, and the same as changes.
func TestRenameEditApplied(t *testing.T) {
	for name, edit := range map[string]func(w *renameWorld) string{
		"documentChanges, gopls's versions": func(w *renameWorld) string {
			return documentChanges(docEdit(w.file("a.go"), "1"), docEdit(w.file("b.go"), "0"), docEdit(w.file("c.go"), "0"))
		},
		"documentChanges, null versions": func(w *renameWorld) string {
			return documentChanges(docEdit(w.file("a.go"), "null"), docEdit(w.file("b.go"), "null"), docEdit(w.file("c.go"), "null"))
		},
		"changes": func(w *renameWorld) string { return changes(w.file("a.go"), w.file("b.go"), w.file("c.go")) },
	} {
		t.Run(name, func(t *testing.T) {
			w := newRenameWorld(t)
			res := w.rename(edit(w))
			text := text0(res)
			if res.IsError || !strings.Contains(text, "renamed to Bar in 3 files:\na.go: 1 edit\nb.go: 1 edit\nc.go: 1 edit\ngit diff is the preview") {
				t.Fatalf("%q", text)
			}
			for _, f := range []string{"a.go", "b.go", "c.go"} {
				if b, _ := os.ReadFile(w.file(f)); string(b) != "package a\n\nfunc Bar() {}\n" {
					t.Errorf("%s: %q", f, b)
				}
			}
			if fi, _ := os.Stat(w.file("b.go")); fi.Mode().Perm() != 0o640 {
				t.Errorf("b.go's mode %v", fi.Mode())
			}
			if leftovers, _ := filepath.Glob(w.file(".*.code-intel-*")); len(leftovers) != 0 {
				t.Errorf("temporary files left: %v", leftovers)
			}
			// The written files reported to the server at once.
			var reported bool
			for _, m := range w.sent(0) {
				reported = reported || m.Method == "workspace/didChangeWatchedFiles" && strings.Contains(string(m.Params), fileURI(w.file("b.go")))
			}
			if !reported {
				t.Error("the written files were not reported")
			}
		})
	}
}

// Every refused edit writes nothing at all, whichever entry is bad, sent as
// documentChanges and, where the form can say it, as changes.
func TestRenameEditRefusedWritesNothing(t *testing.T) {
	w := newRenameWorld(t)
	a, b := w.file("a.go"), w.file("b.go")
	ok := docEdit(a, "1")
	for _, x := range []struct {
		name, edit, want string
	}{
		{"outside the worktree", documentChanges(ok, docEdit(w.outside, "0")), "is outside your task worktree"},
		{"outside the worktree, as changes", changes(a, w.outside), "is outside your task worktree"},
		{"a symlinked file reaching outside", documentChanges(ok, docEdit(w.file("link.go"), "0")), "is outside your task worktree"},
		{"a symlinked file, as changes", changes(a, w.file("link.go")), "is outside your task worktree"},
		{"a symlinked directory reaching outside", documentChanges(ok, docEdit(w.file("linkdir/o.go"), "0")), "is outside your task worktree"},
		{"a symlinked directory, as changes", changes(a, w.file("linkdir/o.go")), "is outside your task worktree"},
		{"a nested worktree", documentChanges(ok, docEdit(filepath.Join(w.nested, "n.go"), "0")), "is outside your task worktree"},
		{"a nested worktree, as changes", changes(a, filepath.Join(w.nested, "n.go")), "is outside your task worktree"},
		{"git's own config", documentChanges(ok, docEdit(w.file(".git/config"), "0")), ".git/config is in git's own files"},
		{"git's own config, as changes", changes(a, w.file(".git/config")), ".git/config is in git's own files"},
		{"a linked worktree's .git file", documentChanges(ok, docEdit(w.file("sub/.git"), "0")), "sub/.git is in git's own files"},
		{"a create", documentChanges(ok, `{"kind":"create","uri":"`+fileURI(w.file("new.go"))+`"}`), "the edit holds a create operation"},
		{"a rename", documentChanges(ok, `{"kind":"rename","oldUri":"`+fileURI(b)+`","newUri":"`+fileURI(w.file("z.go"))+`"}`), "the edit holds a rename operation"},
		{"a delete", documentChanges(ok, `{"kind":"delete","uri":"`+fileURI(b)+`"}`), "the edit holds a delete operation"},
		{"not file://", documentChanges(ok, `{"textDocument":{"uri":"untitled:x.go","version":null},"edits":[`+fooEdit+`]}`), "not a file:// URI"},
		{"not file://, as changes", `{"changes":{"` + fileURI(a) + `":[` + fooEdit + `],"https://x/a.go":[` + fooEdit + `]}}`, "not a file:// URI"},
		{"another scheme with a path", documentChanges(ok, `{"textDocument":{"uri":"vscode://`+b+`","version":0},"edits":[`+fooEdit+`]}`), "not a file:// URI"},
		{"another scheme, as changes", `{"changes":{"` + fileURI(a) + `":[` + fooEdit + `],"vscode://` + b + `":[` + fooEdit + `]}}`, "not a file:// URI"},
		{"a file:// URI with a query", documentChanges(ok, `{"textDocument":{"uri":"`+fileURI(b)+`?x=1","version":0},"edits":[`+fooEdit+`]}`), "not a file:// URI"},
		{"a file:// URI with a fragment", documentChanges(ok, `{"textDocument":{"uri":"`+fileURI(b)+`#f","version":0},"edits":[`+fooEdit+`]}`), "not a file:// URI"},
		{"a file:// URI with a host", documentChanges(ok, `{"textDocument":{"uri":"file://host`+b+`","version":0},"edits":[`+fooEdit+`]}`), "not a file:// URI"},
		{"the opened file's version", documentChanges(docEdit(a, "2"), docEdit(b, "0")), "carries version 2, not 1"},
		{"the opened file at 0", documentChanges(docEdit(a, "0"), docEdit(b, "0")), "carries version 0, not 1"},
		{"another file's version", documentChanges(ok, docEdit(b, "1")), "carries version 1, not 0"},
		{"a file git ignores", documentChanges(ok, docEdit(w.file("gen/g.go"), "0")), "gen/g.go is ignored by git"},
		{"a file git ignores, as changes", changes(a, w.file("gen/g.go")), "gen/g.go is ignored by git"},
		{"overlapping edits", documentChanges(ok, docEdit(b, "0", fooEdit, `{"range":{"start":{"line":2,"character":6},"end":{"line":2,"character":9}},"newText":"x"}`)), "two edits overlap"},
		{"a range past the end of the file", documentChanges(ok, docEdit(b, "0", `{"range":{"start":{"line":9,"character":0},"end":{"line":9,"character":1}},"newText":"x"}`)), "is outside the file's text"},
		{"a range past its line's end", documentChanges(ok, docEdit(b, "0", `{"range":{"start":{"line":2,"character":5},"end":{"line":2,"character":40}},"newText":"x"}`)), "is outside the file's text"},
		{"a range past the end, as changes", `{"changes":{"` + fileURI(a) + `":[` + fooEdit + `],"` + fileURI(b) + `":[{"range":{"start":{"line":9,"character":0},"end":{"line":9,"character":1}},"newText":"x"}]}}`, "is outside the file's text"},
		{"no edit", `null`, "the server returned no edit"},
		{"an empty edit", `{}`, "the server returned no edit"},
	} {
		before := w.snapshot()
		res := w.rename(x.edit)
		text := text0(res)
		if !res.IsError || !strings.HasPrefix(text, "rename refused: ") || !strings.Contains(text, x.want) || !strings.Contains(text, "nothing applied") {
			t.Errorf("%s: %q, want %q", x.name, text, x.want)
		}
		after := w.snapshot()
		for p, s := range before {
			if after[p] != s {
				t.Errorf("%s: %s changed: %q", x.name, p, after[p])
			}
		}
		if len(after) != len(before) {
			t.Errorf("%s: files %d, then %d", x.name, len(before), len(after))
		}
	}
}

// A file changed between the read and the write: the files already written
// are restored and the answer says nothing was applied; a restore that
// fails names the file left changed.
func TestRenameEditChangedDuringTheRename(t *testing.T) {
	w := newRenameWorld(t)
	plan, err := planEdit(context.Background(), []byte(changes(w.file("a.go"), w.file("b.go"), w.file("c.go"))), w.file("a.go"), w.w, w.trees, w.g.env)
	if err != nil || len(plan) != 3 {
		t.Fatalf("plan %v %v", plan, err)
	}
	os.WriteFile(w.file("c.go"), []byte("package a // the coder's\n"), 0o644)
	err = applyEdit(plan)
	if err == nil || err.Error() != "rename refused: c.go changed during the rename; nothing applied" {
		t.Fatalf("%v", err)
	}
	for f, want := range map[string]string{"a.go": fooGo, "b.go": fooGo, "c.go": "package a // the coder's\n"} {
		if b, _ := os.ReadFile(w.file(f)); string(b) != want {
			t.Errorf("%s: %q", f, b)
		}
	}
	if fi, _ := os.Stat(w.file("b.go")); fi.Mode().Perm() != 0o640 {
		t.Errorf("b.go restored with mode %v", fi.Mode())
	}
	// A restore that fails: a.go written, then changed by someone else
	// before b.go's check fails; a.go cannot be put back and is named.
	plan, _ = planEdit(context.Background(), []byte(changes(w.file("a.go"), w.file("b.go"))), w.file("a.go"), w.w, w.trees, w.g.env)
	if err := replace(plan[0].path, plan[0].next, plan[0].mode, plan[0].orig); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(w.file("a.go"), []byte("package a // edited after\n"), 0o644)
	os.WriteFile(w.file("b.go"), []byte("package a // b changed\n"), 0o644)
	err = restore([]*fileEdit{plan[0]}, "b.go changed during the rename")
	if err == nil || !strings.Contains(err.Error(), "restoring failed, left changed: a.go") {
		t.Errorf("%v", err)
	}
}

// rename for a read-only role, and outside the caller's task worktree, is
// refused before any LSP request (1e's checks, kept): no server starts.
func TestRenameEditRefusedBeforeAnyRequest(t *testing.T) {
	w := newRenameWorld(t)
	call := `{"name":"rename","arguments":{"path":"` + w.file("a.go") + `","line":3,"column":6,"new_name":"Bar"}}`
	for name, r := range map[string]*Relay{
		"a read-only role": relayFor("foureyes", nil, w.trees),
		"not its worktree": func() *Relay {
			r := relayFor("coder", nil, w.trees)
			r.Owns = func(context.Context, string) (bool, error) { return false, nil }
			return r
		}(),
	} {
		r.Pool = w.p
		text, isErr := callText(t, serve(t, r).call(1, "tools/call", call))
		if !isErr || !(strings.Contains(text, "unknown tool rename") || strings.HasPrefix(text, "rename refused: ")) {
			t.Errorf("%s: %q", name, text)
		}
	}
	if len(w.p.Running()) != 0 || len(logOf(t, w.log)) != 0 {
		t.Errorf("a refused rename reached a server: %v", w.p.Running())
	}
	if b, _ := os.ReadFile(w.file("a.go")); string(b) != fooGo {
		t.Errorf("a.go %q", b)
	}
	// The coder in its own worktree: through the relay, applied.
	w.answer(map[string]string{"textDocument/prepareRename": lspRange(2, 5, 2, 8), "textDocument/rename": changes(w.file("a.go"))})
	r := relayFor("coder", nil, w.trees)
	r.Pool = w.p
	if text, isErr := callText(t, serve(t, r).call(1, "tools/call", call)); isErr || !strings.Contains(text, "git diff is the preview") {
		t.Errorf("own worktree: %q", text)
	}
}

// prepareRename refusing the position refuses the rename: no rename sent.
func TestRenameEditPrepareRefuses(t *testing.T) {
	w := newRenameWorld(t)
	for _, prep := range []string{`null`, `{"$error":"no identifier here"}`} {
		w.answer(map[string]string{"textDocument/prepareRename": prep, "textDocument/rename": changes(w.file("a.go"))})
		mark := w.mark()
		c := atPos(w.file("a.go"), 1, 1)
		c.NewName, c.Trees = str("Bar"), &w.trees
		res := w.p.Call(context.Background(), w.w, "rename", c)
		if !res.IsError || !strings.HasPrefix(text0(res), "rename refused: ") {
			t.Errorf("%s: %q", prep, text0(res))
		}
		for _, m := range w.sent(mark) {
			if m.Method == "textDocument/rename" {
				t.Errorf("%s: rename sent", prep)
			}
		}
	}
	if b, _ := os.ReadFile(w.file("a.go")); string(b) != fooGo {
		t.Errorf("a.go %q", b)
	}
}
