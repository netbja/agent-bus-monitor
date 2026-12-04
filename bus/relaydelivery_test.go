package bus

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// reviewer-acl-user §3 (PR 2b): the delivery marks a reviewer makes on its
// inbox are copied back to the request (the board) as subscribe's would
// be, only for an entry of its own inbox whose request names it.

func boardRequest(t *testing.T, b *Bus, task string) (RequestInfo, map[string]any) {
	t.Helper()
	raw, err := b.r.HGet(context.Background(), BoardKey(b.project), task).Result()
	if err != nil {
		t.Fatal(err)
	}
	var e struct {
		Request RequestInfo `json:"request"`
	}
	var all map[string]any
	json.Unmarshal([]byte(raw), &e)
	json.Unmarshal([]byte(raw), &all)
	return e.Request, all
}

func TestRelayDeliveryMarks(t *testing.T) {
	b, _ := relayWorld(t)
	ctx := context.Background()
	cur, _, _ := b.FillInbox(ctx, "tok", relayOwner, "")
	id, err := b.Request(ctx, "t1", "master", relayOwner, "", "review t1", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	// A field the board's struct does not know survives the copy-back.
	raw, _ := b.r.HGet(ctx, BoardKey(b.project), "t1").Result()
	var keep map[string]any
	json.Unmarshal([]byte(raw), &keep)
	keep["future_field"] = "kept"
	out, _ := json.Marshal(keep)
	b.r.HSet(ctx, BoardKey(b.project), "t1", out)
	if _, n, err := b.FillInbox(ctx, "tok", relayOwner, cur); err != nil || n != 1 {
		t.Fatalf("fill %d %v", n, err)
	}
	inboxID := inbox(t, b, relayOwner)[0].ID
	mark := func(args map[string]string) RelayResult { return relayOn(t, b, "delivery", args) }
	base := func(mode, delivery string) map[string]string {
		return map[string]string{"inbox_id": inboxID, "cmd_id": id, "task": "t1", "mode": mode, "delivery": delivery}
	}
	if res := mark(base("attempt", "uncertain")); res.State != RelayApplied {
		t.Fatalf("attempt %+v", res)
	}
	r, all := boardRequest(t, b, "t1")
	if r.Attempts != 1 || r.Delivery != "uncertain" || all["future_field"] != "kept" {
		t.Fatalf("after attempt %+v %v", r, all)
	}
	retry := base("attempt", "uncertain")
	retry["recovered"] = "1"
	mark(retry)
	if r, _ = boardRequest(t, b, "t1"); r.Attempts != 2 || !r.DuplicatePossible {
		t.Errorf("recovered attempt %+v", r)
	}
	if res := mark(base("finish", "output_written")); res.State != RelayApplied {
		t.Fatalf("finish %+v", res)
	}
	if r, _ = boardRequest(t, b, "t1"); r.Delivery != "output_written" || r.OutputWrittenAt == 0 {
		t.Errorf("finished %+v", r)
	}
	// Refused: not its inbox's entry, the inbox entry of another cmd, a
	// request that names another, a mode or a delivery not subscribe's.
	other, _ := b.Request(ctx, "t2", "master", "foureyes", "", "for foureyes", time.Hour)
	for _, a := range []map[string]string{
		{"inbox_id": "1-1", "cmd_id": id, "task": "t1", "mode": "attempt", "delivery": "uncertain"},
		{"inbox_id": inboxID, "cmd_id": other, "task": "t2", "mode": "attempt", "delivery": "uncertain"},
		{"inbox_id": inboxID, "cmd_id": id, "task": "t1", "mode": "accept", "delivery": "uncertain"},
		{"inbox_id": inboxID, "cmd_id": id, "task": "t1", "mode": "finish", "delivery": "done"},
	} {
		if res := mark(a); res.State != RelayRefused {
			t.Errorf("%v: %+v", a, res)
		}
	}
	// The inbox entry of another cmd, the request the owner's: refused.
	t3, _ := b.Request(ctx, "t3", "master", relayOwner, "", "not yet copied", time.Hour)
	if res := mark(map[string]string{"inbox_id": inboxID, "cmd_id": t3, "task": "t3", "mode": "attempt", "delivery": "uncertain"}); res.State != RelayRefused {
		t.Errorf("another cmd's request: %+v", res)
	}
	// The request now names another: refused.
	raw, _ = b.r.HGet(ctx, BoardKey(b.project), "t1").Result()
	b.r.HSet(ctx, BoardKey(b.project), "t1", strings.Replace(raw, `"target":"`+relayOwner+`"`, `"target":"foureyes"`, 1))
	if res := mark(base("attempt", "uncertain")); res.State != RelayRefused {
		t.Errorf("reassigned request: %+v", res)
	}
	if r, _ := boardRequest(t, b, "t2"); r.Attempts != 0 {
		t.Errorf("t2 marked %+v", r)
	}
	// An entry with no task: nothing to mark, applied (as subscribe's).
	if res := mark(map[string]string{"inbox_id": inboxID, "cmd_id": id, "task": "", "mode": "finish", "delivery": "output_written"}); res.State != RelayApplied {
		t.Errorf("no task %+v", res)
	}
}

// The request changed between the plan and the script (accepted
// meanwhile): refused, nothing written over the newer entry.
func TestRelayDeliveryMovedMeanwhile(t *testing.T) {
	b, _ := relayWorld(t)
	ctx := context.Background()
	cur, _, _ := b.FillInbox(ctx, "tok", relayOwner, "")
	id, _ := b.Request(ctx, "t1", "master", relayOwner, "", "review t1", time.Hour)
	b.FillInbox(ctx, "tok", relayOwner, cur)
	inboxID := inbox(t, b, relayOwner)[0].ID
	oid := outbox(t, b, relayOwner, "delivery", map[string]string{"inbox_id": inboxID, "cmd_id": id, "task": "t1", "mode": "attempt", "delivery": "uncertain"})
	es, _, _ := b.OutboxAfter(ctx, relayOwner, "0-0", 100)
	e := es[len(es)-1]
	if e.ID != oid {
		t.Fatal("entry")
	}
	plan, err := b.relayPlan(ctx, e, relayHost)
	if err != nil || plan.Refuse != "" {
		t.Fatalf("plan %+v %v", plan, err)
	}
	raw, _ := b.r.HGet(ctx, BoardKey(b.project), "t1").Result()
	moved := strings.Replace(raw, `"from":"master"`, `"from":"master","accepted_meanwhile":true`, 1)
	b.r.HSet(ctx, BoardKey(b.project), "t1", moved)
	res, err := b.applyRelay(ctx, "tok", e, plan)
	if err != nil || res.State != RelayRefused {
		t.Fatalf("%+v %v", res, err)
	}
	if now, _ := b.r.HGet(ctx, BoardKey(b.project), "t1").Result(); now != moved {
		t.Errorf("overwritten: %s", now)
	}
}
