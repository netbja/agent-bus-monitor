package bus

import (
	"context"
	"errors"
	"strings"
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
	const rec = `{"session":"s-1","pid":1,"pid_start":9007199254740993,"at":7,"by":"self","later":[1, 2],"stopping":true,"parked":true`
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
	same := func(when string) { // every other member as it was, a large pid_start to its last digit
		t.Helper()
		got := park()
		got.Tries = ""
		if got != p || !strings.Contains(raw(), `"pid_start":9007199254740993`) || !strings.Contains(raw(), `"later":[1, 2]`) {
			t.Fatalf("%s: %s", when, raw())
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
	now, err := b.ServerTime(ctx)
	if err != nil {
		t.Fatal(err)
	}
	unknown := ParkTryAt(now, "n1")
	log(hand) // before the relaunch, in the same millisecond or not: says nothing of it
	log(SwapEvent{Event: SwapBegin, Episode: ParkWakeEpisode(7, now)})
	try("", unknown)
	byHand := AgentSnapshot{PID: 3, PIDStart: 3, Pane: "k/t5"}
	want("terminal unknown", snap, true)
	want("a terminal a person started before", byHand, true)
	want("the parked process", AgentSnapshot{PID: 1, PIDStart: 9007199254740993, Pane: "k/t2"}, false)
	want("no verified process", AgentSnapshot{Pane: "k/t2"}, false)
	log(SwapEvent{Event: SwapBegin, Kind: SwapKindPop, NewPane: "k/t2"}) // refused, or not started yet
	log(SwapEvent{Role: "docs", Event: SwapRelaunched, NewPane: "k/t2"})
	log(SwapEvent{Event: SwapRelaunched, NewPane: "", Kind: SwapKindPop})
	want("not started by hand", snap, true)
	want("started by hand, terminal not said", AgentSnapshot{PID: 2, PIDStart: 2}, true)
	twin := ParkTryAt(now, "n2") // begun in the same millisecond
	try("", twin)
	try(twin, "")
	want("its twin taken back", snap, true)
	for _, event := range []string{SwapRelaunched, SwapReloaded, SwapDone, SwapBack} {
		started := AgentSnapshot{PID: 3, PIDStart: 3, Pane: "k/" + event}
		want("before "+event, started, true)
		log(SwapEvent{Event: event, NewPane: started.Pane})
		want(event+" by hand since", started, false)
		log(SwapEvent{Event: SwapBegin, Kind: SwapKindReload}) // a later command's, or an older try's: not this relaunch's
		log(SwapEvent{Event: SwapBegin, Episode: ParkWakeEpisode(7, now.Add(-time.Minute))})
		want(event+" by hand, then another begin", started, false)
	}
	want("another terminal started by hand", snap, true)
	log(SwapEvent{Event: SwapRelaunched, Episode: ParkWakeEpisode(7, now), NewPane: "k/t2"})
	want("the relaunch's own entry", snap, true)
	try(unknown, "k/t2")
	want("its terminal, by hand or not", snap, true)
	want("another terminal", AgentSnapshot{PID: 3, PIDStart: 3, Pane: "k/t5"}, false)
	try("", "k/t9")
	want("an older try's terminal", snap, true)
	try("", "k/t9") // the same id again, after a holder restart: one mark
	if got := park(); got.Tries != "k/t2 k/t9" {
		t.Fatalf("record %s", raw())
	}
	same("marked")
	try("k/t2", "")
	try("k/t9", "")
	if strings.Contains(raw(), "tries") {
		t.Fatalf("marks taken out: %s", raw())
	}
	same("marks taken out")

	// Two writers at once: a mark put meanwhile stays, a lease lost or a
	// record dropped meanwhile refuses the write.
	if err := before(b, func() { try("", "k/t3") }).FencedParkTry(ctx, "tok", "coder", p, "", "k/t2"); err != nil || park().Tries != "k/t3 k/t2" {
		t.Errorf("a mark put meanwhile: %v, %s", err, raw())
	}
	reset()
	if err := before(b, func() { b.r.HDel(ctx, key, "coder") }).FencedParkTry(ctx, "tok", "coder", p, "", "k/t2"); err == nil || raw() != "" {
		t.Errorf("a record dropped meanwhile: %v, %s", err, raw())
	}
	reset()
	if err := before(b, func() { b.r.Set(ctx, DispatchKey(b.project), "next", time.Minute) }).FencedParkTry(ctx, "tok", "coder", p, "", "k/t2"); !errors.Is(err, ErrNotHolder) {
		t.Errorf("a lease lost meanwhile: %v", err)
	}
	b.r.Set(ctx, DispatchKey(b.project), "tok", time.Minute)
	b.r.HSet(ctx, key, "coder", strings.Replace(rec, `,"parked":true`, "", 1)+"}")
	if err := b.FencedParkTry(ctx, "tok", "coder", p, "", "k/t2"); err == nil {
		t.Error("an intent not parked yet marked")
	}
	reset()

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
