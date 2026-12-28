package bus

import (
	"context"
	"fmt"
	"os"
	"time"

	"github.com/netbja/agent-bus-monitor/broker"
)

// The records the board's rules read and write, as the broker names them.
const (
	boardKey    broker.Key = "board"
	cmdKey      broker.Key = "cmd"
	notifyKey   broker.Key = "notify"
	agentsKey   broker.Key = "agents"
	eventsKey   broker.Key = "events"
	auditKey    broker.Key = "audit"
	dispatchKey broker.Key = "dispatch"
	statusKey   broker.Key = "status"
	reportKey   broker.Key = "report"
	resumeKey   broker.Key = "resume"
)

// boardRecord is one board entry a rule changes: its JSON members, each kept as
// it was written, those this build does not know included. A rule edits e and
// req, never a BoardEntry (TestNoStructWriterOfTheBoard).
type boardRecord struct {
	task, raw string
	e         broker.Object
	req       broker.Object // e's request, nil when the entry is no tracked request
}

// readRecord is task's entry in the board's fields, nil when there is none.
func readRecord(fields map[string]string, task string) (*boardRecord, error) {
	raw, ok := fields[task]
	if !ok {
		return nil, nil
	}
	e, err := broker.ParseObject(raw)
	if err != nil {
		return nil, fmt.Errorf("board: %s holds a corrupt entry: %w", task, err)
	}
	return &boardRecord{task: task, raw: raw, e: e, req: e.Obj("request")}, nil
}

func (r *boardRecord) state() string { return r.e.Str("state") }

// asRead guards the entry as it was read.
func (r *boardRecord) asRead() broker.Guard { return broker.FieldIs(boardKey, r.task, r.raw) }

// put writes the entry back.
func (r *boardRecord) put() broker.Write {
	if r.req != nil {
		r.e["request"] = r.req.JSON()
	}
	return broker.Put(boardKey, broker.T(r.task), r.e.JSON())
}

// moved stamps the entry's last transition, at the broker's time.
func (r *boardRecord) moved() { r.e["updated"] = broker.Seconds() }

// decision is what a rule on one entry decided: the guards and writes that go
// with the entry's own, which changeTask adds.
type decision struct {
	guards []broker.Guard
	writes []broker.Write
}

// changeTask runs one rule on task's entry: it reads the entry, and more with
// it, decides (decide edits rec), and writes the entry back, guarded as read,
// after the decision's other writes. A nil decision writes nothing. It is
// broker.Retry's try, so decide may run again on what has changed since.
func (b *Bus) changeTask(ctx context.Context, task string, more []broker.Read, decide func(rec *boardRecord, got broker.Snapshot) (*decision, error)) (done broker.Applied, err error) {
	reads := append([]broker.Read{broker.Fields(boardKey, task)}, more...)
	err = broker.Retry(ctx, func() error {
		got, err := b.k.Get(ctx, reads...)
		if err != nil {
			return err
		}
		rec, err := readRecord(got.Found[0].Fields, task)
		if err != nil {
			return err
		}
		d, err := decide(rec, got)
		if err != nil || d == nil {
			return err
		}
		done, err = b.k.Apply(ctx, broker.Change{
			Guards: append(d.guards, rec.asRead()),
			Writes: append(d.writes, rec.put()),
		})
		return err
	})
	return done, err
}

// changeTaskFenced is changeTask by the holder of the dispatch lease: the lease
// is read with the entry and guarded in the write. ErrNotHolder when token no
// longer holds it, even when there is nothing to write. decide is not asked
// about an entry that is no tracked request: more's reads start at got.Found[2].
func (b *Bus) changeTaskFenced(ctx context.Context, token, task string, more []broker.Read, decide func(rec *boardRecord, got broker.Snapshot) (*decision, error)) error {
	reads := append([]broker.Read{broker.Value(dispatchKey)}, more...)
	_, err := b.changeTask(ctx, task, reads, func(rec *boardRecord, got broker.Snapshot) (*decision, error) {
		if !leaseIs(got.Found[1], token) {
			return nil, ErrNotHolder
		}
		if rec == nil || rec.req == nil {
			return nil, nil
		}
		d, err := decide(rec, got)
		if d != nil {
			d.guards = append([]broker.Guard{broker.ValueIs(dispatchKey, token)}, d.guards...)
		}
		return d, err
	})
	return err
}

// tracked is why rec is no request a rule can act on, nil when it is one.
func tracked(rec *boardRecord) error {
	switch {
	case rec == nil:
		return refuseRequest("unknown request")
	case rec.req == nil:
		return refuseRequest("board task is not a tracked request")
	}
	return nil
}

// appendCmd is a cmd entry kept like every other one.
func appendCmd(entry ...broker.Pair) broker.Write {
	return broker.Append(cmdKey, broker.AppendOptions{Keep: broker.KeepActivity}, entry...)
}

// appendNotify is a notice kept like every other one.
func appendNotify(entry ...broker.Pair) broker.Write {
	return broker.Append(notifyKey, broker.AppendOptions{Keep: broker.KeepActivity}, entry...)
}

// appended is the id of the entry that a change's first write made.
func appended(done broker.Applied, err error) (string, error) {
	if err != nil {
		return "", err
	}
	return done.Results[0], nil
}

// appendEvent is an event kept as events are.
func appendEvent(e TermEvent) broker.Write {
	return broker.Append(eventsKey, broker.AppendOptions{Keep: broker.KeepEvents},
		broker.F("kind", e.Kind), broker.F("agent", e.Agent), broker.F("term", e.Term), broker.F("by", e.By), broker.F("detail", e.Detail))
}

// appendDispatchEvent is an event of the dispatcher about agent.
func appendDispatchEvent(kind, agent, detail string) broker.Write {
	return appendEvent(TermEvent{Kind: kind, Agent: agent, By: "dispatch", Detail: detail})
}

// appendAudit is e's line, chained, in the same change as its act. A refused e
// writes no line, said on AuditWarn: the act is never refused for its line.
func appendAudit(e AuditEntry) []broker.Write {
	line, err := auditLine(e, AuditRetention(os.Getenv))
	if err != nil {
		AuditWarn(fmt.Errorf("%s by %s: %w", e.Action, e.Actor, err))
		return nil
	}
	return []broker.Write{line}
}

// auditLine is e's line, checked and redacted (auditArgs), kept for retention.
func auditLine(e AuditEntry, retention time.Duration) (broker.Write, error) {
	args, err := auditArgs(e, retention)
	if err != nil {
		return broker.Write{}, err
	}
	var values [8]string
	for i := range values {
		values[i] = args[i+1].(string)
	}
	return auditRow(values, time.Duration(args[0].(int64))*time.Millisecond), nil
}

// auditRow is the line of values, auditFields' after At, as they are.
func auditRow(values [8]string, retention time.Duration) broker.Write {
	var entry []broker.Pair
	for i, name := range []string{"action", "actor", "human", "typed", "target", "ref", "outcome", "detail"} {
		entry = append(entry, broker.F(name, values[i]))
	}
	return broker.Append(auditKey, broker.AppendOptions{Keep: broker.KeepFor, For: retention, Chain: true}, entry...)
}
