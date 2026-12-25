package bus

import (
	"context"
	"time"

	"github.com/netbja/agent-bus-monitor/broker"
)

// Losable work (cleaning-up-agents §3.1 item 5) needs git, so only the
// dispatcher's merge-queue pass reads it; it writes what it found, fenced, to
// {p}:losable → <role> = {branches, stashes, at}. Every other reader takes a
// role's entry while it is fresh; older, absent or unreadable, item 5 is
// unknown (UnknownLosable), never "owes nothing".

// LosableKey is the hash of each role's losable work, as the last pass found it.
func LosableKey(project string) string { return project + ":losable" }

const losableKey broker.Key = "losable"

// LosableFresh is how long a pass's finding holds: three passes of the
// merge queue (every 5 minutes).
const LosableFresh = 15 * time.Minute

// losableTTL drops the hash an hour after a dispatcher's last write.
const losableTTL int64 = 3600000 // ms

// Losable is one role's losable work.
type Losable struct {
	Branches []string `json:"branches"` // branches it holds open on the board whose local tip is not on the remote
	Stashes  []string `json:"stashes"`  // stash messages that name the role
	At       int64    `json:"at"`       // Unix ms, Redis TIME of the pass's write
}

// FencedPutLosable replaces {p}:losable with found while token holds the
// dispatch lease; each entry's at is the broker's time. A role that is not a
// valid name is skipped.
func (b *Bus) FencedPutLosable(ctx context.Context, token string, found map[string]Losable) error {
	var writes []broker.Write
	for role, l := range named(found) {
		o, err := stamped(Losable{Branches: orEmpty(l.Branches), Stashes: orEmpty(l.Stashes)})
		if err != nil {
			return err
		}
		writes = append(writes, broker.Put(losableKey, broker.T(role), o.JSON()))
	}
	return b.fencedWrite(ctx, token, whole(losableKey, writes, losableTTL)...)
}

func orEmpty(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

// LosableRecord reads {p}:losable; a malformed entry is left out (its role
// then reads unknown), and one without its time is never fresh.
func (b *Bus) LosableRecord(ctx context.Context) (map[string]Losable, error) {
	return readRows[Losable](ctx, b, losableKey)
}

// FreshLosable is role's entry when the pass wrote it less than LosableFresh
// before now, and not after it; false otherwise (item 5 unknown).
func FreshLosable(rec map[string]Losable, role string, now time.Time) (Losable, bool) {
	l, ok := rec[role]
	if !ok {
		return Losable{}, false
	}
	age := now.Sub(time.UnixMilli(l.At))
	if age < 0 || age >= LosableFresh {
		return Losable{}, false
	}
	return l, true
}
