package codeintel

// The rename (code-intel §3.1, §7; the person's Q8 A): the relay is the one
// writer. The server's WorkspaceEdit is checked whole, every file in it, and
// built in memory before anything is written; one bad entry refuses the
// whole edit and writes nothing. The relay's checks of the role, the
// caller's own task worktree and its branch's owner run before any request
// (relay.go).

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"
)

// textEdit is one LSP TextEdit.
type textEdit struct {
	Range   span   `json:"range"`
	NewText string `json:"newText"`
}

// fileEdit is one file of a rename, planned: its content as read, its mode,
// and its content once edited.
type fileEdit struct {
	path  string // resolved
	shown string // relative to the worktree
	orig  []byte
	mode  os.FileMode
	edits []textEdit
	next  []byte
}

// rename is §3.1's rename on b, the caller holding it: prepareRename when the
// server offers it, then rename, its edit checked and applied by the relay.
func (p *Pool) rename(ctx context.Context, b *backend, s Server, w Worktree, q *query) ([]string, error) {
	file, at := q.call.File, *q.at
	var lines []string
	err := b.opened(ctx, file, q.file, func() error {
		if b.caps.PrepareRename {
			raw, err := b.request(ctx, "textDocument/prepareRename", docPos(file, at))
			var se *serverError
			if errors.As(err, &se) {
				return refusal("rename refused: " + se.message)
			}
			if err != nil {
				return err
			}
			if t := strings.TrimSpace(string(raw)); t == "" || t == "null" {
				return noSymbol(fmt.Sprintf("rename refused: no symbol to rename at line %d, column %d", *q.call.Line, *q.call.Column))
			}
		}
		params := docPos(file, at)
		params["newName"] = q.newName
		raw, err := b.request(ctx, "textDocument/rename", params)
		var se *serverError
		if errors.As(err, &se) {
			return refusal("rename refused: " + se.message)
		}
		if err != nil {
			return err
		}
		trees := Trees{List: []Worktree{w}}
		if q.call.Trees != nil {
			trees = *q.call.Trees
		}
		plan, err := planEdit(ctx, raw, file, w, trees, p.gitEnv())
		if err != nil {
			return err
		}
		if err := applyEdit(plan); err != nil {
			return err
		}
		ev := make([]fileEvent, len(plan))
		for i, f := range plan {
			ev[i] = fileEvent{URI: fileURI(f.path), Type: fileChanged}
		}
		if err := b.notify("workspace/didChangeWatchedFiles", map[string]any{"changes": ev}); err != nil {
			return err
		}
		b.disk = p.scan(ctx, w) // reported at once: not again at the next call
		lines = append(lines, fmt.Sprintf("renamed to %s in %d files:", q.newName, len(plan)))
		for _, f := range plan {
			n := fmt.Sprintf("%d edits", len(f.edits))
			if len(f.edits) == 1 {
				n = "1 edit"
			}
			lines = append(lines, f.shown+": "+n)
		}
		lines = append(lines, "git diff is the preview")
		return nil
	})
	return lines, err
}

// planEdit checks a server's WorkspaceEdit, changes and documentChanges both,
// and builds every file's new content; any entry that fails a check refuses
// the whole edit (§3.1): a create, rename or delete; a URI not file://; a
// file whose resolved path lies outside w by §4's deepest root (a worktree
// nested in w is outside it); a file of git's own (.git, security r1); a
// version that does not fit (the opened file 1, any other 0: gopls marks a
// file it has not opened 0; null for either); a file git ignores;
// overlapping edits, or a range outside the file's text.
func planEdit(ctx context.Context, raw json.RawMessage, opened string, w Worktree, trees Trees, env []string) ([]*fileEdit, error) {
	nothing := func(format string, a ...any) error {
		return refusal("rename refused: " + fmt.Sprintf(format, a...) + "; nothing applied")
	}
	var we struct {
		Changes         map[string][]textEdit `json:"changes"`
		DocumentChanges []json.RawMessage     `json:"documentChanges"`
	}
	if t := strings.TrimSpace(string(raw)); t == "" || t == "null" {
		return nil, nothing("the server returned no edit")
	}
	if err := json.Unmarshal(raw, &we); err != nil {
		return nil, nothing("the server's edit unreadable: %v", err)
	}
	type entry struct {
		uri     string
		version json.RawMessage // absent or null: nothing to check
		edits   []textEdit
	}
	var entries []entry
	uris := make([]string, 0, len(we.Changes))
	for uri := range we.Changes {
		uris = append(uris, uri)
	}
	slices.Sort(uris)
	for _, uri := range uris {
		entries = append(entries, entry{uri: uri, edits: we.Changes[uri]})
	}
	for _, dc := range we.DocumentChanges {
		var e struct {
			Kind         string `json:"kind"`
			TextDocument *struct {
				URI     string          `json:"uri"`
				Version json.RawMessage `json:"version"`
			} `json:"textDocument"`
			Edits []textEdit `json:"edits"`
		}
		if err := json.Unmarshal(dc, &e); err != nil {
			return nil, nothing("the server's edit unreadable: %v", err)
		}
		if e.Kind != "" {
			return nil, nothing("the edit holds a %s operation", e.Kind)
		}
		if e.TextDocument == nil {
			return nil, nothing("an entry of the edit names no document")
		}
		entries = append(entries, entry{uri: e.TextDocument.URI, version: e.TextDocument.Version, edits: e.Edits})
	}
	if len(entries) == 0 {
		return nil, nothing("the server returned no edit")
	}
	files := map[string]*fileEdit{}
	var order []*fileEdit
	for _, e := range entries {
		path, err := uriPath(e.uri)
		if err != nil {
			return nil, nothing("%v", err)
		}
		real, err := filepath.EvalSymlinks(path)
		if err != nil {
			return nil, nothing("%s unreadable: %v", path, err)
		}
		if owner, ok := trees.owner(real); !ok || owner.Path != w.Path {
			return nil, nothing("%s is outside your task worktree %s", path, w.Path)
		}
		if inGitDir(w.Path, real) { // .git/config's core.hooksPath runs code (security r1)
			return nil, nothing("%s is in git's own files", path)
		}
		if v := strings.TrimSpace(string(e.version)); v != "" && v != "null" {
			want := "0"
			if real == opened {
				want = "1"
			}
			if v != want {
				return nil, nothing("%s carries version %s, not %s", path, v, want)
			}
		}
		f := files[real]
		if f == nil {
			fi, err := os.Stat(real)
			if err != nil || !fi.Mode().IsRegular() {
				return nil, nothing("%s is not a regular file", path)
			}
			b, err := os.ReadFile(real)
			if err != nil {
				return nil, nothing("%s unreadable: %v", path, err)
			}
			if !utf8.Valid(b) {
				return nil, nothing("%s is not UTF-8", path)
			}
			shown, _ := filepath.Rel(w.Path, real)
			f = &fileEdit{path: real, shown: shown, orig: b, mode: fi.Mode() & (os.ModePerm | os.ModeSetuid | os.ModeSetgid | os.ModeSticky)}
			files[real] = f
			order = append(order, f)
		}
		f.edits = append(f.edits, e.edits...)
	}
	if ig, err := ignored(ctx, w.Path, env, order); err != nil {
		return nil, nothing("git check-ignore: %v", err)
	} else if ig != "" {
		return nil, nothing("%s is ignored by git: the server's view of it may be stale", ig)
	}
	for _, f := range order {
		next, err := edited(f.orig, f.edits)
		if err != nil {
			return nil, nothing("%s: %v", f.shown, err)
		}
		f.next = next
	}
	return order, nil
}

// inGitDir is whether real, below tree, has a .git element: the
// repository's own directory, or a linked worktree's .git file.
func inGitDir(tree, real string) bool {
	rel, err := filepath.Rel(tree, real)
	if err != nil {
		return true
	}
	for _, e := range strings.Split(rel, string(filepath.Separator)) {
		if strings.EqualFold(e, ".git") {
			return true
		}
	}
	return false
}

// ignored is the first of files git ignores in tree, or "".
func ignored(ctx context.Context, tree string, env []string, files []*fileEdit) (string, error) {
	var in bytes.Buffer
	for _, f := range files {
		in.WriteString(f.shown)
		in.WriteByte(0)
	}
	c := exec.CommandContext(ctx, "git", "--no-optional-locks", "-c", "core.fsmonitor=false", "-C", tree, "check-ignore", "-z", "--stdin")
	c.Env = env
	c.Stdin = &in
	out, err := c.Output()
	var ee *exec.ExitError
	switch {
	case err == nil:
		first, _, _ := strings.Cut(string(out), "\x00")
		return first, nil
	case errors.As(err, &ee) && ee.ExitCode() == 1:
		return "", nil // none ignored
	case errors.As(err, &ee) && len(ee.Stderr) > 0:
		return "", errors.New(strings.TrimSpace(string(ee.Stderr)))
	}
	return "", err
}

// edited is orig with edits applied; overlapping edits, or a range outside
// the text, are an error.
func edited(orig []byte, edits []textEdit) ([]byte, error) {
	t := newText(orig)
	type cut struct {
		start, end int
		text       string
	}
	cuts := make([]cut, 0, len(edits))
	for _, e := range edits {
		s, ok1 := t.offset(e.Range.Start)
		end, ok2 := t.offset(e.Range.End)
		if !ok1 || !ok2 || end < s {
			return nil, fmt.Errorf("an edit's range (%d:%d-%d:%d) is outside the file's text", e.Range.Start.Line, e.Range.Start.Character, e.Range.End.Line, e.Range.End.Character)
		}
		cuts = append(cuts, cut{s, end, e.NewText})
	}
	slices.SortStableFunc(cuts, func(a, b cut) int { return a.start - b.start })
	var out bytes.Buffer
	at := 0
	for i, c := range cuts {
		if i > 0 && c.start < cuts[i-1].end {
			return nil, errors.New("two edits overlap")
		}
		out.Write(orig[at:c.start])
		out.WriteString(c.text)
		at = c.end
	}
	out.Write(orig[at:])
	return out.Bytes(), nil
}

// applyEdit writes each planned file through a temporary file in its
// directory, then a rename, its mode kept. Before each rename the file must
// still hold what was read; if not, every file already written is restored
// and nothing is applied.
func applyEdit(plan []*fileEdit) error {
	var done []*fileEdit
	for _, f := range plan {
		if err := replace(f.path, f.next, f.mode, f.orig); errors.Is(err, errChanged) {
			return restore(done, f.shown+" changed during the rename")
		} else if err != nil {
			return restore(done, fmt.Sprintf("%s: %v", f.shown, err))
		}
		done = append(done, f)
	}
	return nil
}

var errChanged = errors.New("changed during the rename")

// replace writes data to path through a temporary file and a rename,
// checking just before the rename that path still holds want (nil: no
// check).
func replace(path string, data []byte, mode os.FileMode, want []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".code-intel-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	_, werr := tmp.Write(data)
	cerr := tmp.Close()
	if err := errors.Join(werr, cerr, os.Chmod(name, mode)); err != nil {
		os.Remove(name)
		return err
	}
	if want != nil {
		if cur, err := os.ReadFile(path); err != nil || !bytes.Equal(cur, want) {
			os.Remove(name)
			return errChanged
		}
	}
	if err := os.Rename(name, path); err != nil {
		os.Remove(name)
		return err
	}
	return nil
}

// restore puts back the files already written, and is the refusal: nothing
// applied, or the files a failed restore left changed.
func restore(done []*fileEdit, why string) error {
	var left []string
	for _, f := range done {
		if err := replace(f.path, f.orig, f.mode, f.next); err != nil {
			left = append(left, f.shown)
		}
	}
	if len(left) > 0 {
		return refusal(fmt.Sprintf("rename failed: %s; restoring failed, left changed: %s", why, strings.Join(left, ", ")))
	}
	return refusal(fmt.Sprintf("rename refused: %s; nothing applied", why))
}
