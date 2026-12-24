package bus

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/netbja/agent-bus-monitor/broker"
)

// The check gate's record (claude-bp §1.1): {p}:checks, one field per agent,
// its last run of the base's scripts/check.sh. The agent's own gate writes
// it, so it is self-reported: a guard against mistakes, never a barrier
// (§1.2). request done reads it.

// The results a check record holds.
const (
	CheckPass       = "pass"       // check.sh exited 0 on the recorded tree
	CheckFail       = "fail"       // it failed (or timed out): a try of the episode
	CheckStopped    = "stopped"    // the episode's tries ran out: the stop went through, master was told
	CheckUnverified = "unverified" // no verified base tip: nothing ran, never a pass
	CheckAbsent     = "absent"     // no scripts/check.sh at the base tip: the gate is off for the project
)

// NoCheckRecord is PutCheck's expectation that the agent has no record yet.
const NoCheckRecord = -1

// CheckRecord is one agent's last gate run.
type CheckRecord struct {
	Head      string `json:"head"`           // the worktree's HEAD
	Tree      string `json:"tree"`           // HEAD plus a hash of its status and tracked diff
	Clean     bool   `json:"clean"`          // the worktree had nothing to commit
	Result    string `json:"result"`         // CheckPass, CheckFail, …
	Tries     int    `json:"tries"`          // failing stops in the episode
	EpisodeAt int64  `json:"episode_at"`     // the episode's start, ms (broker TIME); 0 on a write starts one
	At        int64  `json:"at"`             // this write, ms (broker TIME; the writer's value is ignored)
	BaseTip   string `json:"base_tip"`       // the base commit whose check.sh ran
	Step      string `json:"step,omitempty"` // the first failing step
}

// ChecksKey is {p}:checks.
func ChecksKey(project string) string { return project + ":checks" }

const checksKey broker.Key = "checks"

// Check reads agent's record; ok false when it has none.
func (b *Bus) Check(ctx context.Context, agent string) (CheckRecord, bool, error) {
	got, err := b.k.Get(ctx, broker.Fields(checksKey, agent))
	if err != nil {
		return CheckRecord{}, false, err
	}
	s, ok := got.Found[0].Fields[agent]
	if !ok {
		return CheckRecord{}, false, nil
	}
	var rec CheckRecord
	if err := json.Unmarshal([]byte(s), &rec); err != nil {
		return CheckRecord{}, false, errors.New("check record: corrupt: " + err.Error())
	}
	return rec, true, nil
}

// Checks is every agent's record (agentbus doctor hooks). A record that
// does not decode is an error: unknown, never left out.
func (b *Bus) Checks(ctx context.Context) (map[string]CheckRecord, error) {
	all, err := b.fields(ctx, checksKey)
	if err != nil {
		return nil, err
	}
	m := make(map[string]CheckRecord, len(all))
	for agent, s := range all {
		var rec CheckRecord
		if err := json.Unmarshal([]byte(s), &rec); err != nil {
			return nil, fmt.Errorf("check record of %s: corrupt: %w", agent, err)
		}
		m[agent] = rec
	}
	return m, nil
}

// PutCheck writes agent's record if the stored one still holds expect tries
// (NoCheckRecord: none stored). false, nil when it did not: another run
// wrote first. At is the broker's TIME; EpisodeAt 0 is too.
func (b *Bus) PutCheck(ctx context.Context, agent string, expect int, rec CheckRecord) (bool, error) {
	v, err := stamped(rec)
	if err != nil {
		return false, err
	}
	if rec.EpisodeAt == 0 {
		v["episode_at"] = broker.Now()
	}
	wrote := false
	err = broker.Retry(ctx, func() error {
		got, err := b.k.Get(ctx, broker.Fields(checksKey, agent))
		if err != nil {
			return err
		}
		had := got.Found[0].Fields
		if raw, ok := had[agent]; ok {
			if n, ok := storedTries(raw); expect < 0 || !ok || n != float64(expect) {
				return nil
			}
		} else if expect >= 0 {
			return nil
		}
		_, err = b.k.Apply(ctx, broker.Change{
			Guards: []broker.Guard{broker.FieldWas(checksKey, agent, had)},
			Writes: []broker.Write{broker.Put(checksKey, broker.T(agent), v.JSON())},
		})
		wrote = err == nil
		return err
	})
	return wrote, err
}

// storedTries is the stored record raw's tries, a number or the text of one;
// false when it has none that reads as a number: such a record is not replaced.
func storedTries(raw string) (float64, bool) {
	var rec map[string]any
	if json.Unmarshal([]byte(raw), &rec) != nil {
		return 0, false
	}
	switch v := rec["tries"].(type) {
	case float64:
		return v, true
	case string:
		// As Lua reads it: hex needs no exponent, and "_" is no digit separator.
		v = strings.ToLower(strings.Trim(v, " \t\n\v\f\r"))
		if strings.Contains(v, "0x") && !strings.Contains(v, "p") {
			v += "p0"
		}
		n, err := strconv.ParseFloat(v, 64)
		return n, err == nil && !strings.Contains(v, "_")
	}
	return 0, false
}

// StartCheckEpisode begins agent's new episode (its turn start): tries 0,
// episode_at now, the last run kept for request done. No record, no write.
// Losing a race to a gate's write is fine: that write ends the old episode
// in its own way, and the next turn start begins one.
func (b *Bus) StartCheckEpisode(ctx context.Context, agent string) error {
	rec, ok, err := b.Check(ctx, agent)
	if err != nil || !ok {
		return err
	}
	expect := rec.Tries
	rec.Tries, rec.EpisodeAt = 0, 0
	_, err = b.PutCheck(ctx, agent, expect, rec)
	return err
}
