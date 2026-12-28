package bus

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/netbja/agent-bus-monitor/broker"
	"github.com/netbja/agent-bus-monitor/health"
)

// Check-backs (master-idle §4, docs/superpowers/specs/2026-11-15-master-idle-design.md):
// an agent with work in flight off the bus (a long test run, a build) says
// once when to look again, so a guard can see it: `agentbus checkback 30m
// "<what>"`. One field per agent in {p}:checkback, an agent's write (no
// lease, as status); a new one replaces the old one, --clear and forgetting
// the agent delete it. It never expires by itself. Only master's is judged
// (idle-master); another role's is listed.

// CheckbackKey is {p}:checkback.
func CheckbackKey(project string) string { return project + ":checkback" }

const checkbackKey broker.Key = "checkback"

// CheckbackTextMax bounds what a check-back says (runes).
const CheckbackTextMax = 200

// Checkback is one agent's check-back. DueMs is Redis TIME plus the
// duration, SetID the write's Redis TIME (Unix ms). Count is how many
// check-backs in a row said the same what (trimmed, case folded): a new
// what or a clear starts again at 1; FirstSetID is the SetID of the one that
// started the count.
type Checkback struct {
	Agent      string `json:"-"`
	DueMs      int64  `json:"due_ms"`
	What       string `json:"what"`
	SetID      int64  `json:"set_id"`
	Count      int    `json:"count"`
	FirstSetID int64  `json:"first_set_id"`
	Norm       string `json:"norm"` // What trimmed and case folded: what Count compares
}

// SetCheckback sets agent's check-back, due in d.
func (b *Bus) SetCheckback(ctx context.Context, agent string, d time.Duration, what string) (Checkback, error) {
	what = strings.TrimSpace(what)
	if !ValidName(agent) {
		return Checkback{}, fmt.Errorf("invalid agent %q", agent)
	}
	if err := validCheckback(d, what); err != nil {
		return Checkback{}, err
	}
	if relayed, err := b.relayedFor(agent); relayed || err != nil {
		if err != nil {
			return Checkback{}, err
		}
		return relayCheckback(ctx, b, agent, d, what)
	}
	var c Checkback
	err := broker.Retry(ctx, func() error {
		got, err := b.k.Get(ctx, broker.Fields(checkbackKey, agent))
		if err != nil {
			return err
		}
		had := got.Found[0].Fields
		var v broker.Object
		c, v = nextCheckback(had[agent], d, what)
		c.Agent = agent
		done, err := b.k.Apply(ctx, broker.Change{
			Guards: []broker.Guard{broker.FieldWas(checkbackKey, agent, had)},
			Writes: []broker.Write{broker.Put(checkbackKey, broker.T(agent), v.JSON())},
		})
		if err != nil {
			return err
		}
		c.SetID = done.Time.UnixMilli()
		c.DueMs = c.SetID + d.Milliseconds()
		if c.FirstSetID == 0 {
			c.FirstSetID = c.SetID
		}
		return nil
	})
	if err != nil {
		return Checkback{}, err
	}
	return c, nil
}

// validCheckback is why there can be no check-back on what, due in d.
func validCheckback(d time.Duration, what string) error {
	switch {
	case d < time.Millisecond: // the record's times are whole ms: due must be after set (reviewer-codex)
		return errors.New("a check-back is due after at least a millisecond")
	case what == "" || utf8.RuneCountInString(what) > CheckbackTextMax || !health.SafeText(what) || strings.ContainsAny(what, "\n\t"):
		return fmt.Errorf("a check-back says what is in flight in one line of plain text, at most %d characters, with no credential", CheckbackTextMax)
	}
	return nil
}

// nextCheckback is the check-back on what, due in d, after had, the agent's record
// as read: set again for the same what, it keeps its first time and counts. It
// comes without what only the write gives, FirstSetID being 0 when that is this
// one, and with the record to write.
func nextCheckback(had string, d time.Duration, what string) (Checkback, broker.Object) {
	c, first := Checkback{What: what, Norm: strings.ToLower(what), Count: 1}, broker.Now()
	if old, err := broker.ParseObject(had); err == nil && old.Str("norm") == c.Norm && old.Int("count") > 0 && old.Int("first_set_id") > 0 {
		c.Count, c.FirstSetID = int(old.Int("count"))+1, old.Int("first_set_id")
		first = broker.Int(c.FirstSetID)
	}
	return c, broker.Object{"due_ms": broker.Later(d), "what": broker.String(c.What), "set_id": broker.Now(),
		"count": broker.Int(int64(c.Count)), "first_set_id": first, "norm": broker.String(c.Norm)}
}

// complete: every field present and consistent, as SetCheckback writes them
// (reviewer-codex: valid JSON may still omit fields, which would read as a
// blank check-back and restart the count).
func (c Checkback) complete() bool {
	return c.What != "" && c.Norm == strings.ToLower(strings.TrimSpace(c.What)) && c.Count >= 1 &&
		c.SetID > 0 && c.FirstSetID > 0 && c.FirstSetID <= c.SetID && c.DueMs > c.SetID
}

// ClearCheckback deletes agent's check-back; false when it had none.
func (b *Bus) ClearCheckback(ctx context.Context, agent string) (bool, error) {
	if relayed, err := b.relayedFor(agent); relayed || err != nil {
		if err != nil {
			return false, err
		}
		return relayClearCheckback(ctx, b, agent)
	}
	return b.removeField(ctx, checkbackKey, agent)
}

// Checkbacks are every agent's check-back. A corrupt field is an error
// naming it (reviewer-codex): never read as no check-back, so a guard that
// reads them is unknown, not silent; the agent's next set replaces it.
func (b *Bus) Checkbacks(ctx context.Context) (map[string]Checkback, error) {
	h, err := b.fields(ctx, checkbackKey)
	if err != nil {
		return nil, err
	}
	out := map[string]Checkback{}
	for agent, raw := range h {
		var c Checkback
		if err := json.Unmarshal([]byte(raw), &c); err != nil || !ValidName(agent) || !c.complete() {
			return nil, fmt.Errorf("check-backs: a corrupt field %q (its next checkback replaces it)", agent)
		}
		c.Agent = agent
		out[agent] = c
	}
	return out, nil
}
