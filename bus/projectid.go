package bus

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"

	"github.com/netbja/agent-bus-monitor/broker"
)

// A project's identity (project-lifecycle §2.1): {p}:project-id names the
// project on its broker, and what a disk keeps for it follows. It is drawn at
// random, claimed once by the dispatcher under its lease, or written with a
// backup's keys by a restore, never replaced, and deleted with the project's
// keys.

// ProjectIDKey is {p}:project-id.
func ProjectIDKey(project string) string { return project + ":project-id" }

// projectIDForm is a project's id: 16 random bytes in hex. It becomes a
// directory's name, so its form is checked at every read.
var projectIDForm = regexp.MustCompile(`^[0-9a-f]{32}$`)

// ErrMalformedProjectID: {p}:project-id holds a value no dispatcher claims.
// The value is never repeated.
var ErrMalformedProjectID = errors.New("the project's id on the broker is malformed")

// ErrOtherProject: the project under this name is not, or no longer, the one
// the caller names.
var ErrOtherProject = errors.New("the project's id on the broker is another one")

// ProjectID is the project's id: "" when the dispatcher has claimed none.
func (b *Bus) ProjectID(ctx context.Context) (string, error) {
	id, err := b.value(ctx, projectIDRecord)
	if err != nil {
		return "", err
	}
	return projectIDOf(id)
}

// projectIDOf is the id in its record as read.
func projectIDOf(f broker.Found) (string, error) {
	if f.Exists && !projectIDForm.MatchString(f.Value) {
		return "", ErrMalformedProjectID
	}
	return f.Value, nil
}

// ValidProjectID reports a project id's form: checked before it is a path.
func ValidProjectID(id string) bool { return projectIDForm.MatchString(id) }

// NewProjectID draws an id for a project that has none.
func NewProjectID() string {
	var raw [16]byte
	rand.Read(raw[:]) // never fails (crypto/rand)
	return hex.EncodeToString(raw[:])
}

// ClaimProjectID gives the project its id while token holds the dispatch
// lease: proposed when it has none, else the one it has, which is what the
// caller must use.
func (b *Bus) ClaimProjectID(ctx context.Context, token, proposed string) (string, error) {
	if !projectIDForm.MatchString(proposed) {
		return "", errors.New("invalid project id")
	}
	id := ""
	err := broker.Retry(ctx, func() error {
		have, _, err := b.held(ctx, token)
		if id = have; err != nil || id != "" {
			return err
		}
		id = proposed
		return b.fenced(ctx, token, broker.Change{
			Guards: []broker.Guard{broker.Absent(projectIDRecord)},
			Writes: []broker.Write{broker.Set(projectIDRecord, broker.T(proposed), 0)},
		})
	})
	if err != nil {
		return "", err
	}
	return id, nil
}

// held reads the lease and the project's id at once with more, whose records it
// gives: ErrNotHolder when token does not hold the lease.
func (b *Bus) held(ctx context.Context, token string, more ...broker.Read) (string, []broker.Found, error) {
	got, err := b.k.Get(ctx, append([]broker.Read{broker.Value(dispatchKey), broker.Value(projectIDRecord)}, more...)...)
	if err != nil {
		return "", nil, err
	}
	if !leaseIs(got.Found[0], token) {
		return "", nil, ErrNotHolder
	}
	id, err := projectIDOf(got.Found[1])
	return id, got.Found[2:], err
}

// heldAs is held for the project id: ErrOtherProject when it is another's.
func (b *Bus) heldAs(ctx context.Context, token, id string, more ...broker.Read) ([]broker.Found, error) {
	have, found, err := b.held(ctx, token, more...)
	if err == nil && (have != id || id == "") {
		err = ErrOtherProject
	}
	return found, err
}

// HeldProjectID is the project's id read at once with the lease: ErrNotHolder
// when token does not hold it.
func (b *Bus) HeldProjectID(ctx context.Context, token string) (string, error) {
	id, _, err := b.held(ctx, token)
	return id, err
}

// HeldStreamAfter is StreamAfter for the holder of the lease of project id: it
// gives no entry to another (§2.2 step 5). The lease and the id are read after the
// entries: when the id is still id, the entries were that project's, since a name
// deleted and given again never has it back.
func (b *Bus) HeldStreamAfter(ctx context.Context, token, id, kind, after string, count int64) ([]RawEntry, error) {
	out, err := b.StreamAfter(ctx, kind, after, count)
	if err != nil {
		return nil, err
	}
	if _, err := b.heldAs(ctx, token, id); err != nil {
		return nil, err
	}
	return out, nil
}

// HeldStream is what the broker holds of one stream: its live ids, oldest
// first, how many entries it removed (trimmed or deleted) since the stream
// was made, and the last id it gave ("" for a stream that does not exist). Of
// a project restored from a backup, Last is what it was then (RestoredKey).
type HeldStream struct {
	IDs     []string
	Removed int64
	Last    string
}

// HeldStreams reads kinds' streams, the lease and the id at one instant, so
// no trim, delete or new project falls between two of its reads (§2.3). A
// stream that does not exist holds nothing and lost nothing.
func (b *Bus) HeldStreams(ctx context.Context, token, id string, kinds []string) (map[string]HeldStream, error) {
	reads := []broker.Read{broker.All(restoredRecord)}
	for _, k := range kinds {
		if !streamKind.MatchString(k) {
			return nil, fmt.Errorf("invalid stream kind %q", k)
		}
		reads = append(reads, broker.Tail(broker.Key(k)), broker.Span(broker.Key(k)))
	}
	found, err := b.heldAs(ctx, token, id, reads...)
	if err != nil {
		return nil, err
	}
	restored, out := found[0].Fields, make(map[string]HeldStream, len(kinds))
	for i, k := range kinds {
		h, err := heldStream(found[1+2*i], found[2+2*i].Span)
		if err != nil {
			return nil, fmt.Errorf("stream %s: %w", k, err)
		}
		if len(restored) > 0 {
			h.Last = restored[StreamKey(b.project, k)]
		}
		out[k] = h
	}
	return out, nil
}

// heldStream is a stream by its tail and its entries. A server that does not count
// the entries added cannot say how many it removed: an error, never 0.
func heldStream(tail broker.Found, live []broker.Entry) (HeldStream, error) {
	h := HeldStream{Removed: tail.Added - int64(len(live)), Last: tail.LastID}
	if h.Removed < 0 || tail.Added == 0 && h.Last != "" && h.Last != "0-0" {
		return h, errors.New("the broker gives no entries-added (Redis 7.2 or later)")
	}
	for _, e := range live {
		h.IDs = append(h.IDs, e.ID)
	}
	return h, nil
}
