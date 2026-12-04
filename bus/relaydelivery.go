package bus

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/redis/go-redis/v9"
)

// The delivery marks through the relay (reviewer-acl-user §3, PR 2b): a
// reviewer consumes its inbox, not {p}:cmd, so the marks subscribe makes on
// a tracked request (deliveryRecord: its attempts, a possible duplicate,
// its delivery and when its output was written) are sent as an outbox
// entry naming the inbox entry, and copied back by the relay: only for an
// entry of the owner's inbox, whose request is that cmd entry addressed to
// the owner. The board entry is changed as JSON, never through a struct
// (TestNoStructWriterOfTheBoard), and only while it is unchanged.

var relayDeliveries = map[string]bool{"uncertain": true, "output_written": true, "missing": true, "expired": true}

func (b *Bus) planDelivery(ctx context.Context, e OutboxEntry) (relayPlan, error) {
	a := e.Args
	inboxID, cmdID, task, mode, delivery := a["inbox_id"], a["cmd_id"], a["task"], a["mode"], a["delivery"]
	if mode != "attempt" && mode != "finish" && mode != "skip" {
		return refuse("delivery mode %q: attempt, finish or skip", mode), nil
	}
	if !relayDeliveries[delivery] {
		return refuse("delivery %q: uncertain, output_written, missing or expired", delivery), nil
	}
	if !validStreamID(inboxID) || !validStreamID(cmdID) || (task != "" && !ValidName(task)) {
		return refuse("delivery needs the inbox entry, its cmd id and the task"), nil
	}
	es, err := b.r.XRange(ctx, InboxKey(b.project, e.Owner), inboxID, inboxID).Result()
	if err != nil {
		return relayPlan{}, err
	}
	if len(es) == 0 || toStringMap(es[0].Values)["cmd_id"] != cmdID {
		return refuse("%s is not an entry of %s's inbox copying %s", inboxID, e.Owner, cmdID), nil
	}
	if task == "" || mode == "skip" {
		return relayPlan{Text: "no request to mark"}, nil
	}
	k := BoardKey(b.project)
	raw, err := b.r.HGet(ctx, k, task).Result()
	if errors.Is(err, redis.Nil) {
		return relayPlan{Text: "no request to mark"}, nil
	}
	if err != nil {
		return relayPlan{}, err
	}
	var entry map[string]any
	dec := json.NewDecoder(bytes.NewReader([]byte(raw)))
	dec.UseNumber() // a large number is kept as written
	if err := dec.Decode(&entry); err != nil {
		return refuse("the board's %s is not JSON", task), nil
	}
	r, _ := entry["request"].(map[string]any)
	if r == nil || r["id"] != cmdID || r["target"] != e.Owner {
		return refuse("the request of %s is not %s addressed to %s", task, cmdID, e.Owner), nil
	}
	now, err := b.ServerTime(ctx)
	if err != nil {
		return relayPlan{}, err
	}
	r["delivery"] = delivery
	if mode == "attempt" {
		n, _ := r["attempts"].(json.Number)
		c, _ := n.Int64()
		r["attempts"] = c + 1
		if a["recovered"] == "1" {
			r["duplicate_possible"] = true
		}
	} else if delivery == "output_written" {
		r["output_written_at"] = now.UnixMilli()
	}
	out, err := json.Marshal(entry)
	if err != nil {
		return relayPlan{}, err
	}
	p := relayPlan{Text: fmt.Sprintf("%s: %s %s", task, mode, delivery)}
	kk := p.key(k)
	p.Pre = append(p.Pre, relayPre{K: kk, F: task, V: raw, Why: "the board's " + task + " changed meanwhile"})
	p.Ops = append(p.Ops, relayOp{Op: "hset", K: kk, F: task, V: string(out)})
	return p, nil
}
