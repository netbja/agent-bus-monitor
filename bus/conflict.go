package bus

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/netbja/agent-bus-monitor/broker"
)

// The conflict hand-off's record (spec
// docs/superpowers/specs/2026-11-21-conflict-owner-design.md §4):
// {p}:conflicts, one field per PR ("pr:<n>") or, in the git fallback, per
// branch digest ("br:<digest>"): last|count|first|escalated. last is the
// digest of the episode last counted (it names the head), count the
// hand-offs counted, first the Redis time the field was made, escalated 1
// once master has it. The directives themselves go through FencedCmdOnce,
// each with its mark in {p}:quota (ConflictMarks).

// ConflictsKey is the record, runtime.
func ConflictsKey(project string) string { return project + ":conflicts" }

const conflictsKey broker.Key = "conflicts"

// ErrConflictBadType: {p}:conflicts holds another type; nothing written.
var ErrConflictBadType = errors.New("conflicts: the record holds another type")

// ConflictEntry is one field of {p}:conflicts.
type ConflictEntry struct {
	Last      string // the digest last counted, "" when none was
	Count     int    // hand-offs counted
	First     int64  // Redis time the field was made, Unix seconds
	Escalated bool   // master has it: no more hand-offs
}

// ConflictTrack is one call of FencedConflictTrack: Count counts Digest when it
// is not the last one counted; Escalate marks the field escalated. Neither:
// the field is made (first set) and nothing else changes (a held owner).
type ConflictTrack struct {
	Field, Digest   string
	Count, Escalate bool
}

// ConflictMarks are a field's FencedCmdOnce marks: the owner's hand-off,
// master's copy, the escalation.
func ConflictMarks(field string) [3]string {
	return [3]string{"conflict:" + field, "conflict-copy:" + field, "conflict-esc:" + field}
}

// FencedConflictTrack updates one field under the dispatch lease and returns
// it: made with the broker's time when it is new; one escalated is never counted
// again; counted when the digest is not the last one counted; escalated.
func (b *Bus) FencedConflictTrack(ctx context.Context, token string, tr ConflictTrack) (ConflictEntry, error) {
	if tr.Field == "" || strings.ContainsAny(tr.Field, "|\n") || len(tr.Digest) != 40 {
		return ConflictEntry{}, fmt.Errorf("conflict track: invalid field %q or digest", tr.Field)
	}
	var v string
	err := broker.Retry(ctx, func() error {
		got, err := b.k.Get(ctx, broker.Fields(conflictsKey, tr.Field))
		if err != nil {
			return err
		}
		was, last, count, first, esc := got.Found[0].Fields, "", 0, "", "0"
		if p := strings.SplitN(was[tr.Field], "|", 4); len(p) == 4 {
			last, first, esc = p[0], p[2], p[3]
			count, _ = strconv.Atoi(p[1])
		}
		if esc != "1" {
			if tr.Count && last != tr.Digest {
				last, count = tr.Digest, count+1
			}
			if tr.Escalate {
				esc = "1"
			}
		}
		made := broker.T(first)
		if first == "" {
			made = broker.Seconds()
		}
		counted, end := last+"|"+strconv.Itoa(count)+"|", "|"+esc
		done, err := b.fencedDone(ctx, token, broker.Change{
			Guards: []broker.Guard{broker.FieldWas(conflictsKey, tr.Field, was)},
			Writes: []broker.Write{broker.Put(conflictsKey, broker.T(tr.Field), broker.Join(broker.T(counted), made, broker.T(end)))},
		})
		if first == "" {
			first = strconv.FormatInt(done.Time.Unix(), 10)
		}
		v = counted + first + end
		return err
	})
	if errors.Is(err, broker.ErrWrongType) {
		err = ErrConflictBadType
	}
	if err != nil {
		return ConflictEntry{}, err
	}
	e, ok := parseConflict(v)
	if !ok {
		return ConflictEntry{}, fmt.Errorf("conflict track: unreadable field %q", v)
	}
	return e, nil
}

func parseConflict(v string) (ConflictEntry, bool) {
	parts := strings.SplitN(v, "|", 4)
	if len(parts) != 4 {
		return ConflictEntry{}, false
	}
	c, err1 := strconv.Atoi(parts[1])
	f, err2 := strconv.ParseInt(parts[2], 10, 64)
	if err1 != nil || err2 != nil {
		return ConflictEntry{}, false
	}
	return ConflictEntry{Last: parts[0], Count: c, First: f, Escalated: parts[3] == "1"}, true
}

// ConflictRecord reads {p}:conflicts, field → entry; a field that does not
// parse is left out.
func (b *Bus) ConflictRecord(ctx context.Context) (map[string]ConflictEntry, error) {
	h, err := b.fields(ctx, conflictsKey)
	if err != nil {
		return nil, err
	}
	out := map[string]ConflictEntry{}
	for k, v := range h {
		if e, ok := parseConflict(v); ok {
			out[k] = e
		}
	}
	return out, nil
}

// FencedConflictForget removes resolved fields and their marks (§4 step 1):
// a later conflict on the same PR starts afresh.
func (b *Bus) FencedConflictForget(ctx context.Context, token string, fields []string) error {
	var writes []broker.Write
	for _, f := range fields {
		writes = append(writes, broker.Remove(conflictsKey, f))
		for _, m := range ConflictMarks(f) {
			writes = append(writes, broker.Remove(quotaKey, m))
		}
	}
	return b.fencedWrite(ctx, token, writes...)
}
