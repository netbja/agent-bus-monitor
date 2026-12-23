package bus

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/netbja/agent-bus-monitor/broker"
)

// The delivery link (cleaning-up-agents §8.2, step 4a, spec
// docs/superpowers/specs/2026-11-26-cleaning-up-agents-design.md): agentbus
// deliver records on the board request it delivers what it delivered, so
// the merge queue's pass (step 4b) can close the request of an owner gone,
// by the pull request and never by a name it infers.

// DeliveredLink is request.delivered: the pull request (0 in local mode or
// with no forge), the delivered head, its branch and base, and when (Unix
// ms, the broker's time).
type DeliveredLink struct {
	PR     int    `json:"pr,omitempty"`
	Head   string `json:"head"`
	Branch string `json:"branch"`
	Base   string `json:"base"`
	At     int64  `json:"at,omitempty"`
}

// RecordDelivered records l on the request whose task is exactly subject,
// else, for "pr-<task>", on <task>; only when that request's target is
// author (the author of the approve that names the head) and its state is
// accepted or review. It returns the task and its state, or "" when no
// request matched: nothing is recorded then, and nothing is refused. A step
// subject (retro-build-1) is not its build's task, so a step never records
// onto the build's request. The entry is edited in its JSON, never from a
// Go struct.
func (b *Bus) RecordDelivered(ctx context.Context, subject, author string, l DeliveredLink) (task, state string, err error) {
	if !ValidName(author) || l.Head == "" {
		return "", "", fmt.Errorf("invalid author or head")
	}
	cands := []string{subject}
	if t, ok := strings.CutPrefix(subject, "pr-"); ok {
		cands = append(cands, t)
	}
	cands = slices.DeleteFunc(cands, func(c string) bool { return !ValidName(c) })
	if len(cands) == 0 {
		return "", "", nil
	}
	link := broker.Object{"head": broker.String(l.Head), "branch": broker.String(l.Branch), "base": broker.String(l.Base), "at": broker.Now()}
	if l.PR > 0 {
		link["pr"] = broker.Int(int64(l.PR))
	}
	err = broker.Retry(ctx, func() error {
		task, state = "", ""
		got, err := b.k.Get(ctx, broker.Fields(boardKey, cands...))
		if err != nil {
			return err
		}
		fields := got.Found[0].Fields
		var c broker.Change
		for _, cand := range cands { // the first that matches; the ones passed over are guarded too
			c.Guards = append(c.Guards, broker.FieldWas(boardKey, cand, fields))
			rec, err := readRecord(fields, cand)
			if err != nil || rec == nil || rec.req == nil || rec.req.Str("target") != author {
				continue
			}
			if st := rec.state(); st != "accepted" && st != "review" {
				continue
			}
			rec.req["delivered"] = link.JSON()
			c.Writes = []broker.Write{rec.put()}
			if _, err := b.k.Apply(ctx, c); err != nil {
				return err
			}
			task, state = cand, rec.state()
			return nil
		}
		return nil
	})
	return task, state, err
}
