// Package life says whose files a machine keeps for a project's name, and moves
// them away when that life ends (project-admin design §2.2 to §2.4).
//
// Units, run files, worktrees and logs are bound by the name, so a machine
// serves one project of a name at a time. The broker says which life and which
// copy of it the name has (bus.Life); the mark, <state>/agentbus/<p>/life, says
// which one this machine's files are of. A life is past here because its files
// were moved to past/, by an act of the person's: no program concludes it.
//
// Every read that fails is an error, never "none": what cannot be told is
// neither served nor moved.
package life

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"syscall"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/holderdrain"
	"github.com/netbja/agent-bus-monitor/internal/files"
	"github.com/netbja/agent-bus-monitor/onboard"
	"github.com/netbja/agent-bus-monitor/rolecfg"
	"github.com/netbja/agent-bus-monitor/service"
)

// KeptNames are the folders Agent Bus keeps beside the projects' own (§2.1): no
// new project takes one.
var KeptNames = []string{"logs", "updates", "codex-rules", "reviewer-auth"}

// shared: the project's folder is one of KeptNames, which holds every project's
// files. A project made by an older build, or by a mistyped --project, may have
// such a name: of that folder only its archives by id, its mark and past/ are
// its own, and nothing else there is moved or erased (security, S1).
func (h Here) shared() bool { return slices.Contains(KeptNames, h.P) }

// Unknown stands for a copy nobody could note.
const Unknown = "unknown"

// Copy is one putting of a life on a broker.
type Copy struct {
	ID     string `json:"id,omitempty"`
	Copy   string `json:"copy,omitempty"`
	Broker string `json:"broker,omitempty"` // without its password, for messages only
}

// Mark is the life and the copy this machine serves. One with no id waits: the
// update that brings the mark met a project whose id nobody had claimed.
type Mark struct {
	Copy
	Pending bool   `json:"pending,omitempty"` // written before the claim it proposes
	Earlier []Copy `json:"earlier,omitempty"` // may still be alive there, and these files were made for them
}

func (m *Mark) waits() bool { return m.ID == "" }
func (m *Mark) bare() bool  { return m.ID == "" && m.Copy.Copy == "" }

// Here is one project's place on this machine.
type Here struct {
	P     string
	Paths service.Paths
	cache string // the user's cache folder
	rules string // Codex's rules for its reviewers
}

// On is project p on the machine that getenv describes.
func On(p string, getenv func(string) string) (Here, error) {
	if !bus.ValidName(p) { // it becomes a path
		return Here{}, fmt.Errorf("invalid project name %q", p)
	}
	paths, err := service.PathsFrom(getenv)
	if err != nil {
		return Here{}, err
	}
	cache, err := onboard.CacheDir(getenv)
	if err != nil {
		return Here{}, err
	}
	rules, err := rolecfg.CodexRulesPath(getenv, p)
	if err != nil {
		return Here{}, err
	}
	return Here{P: p, Paths: paths, cache: cache, rules: rules}, nil
}

func (h Here) root(rel ...string) string {
	return filepath.Join(append([]string{h.Paths.StateHome, "agentbus"}, rel...)...)
}

func (h Here) dir(rel ...string) string {
	return filepath.Join(append([]string{h.Paths.StateDir(h.P)}, rel...)...)
}

const (
	markFile = "life"
	lockFile = "life.lock"
)

// Mark reads the mark, nil when this machine has none.
func (h Here) Mark() (*Mark, error) {
	b, err := os.ReadFile(h.dir(markFile))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("the mark of %s: %w", h.P, err)
	}
	var m Mark
	if err := json.Unmarshal(b, &m); err != nil {
		return nil, fmt.Errorf("the mark of %s (%s) cannot be read: %w", h.P, h.dir(markFile), err)
	}
	for _, v := range []string{m.ID, m.Copy.Copy} {
		if v != "" && !bus.ValidProjectID(v) { // the id becomes a path
			return nil, fmt.Errorf("the mark of %s (%s) is malformed", h.P, h.dir(markFile))
		}
	}
	m.Broker = holderdrain.Plain(m.Broker) // printed in the question the person answers
	for i := range m.Earlier {
		m.Earlier[i].Broker = holderdrain.Plain(m.Earlier[i].Broker)
	}
	return &m, nil
}

func (h Here) write(m Mark) error {
	b, err := json.Marshal(m)
	if err != nil {
		return err
	}
	return files.WriteAtomic(h.dir(markFile), append(b, '\n'))
}

// locked runs f alone among the writers of the mark and of past/ on this
// machine: a service, its sibling and a command of the person's may look at one
// moment.
func (h Here) locked(ctx context.Context, f func() error) error {
	if err := os.MkdirAll(h.dir(), 0o700); err != nil {
		return err
	}
	l, err := os.OpenFile(h.dir(lockFile), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	defer l.Close() // which ends the lock
	for {
		err := syscall.Flock(int(l.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			return f()
		}
		if !errors.Is(err, syscall.EWOULDBLOCK) && !errors.Is(err, syscall.EINTR) {
			return err
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("%s: another command of it holds %s: %w", h.P, h.dir(lockFile), ctx.Err())
		case <-time.After(20 * time.Millisecond):
		}
	}
}

// State is where this machine stands with the broker's life of the name.
type State string

const (
	Ours     State = "ours"      // the mark has the broker's id and copy
	Moved    State = "moved"     // the same life in another copy: restored
	Free     State = "free"      // no mark, and no archive of another life
	Anothers State = "another's" // anything else
)

// state is §2.3's first table. ids are the lives with an archive in history/.
func state(l bus.Life, m *Mark, ids []string) State {
	if m != nil {
		same := l.Copy != "" && m.Copy.Copy == l.Copy
		switch {
		case m.waits() && same, !m.waits() && m.ID == l.ID && same:
			return Ours
		case m.waits():
			return Anothers // of its own unit's broker alone (security, W2)
		case m.Pending: // the broker never took it
		case m.ID == l.ID:
			return Moved
		default:
			return Anothers
		}
	}
	if slices.ContainsFunc(ids, func(id string) bool { return id != l.ID }) {
		return Anothers
	}
	return Free
}

// errAnothers: the mark is not this life's to follow.
var errAnothers = errors.New("this machine's mark is another life's")

// next is the mark once this machine serves life l on broker, from m, the one
// that is there (nil for none). It keeps every earlier copy: the life may still
// be alive there (security, V1).
func next(m *Mark, l bus.Life, broker string) (Mark, error) {
	n := Mark{Copy: Copy{l.ID, l.Copy, broker}}
	switch {
	case l.ID == "" || l.Copy == "":
		return Mark{}, errors.New("the broker names no life to mark")
	case m == nil:
		return n, nil
	case m.bare():
		// Whose files these are was never noted, and the name may have been made
		// again meanwhile (security, S1).
		n.Earlier = add(n.Earlier, l.Copy, append([]Copy{{Copy: Unknown, Broker: m.Broker}}, m.Earlier...)...)
	case m.Copy.Copy == l.Copy && (m.waits() || m.ID == l.ID):
		n.Earlier = add(n.Earlier, l.Copy, m.Earlier...)
	case m.waits():
		return Mark{}, errAnothers
	case m.Pending:
	case m.ID == l.ID:
		n.Earlier = add(n.Earlier, l.Copy, append([]Copy{m.Copy}, m.Earlier...)...)
	default:
		return Mark{}, errAnothers
	}
	return n, nil
}

// add is to with each of cs it has not yet, but for own, the mark's own copy.
func add(to []Copy, own string, cs ...Copy) []Copy {
	for _, c := range cs {
		if c.Copy == "" {
			c.Copy = Unknown
		}
		if c.Copy != own && !slices.Contains(to, c) {
			to = append(to, c)
		}
	}
	return to
}

// follow marks this machine with l, from the mark that is there now.
func (h Here) follow(ctx context.Context, l bus.Life, broker string) error {
	return h.locked(ctx, func() error {
		m, err := h.Mark()
		if err != nil {
			return err
		}
		n, err := next(m, l, broker)
		if err != nil {
			return err
		}
		if m != nil && same(*m, n) {
			return nil
		}
		return h.write(n)
	})
}

func same(a, b Mark) bool {
	return a.Copy.ID == b.Copy.ID && a.Copy.Copy == b.Copy.Copy && a.Pending == b.Pending && slices.Equal(a.Earlier, b.Earlier)
}

// Forget takes a copy that a delete ended out of the mark's earlier ones.
func (h Here) Forget(ctx context.Context, copy string) error {
	if m, err := h.Mark(); err != nil || m == nil {
		return err
	}
	return h.locked(ctx, func() error {
		m, err := h.Mark()
		if err != nil || m == nil {
			return err
		}
		was := len(m.Earlier)
		m.Earlier = slices.DeleteFunc(m.Earlier, func(c Copy) bool { return c.Copy == copy && copy != Unknown })
		if len(m.Earlier) == was {
			return nil
		}
		return h.write(*m)
	})
}

// lives are the ids with an archive in history/, which may be alive somewhere.
func (h Here) lives() ([]string, error) {
	es, err := os.ReadDir(h.dir("history"))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("the archives of %s: %w", h.P, err)
	}
	var out []string
	for _, e := range es {
		if e.IsDir() && bus.ValidProjectID(e.Name()) {
			out = append(out, e.Name())
		}
	}
	return out, nil
}

func short(id string) string { return id[:min(8, len(id))] }
