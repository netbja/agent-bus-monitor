package bus

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode"

	"github.com/netbja/agent-bus-monitor/broker"
)

// The CI history (claude-bp §6): {p}:cihist, one field per head whose
// checks finished, {pr, author, red|green, failing checks, at}. The
// merge-queue pass's CI loop writes it under the dispatch lease; agentbus
// mine reads it, and model-follow step 7 reads the same record (the two
// specs build one). A head keeps its first finished result: a re-run that
// turns green does not erase the red the mining counts.

// CIHistKey is the history: a hash, field = head, plus ciHistSeqField.
func CIHistKey(project string) string { return project + ":cihist" }

const ciHistKey broker.Key = "cihist"

// ciHistMax caps the entries; past it the oldest tenth goes in one sweep
// (a variable so a test can lower it).
var ciHistMax = 2000

// ciHistSeqField orders the entries; never a head (heads are lower hex).
const ciHistSeqField = "seq"

// ciHistMaxFailing and ciHistNameRunes bound what forge text an entry keeps.
const (
	ciHistMaxFailing = 20
	ciHistNameRunes  = 200
)

// CIHistEntry is one head's finished checks. At is Redis TIME in ms, N the
// write order; both are set at the write.
type CIHistEntry struct {
	Head    string   `json:"-"`
	PR      int      `json:"pr"`
	Author  string   `json:"author"`
	Red     bool     `json:"-"`
	Result  string   `json:"result"` // red | green, as stored
	Failing []string `json:"failing,omitempty"`
	At      int64    `json:"at"`
	N       int64    `json:"n"`
}

func (e CIHistEntry) check() error {
	if !ValidHead(e.Head) || e.PR <= 0 || !ValidName(e.Author) {
		return fmt.Errorf("ci history: invalid head, PR or author")
	}
	if e.Red != (len(e.Failing) > 0) {
		return errors.New("ci history: a red head names its failing checks, a green one none")
	}
	if len(e.Failing) > ciHistMaxFailing {
		return fmt.Errorf("ci history: more than %d failing checks", ciHistMaxFailing)
	}
	for _, name := range e.Failing {
		if name == "" || strings.IndexFunc(name, unicode.IsControl) >= 0 {
			return errors.New("ci history: an empty check name, or one with a control character")
		}
		if err := ValidateText(name, ciHistNameRunes); err != nil {
			return fmt.Errorf("ci history: a check name: %w", err)
		}
	}
	return nil
}

// FencedCIHistPut records each entry whose head has none yet, under the
// dispatch lease, and sweeps the oldest past the cap. A malformed entry
// refuses the whole batch before any write. It returns how many it wrote.
func (b *Bus) FencedCIHistPut(ctx context.Context, token string, es []CIHistEntry) (written int, err error) {
	for _, e := range es {
		if err := e.check(); err != nil {
			return 0, err
		}
	}
	if len(es) == 0 {
		return 0, nil
	}
	err = broker.Retry(ctx, func() error {
		got, err := b.k.Get(ctx, broker.All(ciHistKey))
		if err != nil {
			return err
		}
		old := got.Found[0].Fields
		// Every entry added raises seq, and none is ever rewritten: seq as read is
		// every head as read, and their count.
		c := broker.Change{Guards: []broker.Guard{broker.FieldWas(ciHistKey, ciHistSeqField, old)}}
		seq, _ := strconv.ParseInt(old[ciHistSeqField], 10, 64)
		delete(old, ciHistSeqField)
		var fresh []string
		for _, e := range es {
			if _, had := old[e.Head]; had || slices.Contains(fresh, e.Head) {
				continue
			}
			fresh = append(fresh, e.Head)
			e.N, e.Result = seq+int64(len(fresh)), "green"
			if e.Red {
				e.Result = "red"
			}
			o, err := stamped(e)
			if err != nil {
				return err
			}
			c.Writes = append(c.Writes, broker.Put(ciHistKey, broker.T(e.Head), o.JSON()))
		}
		if written = len(fresh); written > 0 {
			c.Writes = append(c.Writes, broker.Add(ciHistKey, ciHistSeqField, int64(written)))
		}
		if n := len(old) + written; n > ciHistMax {
			for _, head := range append(oldestFirst(old), fresh...)[:n-ciHistMax+ciHistMax/10] {
				c.Writes = append(c.Writes, broker.Remove(ciHistKey, head))
			}
		}
		return b.fenced(ctx, token, c)
	})
	if err != nil {
		return 0, err
	}
	return written, nil
}

// oldestFirst are the heads of a history in the order they were written, a
// malformed entry before the others.
func oldestFirst(entries map[string]string) []string {
	n := make(map[string]int64, len(entries))
	for head, raw := range entries {
		e, _ := broker.ParseObject(raw)
		n[head] = e.Int("n")
	}
	return slices.SortedFunc(maps.Keys(entries), func(x, y string) int { return cmp.Or(cmp.Compare(n[x], n[y]), cmp.Compare(x, y)) })
}

// CIHist is every well-formed entry, oldest first; a malformed field is
// skipped (an older or foreign writer), never an error.
func (b *Bus) CIHist(ctx context.Context) ([]CIHistEntry, error) {
	raw, err := b.fields(ctx, ciHistKey)
	if err != nil {
		return nil, err
	}
	out := make([]CIHistEntry, 0, len(raw))
	for head, v := range raw {
		if !ValidHead(head) {
			continue
		}
		var e CIHistEntry
		if json.Unmarshal([]byte(v), &e) != nil || (e.Result != "red" && e.Result != "green") {
			continue
		}
		e.Head, e.Red = head, e.Result == "red"
		if e.check() != nil {
			continue
		}
		out = append(out, e)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].N < out[j].N })
	return out, nil
}
