package bus

import (
	"context"
	"fmt"

	"github.com/netbja/agent-bus-monitor/broker"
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
	got, err := b.k.Get(ctx, broker.Entries(inboxKey(e.Owner), inboxID), broker.Fields(boardKey, task))
	if err != nil {
		return relayPlan{}, err
	}
	if got.Found[0].Entries[inboxID].Fields["cmd_id"] != cmdID {
		return refuse("%s is not an entry of %s's inbox copying %s", inboxID, e.Owner, cmdID), nil
	}
	if task == "" || mode == "skip" {
		return relayPlan{Text: "no request to mark"}, nil
	}
	rec, err := readRecord(got.Found[1].Fields, task)
	if err != nil {
		return refuse("the board's %s is not JSON", task), nil
	}
	if rec == nil {
		return relayPlan{Text: "no request to mark"}, nil
	}
	r := rec.req
	if r == nil || r.Str("id") != cmdID || r.Str("target") != e.Owner {
		return refuse("the request of %s is not %s addressed to %s", task, cmdID, e.Owner), nil
	}
	r["delivery"] = broker.String(delivery)
	if mode == "attempt" {
		r["attempts"] = broker.Int(r.Int("attempts") + 1)
		if a["recovered"] == "1" {
			r["duplicate_possible"] = broker.T("true")
		}
	} else if delivery == "output_written" {
		r["output_written_at"] = broker.Now()
	}
	p := relayPlan{Text: fmt.Sprintf("%s: %s %s", task, mode, delivery)}
	p.while(rec.asRead(), "the board's "+task+" changed meanwhile")
	p.write(rec.put())
	return p, nil
}
