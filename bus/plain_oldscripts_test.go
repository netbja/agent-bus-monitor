package bus

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"strconv"
	"strings"
	"time"

	"github.com/netbja/agent-bus-monitor/broker"
	"github.com/redis/go-redis/v9"
)

// The agents' snapshots and resumes, the leases, the gates and the model records as
// they were before the broker interface, plain commands and WATCH, word for word but
// for their receiver, beside which plain_broker_test.go runs the rules of today.

func (b oldBus) putSnapshot(ctx context.Context, agent string, next AgentSnapshot, identityOnly bool) error {
	return b.updateSnapshot(ctx, agent, func(old *AgentSnapshot) (AgentSnapshot, error) {
		return mergeSnapshot(old, next, identityOnly), nil
	})
}

func (b oldBus) updateSnapshot(ctx context.Context, agent string, change func(old *AgentSnapshot) (AgentSnapshot, error)) error {
	key := AgentsKey(b.project)
	txf := func(tx *redis.Tx) error {
		var old *AgentSnapshot
		raw, err := tx.HGet(ctx, key, agent).Result()
		switch {
		case err == redis.Nil:
		case err != nil:
			return err
		default:
			var s AgentSnapshot
			if json.Unmarshal([]byte(raw), &s) == nil {
				old = &s
			}
		}
		next, err := change(old)
		if err != nil {
			return err
		}
		snap, err := json.Marshal(next)
		if err != nil {
			return err
		}
		_, err = tx.TxPipelined(ctx, func(p redis.Pipeliner) error {
			p.HSet(ctx, key, agent, snap)
			return nil
		})
		return err
	}
	// The hash holds every agent, so busy peers make the WATCH fail; back off a
	// little, with jitter, before trying again.
	for i := 0; i < 50; i++ {
		err := b.r.Watch(ctx, txf, key)
		if !errors.Is(err, redis.TxFailedErr) {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Duration(1+rand.IntN(5)) * time.Millisecond):
		}
	}
	return redis.TxFailedErr
}

func (b oldBus) RecordResume(ctx context.Context, agent string, chain []ProcID, profile, session string) error {
	if !ValidName(agent) {
		return fmt.Errorf("invalid agent %q", agent)
	}
	if !ValidSessionID(session) {
		return fmt.Errorf("record resume: %q is not a session id", session)
	}
	if profile != "" && !ValidName(profile) {
		return fmt.Errorf("record resume: %q is not a profile name", profile)
	}
	if len(chain) == 0 || len(chain) > MaxResumeAncestors {
		return ErrNotProved
	}
	if relayed, err := b.relayedFor(agent); relayed || err != nil {
		if err != nil {
			return err
		}
		return relayResume(ctx, b.Bus, chain, profile, session)
	}
	agentsKey, resumeKey := AgentsKey(b.project), ResumeKey(b.project)
	txf := func(tx *redis.Tx) error {
		raw, err := tx.HGet(ctx, agentsKey, agent).Result()
		if err == redis.Nil {
			return ErrNotProved
		}
		if err != nil {
			return err
		}
		var s AgentSnapshot
		if json.Unmarshal([]byte(raw), &s) != nil || s.PID <= 0 || s.PIDStart == 0 {
			return ErrNotProved
		}
		proved := false
		for _, p := range chain {
			if p.PID == s.PID && p.Start == s.PIDStart {
				proved = true
			}
		}
		if !proved {
			return ErrNotProved
		}
		now, err := tx.Time(ctx).Result()
		if err != nil {
			return err
		}
		rec, err := json.Marshal(ResumeRecord{Session: session, Profile: profile, At: now.UnixMilli()})
		if err != nil {
			return err
		}
		_, err = tx.TxPipelined(ctx, func(p redis.Pipeliner) error {
			p.HSet(ctx, resumeKey, agent, rec)
			return nil
		})
		return err
	}
	for i := 0; i < 50; i++ { // a busy {p}:agents fails the WATCH: back off and retry, as updateSnapshot
		err := b.r.Watch(ctx, txf, agentsKey)
		if !errors.Is(err, redis.TxFailedErr) {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Duration(1+rand.IntN(5)) * time.Millisecond):
		}
	}
	return redis.TxFailedErr
}

func (b oldBus) ResumeOf(ctx context.Context, agent string) (*ResumeRecord, error) {
	raw, err := b.r.HGet(ctx, ResumeKey(b.project), agent).Result()
	if err == redis.Nil {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return parseResume(raw), nil
}

func (b oldBus) ResumeRecords(ctx context.Context) (map[string]ResumeRecord, error) {
	all, err := b.r.HGetAll(ctx, ResumeKey(b.project)).Result()
	if err != nil {
		return nil, err
	}
	out := make(map[string]ResumeRecord, len(all))
	for agent, raw := range all {
		if r := parseResume(raw); r != nil && ValidName(agent) {
			out[agent] = *r
		}
	}
	return out, nil
}

func (b oldBus) ModelRecords(ctx context.Context, profile string) (*ModelYes, *ModelFollow, error) {
	if err := modelProfile(profile); err != nil {
		return nil, nil, err
	}
	pipe := b.r.Pipeline()
	y := pipe.HMGet(ctx, ModelYesKey(b.project, profile), "id", "floor")
	f := pipe.HMGet(ctx, ModelFollowKey(b.project, profile), "id", "floor", "base")
	if _, err := pipe.Exec(ctx); err != nil {
		return nil, nil, err
	}
	str := func(v any) string { s, _ := v.(string); return s }
	var yes *ModelYes
	if v := y.Val(); str(v[0]) != "" {
		yes = &ModelYes{ID: str(v[0]), Floor: str(v[1])}
	}
	var fol *ModelFollow
	if v := f.Val(); str(v[0]) != "" {
		fol = &ModelFollow{ID: str(v[0]), Floor: str(v[1]), Base: str(v[2])}
	}
	return yes, fol, nil
}

func (b oldBus) PutModelFollow(ctx context.Context, profile string, f ModelFollow) error {
	if err := modelProfile(profile); err != nil {
		return err
	}
	return b.r.HSet(ctx, ModelFollowKey(b.project, profile), "id", f.ID, "floor", f.Floor, "base", f.Base).Err()
}

func (b oldBus) ServerFloor(ctx context.Context) (string, error) {
	t, err := b.r.Time(ctx).Result()
	if err != nil {
		return "", err
	}
	return strconv.FormatInt(t.UnixMilli(), 10) + "-0", nil
}

func (b oldBus) Pilot(ctx context.Context, driver string, ttl time.Duration) error {
	if driver == "" {
		return fmt.Errorf("pilot driver must not be empty")
	}
	return b.r.Set(ctx, PilotKey(b.project), driver, ttl).Err()
}

func (b oldBus) ReleasePilot(ctx context.Context) error {
	return b.r.Del(ctx, PilotKey(b.project)).Err()
}

func (b oldBus) PilotDriver(ctx context.Context) (string, error) {
	v, err := b.r.Get(ctx, PilotKey(b.project)).Result()
	if errors.Is(err, redis.Nil) {
		return "", nil
	}
	return v, err
}

func (b oldBus) Arm(ctx context.Context, agent, consumer string, ttl time.Duration) error {
	if !ValidName(agent) {
		return fmt.Errorf("invalid agent %q", agent)
	}
	return b.r.Set(ctx, ArmedKey(b.project, agent), consumer, ttl).Err()
}

func (b oldBus) Disarm(ctx context.Context, agent string) error {
	if !ValidName(agent) {
		return fmt.Errorf("invalid agent %q", agent)
	}
	return b.r.Del(ctx, ArmedKey(b.project, agent)).Err()
}

func (b oldBus) ArmedAgents(ctx context.Context) (map[string]string, error) {
	out := make(map[string]string)
	for _, kind := range []string{"armed", "receiver"} {
		prefix := b.project + ":" + kind + ":"
		var cursor uint64
		for {
			keys, next, err := b.r.Scan(ctx, cursor, prefix+"*", 100).Result()
			if err != nil {
				return out, err
			}
			for _, k := range keys {
				v, err := b.r.Get(ctx, k).Result()
				if errors.Is(err, redis.Nil) {
					continue
				}
				if err != nil {
					return out, err
				}
				if kind == "receiver" {
					if i := strings.LastIndexByte(v, ':'); i >= 0 {
						v = v[:i]
					}
				}
				out[strings.TrimPrefix(k, prefix)] = v
			}
			if next == 0 {
				break
			}
			cursor = next
		}
	}
	return out, nil
}

func (b oldBus) ResolveChallenge(ctx context.Context, agent, ref string) error {
	n, err := b.r.HDel(ctx, GateKey(b.project, agent), ref).Result()
	if err != nil {
		return err
	}
	if n == 0 {
		return fmt.Errorf("no open challenge %q for agent %q", ref, agent)
	}
	return nil
}

func (b oldBus) OpenChallenges(ctx context.Context, agent string) (map[string]string, error) {
	return b.r.HGetAll(ctx, GateKey(b.project, agent)).Result()
}

func (b oldBus) Agents(ctx context.Context) (map[string]AgentSnapshot, error) {
	var raw map[string]string
	var err error
	if b.native {
		var s broker.Snapshot
		if s, err = b.k.Get(ctx, broker.All("agents")); err == nil {
			raw = s.Found[0].Fields
		}
	} else {
		raw, err = b.r.HGetAll(ctx, AgentsKey(b.project)).Result()
	}
	if err != nil {
		return nil, err
	}
	return agentsOf(raw), nil
}
