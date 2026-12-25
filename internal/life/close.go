package life

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/netbja/agent-bus-monitor/internal/files"
	"github.com/netbja/agent-bus-monitor/notify"
	"github.com/netbja/agent-bus-monitor/projfiles"
)

// Close is past/<id>/life.json (§2.4): a life being closed on this machine, or
// closed. Not ended, it says that a close began, not that the life is over.
type Close struct {
	Name      string     `json:"name"`
	ID        string     `json:"id,omitempty"`
	Copy      string     `json:"copy,omitempty"`
	Broker    string     `json:"broker,omitempty"`
	Earlier   []Copy     `json:"earlier,omitempty"`
	Next      string     `json:"next,omitempty"` // the life a restore puts in its place
	Worktrees []Worktree `json:"worktrees,omitempty"`
	Began     time.Time  `json:"began"`
	KeysGone  bool       `json:"keys_gone,omitempty"` // files move from here on
	Ended     *time.Time `json:"ended,omitempty"`

	h   Here
	dir string
}

// Worktree is a mission's worktree that moved, and git's entry for it, noted
// before the move: the link no longer holds after.
type Worktree struct {
	Dir    string `json:"dir"`
	Entry  string `json:"entry"`
	Branch string `json:"branch,omitempty"`
	Commit string `json:"commit,omitempty"`
}

const (
	closeFile = "life.json"
	envCopy   = "services.env"
)

// Dir is where the life's files go.
func (c *Close) Dir() string { return c.dir }

func (c *Close) folder() string { return filepath.Base(c.dir) }

// dropNote removes life.json: nothing says any more that a close began.
func (c *Close) dropNote() error { return remove(filepath.Join(c.dir, closeFile)) }

// Begin notes that a life is to be closed here: nothing moves before End. A
// close of the same life and copy that had begun is taken up again.
func (h Here) Begin(ctx context.Context, what Copy, earlier []Copy, next string) (*Close, error) {
	var c *Close
	err := h.locked(ctx, func() error {
		trees, err := h.trees()
		if err != nil {
			return err
		}
		begun, err := h.unfinished(what)
		if err != nil {
			return err
		}
		c = &Close{Name: h.P, ID: what.ID, Copy: what.Copy, Broker: what.Broker, Earlier: earlier, Next: next, Worktrees: trees, Began: time.Now().UTC(), h: h}
		if begun != nil {
			c.dir, c.KeysGone = begun.dir, begun.KeysGone
			for _, w := range begun.Worktrees { // those that have moved since
				if !slices.Contains(c.Worktrees, w) {
					c.Worktrees = append(c.Worktrees, w)
				}
			}
			return c.save()
		}
		name := what.ID
		if name == "" {
			name = "unknown-" + stamp()
		}
		if c.dir, err = h.fresh(name); err != nil {
			return err
		}
		return c.save()
	})
	if err != nil {
		return nil, fmt.Errorf("beginning to close %s here: %w", h.P, err)
	}
	return c, nil
}

func (c *Close) save() error {
	b, err := json.MarshalIndent(c, "", " ")
	if err != nil {
		return err
	}
	return files.WriteAtomic(filepath.Join(c.dir, closeFile), append(b, '\n'))
}

// readClose is dir's life.json, nil when it has none.
func (h Here) readClose(dir string) (*Close, error) {
	b, err := os.ReadFile(filepath.Join(dir, closeFile))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	c := Close{h: h, dir: dir}
	if err := json.Unmarshal(b, &c); err != nil {
		return nil, fmt.Errorf("%s: %w", filepath.Join(dir, closeFile), err)
	}
	return &c, nil
}

// pasts are the folders of past/.
func (h Here) pasts() ([]string, error) {
	es, err := os.ReadDir(h.dir("past"))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []string
	for _, e := range es {
		if e.IsDir() {
			out = append(out, h.dir("past", e.Name()))
		}
	}
	return out, nil
}

// unfinished is the close of what that had begun, nil for none.
func (h Here) unfinished(what Copy) (*Close, error) {
	ds, err := h.pasts()
	if err != nil {
		return nil, err
	}
	for _, d := range ds {
		c, err := h.readClose(d)
		if err != nil {
			return nil, err
		}
		if c != nil && c.Ended == nil && c.ID == what.ID && c.Copy == what.Copy {
			return c, nil
		}
	}
	return nil, nil
}

// Interrupted finishes a restore's close that stopped after the broker took
// the new life: the mark still names the old one, and its life.json the one
// that the broker has now. It reports whether there was one.
func (s Seen) Interrupted(ctx context.Context) (bool, error) {
	c, err := s.interrupted()
	if err != nil || c == nil {
		return false, err
	}
	return true, c.End(ctx, true)
}

// interrupted is that close, nil when there is none.
func (s Seen) interrupted() (*Close, error) {
	if s.State != Anothers || s.M == nil || s.M.Pending || s.M.Broker != s.Broker {
		return nil, nil
	}
	c, err := s.unfinished(s.M.Copy)
	if err != nil || c == nil || c.Next == "" || c.Next != s.ID {
		return nil, err
	}
	return c, nil
}

// KeepEnv copies the services' settings to past/, 0600, before the units go:
// they hold the choices of an earlier up, which the next one does not know. A
// copy of an earlier try stays when the file has gone since.
func (c *Close) KeepEnv() error {
	b, err := os.ReadFile(c.h.Paths.EnvFile(c.h.P))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	return files.WriteAtomic(filepath.Join(c.dir, envCopy), b)
}

// Undo is a close that does not happen, the life being still there: the
// services' settings go back, and nothing says that a close began.
func (c *Close) Undo() error {
	kept, env := filepath.Join(c.dir, envCopy), c.h.Paths.EnvFile(c.h.P)
	b, err := os.ReadFile(kept)
	if err == nil {
		if _, serr := os.Lstat(env); errors.Is(serr, fs.ErrNotExist) {
			err = files.WriteAtomic(env, b)
		} else {
			err = serr
		}
	}
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("the services' settings are still in %s: %w", kept, err)
	}
	if err := errors.Join(remove(kept), c.dropNote()); err != nil {
		return err
	}
	_ = os.Remove(c.dir) // when it is empty
	return nil
}

// End moves the life's files to past/, removes what is made again, and the
// mark last (§2.4, steps 2 to 5), once its keys are gone or the person said
// that it is over. The files bound by the name alone go only when the mark is
// this copy's. byDelete: the archives of older builds go too. A stop anywhere
// leaves the mark, and End can be run again.
func (c *Close) End(ctx context.Context, byDelete bool) error {
	h := c.h
	err := h.locked(ctx, func() error {
		m, err := h.Mark()
		if err != nil {
			return err
		}
		c.KeysGone = true
		if err := c.save(); err != nil {
			return err
		}
		if c.ID != "" {
			if err := move(h.dir("history", c.ID), filepath.Join(c.dir, "history")); err != nil {
				return err
			}
		}
		if byDelete {
			if err := h.legacy(); err != nil {
				return err
			}
		}
		if m != nil && m.ID == c.ID && m.Copy.Copy == c.Copy {
			if err := h.byNameTo(c.dir); err != nil {
				return err
			}
			if err := c.caches(); err != nil {
				return err
			}
			if err := h.remade(); err != nil {
				return err
			}
			if err := os.RemoveAll(h.root("reviewer-auth", h.P)); err != nil {
				return err
			}
			if err := remove(h.dir(markFile)); err != nil {
				return err
			}
		}
		now := time.Now().UTC()
		c.Ended = &now
		return c.save()
	})
	if err != nil {
		return fmt.Errorf("moving the files of %s to %s: %w", h.P, c.dir, err)
	}
	return nil
}

// caches are row 11 and the kept settings: with an earlier copy they stay in
// past/, since that one may still need them; else they are erased.
func (c *Close) caches() error {
	for from, name := range c.h.cached() {
		if len(c.Earlier) > 0 {
			if err := move(from, filepath.Join(c.dir, name)); err != nil {
				return err
			}
		} else if err := remove(from); err != nil {
			return err
		}
	}
	if len(c.Earlier) > 0 {
		return nil
	}
	return remove(filepath.Join(c.dir, envCopy))
}

// setApart is a free machine's: the files of the name, whose life nobody knows,
// go to past/unknown-<time>/. The reviewers' passwords stay (§2.3).
func (h Here) setApart() error {
	from, err := h.byName()
	if err != nil {
		return err
	}
	if len(from) > 0 {
		dir, err := h.fresh("unknown-" + stamp())
		if err != nil {
			return err
		}
		if err := h.byNameTo(dir); err != nil {
			return err
		}
	}
	for f := range h.cached() {
		if err := remove(f); err != nil {
			return err
		}
	}
	return h.remade()
}

// legacy moves row 8, the archives of older builds.
func (h Here) legacy() error {
	if h.shared() {
		return nil
	}
	old, err := filepath.Glob(h.dir("history", "*.json*"))
	if err != nil || len(old) == 0 {
		return err
	}
	dir, err := h.fresh("legacy-" + stamp())
	if err != nil {
		return err
	}
	for _, f := range old {
		if err := move(f, filepath.Join(dir, filepath.Base(f))); err != nil {
			return err
		}
	}
	return nil
}

// byName are rows 9, 10 and 23, what is bound by the name alone, and where each
// goes in a folder of past/.
func (h Here) byName() (map[string]string, error) {
	out := map[string]string{}
	var es []os.DirEntry
	var err error
	if !h.shared() { // else what is there may be any project's
		es, err = os.ReadDir(h.dir())
	}
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	for _, e := range es {
		if n := e.Name(); !slices.Contains([]string{"history", "past", markFile, lockFile}, n) {
			out[h.dir(n)] = n
		}
	}
	// demo-2-dispatch.log is another project's than demo.
	ours := regexp.MustCompile(`^` + regexp.QuoteMeta(h.P) + `-(dispatch|missions|holder)\.log`)
	if es, err = os.ReadDir(h.root("logs")); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	for _, e := range es {
		if ours.MatchString(e.Name()) {
			out[h.root("logs", e.Name())] = filepath.Join("logs", e.Name())
		}
	}
	rules := h.root("codex-rules", h.P+".log")
	if _, err := os.Lstat(rules); err == nil {
		out[rules] = filepath.Join("logs", "codex-rules.log")
	} else if !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	return out, nil
}

// byNameTo moves them to dir, git's entries for the worktrees removed first:
// git refuses a branch that another worktree holds, so a later mission on the
// same change would fail.
func (h Here) byNameTo(dir string) error {
	trees, err := h.trees()
	if err != nil {
		return err
	}
	for _, w := range trees {
		if err := os.RemoveAll(w.Entry); err != nil {
			return err
		}
	}
	from, err := h.byName()
	if err != nil {
		return err
	}
	for f, name := range from {
		if err := move(f, filepath.Join(dir, name)); err != nil {
			return err
		}
	}
	return nil
}

// trees are the missions' worktrees (row 23) that git links both ways. No git
// is run: it would run what an agent put in the repository's config (security,
// T1).
func (h Here) trees() ([]Worktree, error) {
	if h.shared() { // byName leaves the folders, so git's entries stay too
		return nil, nil
	}
	below, err := filepath.EvalSymlinks(h.dir())
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []Worktree
	for _, form := range []string{"integration", "check-*"} {
		ds, err := filepath.Glob(filepath.Join(globEscape(below), "*", form))
		if err != nil {
			return nil, err
		}
		for _, d := range ds {
			if rel, _ := filepath.Rel(below, d); strings.HasPrefix(rel, "past"+string(filepath.Separator)) {
				continue
			}
			if w, why := projfiles.Linked(below, d); why == "" {
				out = append(out, Worktree{Dir: w.Dir, Entry: w.Entry, Branch: w.Branch, Commit: commitOf(w.Entry, w.Branch)})
			}
		}
	}
	return out, nil
}

// commitOf is the commit of a worktree's branch, or of its detached HEAD, read
// as text; "" when it cannot be told: it is a note for the person.
func commitOf(entry, branch string) string {
	repo := filepath.Dir(filepath.Dir(entry))
	from := filepath.Join(entry, "HEAD")
	if branch != "" {
		from = filepath.Join(repo, "refs", "heads", filepath.FromSlash(branch))
	}
	if b, err := os.ReadFile(from); err == nil && commitForm.Match(b) {
		return strings.TrimSpace(string(b))
	}
	if b, err := os.ReadFile(filepath.Join(repo, "packed-refs")); err == nil && branch != "" {
		for _, l := range strings.Split(string(b), "\n") {
			if c, ok := strings.CutSuffix(l, " refs/heads/"+branch); ok {
				return c
			}
		}
	}
	return ""
}

var commitForm = regexp.MustCompile(`^[0-9a-f]{40,64}\s*$`)

func globEscape(p string) string {
	return strings.NewReplacer(`\`, `\\`, `*`, `\*`, `?`, `\?`, `[`, `\[`).Replace(p)
}

// cached is row 11, and what each is called in past/.
func (h Here) cached() map[string]string {
	return map[string]string{
		filepath.Join(h.cache, "agentbus", "busmon", h.P+".json"):    filepath.Join("cache", "busmon.json"),
		filepath.Join(h.cache, "agentbus", "onboarding-"+h.P+".key"): filepath.Join("cache", "onboarding.key"),
	}
}

// remade removes rows 24 and 25, which are made again: Codex's rules for the
// old reviewers, and the name in two files that all projects share.
func (h Here) remade() error {
	if err := remove(h.rules); err != nil {
		return err
	}
	last := filepath.Join(h.cache, "agentbus", "busmon", "last-project") // cmd/busmon/lastused.go: "<broker> <project>"
	b, err := os.ReadFile(last)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	lines := strings.SplitAfter(string(b), "\n")
	if kept := slices.DeleteFunc(slices.Clone(lines), func(l string) bool { return strings.HasSuffix(strings.TrimSpace(l), " "+h.P) }); len(kept) < len(lines) {
		if err := files.WriteAtomic(last, []byte(strings.Join(kept, ""))); err != nil {
			return err
		}
	}
	return notify.ForgetProject(notify.LastPath(h.root()), h.P)
}

// SetAside copies a file that a restore is about to replace to past/<folder>/,
// where the earlier copy that may still need it can be served from again.
func (h Here) SetAside(folder, path string) (string, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	dir := h.dir("past", folder, "replaced-"+stamp())
	to := filepath.Join(dir, strings.ReplaceAll(strings.Trim(path, "/"), "/", "_"))
	for i := 2; ; i++ {
		if _, err := os.Lstat(to); errors.Is(err, fs.ErrNotExist) {
			return to, files.WriteAtomic(to, b)
		} else if err != nil {
			return "", err
		}
		to = fmt.Sprintf("%s-%d", filepath.Join(dir, strings.ReplaceAll(strings.Trim(path, "/"), "/", "_")), i)
	}
}

func stamp() string { return time.Now().UTC().Format("20060102T150405") }

// fresh makes a folder of past/ that was not there: <name>, else <name>-2 and
// so on, 0700.
func (h Here) fresh(name string) (string, error) {
	if err := os.MkdirAll(h.dir("past"), 0o700); err != nil {
		return "", err
	}
	d := h.dir("past", name)
	for i := 2; ; i++ {
		err := os.Mkdir(d, 0o700)
		if !errors.Is(err, fs.ErrExist) {
			return d, err
		}
		d = h.dir("past", fmt.Sprintf("%s-%d", name, i))
	}
}

func remove(path string) error {
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// move renames from to to, which takes another name when a close that stopped
// had put something there. A file goes to another file system by a copy, 0600.
func move(from, to string) error {
	if _, err := os.Lstat(from); errors.Is(err, fs.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(to), 0o700); err != nil {
		return err
	}
	free := to
	for i := 2; ; i++ {
		if _, err := os.Lstat(free); errors.Is(err, fs.ErrNotExist) {
			break
		} else if err != nil {
			return err
		}
		free = fmt.Sprintf("%s-%d", to, i)
	}
	err := os.Rename(from, free)
	if !errors.Is(err, syscall.EXDEV) {
		return err
	}
	st, serr := os.Lstat(from)
	if serr != nil || !st.Mode().IsRegular() {
		return err
	}
	b, rerr := os.ReadFile(from)
	if rerr != nil {
		return rerr
	}
	if werr := files.WriteAtomic(free, b); werr != nil {
		return werr
	}
	return os.Remove(from)
}
