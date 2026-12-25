package bus

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"fmt"
	"sort"
	"strings"

	"github.com/netbja/agent-bus-monitor/broker"
)

// The inputs derive read for the tasks a draft drops while not in hand
// (onboarding §8.5): plan load reads them raw before it derives, and
// runPlanLoadDraft re-reads each and compares it byte for byte, so a dropped
// task that came into hand in the window refuses the load.

// DraftInput kinds.
const (
	InputField      = "field"  // Key's field Field: raw, or absent
	InputHashDigest = "digest" // HashDigest of the whole of Key
	InputLastEntry  = "last"   // the id of Key's last entry, "" none
)

// DraftInput is one input as read: Value and Present are filled by
// ReadDraftInputs (a digest and a last entry are always present).
type DraftInput struct {
	Kind, Key, Field string
	Value            string
	Present          bool
}

// HashDigest is the SHA-1 hex of a hash's fields and values, sorted by
// field, each followed by a NUL. It detects change only; nothing approves from
// it.
func HashDigest(h map[string]string) string {
	fields := make([]string, 0, len(h))
	for f := range h {
		fields = append(fields, f)
	}
	sort.Strings(fields)
	s := sha1.New()
	for _, f := range fields {
		s.Write([]byte(f))
		s.Write([]byte{0})
		s.Write([]byte(h[f]))
		s.Write([]byte{0})
	}
	return hex.EncodeToString(s.Sum(nil))
}

// ReadDraftInputs reads each input's current value. Every key must be the
// project's.
func (b *Bus) ReadDraftInputs(ctx context.Context, in []DraftInput) ([]DraftInput, error) {
	out := make([]DraftInput, len(in))
	reads, err := b.draftReads(in)
	if err != nil || len(reads) == 0 {
		return out, err
	}
	got, err := b.records(ctx, reads)
	if err != nil {
		return nil, err
	}
	for i, x := range in {
		out[i] = x.as(got.Found[i])
	}
	return out, nil
}

// draftReads reads each input, in their order.
func (b *Bus) draftReads(in []DraftInput) ([]broker.Read, error) {
	out := make([]broker.Read, len(in))
	for i, x := range in {
		if !ownKey(b.project, x.Key) {
			return nil, fmt.Errorf("draft input %q is not a key of %s", x.Key, b.project)
		}
		switch k := x.record(b.project); x.Kind {
		case InputField:
			out[i] = broker.Fields(k, x.Field)
		case InputHashDigest:
			out[i] = broker.All(k)
		case InputLastEntry:
			out[i] = broker.Tail(k)
		default:
			return nil, fmt.Errorf("draft input kind %q", x.Kind)
		}
	}
	return out, nil
}

func (x DraftInput) record(project string) broker.Key {
	return broker.Key(strings.TrimPrefix(x.Key, project+":"))
}

// as is x with the value found.
func (x DraftInput) as(found broker.Found) DraftInput {
	x.Value, x.Present = "", true
	switch x.Kind {
	case InputField:
		x.Value, x.Present = found.Fields[x.Field]
	case InputHashDigest:
		x.Value = HashDigest(found.Fields)
	case InputLastEntry:
		if found.Last != nil {
			x.Value = found.Last.ID
		}
	}
	return x
}

// still guards that x is as found.
func (x DraftInput) still(project string, found broker.Found) broker.Guard {
	if x.Kind == InputField {
		return broker.FieldWas(x.record(project), x.Field, found.Fields)
	}
	return broker.Unchanged(x.record(project), found.Rev)
}

func ownKey(project, key string) bool {
	return len(key) > len(project) && key[:len(project)+1] == project+":"
}
