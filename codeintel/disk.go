package codeintel

// Changes on disk (code-intel §3.1): servers do not all watch files (gopls
// v0.24.0's own watcher is off by default), so at each call the relay
// reports what changed since its last call to that backend, in one
// workspace/didChangeWatchedFiles: the paths whose git status changed, a
// dirty path's size or mtime, and after a HEAD change the files between the
// two heads. A file git ignores is not reported.

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// LSP's FileChangeType.
const (
	fileCreated = 1
	fileChanged = 2
	fileDeleted = 3
)

// diskState is one read of a worktree: its HEAD, and each path git status
// lists with its state (the status code, and the size and mtime of a file
// that exists); err is why it could not be read.
type diskState struct {
	head  string
	paths map[string]string // by path relative to the worktree
	err   error
}

func (p *Pool) gitEnv() []string {
	if p.GitEnv != nil {
		return p.GitEnv
	}
	return p.Env
}

// scan reads w's state now.
func (p *Pool) scan(ctx context.Context, w Worktree) *diskState {
	head, err := git(ctx, w.Path, p.gitEnv(), "rev-parse", "HEAD")
	if err != nil {
		return &diskState{err: err}
	}
	st, err := git(ctx, w.Path, p.gitEnv(), "status", "--porcelain=v1", "-z", "--untracked-files=all")
	if err != nil {
		return &diskState{err: err}
	}
	d := &diskState{head: strings.TrimSpace(head), paths: map[string]string{}}
	recs := strings.Split(st, "\x00")
	for i := 0; i < len(recs); i++ {
		r := recs[i]
		if len(r) < 4 {
			continue
		}
		code, path := r[:2], r[3:]
		d.paths[path] = code + stat(filepath.Join(w.Path, path))
		if code[0] == 'R' || code[0] == 'C' { // the source follows the destination
			if i+1 < len(recs) {
				i++
				d.paths[recs[i]] = code + " source" + stat(filepath.Join(w.Path, recs[i]))
			}
		}
	}
	return d
}

// stat is a file's size and mtime, or that it is gone.
func stat(path string) string {
	fi, err := os.Lstat(path)
	if err != nil {
		return " gone"
	}
	return fmt.Sprintf(" %d %d", fi.Size(), fi.ModTime().UnixNano())
}

// fileEvent is one LSP FileEvent.
type fileEvent struct {
	URI  string `json:"uri"`
	Type int    `json:"type"`
}

// changes is what differs from old to now, as file events, sorted by path.
func (p *Pool) changes(ctx context.Context, w Worktree, old, now *diskState) []fileEvent {
	if old == nil || old.err != nil || now.err != nil {
		return nil
	}
	set := map[string]bool{}
	for path, s := range now.paths {
		if old.paths[path] != s {
			set[path] = true
		}
	}
	for path := range old.paths {
		if _, ok := now.paths[path]; !ok {
			set[path] = true
		}
	}
	if old.head != now.head {
		if out, err := git(ctx, w.Path, p.gitEnv(), "diff", "--name-only", "-z", "--no-renames", old.head, now.head); err == nil {
			for _, path := range strings.Split(out, "\x00") {
				if path != "" {
					set[path] = true
				}
			}
		}
	}
	paths := make([]string, 0, len(set))
	for path := range set {
		paths = append(paths, path)
	}
	slices.Sort(paths)
	var out []fileEvent
	for _, path := range paths {
		abs := filepath.Join(w.Path, path)
		typ := fileChanged
		if _, err := os.Lstat(abs); err != nil {
			typ = fileDeleted
		} else if _, was := old.paths[path]; !was && strings.HasPrefix(now.paths[path], "??") {
			typ = fileCreated
		}
		out = append(out, fileEvent{URI: fileURI(abs), Type: typ})
	}
	return out
}

// report sends what changed on disk since b's last call, and keeps the new
// state; a state git could not read is said in the answer, never guessed.
func (p *Pool) report(ctx context.Context, b *backend, w Worktree) (note string, err error) {
	now := p.scan(ctx, w)
	if now.err != nil {
		return fmt.Sprintf("note: changes on disk not reported to the server: %v", now.err), nil
	}
	ev := p.changes(ctx, w, b.disk, now)
	b.disk = now
	if len(ev) == 0 {
		return "", nil
	}
	return "", b.notify("workspace/didChangeWatchedFiles", map[string]any{"changes": ev})
}
