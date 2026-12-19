package bus

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/redis/go-redis/v9"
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

// checkPut: KEYS[1] {p}:checks; ARGV[1] the agent, ARGV[2] the tries the
// stored record must hold (-1: no record), ARGV[3] the record's JSON with
// "at":0 and, to start an episode, "episode_at":0. The broker's TIME is
// written into the text, never through cjson.encode, which turns a large
// integer into a float. 0 when the stored tries differ: the write is lost.
var checkPut = redis.NewScript(`
local cur = redis.call('HGET', KEYS[1], ARGV[1])
local want = tonumber(ARGV[2])
if cur then
  local ok, d = pcall(cjson.decode, cur)
  if want < 0 or not ok or type(d) ~= 'table' or tonumber(d.tries) ~= want then
    return 0
  end
elseif want >= 0 then
  return 0
end
local t = redis.call('TIME')
local now = tostring(tonumber(t[1]) * 1000 + math.floor(tonumber(t[2]) / 1000))
local v = string.gsub(ARGV[3], '"at":0([,}])', '"at":' .. now .. '%1', 1)
v = string.gsub(v, '"episode_at":0([,}])', '"episode_at":' .. now .. '%1', 1)
redis.call('HSET', KEYS[1], ARGV[1], v)
return 1`)

// Check reads agent's record; ok false when it has none.
func (b *Bus) Check(ctx context.Context, agent string) (CheckRecord, bool, error) {
	s, err := b.r.HGet(ctx, ChecksKey(b.project), agent).Result()
	if errors.Is(err, redis.Nil) {
		return CheckRecord{}, false, nil
	}
	if err != nil {
		return CheckRecord{}, false, err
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
	all, err := b.r.HGetAll(ctx, ChecksKey(b.project)).Result()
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
	rec.At = 0
	js, err := json.Marshal(rec)
	if err != nil {
		return false, err
	}
	n, err := checkPut.Run(ctx, b.r, []string{ChecksKey(b.project)}, agent, expect, string(js)).Int()
	return n == 1, err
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
