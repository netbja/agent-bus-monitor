package bus

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/netbja/agent-bus-monitor/broker"
	"github.com/redis/go-redis/v9"
)

// The missions conductor (spec specs/2026-10-11-missions-design.md
// §5.1) holds its own lease, {p}:conductor, and every write it makes goes
// through one of the rules below, a change whose first guard is that lease
// (conducted). They mirror the dispatcher's fenced writes; a conductor that lost
// its lease writes nothing.

const (
	conductorKey      broker.Key = "conductor"
	missionOpsKey     broker.Key = "missionops"
	missionResultsKey broker.Key = "missionops:results"
)

func ConductorKey(project string) string        { return project + ":conductor" }
func ChangeKey(project, change string) string   { return project + ":change:" + change }
func MissionsKey(project, change string) string { return project + ":missions:" + change }
func MissionOpsKey(project string) string       { return project + ":missionops" }

// MissionResultsKey holds the conductor's answers to operator commands. It is
// a separate stream so the conductor's consumer group never reads its own
// results; two colons keep it out of the project scanner.
func MissionResultsKey(project string) string { return project + ":missionops:results" }

// AcquireConductor takes the project's conductor lease (SET NX PX).
func (b *Bus) AcquireConductor(ctx context.Context, token string, ttl time.Duration) (bool, error) {
	if token == "" {
		return false, fmt.Errorf("empty conductor token")
	}
	return b.r.SetNX(ctx, ConductorKey(b.project), token, ttl).Result()
}

// RenewConductor extends the lease only while token holds it; false = lost.
func (b *Bus) RenewConductor(ctx context.Context, token string, ttl time.Duration) (bool, error) {
	n, err := renewDispatch.Run(ctx, b.r, []string{ConductorKey(b.project)}, token, ttl.Milliseconds()).Int()
	return n == 1, err
}

// ReleaseConductor deletes the lease only if token holds it.
func (b *Bus) ReleaseConductor(ctx context.Context, token string) error {
	return releaseDispatch.Run(ctx, b.r, []string{ConductorKey(b.project)}, token).Err()
}

// ConductorAlive reports whether any conductor holds the project's lease.
func (b *Bus) ConductorAlive(ctx context.Context) (bool, error) {
	n, err := b.r.Exists(ctx, ConductorKey(b.project)).Result()
	return n > 0, err
}

// ServerNowMS is Redis TIME in Unix milliseconds: persisted times never come
// from the local clock.
func (b *Bus) ServerNowMS(ctx context.Context) (int64, error) {
	t, err := b.ServerTime(ctx)
	return t.UnixMilli(), err
}

const fenceCheck = `if redis.call('GET', KEYS[1]) ~= ARGV[1] then return redis.error_reply('NOTHOLDER') end
`

func notHolder(err error) error {
	if err != nil && strings.Contains(err.Error(), "NOTHOLDER") {
		return ErrNotHolder
	}
	return err
}

// conducted applies c while token holds the conductor lease, ErrNotHolder when it
// does not. c's own guards are numbered from 1.
func (b *Bus) conducted(ctx context.Context, token string, c broker.Change) (broker.Applied, error) {
	return b.leased(ctx, conductorKey, token, c)
}

// FencedHashSet sets one field of a change or missions hash of this project;
// any other key is refused before the broker is asked.
func (b *Bus) FencedHashSet(ctx context.Context, token, key, field, value string) error {
	if !strings.HasPrefix(key, b.project+":change:") && !strings.HasPrefix(key, b.project+":missions:") {
		return fmt.Errorf("FencedHashSet: %q is not a change or missions key of %s", key, b.project)
	}
	_, err := b.conducted(ctx, token, broker.Change{Writes: []broker.Write{broker.Put(b.record(key), broker.T(field), broker.T(value))}})
	return err
}

// FencedRequest is Bus.Request with no TTL, written only under the lease.
func (b *Bus) FencedRequest(ctx context.Context, token, task, from, target, ref, body string) (string, error) {
	if !ValidName(task) || !ValidName(from) || !ValidName(target) {
		return "", fmt.Errorf("invalid task, sender or target")
	}
	if err := ValidateText(body, CmdMaxRunes); err != nil {
		return "", err
	}
	return b.publish(ctx, publication{task: task, from: from, target: target, ref: ref, body: body, conductor: &token})
}

// FencedBoardState sets a board entry's state, leaving its request metadata.
func (b *Bus) FencedBoardState(ctx context.Context, token, task, state string) error {
	_, err := b.changeTask(ctx, task, []broker.Read{broker.Value(conductorKey)}, func(rec *boardRecord, got broker.Snapshot) (*decision, error) {
		if !leaseIs(got.Found[1], token) {
			return nil, ErrNotHolder
		}
		if rec == nil {
			return nil, fmt.Errorf("unknown board task %s", task)
		}
		rec.e["state"] = broker.String(state)
		rec.moved()
		return &decision{guards: []broker.Guard{broker.ValueIs(conductorKey, token)}}, nil
	})
	return err
}

// FencedChallenge opens a 4-eyes gate on reviewer (meta "<from>|<msg>") and
// publishes the challenge cmd, in one change.
func (b *Bus) FencedChallenge(ctx context.Context, token, reviewer, ref, from, msg string) error {
	if !ValidName(reviewer) || ref == "" {
		return fmt.Errorf("invalid reviewer or empty ref")
	}
	if err := ValidateText(msg, CmdMaxRunes); err != nil {
		return err
	}
	_, err := b.conducted(ctx, token, broker.Change{
		Guards: []broker.Guard{broker.Absent(swapKey(reviewer)), broker.Absent(swapKey(from))},
		Writes: []broker.Write{broker.Put(gateKey(reviewer), broker.T(ref), broker.T(from+"|"+msg)), appendCmd(cmdAbout(ref, from, reviewer, CmdChallenge, msg)...)},
	})
	if errors.Is(err, broker.ErrConflict) {
		return beingSwapped(reviewer + " or " + from)
	}
	return err
}

func gateKey(agent string) broker.Key { return broker.Key("gate:" + agent) }

// FencedResolveChallenge closes a gate; a ref already closed is not an error.
func (b *Bus) FencedResolveChallenge(ctx context.Context, token, reviewer, ref string) error {
	if !ValidName(reviewer) {
		return fmt.Errorf("invalid reviewer %q", reviewer)
	}
	_, err := b.conducted(ctx, token, broker.Change{Writes: []broker.Write{broker.Remove(gateKey(reviewer), ref)}})
	return err
}

// FencedCmdRef is Bus.Cmd with a ref (and wake=no when noWake), written only
// under the conductor lease.
func (b *Bus) FencedCmdRef(ctx context.Context, token, from, target, typ, ref, command string, noWake bool) (string, error) {
	if err := ValidateText(command, CmdMaxRunes); err != nil {
		return "", err
	}
	if !ValidName(target) {
		return "", fmt.Errorf("invalid target %q", target)
	}
	if !validCmdTypes[typ] {
		return "", fmt.Errorf("invalid cmd type %q", typ)
	}
	entry := cmdAbout(ref, from, target, typ, command)
	if noWake {
		entry = append(entry, broker.F("wake", "no"))
	}
	return appended(b.conducted(ctx, token, broker.Change{Writes: []broker.Write{appendCmd(entry...)}}))
}

// MissionOp is one operator command queued for the conductor.
type MissionOp struct {
	ID, From, Op string
	Args         []string
}

// SubmitMissionOp queues an operator command. It is not fenced: the CLI holds
// no lease, and only the conductor ever applies what it reads here.
func (b *Bus) SubmitMissionOp(ctx context.Context, from, op string, args []string) (string, error) {
	if !ValidName(from) {
		return "", fmt.Errorf("invalid sender %q", from)
	}
	a, _ := json.Marshal(args)
	return appended(b.k.Apply(ctx, broker.Change{Writes: []broker.Write{broker.Append(missionOpsKey, broker.AppendOptions{Keep: broker.KeepActivity},
		broker.F("from", from), broker.F("op", op), broker.F("args", string(a)))}}))
}

// ReadMissionOps reads new operations for group (created at "0" when
// missing). block <= 0 does not wait.
func (b *Bus) ReadMissionOps(ctx context.Context, group, consumer string, block time.Duration) ([]MissionOp, error) {
	key := MissionOpsKey(b.project)
	if err := b.r.XGroupCreateMkStream(ctx, key, group, "0").Err(); err != nil && !strings.Contains(err.Error(), "BUSYGROUP") {
		return nil, err
	}
	// Ops a crashed reader took but never acknowledged come first: only one
	// conductor runs per project, so whatever is pending is ours to redo.
	if msgs, _, err := b.r.XAutoClaim(ctx, &redis.XAutoClaimArgs{Stream: key, Group: group, Consumer: consumer, MinIdle: 0, Start: "0-0", Count: 32}).Result(); err != nil {
		return nil, err
	} else if len(msgs) > 0 {
		return missionOps(msgs), nil
	}
	if block <= 0 {
		block = -1 // go-redis omits BLOCK for a negative duration
	}
	res, err := b.r.XReadGroup(ctx, &redis.XReadGroupArgs{Group: group, Consumer: consumer, Streams: []string{key, ">"}, Count: 32, Block: block}).Result()
	if err == redis.Nil {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []MissionOp
	for _, s := range res {
		out = append(out, missionOps(s.Messages)...)
	}
	return out, nil
}

func missionOps(msgs []redis.XMessage) []MissionOp {
	out := make([]MissionOp, 0, len(msgs))
	for _, m := range msgs {
		op := MissionOp{ID: m.ID, From: fmt.Sprint(m.Values["from"]), Op: fmt.Sprint(m.Values["op"])}
		_ = json.Unmarshal([]byte(fmt.Sprint(m.Values["args"])), &op.Args)
		out = append(out, op)
	}
	return out
}

// AckMissionOp acknowledges an applied operation, only while token holds the
// conductor lease: a conductor that lost it must leave the op to its successor.
// One acknowledged already is no error.
func (b *Bus) AckMissionOp(ctx context.Context, token, group, id string) error {
	err := b.k.Ack(ctx, broker.AckRequest{Journal: missionOpsKey, Reader: group, ID: id, Change: broker.Change{Guards: []broker.Guard{broker.ValueIs(conductorKey, token)}}})
	switch {
	case failed(err, 0):
		return ErrNotHolder
	case errors.Is(err, broker.ErrNotPending):
		return nil
	}
	return err
}

// MissionOpResult records the conductor's answer to operation reqID.
func (b *Bus) MissionOpResult(ctx context.Context, token, reqID string, ok bool, msg string) error {
	okv := "0"
	if ok {
		okv = "1"
	}
	_, err := b.conducted(ctx, token, broker.Change{Writes: []broker.Write{broker.Append(missionResultsKey, broker.AppendOptions{Keep: broker.KeepActivity},
		broker.F("req", reqID), broker.F("ok", okv), broker.F("msg", msg))}})
	return err
}

// WaitMissionOpResult waits up to timeout for the answer to reqID. found is
// false on timeout: the operation is queued, not known to be applied.
func (b *Bus) WaitMissionOpResult(ctx context.Context, reqID string, timeout time.Duration) (ok bool, msg string, found bool, err error) {
	deadline := time.Now().Add(timeout)
	cursor := "0"
	// Results are written after the request, possibly in the same millisecond;
	// a read starts after its position, so start one millisecond earlier.
	if ms, _, cut := strings.Cut(reqID, "-"); cut {
		if n, err := strconv.ParseInt(ms, 10, 64); err == nil && n > 0 {
			cursor = strconv.FormatInt(n-1, 10) + "-0"
		}
	}
	for {
		block, ok := resultBlock(time.Until(deadline))
		if !ok {
			return false, "", false, nil
		}
		es, err := b.k.Read(ctx, broker.ReadRequest{After: []broker.From{{Journal: missionResultsKey, ID: cursor}}, Limit: 64, Wait: block})
		if err != nil {
			return false, "", false, err
		}
		for _, e := range es {
			cursor = e.ID
			if e.Fields["req"] == reqID {
				return e.Fields["ok"] == "1", e.Fields["msg"], true, nil
			}
		}
	}
}

// ReadMissionHash reads a change or missions hash of this project (any other
// key is refused). Reads need no lease: busmon and the CLI use them too.
func (b *Bus) ReadMissionHash(ctx context.Context, key string) (map[string]string, error) {
	if !strings.HasPrefix(key, b.project+":change:") && !strings.HasPrefix(key, b.project+":missions:") {
		return nil, fmt.Errorf("ReadMissionHash: %q is not a change or missions key of %s", key, b.project)
	}
	return b.fields(ctx, b.record(key))
}

// ChangeNames lists the project's loaded changes, sorted. A key whose suffix
// is not a valid name is someone else's and is skipped.
func (b *Bus) ChangeNames(ctx context.Context) ([]string, error) {
	const prefix = "change:"
	found, err := b.k.List(ctx, prefix)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, r := range found { // sorted
		if name := strings.TrimPrefix(string(r.Key), prefix); ValidName(name) {
			out = append(out, name)
		}
	}
	return out, nil
}

// ChangeRecordField is the field of {p}:change:{c} that holds the change record.
const ChangeRecordField = "record"

// FencedMissionBatch writes several mission records and the change record in
// one change: a reload or a recover is all or nothing.
func (b *Bus) FencedMissionBatch(ctx context.Context, token, change string, missions map[string]string, changeRecord string) error {
	if !ValidName(change) {
		return fmt.Errorf("invalid change %q", change)
	}
	var writes []broker.Write
	for id, record := range missions {
		writes = append(writes, broker.Put(b.record(MissionsKey(b.project, change)), broker.T(id), broker.T(record)))
	}
	_, err := b.conducted(ctx, token, broker.Change{Writes: append(writes, putChange(change, changeRecord))})
	return err
}

func changeKey(change string) broker.Key { return broker.Key("change:" + change) }

func putChange(change, record string) broker.Write {
	return broker.Put(changeKey(change), broker.T(ChangeRecordField), broker.T(record))
}

// FencedCmdWithChange appends one cmd entry and writes the change record in
// one change under the conductor lease: a signal sent exactly once with the
// marker that says it was sent (v0.10.1, change complete). Its id is "" when it
// was sent already.
func (b *Bus) FencedCmdWithChange(ctx context.Context, token, change, from, target, typ, command, changeRecord string) (string, error) {
	ids, err := b.sendWithChange(ctx, token, change, []CmdSpec{{From: from, Target: target, Type: typ, Command: command}}, changeRecord)
	if err != nil || len(ids) == 0 {
		return "", err
	}
	return ids[0], nil
}

// resultBlock is the next read's part of what is left of a wait, in whole
// milliseconds: under one, the wait ends.
func resultBlock(left time.Duration) (time.Duration, bool) {
	if left < time.Millisecond {
		return 0, false
	}
	return min(left, time.Second).Truncate(time.Millisecond), true
}

// CmdSpec is one cmd entry of a FencedCmdsWithChange batch.
type CmdSpec struct {
	From, Target, Type, Command string
}

// FencedCmdsWithChange appends several cmd entries and writes the change
// record in one change under the conductor lease: change complete plus the
// docs agent's directive, sent together and exactly once with their marker.
func (b *Bus) FencedCmdsWithChange(ctx context.Context, token, change string, cmds []CmdSpec, changeRecord string) error {
	_, err := b.sendWithChange(ctx, token, change, cmds, changeRecord)
	return err
}

// sendWithChange appends cmds and writes the change record with them: the
// entries' ids. A record already stored means that they were sent: it writes
// nothing, for a retry whose first answer was lost.
func (b *Bus) sendWithChange(ctx context.Context, token, change string, cmds []CmdSpec, changeRecord string) (ids []string, err error) {
	if !ValidName(change) {
		return nil, fmt.Errorf("invalid change %q", change)
	}
	var writes []broker.Write
	for _, c := range cmds {
		switch {
		case !ValidName(c.Target):
			return nil, fmt.Errorf("invalid target %q", c.Target)
		case !validCmdTypes[c.Type]:
			return nil, fmt.Errorf("invalid cmd type %q", c.Type)
		}
		if err := ValidateText(c.Command, CmdMaxRunes); err != nil {
			return nil, err
		}
		writes = append(writes, appendCmd(cmdOf(c.From, c.Target, c.Type, c.Command)...))
	}
	writes = append(writes, putChange(change, changeRecord))
	key := changeKey(change)
	err = broker.Retry(ctx, func() error {
		got, err := b.k.Get(ctx, broker.Value(conductorKey), broker.Fields(key, ChangeRecordField))
		if err != nil {
			return err
		}
		if !leaseIs(got.Found[0], token) {
			return ErrNotHolder
		}
		was := got.Found[1].Fields
		if v, ok := was[ChangeRecordField]; ok && v == changeRecord {
			return nil
		}
		done, err := b.conducted(ctx, token, broker.Change{Guards: []broker.Guard{broker.FieldWas(key, ChangeRecordField, was)}, Writes: writes})
		if err == nil {
			ids = done.Results[:len(cmds)]
		}
		return err
	})
	return ids, err
}
