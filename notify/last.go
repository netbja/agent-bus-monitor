package notify

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"syscall"
	"time"
)

// notify-last.json (spec "The sender interface", "The outcome"): the host's
// record of sends, never a message, a URL or a token. Per target, recent
// (the latest 20 outcomes, for display and health) and hour (the time of
// every send the limit counts, pruned past one hour only, so exempt sends
// never push a counted one out of the count: reviewer-codex); per project,
// the sources it could not read and since when. Every project's dispatch
// service writes it, so every read-modify-write is made under the host lock
// notify.lock beside it, and the file is replaced by a renamed temporary.

const recentMax = 20

// Outcome is one send to one target.
type Outcome struct {
	Project string    `json:"project,omitempty"` // "" = the person's test
	At      time.Time `json:"at"`
	OK      bool      `json:"ok"`
	Err     string    `json:"err,omitempty"` // the short error: target and status, never the URL
	Test    bool      `json:"test,omitempty"`
}

// TargetRecord is one target's sends.
type TargetRecord struct {
	Recent []Outcome   `json:"recent"`
	Hour   []time.Time `json:"hour,omitempty"`
}

// Last is notify-last.json.
type Last struct {
	Targets map[string]*TargetRecord        `json:"targets,omitempty"`
	Sources map[string]map[string]time.Time `json:"sources,omitempty"` // project -> source -> failing since
	Reset   *Reset                          `json:"reset,omitempty"`   // the record was started afresh
}

// Reset says when and why the record was started afresh (spec
// config-closed-sets §2.1): the targets' outcomes and hour counts before it
// are lost.
type Reset struct {
	At  time.Time `json:"at"`
	Why string    `json:"why"`
}

// ResetFor is the reset while target has no outcome recorded since it. The
// reset record started empty, so any outcome in it came after (a pass's
// outcome may carry a time read before the heal).
func (l Last) ResetFor(target string) (Reset, bool) {
	if l.Reset == nil {
		return Reset{}, false
	}
	if _, ok := l.Latest(target); ok {
		return Reset{}, false
	}
	return *l.Reset, true
}

// CanHeal says whether a writer may set path aside: the rename needs its
// folder writable (a read-only mount or a folder the service may not write
// refuses it) and BadPath not a folder, which a file's rename cannot
// replace (reviewer-codex). Health reads it: a damaged record no pass can
// heal stops every send (spec config-closed-sets §2.1 item 6).
func CanHeal(path string) error {
	dir := filepath.Dir(path)
	if err := syscall.Access(dir, 0x2 /* W_OK */); err != nil {
		return &os.PathError{Op: "write", Path: dir, Err: err}
	}
	if st, err := os.Lstat(BadPath(path)); err == nil && st.IsDir() {
		return &os.PathError{Op: "set aside", Path: BadPath(path), Err: syscall.EISDIR}
	}
	return nil
}

// BadPath is where UpdateLast keeps the last record that did not parse.
func BadPath(path string) string { return path + ".bad" }

// DamagedText is a reader's line for a record that does not parse: the
// next writer replaces it. on: notify.on, so a pass runs.
func DamagedText(on bool) string {
	when := "the next notification pass replaces it"
	if !on {
		when = "replaced at the next send or test"
	}
	return "notify-last.json is damaged; " + when + " (kept as notify-last.json.bad)"
}

// Text is the reset's line, shown for a target until its next outcome.
func (r Reset) Text() string {
	return "record reset " + r.At.Local().Format("2006-01-02 15:04") + ": " + r.Why + " (kept as notify-last.json.bad)"
}

// LastPath is notify-last.json in stateDir (<state> = $XDG_STATE_HOME/agentbus).
func LastPath(stateDir string) string { return filepath.Join(stateDir, "notify-last.json") }

// Add records o for target; counted adds it to the hour the limit reads.
func (l *Last) Add(target string, o Outcome, counted bool) {
	if l.Targets == nil {
		l.Targets = map[string]*TargetRecord{}
	}
	r := l.Targets[target]
	if r == nil {
		r = &TargetRecord{}
		l.Targets[target] = r
	}
	r.Recent = append(r.Recent, o)
	if len(r.Recent) > recentMax {
		r.Recent = append([]Outcome(nil), r.Recent[len(r.Recent)-recentMax:]...)
	}
	if counted {
		r.Hour = append(r.Hour, o.At)
	}
	r.Hour = within(r.Hour, o.At)
}

// Reserve counts a send about to be made in target's hour, under the host
// lock, so two services deciding at once see each other's sends; the send
// itself happens outside the lock.
func (l *Last) Reserve(target string, at time.Time) {
	if l.Targets == nil {
		l.Targets = map[string]*TargetRecord{}
	}
	r := l.Targets[target]
	if r == nil {
		r = &TargetRecord{}
		l.Targets[target] = r
	}
	r.Hour = append(within(r.Hour, at), at)
}

// Unreserve gives back one reservation at at (the send failed or was not
// made): a target that is down does not use up its hour.
func (l *Last) Unreserve(target string, at time.Time) {
	r := l.Targets[target]
	if r == nil {
		return
	}
	for i, t := range r.Hour {
		if t.Equal(at) {
			r.Hour = append(r.Hour[:i], r.Hour[i+1:]...)
			return
		}
	}
}

// within keeps the times less than an hour before now.
func within(ts []time.Time, now time.Time) []time.Time {
	out := ts[:0]
	for _, t := range ts {
		if now.Sub(t) < time.Hour {
			out = append(out, t)
		}
	}
	return out
}

// SentInHour is how many counted sends target had in the hour before now.
func (l Last) SentInHour(target string, now time.Time) int {
	r := l.Targets[target]
	if r == nil {
		return 0
	}
	n := 0
	for _, t := range r.Hour {
		if now.Sub(t) < time.Hour && !t.After(now) {
			n++
		}
	}
	return n
}

// Latest is target's newest outcome.
func (l Last) Latest(target string) (Outcome, bool) {
	r := l.Targets[target]
	if r == nil || len(r.Recent) == 0 {
		return Outcome{}, false
	}
	return r.Recent[len(r.Recent)-1], true
}

// SetSources records the sources project could not read at now, each with
// the first time it failed in this stretch; nil or empty clears the project.
func (l *Last) SetSources(project string, failing map[string]time.Time, now time.Time) {
	if len(failing) == 0 {
		delete(l.Sources, project)
		return
	}
	if l.Sources == nil {
		l.Sources = map[string]map[string]time.Time{}
	}
	prev := l.Sources[project]
	next := map[string]time.Time{}
	for src, at := range failing {
		if since, ok := prev[src]; ok && !since.After(at) {
			at = since
		}
		next[src] = at
	}
	l.Sources[project] = next
}

// FailingSources is project's failing sources, by name.
func (l Last) FailingSources(project string) []string {
	var out []string
	for s := range l.Sources[project] {
		out = append(out, s)
	}
	sort.Strings(out)
	return out
}

// ReadLast reads path; a missing file is an empty record.
func ReadLast(path string) (Last, error) {
	var l Last
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return l, nil
	}
	if err != nil {
		return l, err
	}
	if err := json.Unmarshal(b, &l); err != nil {
		return Last{}, ErrCorrupt
	}
	return l, nil
}

// ErrCorrupt: notify-last.json is there but does not parse (empty after a
// crash, or garbage). A reader says unknown; UpdateLast starts afresh.
var ErrCorrupt = errors.New("notify-last.json does not parse")

// The file calls writeLast makes, replaced by a test.
var (
	syncFile   = func(f *os.File) error { return f.Sync() }
	renameFile = os.Rename
)

// ErrLockBusy: the host lock was not had within lockWait; nothing was read
// nor written, and a pass sends nothing this time.
var ErrLockBusy = errors.New("notify.lock is held: nothing sent this time")

var lockWait = 5 * time.Second

// UpdateLast reads path under the host lock, lets fn change the record, and
// writes it back (fn's error writes nothing).
func UpdateLast(path string, fn func(*Last) error) error {
	unlock, err := LockHost(filepath.Dir(path))
	if err != nil {
		return err
	}
	defer unlock()
	l, err := ReadLast(path)
	if errors.Is(err, ErrCorrupt) {
		// notify-last-parse (spec config-closed-sets §2.1): a record that
		// does not parse would stop every pass for good. Under the lock it
		// is kept as .bad (replacing an older one) and a fresh record starts,
		// carrying the reset: the hour's counts are lost once.
		if rerr := renameFile(path, BadPath(path)); rerr != nil {
			return fmt.Errorf("%w; setting it aside failed: %v", err, rerr)
		}
		l, err = Last{Reset: &Reset{At: time.Now(), Why: "the old one did not parse"}}, nil
	}
	if err != nil {
		return err
	}
	if err := fn(&l); err != nil {
		return err
	}
	return writeLast(path, l)
}

// LockHost takes <dir>/notify.lock, waiting at most lockWait; the caller
// holds it across the limit's decision and the record's write.
func LockHost(dir string) (func(), error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(filepath.Join(dir, "notify.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	deadline := time.Now().Add(lockWait)
	for {
		err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			break
		}
		if !errors.Is(err, syscall.EWOULDBLOCK) || time.Now().After(deadline) {
			f.Close()
			if errors.Is(err, syscall.EWOULDBLOCK) {
				return nil, ErrLockBusy
			}
			return nil, err
		}
		time.Sleep(25 * time.Millisecond)
	}
	return func() {
		_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
		f.Close()
	}, nil
}

func writeLast(path string, l Last) error {
	b, err := json.MarshalIndent(l, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".notify-last-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(append(b, '\n')); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	// The data reaches the disk before the rename replaces the old record:
	// without it a crash can leave an empty notify-last.json (xfs, ext4).
	if err := syncFile(tmp); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := renameFile(tmp.Name(), path); err != nil {
		return err
	}
	_ = syncDir(filepath.Dir(path)) // best effort: the record is whole under its name
	return nil
}

// Rename moves target old's record to name (notify-guided-setup §3: its last
// test stays). A record already under name is a removed target's, stale
// (notify.toml holds name free): it is replaced (foureyes). Nothing moves
// when old has none.
func (l *Last) Rename(old, name string) {
	r, ok := l.Targets[old]
	if !ok {
		return
	}
	l.Targets[name] = r
	delete(l.Targets, old)
}

// ForgetProject removes project's outcomes and unread sources from the record
// at path; the hour's counts stay, since the limit is the host's. No file, or
// nothing of the project in it, writes nothing.
func ForgetProject(path, project string) error {
	l, err := ReadLast(path)
	if errors.Is(err, ErrCorrupt) {
		return nil // a damaged record is replaced by the next pass
	}
	if err != nil {
		return err
	}
	if !l.forget(project) {
		return nil
	}
	return UpdateLast(path, func(l *Last) error { l.forget(project); return nil })
}

func (l *Last) forget(project string) bool {
	_, had := l.Sources[project]
	delete(l.Sources, project)
	for _, r := range l.Targets {
		if r == nil {
			continue
		}
		var kept []Outcome
		for _, o := range r.Recent {
			if o.Project == project {
				had = true
				continue
			}
			kept = append(kept, o)
		}
		r.Recent = kept
	}
	return had
}
