package main

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/internal/busarchive"
	"github.com/netbja/agent-bus-monitor/mission"
	"github.com/netbja/agent-bus-monitor/onboard"
	"golang.org/x/sys/unix"
)

// The answers' verbs (onboarding §5.5, step d3): init keep and init mac are
// the architect's, with no guard (§4.1: keep copies only the person's typed
// replies to onboarding asks, mac prints a MAC, never the key); init
// forget-answers and init --export-answers are the person's, with init's
// guard.

// defaultExport is --export-answers' path, relative to the repository's top.
const defaultExport = ".agent-bus/onboarding-answers.md"

// onboardKey is the project's local MAC key, made on first need.
func onboardKey(d initDeps, project string) ([]byte, error) {
	dir, err := onboard.CacheDir(d.Getenv)
	if err != nil {
		return nil, fmt.Errorf("the onboarding key's directory: %w", err)
	}
	return onboard.LoadKey(onboard.KeyPath(dir, project))
}

// replyEntry is the cmd entry id: the stream's, else the archive's (the
// stream rolls in about a day).
func replyEntry(ctx context.Context, b *bus.Bus, open busarchive.Opener, id string) (bus.Event, bool, error) {
	if e, ok, err := b.EntryByID(ctx, "cmd", id); err != nil || ok {
		return e, ok, err
	}
	ms, err := strconv.ParseInt(strings.SplitN(id, "-", 2)[0], 10, 64)
	if err != nil {
		return bus.Event{}, false, fmt.Errorf("entry id %q", id)
	}
	at := time.UnixMilli(ms)
	a, err := open(ctx)
	if err != nil {
		return bus.Event{}, false, fmt.Errorf("the history archive: %w", err)
	}
	es, cut, err := a.ReadDays(at.Add(-24*time.Hour), at.Add(24*time.Hour), 256<<20)
	if err != nil {
		return bus.Event{}, false, fmt.Errorf("the history archive: %w", err)
	}
	if cut {
		return bus.Event{}, false, errors.New("the history archive is larger than one read: the entry may be missed")
	}
	for _, e := range es {
		if e.Stream == "cmd" && e.ID == id {
			return bus.ParseEntry(b.Project()+":cmd", e.ID, e.F), true, nil
		}
	}
	return bus.Event{}, false, nil
}

// checkedReply is id as a kept answer, checked (bus.CheckOnboardingReply).
func checkedReply(ctx context.Context, b *bus.Bus, open busarchive.Opener, id string) (bus.OnboardingAnswer, error) {
	if !validEntryID(id) {
		return bus.OnboardingAnswer{}, fmt.Errorf("%q is not an entry id (<ms>-<seq>)", id)
	}
	e, ok, err := replyEntry(ctx, b, open, id)
	if err != nil {
		return bus.OnboardingAnswer{}, err
	}
	if !ok {
		return bus.OnboardingAnswer{}, fmt.Errorf("no entry %s in the cmd stream or the history archive", id)
	}
	return b.CheckOnboardingReply(ctx, e)
}

func validEntryID(id string) bool {
	ms, seq, ok := strings.Cut(id, "-")
	_, e1 := strconv.ParseUint(ms, 10, 64)
	_, e2 := strconv.ParseUint(seq, 10, 64)
	return ok && e1 == nil && e2 == nil
}

// runInitKeep is init keep <reply id>...: every id checked first, then all
// kept; one refused keeps none. Each kept line names its question and MAC.
func runInitKeep(ctx context.Context, b *bus.Bus, d initDeps, ids []string, out, errw io.Writer) int {
	if len(ids) == 0 {
		fmt.Fprintln(errw, initUsage)
		return 2
	}
	open := projectArchive(b, d.Getenv)
	answers := make([]bus.OnboardingAnswer, len(ids))
	bad := false
	for i, id := range ids {
		a, err := checkedReply(ctx, b, open, id)
		if err != nil {
			fmt.Fprintf(errw, "init keep: %v\n", err)
			bad = true
		}
		answers[i] = a
	}
	if bad {
		fmt.Fprintln(errw, "init keep: nothing kept")
		return 1
	}
	key, err := onboardKey(d, b.Project())
	if err != nil {
		fmt.Fprintf(errw, "init keep: %v\n", err)
		return 1
	}
	for i, id := range ids {
		if err := b.KeepOnboardingAnswer(ctx, id, answers[i]); err != nil {
			fmt.Fprintf(errw, "init keep: %s: %v\n", id, err)
			return 1
		}
		fmt.Fprintf(out, "kept %s (%s, ask %s) %s\n", id, answers[i].QID, answers[i].Ask, onboard.MAC(key, answers[i].Said))
	}
	return 0
}

// runInitMAC is init mac <reply id>: the MAC of the reply's said, read
// from the checked entry, else from the kept answer when the entry rolled
// out. The key is never printed.
func runInitMAC(ctx context.Context, b *bus.Bus, d initDeps, args []string, out, errw io.Writer) int {
	if len(args) != 1 {
		fmt.Fprintln(errw, initUsage)
		return 2
	}
	id := args[0]
	said := ""
	a, err := checkedReply(ctx, b, projectArchive(b, d.Getenv), id)
	switch {
	case err == nil:
		said = a.Said
	default:
		kept, kerr := b.OnboardingAnswerOf(ctx, id)
		if kerr != nil {
			fmt.Fprintf(errw, "init mac: %v; and %v\n", err, kerr)
			return 1
		}
		said = kept.Said
	}
	key, err := onboardKey(d, b.Project())
	if err != nil {
		fmt.Fprintf(errw, "init mac: %v\n", err)
		return 1
	}
	fmt.Fprintln(out, onboard.MAC(key, said))
	return 0
}

// runInitForget is init forget-answers: the person's; deletes the kept
// answers. The key stays: state.json's MACs are still checkable.
func runInitForget(ctx context.Context, b *bus.Bus, d initDeps, args []string, out, errw io.Writer) int {
	if len(args) != 0 {
		fmt.Fprintln(errw, initUsage)
		return 2
	}
	if why := initGuard(ctx, d, "forgetting the onboarding's answers"); why != "" {
		fmt.Fprintf(errw, "init forget-answers: %s\n", why)
		return 2
	}
	n, err := b.ForgetOnboardingAnswers(ctx)
	if err != nil {
		fmt.Fprintf(errw, "init forget-answers: %v\n", err)
		return 1
	}
	fmt.Fprintf(out, "forgot %d kept answer(s) of %s\n", n, b.Project())
	return 0
}

// runInitExport is init --export-answers [<path>]: the person's; the kept
// answers as Markdown, only to a path git ignores, never through a link
// (writeInside).
func runInitExport(ctx context.Context, b *bus.Bus, d initDeps, args []string, out, errw io.Writer) int {
	if len(args) > 1 {
		fmt.Fprintln(errw, initUsage)
		return 2
	}
	fail := func(code int, format string, a ...any) int {
		fmt.Fprintf(errw, "init --export-answers: "+format+"\n", a...)
		return code
	}
	if why := initGuard(ctx, d, "exporting the onboarding's answers"); why != "" {
		return fail(2, "%s", why)
	}
	top, err := mission.Git{Repo: d.Repo}.Run(ctx, "rev-parse", "--show-toplevel")
	if err != nil {
		return fail(1, "not in the project's repository (%v)", err)
	}
	top = strings.TrimSpace(top)
	path := defaultExport
	if len(args) == 1 {
		path = args[0]
	}
	if !filepath.IsAbs(path) {
		path = filepath.Join(top, path)
	}
	rel, err := filepath.Rel(top, path)
	if err != nil || rel == "." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || rel == ".." {
		return fail(1, "%s is not inside the repository %s", path, top)
	}
	// The answers are first written to a temporary file beside the path:
	// git must ignore it too, so a crash before the rename never leaves them
	// in a file git would show (reviewer-codex r3).
	tmp, err := exportTempName()
	if err != nil {
		return fail(1, "%v", err)
	}
	var missing []string
	for _, c := range []struct{ rel, line string }{
		{rel, "/" + filepath.ToSlash(rel)},
		{filepath.Join(filepath.Dir(rel), tmp), "/" + filepath.ToSlash(filepath.Join(filepath.Dir(rel), exportTempPrefix+"*"))},
	} {
		ignored, err := gitIgnores(ctx, top, c.rel)
		if err != nil {
			return fail(1, "git check-ignore: %v", err)
		}
		if !ignored {
			missing = append(missing, c.line)
		}
	}
	if len(missing) > 0 {
		return fail(1, "git does not ignore %s or its temporary file: add these lines to %s (or ignore its directory) and run again:\n%s", rel, filepath.Join(top, ".gitignore"), strings.Join(missing, "\n"))
	}
	kept, err := b.OnboardingAnswers(ctx)
	if err != nil {
		return fail(1, "%v", err)
	}
	if len(kept) == 0 {
		return fail(1, "no kept answers on %s (agentbus init keep keeps them)", b.Project())
	}
	var as []onboard.Answer
	for id, a := range kept {
		as = append(as, onboard.Answer{ID: id, Ask: a.Ask, QID: a.QID, Said: a.Said, At: a.At})
	}
	if err := writeInside(top, rel, tmp, onboard.ExportMarkdown(b.Project(), as)); err != nil {
		return fail(1, "%v", err)
	}
	fmt.Fprintf(out, "wrote %d answer(s) to %s\n", len(as), path)
	return 0
}

// exportTempPrefix starts the export's temporary file's name, beside its
// path; exportTempName is a fresh one.
const exportTempPrefix = ".answers-export-"

func exportTempName() (string, error) {
	var rnd [8]byte
	if _, err := rand.Read(rnd[:]); err != nil {
		return "", err
	}
	return fmt.Sprintf("%s%x", exportTempPrefix, rnd), nil
}

// writeInside writes data to rel under top, through tmp, a file beside it, opening each component from
// top's directory with O_NOFOLLOW (openat), so a link anywhere on the path,
// even one made after git's check, is refused and never followed
// (reviewer-codex on d3). Missing directories are made 0700; the file is
// written fresh, 0600, and renamed over the entry, never written through
// an existing one.
func writeInside(top, rel, tmp, data string) error {
	rel = filepath.Clean(rel)
	parts := strings.Split(rel, string(filepath.Separator))
	if rel == "." || filepath.IsAbs(rel) || slices.Contains(parts, "..") {
		return fmt.Errorf("%q is not a path inside the repository", rel)
	}
	dir, err := unix.Open(top, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		return fmt.Errorf("open %s: %w", top, err)
	}
	defer func() { unix.Close(dir) }()
	for _, c := range parts[:len(parts)-1] {
		next, err := unix.Openat(dir, c, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
		if errors.Is(err, unix.ENOENT) {
			if err := unix.Mkdirat(dir, c, 0o700); err != nil && !errors.Is(err, unix.EEXIST) {
				return fmt.Errorf("mkdir %s: %w", c, err)
			}
			if afterMkdir != nil {
				afterMkdir(c)
			}
			next, err = unix.Openat(dir, c, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
		}
		if err != nil {
			return fmt.Errorf("%s in %s: %w (a link is never followed)", c, rel, err)
		}
		unix.Close(dir)
		dir = next
	}
	name := parts[len(parts)-1]
	var st unix.Stat_t
	switch err := unix.Fstatat(dir, name, &st, unix.AT_SYMLINK_NOFOLLOW); {
	case err == nil && uint32(st.Mode)&unix.S_IFMT != unix.S_IFREG:
		return fmt.Errorf("%s is not a regular file (a link is never followed)", rel)
	case err != nil && !errors.Is(err, unix.ENOENT):
		return fmt.Errorf("%s: %w", rel, err)
	}
	// A fresh file renamed over the entry: an existing one is replaced, never
	// written through, so a hard link to a file elsewhere keeps that file
	// untouched (reviewer-codex r2); a link put there since is replaced too.
	fd, err := unix.Openat(dir, tmp, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0o600)
	if err != nil {
		return fmt.Errorf("%s: %w", rel, err)
	}
	f := os.NewFile(uintptr(fd), tmp)
	err = unix.Fchmod(fd, 0o600)
	if err == nil {
		_, err = io.WriteString(f, data)
	}
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil && beforeRename != nil {
		beforeRename(name)
	}
	if err == nil {
		err = unix.Renameat(dir, tmp, dir, name)
	}
	if err != nil {
		unix.Unlinkat(dir, tmp, 0)
		return fmt.Errorf("%s: %w", rel, err)
	}
	return nil
}

// afterMkdir is a test's hook between a directory's creation and its open:
// a link swapped in there is refused too.
var afterMkdir func(name string)

// beforeRename is a test's hook before the fresh file replaces the entry: a
// failed rename leaves no temporary file.
var beforeRename func(name string)

// gitIgnores is git check-ignore's verdict on rel in top: exit 0 ignored,
// 1 not (a tracked file included: answers never overwrite one); anything
// else, a path through a link among them, an error.
func gitIgnores(ctx context.Context, top, rel string) (bool, error) {
	c := exec.CommandContext(ctx, "git", "-C", top, "check-ignore", "-q", "--", rel) // a tracked file is never ignored
	err := c.Run()
	var ee *exec.ExitError
	switch {
	case err == nil:
		return true, nil
	case errors.As(err, &ee) && ee.ExitCode() == 1:
		return false, nil
	}
	return false, err
}
