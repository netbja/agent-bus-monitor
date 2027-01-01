package noderun

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// keepFor is how long a copy or a worktree that no run uses stays.
const keepFor = 14 * 24 * time.Hour

// store is the node's own folder: for each host and repository a bare copy
// (<repo>/git) and one worktree a run (<repo>/<tree>-<n>), each beside its
// lock. Nothing is written outside it.
type store struct {
	path string
	root *os.Root
}

// openStore opens the folder the person's configuration names, by default
// <home>/.local/share/agentbus/node.
func openStore(dir, home, data string) (*store, error) {
	switch {
	case dir == "":
		dir = filepath.Join(data, "agentbus", "node")
	case dir == "~" || strings.HasPrefix(dir, "~/"):
		dir = filepath.Join(home, dir[1:])
	}
	if !filepath.IsAbs(dir) {
		return nil, fmt.Errorf("its folder %q is not an absolute path", dir)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	dir, err := filepath.EvalSymlinks(dir) // git and the command see one name
	if err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	return &store{dir, root}, nil
}

// lock locks name.lock in the folder, and marks it used now. Without wait, a
// lock another process holds is errHeld.
func (s *store) lock(name string, how int, used bool) (*os.File, error) {
	f, err := s.root.OpenFile(name+".lock", os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	for {
		err = syscall.Flock(int(f.Fd()), how)
		if !errors.Is(err, syscall.EINTR) {
			break
		}
	}
	if err != nil {
		f.Close()
		return nil, err
	}
	if used {
		now := time.Now()
		_ = s.root.Chtimes(name+".lock", now, now)
	}
	return f, nil
}

// repo is one host's repository on the node, held (shared) for the link.
type repo struct {
	s    *store
	key  string
	lock *os.File
	git  gitAt // in the bare copy
}

// nodeEnv is the environment of the node's own git: none of the account's
// configuration, so a checkout gives the same bytes everywhere.
func nodeEnv() []string {
	return repoEnv("GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1", "GIT_TERMINAL_PROMPT=0", "LC_ALL=C")
}

func (s *store) openRepo(ctx context.Context, key, format, host string) (*repo, error) {
	r := &repo{s: s, key: key, git: gitAt{filepath.Join(s.path, key, "git"), nodeEnv()}}
	// The copy is made once, under a lock of its own: a run holds the
	// repository's, shared, to its end.
	making, err := s.lock(key+"-new", syscall.LOCK_EX, false)
	if err != nil {
		return nil, err
	}
	defer making.Close()
	if r.lock, err = s.lock(key, syscall.LOCK_SH, true); err != nil {
		return nil, err
	}
	if err := r.create(ctx, format); err != nil {
		r.lock.Close()
		return nil, err
	}
	if host != "" {
		if err := s.root.WriteFile(key+"/host", []byte(host), 0o600); err != nil {
			r.lock.Close()
			return nil, err
		}
	}
	return r, nil
}

// create makes the bare copy, whole or not at all: a file written last says
// that it is whole.
func (r *repo) create(ctx context.Context, format string) error {
	ready := r.key + "/git/agentbus-ready"
	if _, err := r.s.root.Stat(ready); err == nil {
		return nil
	}
	if err := r.s.root.MkdirAll(r.key, 0o700); err != nil {
		return err
	}
	if err := r.s.root.RemoveAll(r.key + "/git"); err != nil {
		return err
	}
	top := gitAt{filepath.Join(r.s.path, r.key), nodeEnv()}
	if _, err := top.out(ctx, nil, "init", "-q", "--bare", "--object-format="+format, "git"); err != nil {
		return err
	}
	return r.s.root.WriteFile(ready, nil, 0o600)
}

const refs = "refs/agentbus/"

// held lists the snapshots the copy holds.
func (r *repo) held(ctx context.Context) ([]string, error) {
	out, err := r.git.out(ctx, nil, "for-each-ref", "--format=%(objectname)", refs)
	return strings.Fields(out), err
}

// receive takes a pack. It may fill half of the free disk: a limit that
// follows the machine.
func (r *repo) receive(ctx context.Context, pack io.Reader) error {
	args := []string{"index-pack", "--stdin", "--fix-thin", "--strict"}
	if free := freeDisk(r.git.dir); free >= 0 {
		args = append(args, "--max-input-size="+strconv.FormatInt(max(1, free/2), 10))
	}
	_, err := r.git.out(ctx, pack, args...)
	if err != nil && strings.Contains(err.Error(), "maximum allowed size") {
		return fmt.Errorf("the files to send take more than half of its free disk: %w", err)
	}
	return err
}

// freeDisk is the bytes free in dir's file system, -1 when unknown.
func freeDisk(dir string) int64 {
	var fs syscall.Statfs_t
	if syscall.Statfs(dir, &fs) != nil {
		return -1
	}
	return int64(uint64(fs.Bavail) * uint64(fs.Bsize))
}

// copiesOf counts host's repositories and what they take, after removing
// those that no run uses when asked to.
func (s *store) copiesOf(host string, remove bool) Copies {
	c := Copies{Dir: s.path}
	es, _ := fs.ReadDir(s.root.FS(), ".")
	for _, e := range es {
		if b, err := s.root.ReadFile(e.Name() + "/host"); !keyRE.MatchString(e.Name()) || err != nil || string(b) != host {
			continue
		}
		if remove {
			l, err := s.lock(e.Name(), syscall.LOCK_EX|syscall.LOCK_NB, false)
			if err == nil {
				err = s.root.RemoveAll(e.Name()) // its lock file stays: another serve may wait on it
				l.Close()
			}
			if err == nil {
				continue
			}
			c.Busy++
		}
		c.Repos++
		_ = fs.WalkDir(s.root.FS(), e.Name(), func(_ string, d fs.DirEntry, err error) error {
			if err == nil && d.Type().IsRegular() {
				if i, err := d.Info(); err == nil {
					c.Bytes += i.Size()
				}
			}
			return nil
		})
	}
	return c
}

// checkTree refuses a snapshot that reaches out of its tree.
func (r *repo) checkTree(ctx context.Context, snapshot string) error {
	es, err := entries(ctx, r.git, snapshot)
	if err != nil {
		return err
	}
	links := map[string]string{}
	for _, e := range es {
		switch e.mode {
		case "160000":
			return fmt.Errorf("%s is another repository", e.path)
		case "120000":
			to, err := r.git.out(ctx, nil, "cat-file", "blob", e.oid)
			if err != nil {
				return err
			}
			links[e.path] = to
		}
	}
	for _, e := range es {
		if e.mode == "120000" && leaves(e.path, links) {
			return fmt.Errorf("%s is a link out of the tree", e.path)
		}
	}
	return nil
}

// leaves follows name from the tree's top as the kernel does, through the
// tree's own links: "b/.." is above the tree where b is a link to ".".
func leaves(name string, links map[string]string) bool {
	var at []string
	todo := strings.Split(name, "/")
	for followed := 0; len(todo) > 0; {
		c := todo[0]
		todo = todo[1:]
		switch c {
		case "", ".":
			continue
		case "..":
			if len(at) == 0 {
				return true
			}
			at = at[:len(at)-1]
			continue
		}
		at = append(at, c)
		to, ok := links[strings.Join(at, "/")]
		if !ok {
			continue
		}
		if path.IsAbs(to) {
			return true
		}
		if followed++; followed > 40 { // the kernel's ELOOP: it leads nowhere
			return false
		}
		at, todo = at[:len(at)-1], append(strings.Split(to, "/"), todo...)
	}
	return false
}

// checkout gives the run a worktree of its own that holds snapshot and what
// earlier runs left ignored in it (caches), and its lock. Two runs of one
// worktree at once get two.
func (r *repo) checkout(ctx context.Context, tree, snapshot string) (dir string, lock *os.File, err error) {
	name := ""
	for i := 0; ; i++ {
		name = r.key + "/" + tree + "-" + strconv.Itoa(i)
		lock, err = r.s.lock(name, syscall.LOCK_EX|syscall.LOCK_NB, true)
		if err == nil {
			break
		}
		if !errors.Is(err, syscall.EWOULDBLOCK) {
			return "", nil, err
		}
	}
	defer func() {
		if err != nil {
			lock.Close()
		}
	}()
	ref := refs + path.Base(name)
	if _, err := r.git.out(ctx, nil, "update-ref", ref, snapshot); err != nil {
		return "", nil, err
	}
	dir = filepath.Join(r.s.path, name)
	if _, serr := r.s.root.Stat(name + "/.git"); serr == nil {
		if r.reset(ctx, dir, snapshot) == nil {
			return dir, lock, nil
		}
		// A lock file left by a killed git, or a tree a command broke: anew.
	}
	if err := r.s.root.RemoveAll(name); err != nil {
		return "", nil, err
	}
	if _, err := r.git.out(ctx, nil, "worktree", "add", "-f", "-f", "-q", "--detach", dir, snapshot); err != nil {
		return "", nil, err
	}
	return dir, lock, nil
}

func (r *repo) reset(ctx context.Context, dir, snapshot string) error {
	g := gitAt{dir, r.git.env}
	// The tree's .git must still lead here: a command may have changed it.
	out, err := g.out(ctx, nil, "rev-parse", "--path-format=absolute", "--git-common-dir", "--show-toplevel")
	if err != nil {
		return err
	}
	if out != r.git.dir+"\n"+dir+"\n" {
		return fmt.Errorf("%s belongs to another repository", dir)
	}
	if _, err := g.out(ctx, nil, "checkout", "-q", "-f", "--detach", snapshot); err != nil {
		return err
	}
	_, err = g.out(ctx, nil, "clean", "-q", "-ffd")
	return err
}

// changed counts the tracked files that differ from snapshot.
func (r *repo) changed(ctx context.Context, dir, snapshot string) int {
	out, err := gitAt{dir, r.git.env}.out(ctx, nil, "diff", "--name-only", "-z", "--no-ext-diff", snapshot, "--")
	if err != nil {
		return 0
	}
	return strings.Count(out, "\x00")
}

// tidy packs the repository and removes what no run has used for keepFor.
// Each is done only when nothing uses it: a run that starts meanwhile waits
// for it. Nothing here is the run's business, so an error is not said.
func (s *store) tidy(ctx context.Context, used string, now time.Time) {
	if l, err := s.lock(used, syscall.LOCK_EX|syscall.LOCK_NB, false); err == nil {
		g := gitAt{filepath.Join(s.path, used, "git"), nodeEnv()}
		_, _ = g.out(ctx, nil, "-c", "gc.autoDetach=false", "gc", "--auto", "--quiet")
		for _, name := range s.stale(used, now) {
			_ = s.root.RemoveAll(name)
			_ = s.root.Remove(name + ".lock") // under the repository's lock: nobody waits on it
			_, _ = g.out(ctx, nil, "update-ref", "-d", refs+path.Base(name))
		}
		_, _ = g.out(ctx, nil, "worktree", "prune")
		l.Close()
	}
	for _, name := range s.stale(".", now) {
		if l, err := s.lock(name, syscall.LOCK_EX|syscall.LOCK_NB, false); err == nil {
			_ = s.root.RemoveAll(name) // its lock file stays: another serve may wait on it
			l.Close()
		}
	}
}

// stale lists dir's copies or worktrees whose lock was last used keepFor ago.
func (s *store) stale(dir string, now time.Time) []string {
	es, err := fs.ReadDir(s.root.FS(), dir)
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range es {
		name := strings.TrimSuffix(e.Name(), ".lock")
		key, _, _ := strings.Cut(name, "-")
		if name == e.Name() || !keyRE.MatchString(key) {
			continue
		}
		name = path.Join(dir, name)
		if st, err := s.root.Stat(name); err != nil || !st.IsDir() {
			continue
		}
		if i, err := e.Info(); err == nil && now.Sub(i.ModTime()) > keepFor {
			out = append(out, name)
		}
	}
	return out
}
