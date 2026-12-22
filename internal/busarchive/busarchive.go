// Package busarchive reads cmd entries back from a project's history
// archive once {p}:cmd has trimmed them (the stream keeps about a day): one
// entry by its id, for request send's --ref and a request's availability on
// the board, and a whole thread, for agentbus thread (body-lost-fix).
package busarchive

import (
	"context"
	"errors"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/history"
)

// ErrCut says the archive held more than one read: an entry may be missed.
var ErrCut = errors.New("the archive is larger than one read: an entry may be missed")

// threadCap bounds a thread's read, newest first.
const threadCap = 64 << 20

// Opener opens the project's own archive (history.Open), asked at each read:
// the project under a name may be another one since the last.
type Opener func(ctx context.Context) (history.Archive, error)

// Of opens b's project's archive under root, the archives' root on this host.
func Of(b *bus.Bus, root string) Opener {
	return func(ctx context.Context) (history.Archive, error) { return history.Open(ctx, root, b.ProjectID) }
}

// Entry reads one cmd entry from the project's history archive (the days
// around its id's time); no archive on this host reads nothing. One that is
// not ready is an error: the entry may be in it once it is.
func Entry(project string, open Opener) bus.EntryArchive {
	return func(ctx context.Context, id string) (bus.Event, bool, error) {
		at, ok := idTime(id)
		if !ok {
			return bus.Event{}, false, nil
		}
		a, err := open(ctx)
		if err != nil {
			return bus.Event{}, false, err
		}
		es, cut, err := a.ReadDays(at.Add(-24*time.Hour), at.Add(24*time.Hour), 256<<20)
		if err != nil {
			return bus.Event{}, false, err
		}
		for _, e := range es {
			if e.Stream == "cmd" && e.ID == id {
				return bus.ParseEntry(project+":cmd", e.ID, e.F), true, nil
			}
		}
		if cut {
			return bus.Event{}, false, ErrCut
		}
		return bus.Event{}, false, nil
	}
}

// Memo is f remembering each id's definite answer, found or not: an
// archived entry never changes, and one the stream trimmed before it was
// archived never comes back. An error is never remembered. What it remembers
// is one project's: projectID is asked at each call, and another project
// under the name starts from nothing.
func Memo(projectID func(context.Context) (string, error), f bus.EntryArchive) bus.EntryArchive {
	type answer struct {
		e  bus.Event
		ok bool
	}
	var mu sync.Mutex
	var of string // the project whose answers seen holds
	seen := map[string]answer{}
	return func(ctx context.Context, id string) (bus.Event, bool, error) {
		p, err := projectID(ctx)
		if err != nil {
			return bus.Event{}, false, err
		}
		mu.Lock()
		if p != of {
			of, seen = p, map[string]answer{}
		}
		a, done := seen[id]
		mu.Unlock()
		if done {
			return a.e, a.ok, nil
		}
		e, ok, err := f(ctx, id)
		if err != nil {
			return e, ok, err
		}
		mu.Lock()
		if p == of {
			seen[id] = answer{e, ok}
		}
		mu.Unlock()
		return e, ok, nil
	}
}

// Thread is the archive's cmd entries of thread, oldest first: the one whose
// id is thread and those whose ref is, as Bus.Thread matches the stream. A
// thread named by a stream id is read from its day to now; any other ref
// from now back, up to threadCap. A read cut short returns what it found
// and ErrCut. No archive on this host reads nothing.
func Thread(ctx context.Context, project string, open Opener, thread string, now time.Time) ([]bus.Event, error) {
	a, err := open(ctx)
	if err != nil {
		return nil, err
	}
	var from time.Time
	if at, ok := idTime(thread); ok {
		from = at
	}
	es, cut, err := a.ReadDays(from, now, threadCap)
	if err != nil {
		return nil, err
	}
	bareMS := thread != "" && strings.Trim(thread, "0123456789") == ""
	var out []bus.Event
	for _, e := range es {
		if e.Stream != "cmd" {
			continue
		}
		if e.ID == thread || e.F["ref"] == thread || (bareMS && strings.HasPrefix(e.ID, thread+"-")) {
			out = append(out, bus.ParseEntry(project+":cmd", e.ID, e.F))
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return bus.IDLess(out[i].ID, out[j].ID) })
	if cut {
		return out, ErrCut
	}
	return out, nil
}

// idTime is a stream id's time, ok false for any other text.
func idTime(id string) (time.Time, bool) {
	ms, seq, found := strings.Cut(id, "-")
	if !found && strings.Trim(id, "0123456789") == "" && id != "" {
		seq = "0"
	}
	m, err := strconv.ParseInt(ms, 10, 64)
	if err != nil || m <= 0 || strings.Trim(seq, "0123456789") != "" || seq == "" {
		return time.Time{}, false
	}
	return time.UnixMilli(m), true
}
