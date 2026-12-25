package bus

import (
	"context"
	"testing"
	"time"
)

// The person's mark reaches the dispatcher: OwedEntry.Human is the entry's
// human=yes, pending or unread (latency-1).
func TestObligationOwedHuman(t *testing.T) {
	b := dialTest(t)
	ctx := context.Background()
	if err := b.r.XGroupCreateMkStream(ctx, StreamKey(b.project, "cmd"), "coder", "0").Err(); err != nil {
		t.Fatal(err)
	}
	send := func(human bool) {
		t.Helper()
		var err error
		if human {
			_, err = b.HumanCmd(ctx, "pat", "coder", "hi")
		} else {
			_, err = b.Cmd(ctx, "master", "coder", CmdDirective, "", "hi")
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	send(true)
	send(false)
	if _, err := b.r.Do(ctx, "XREADGROUP", "GROUP", "coder", "c", "COUNT", "2", "STREAMS", StreamKey(b.project, "cmd"), ">").Result(); err != nil {
		t.Fatal(err)
	}
	send(true)
	send(false)
	o, err := b.Obligation(ctx, "coder", time.Hour)
	if err != nil || o.Pending != 2 || o.Unread != 2 || len(o.Owed) != 4 {
		t.Fatalf("%+v %v", o, err)
	}
	for i, want := range []bool{true, false, true, false} {
		if o.Owed[i].Human != want {
			t.Errorf("entry %d: human %v, want %v", i, o.Owed[i].Human, want)
		}
	}
}

// The record keeps that the agent drained since the wake; a reservation
// writes what its caller says.
func TestWakeRecordKeepsDrained(t *testing.T) {
	b := dialTest(t)
	ctx := context.Background()
	if ok, err := b.AcquireDispatch(ctx, "tok", time.Minute); !ok || err != nil {
		t.Fatal(ok, err)
	}
	t.Cleanup(func() { b.r.Del(ctx, DispatchKey(b.project), WakeKey(b.project, "coder")) })
	if err := b.PutWake(ctx, "coder", "tok", WakeRecord{State: "clear", At: 1, Drained: true}); err != nil {
		t.Fatal(err)
	}
	if w, _, err := b.Wake(ctx, "coder"); err != nil || !w.Drained {
		t.Fatalf("%+v %v", w, err)
	}
	w, ok, err := b.ReserveWake(ctx, "coder", "tok", WakeRecord{State: "prompting"}, time.Minute, time.Second)
	if err != nil || !ok || w.Drained {
		t.Fatalf("%+v %v %v", w, ok, err)
	}
}
