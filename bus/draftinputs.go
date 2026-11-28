package bus

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"errors"
	"fmt"
	"sort"

	"github.com/redis/go-redis/v9"
)

// The inputs derive read for the tasks a draft drops while not in hand
// (onboarding §8.5): plan load reads them raw before it derives, and
// planLoadDraft re-reads each and compares it byte for byte, so a dropped
// task that came into hand in the window refuses the load.

// DraftInput kinds.
const (
	InputField      = "field"  // HGET Key Field: raw, or absent
	InputHashDigest = "digest" // HashDigest of HGETALL Key
	InputLastEntry  = "last"   // the id of Key's last stream entry, "" none
)

// DraftInput is one input as read: Value and Present are filled by
// ReadDraftInputs (a digest and a last entry are always present).
type DraftInput struct {
	Kind, Key, Field string
	Value            string
	Present          bool
}

// HashDigest is the SHA-1 hex of a hash's fields and values, sorted by
// field, each followed by a NUL: planLoadDraft computes the same with
// redis.sha1hex. It detects change only; nothing approves from it.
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
	for i, x := range in {
		if !ownKey(b.project, x.Key) {
			return nil, fmt.Errorf("draft input %q is not a key of %s", x.Key, b.project)
		}
		switch x.Kind {
		case InputField:
			v, err := b.r.HGet(ctx, x.Key, x.Field).Result()
			switch {
			case errors.Is(err, redis.Nil):
			case err != nil:
				return nil, err
			default:
				x.Value, x.Present = v, true
			}
		case InputHashDigest:
			h, err := b.r.HGetAll(ctx, x.Key).Result()
			if err != nil {
				return nil, err
			}
			x.Value, x.Present = HashDigest(h), true
		case InputLastEntry:
			es, err := b.r.XRevRangeN(ctx, x.Key, "+", "-", 1).Result()
			if err != nil {
				return nil, err
			}
			x.Value, x.Present = "", true
			if len(es) > 0 {
				x.Value = es[0].ID
			}
		default:
			return nil, fmt.Errorf("draft input kind %q", x.Kind)
		}
		out[i] = x
	}
	return out, nil
}

func ownKey(project, key string) bool {
	return len(key) > len(project) && key[:len(project)+1] == project+":"
}
