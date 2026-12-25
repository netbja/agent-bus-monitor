package bus

import (
	"context"
	"errors"
	"testing"
	"time"
)

// Which registration is a relaunch's that never proved itself: the one in a
// terminal the relaunch started, or, when no terminal is known, any until a
// person's own start. The marks live and die with the park record, which
// keeps every other byte.
func TestParkUnproved(t *testing.T) {
	b := leased(t)
	ctx := context.Background()
	const rec = `{"session":"s-1","pid":1,"pid_start":9007199254740993,"at":7,"by":"self","stopping":true,"parked":true`
	key := ParkKey(b.project)
	raw := func() string { return b.r.HGet(ctx, key, "coder").Val() }
	park := func() Park {
		p, err := b.ParkOf(ctx, "coder")
		if err != nil || p == nil {
			t.Fatalf("park %v (%v)", p, err)
		}
		return *p
	}
	reset := func() { b.r.HSet(ctx, key, "coder", rec+"}") }
	reset()
	p := park()
	try := func(old, next string) {
		t.Helper()
		if err := b.FencedParkTry(ctx, "tok", "coder", p, old, next); err != nil {
			t.Fatal(err)
		}
	}
	snap := AgentSnapshot{PID: 2, PIDStart: 2, Pane: "k/t2"}
	want := func(name string, s AgentSnapshot, unproved bool) {
		t.Helper()
		if got, err := b.ParkUnproved(ctx, "coder", park(), s); err != nil || got != unproved {
			t.Errorf("%s: %v (%v), want %v; %s", name, got, err, unproved, raw())
		}
	}
	log := func(e SwapEvent) {
		t.Helper()
		if e.Role == "" {
			e.Role = "coder"
		}
		if err := b.LogSwap(ctx, e); err != nil {
			t.Fatal(err)
		}
	}
	hand := SwapEvent{Event: SwapRelaunched, Kind: SwapKindPop, NewPane: "k/t5"}

	want("nothing tried", snap, false)
	log(hand) // before the relaunch: says nothing of it
	time.Sleep(2 * time.Millisecond)
	now, err := b.ServerTime(ctx)
	if err != nil {
		t.Fatal(err)
	}
	unknown := ParkTryAt(now)
	try("", unknown)
	want("terminal unknown", snap, true)
	want("the parked process", AgentSnapshot{PID: 1, PIDStart: 9007199254740993, Pane: "k/t2"}, false)
	want("no verified process", AgentSnapshot{Pane: "k/t2"}, false)
	log(SwapEvent{Event: SwapBegin, Kind: SwapKindPop}) // refused, or not started yet
	log(SwapEvent{Role: "docs", Event: SwapRelaunched})
	log(SwapEvent{Event: SwapRelaunched, Episode: ParkWakeEpisode(7, now)})
	want("not started by hand", snap, true)
	log(hand)
	want("started by hand since", snap, false)
	try(unknown, "k/t2")
	want("its terminal, by hand or not", snap, true)
	want("another terminal", AgentSnapshot{PID: 3, PIDStart: 3, Pane: "k/t5"}, false)
	try("", "k/t9")
	want("an older try's terminal", snap, true)
	if got := raw(); got != rec+`,"tries":"k/t2 k/t9"}` {
		t.Fatalf("record %s", got)
	}
	try("k/t2", "")
	try("k/t9", "")
	if got := raw(); got != rec+"}" {
		t.Fatalf("marks taken out: %s", got)
	}

	if err := b.FencedParkTry(ctx, "other", "coder", p, "", "k/t2"); !errors.Is(err, ErrNotHolder) {
		t.Errorf("without the lease: %v", err)
	}
	if err := b.FencedParkTry(ctx, "tok", "coder", p, "", `x","at":1`); err == nil {
		t.Error("a mark that breaks the record")
	}
	other := p
	other.At = 8
	if err := b.FencedParkTry(ctx, "tok", "coder", other, "", "k/t2"); err == nil {
		t.Error("another park's record marked")
	}
	if got := raw(); got != rec+"}" {
		t.Fatalf("a refused mark wrote %s", got)
	}
}
