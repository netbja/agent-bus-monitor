// Shared task-ownership board. {project}:board is a Redis hash: field = task
// slug, value = JSON BoardEntry. It answers "who owns what" so agents on the
// same project stop duplicating work. The claim is the only guard — the team
// is trusted, so state updates and drops carry no owner check.
package bus

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/netbja/agent-bus-monitor/broker"
)

// BoardKey is the per-project hash of task ownership ({task} → JSON
// BoardEntry). It is a hash, not a stream: it survives Bus.Purge (--reset)
// exactly like the agents/usage/budget hashes.
func BoardKey(project string) string { return project + ":board" }

// BoardEntry is one task's ownership record. State is any ValidName word
// (working, review, done, blocked, …) — the board does not hardcode a state
// list, only "done" is special (a done task can be re-claimed by anyone).
// Updated is unix seconds.
type BoardEntry struct {
	Owner   string       `json:"owner"`
	State   string       `json:"state"`
	Branch  string       `json:"branch,omitempty"`
	Updated int64        `json:"updated"`
	Request *RequestInfo `json:"request,omitempty"`
}

// Board returns task → entry for the whole board. Unparseable fields are
// skipped, like Agents/Usage.
func (b *Bus) Board(ctx context.Context) (map[string]BoardEntry, error) {
	got, err := b.k.Get(ctx, broker.All(boardKey))
	if err != nil {
		return nil, err
	}
	raw := got.Found[0].Fields
	out := make(map[string]BoardEntry, len(raw))
	for task, v := range raw {
		var e BoardEntry
		if json.Unmarshal([]byte(v), &e) == nil {
			out[task] = e
		}
	}
	if err := b.requestAvailability(ctx, out); err != nil {
		return nil, err
	}
	return out, nil
}

// BoardClaim takes ownership of task for owner, setting state to "working".
// If the task exists with a state other than "done" and a different owner, the
// claim fails loudly — surfacing that conflict is the entire point of the
// board. A re-claim by the same owner just refreshes the entry (branch,
// timestamp), and a "done" task can be picked up by anyone.
func (b *Bus) BoardClaim(ctx context.Context, task, owner, branch string) error {
	if !ValidName(task) {
		return fmt.Errorf("invalid task %q", task)
	}
	if !ValidName(owner) {
		return fmt.Errorf("invalid owner %q", owner)
	}
	return b.changeUntracked(ctx, task, func(e broker.Object) error {
		if st, had := e.Str("state"), e.Str("owner"); len(e) > 0 && st != "done" && had != owner {
			return fmt.Errorf("board: %s owned by %s (%s)", task, had, st)
		}
		e["owner"], e["state"], e["branch"] = broker.String(owner), broker.String("working"), broker.String(branch)
		return nil
	})
}

// changeUntracked runs a rule on task's entry (empty: no such task) and writes
// it back; a tracked request is refused: its state is requests.go's.
func (b *Bus) changeUntracked(ctx context.Context, task string, change func(e broker.Object) error) error {
	return broker.Retry(ctx, func() error {
		got, err := b.k.Get(ctx, broker.Fields(boardKey, task))
		if err != nil {
			return err
		}
		fields := got.Found[0].Fields
		rec, err := readRecord(fields, task)
		if err != nil {
			return err
		}
		if rec == nil {
			rec = &boardRecord{task: task, e: broker.Object{}}
		}
		if rec.e.Has("request") {
			return errors.New("tracked request: use request accept/block/done or explicit board drop")
		}
		if err := change(rec.e); err != nil {
			return err
		}
		rec.e["updated"] = broker.Int(time.Now().Unix())
		_, err = b.k.Apply(ctx, broker.Change{Guards: []broker.Guard{broker.FieldWas(boardKey, task, fields)}, Writes: []broker.Write{rec.put()}})
		return err
	})
}

// BoardState updates the state (and timestamp) of an existing entry, keeping
// its owner and branch. There is deliberately no owner check — the team is
// trusted; the claim is the guard. An unknown task is an error, so a typo
// fails loud instead of inventing an entry with no owner.
func (b *Bus) BoardState(ctx context.Context, task, state string) error {
	if !ValidName(task) {
		return fmt.Errorf("invalid task %q", task)
	}
	if !ValidName(state) {
		return fmt.Errorf("invalid board state %q (a word like working|review|done|blocked)", state)
	}
	return b.changeUntracked(ctx, task, func(e broker.Object) error {
		if len(e) == 0 {
			return fmt.Errorf("board: no task %s (claim it first)", task)
		}
		e["state"] = broker.String(state)
		return nil
	})
}

// BoardDrop removes task from the board. Dropping an unknown task is a no-op
// success, like ReleasePilot/Disarm.
func (b *Bus) BoardDrop(ctx context.Context, task string) error {
	if !ValidName(task) {
		return fmt.Errorf("invalid task %q", task)
	}
	_, err := b.k.Apply(ctx, broker.Change{Writes: []broker.Write{broker.Remove(boardKey, task)}})
	return err
}
