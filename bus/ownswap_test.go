package bus

import (
	"context"
	"errors"
	"testing"
	"time"
)

// dev-review D.5: an intent held for a whole operation is renewed and ended
// by its owner only. Another operation's, however it came there, is never
// touched: a late drain once could delete it.
func TestOwnSwapRedis(t *testing.T) {
	b := dialDispatch(t)
	ctx := context.Background()
	key := SwapKey(b.Project(), "coder")
	mine := SwapIntent{Kind: SwapKindReload, By: "holder-drain", Nonce: NewIntentNonce()}
	theirs := mine
	theirs.Nonce = NewIntentNonce() // the same operation, another run of it
	short := func() {
		t.Helper()
		if err := b.r.PExpire(ctx, key, 5*time.Second).Err(); err != nil {
			t.Fatal(err)
		}
	}
	ttl := func() time.Duration { return b.r.PTTL(ctx, key).Val() }
	hold := func(in SwapIntent) {
		t.Helper()
		b.r.Del(ctx, key)
		if err := b.r.Set(ctx, key, in.Encode(), 5*time.Second).Err(); err != nil {
			t.Fatal(err)
		}
	}
	hold(mine)
	if err := b.RenewSwap(ctx, "coder", mine); err != nil || ttl() < SwapTTL-10*time.Second {
		t.Fatalf("renewed: %v, ttl %v", err, ttl())
	}
	short()
	if err := b.RenewSwap(ctx, "coder", theirs); !errors.Is(err, ErrNotOwnIntent) || ttl() > 5*time.Second {
		t.Fatalf("another run renewed mine: %v, ttl %v", err, ttl())
	}
	if err := b.EndOwnSwap(ctx, "coder", theirs); !errors.Is(err, ErrNotOwnIntent) {
		t.Fatalf("another run ended mine: %v", err)
	}
	if held, _ := b.Swapping(ctx, "coder"); !held {
		t.Fatal("my intent is gone")
	}
	if err := b.EndOwnSwap(ctx, "coder", mine); err != nil {
		t.Fatal(err)
	}
	if held, _ := b.Swapping(ctx, "coder"); held {
		t.Fatal("not ended")
	}
	// Expired: nothing to end, and nothing to renew: another may have held
	// the role since, and ended.
	if err := b.EndOwnSwap(ctx, "coder", mine); err != nil {
		t.Fatalf("the end of an expired intent: %v", err)
	}
	if err := b.RenewSwap(ctx, "coder", mine); !errors.Is(err, ErrNotOwnIntent) {
		t.Fatalf("an expired intent renewed: %v", err)
	}
	if held, _ := b.Swapping(ctx, "coder"); held {
		t.Fatal("a renewal took the role again")
	}
	// With no nonce no intent is anyone's own: two runs would look alike.
	bare := SwapIntent{Kind: SwapKindReload, By: "holder-drain"}
	hold(bare)
	if b.RenewSwap(ctx, "coder", bare) == nil || b.EndOwnSwap(ctx, "coder", bare) == nil {
		t.Fatal("an intent with no nonce was owned")
	}
	if err := b.EndOwnSwap(ctx, "Coder", mine); err == nil {
		t.Fatal("an invalid role")
	}
}

// A pop's begin and end are records: whoever reads a role's last ledger
// entry concludes what it concluded before pop wrote there.
func TestPopEntriesChangeNoReaderRedis(t *testing.T) {
	b := dialDispatch(t)
	ctx := context.Background()
	pop := func(role, end string) {
		t.Helper()
		in := SwapIntent{Kind: SwapKindPop, By: "master", Nonce: NewIntentNonce()}
		if err := b.BeginSwap(ctx, role, in, SwapEvent{Kind: SwapKindPop, By: "master"}); err != nil {
			t.Fatal(err)
		}
		if end != "" {
			if err := b.LogSwap(ctx, SwapEvent{Role: role, Event: end, Kind: SwapKindPop, By: "master"}); err != nil {
				t.Fatal(err)
			}
		}
		if err := b.EndOwnSwap(ctx, role, in); err != nil {
			t.Fatal(err)
		}
	}
	for _, end := range []string{SwapFailed, SwapRelaunched, ""} { // "": the pop died
		role := "docs-" + map[string]string{SwapFailed: "f", SwapRelaunched: "r", "": "d"}[end]
		if err := b.RetireSwap(ctx, SwapEvent{Role: role, By: "dispatch", Forgot: "true"}); err != nil {
			t.Fatal(err)
		}
		pop(role, end)
		if ok, err := b.RetiredForgotten(ctx, role); !ok || err != nil {
			t.Errorf("after a pop that ended %q: retired %v %v", end, ok, err)
		}
		if bad, ev, err := b.Interrupted(ctx, role); bad || err != nil {
			t.Errorf("after a pop that ended %q: interrupted %+v %v", end, ev, err)
		}
	}
	// A swap whose caller died still reads as interrupted, a pop after it or not.
	if err := b.BeginSwap(ctx, "coder", SwapIntent{ToProfile: "opus", By: "master"}); err != nil {
		t.Fatal(err)
	}
	_ = b.EndSwap(ctx, "coder")
	pop("coder", SwapFailed)
	if bad, ev, err := b.Interrupted(ctx, "coder"); !bad || ev.ToProfile != "opus" || err != nil {
		t.Errorf("the dead swap is hidden by a pop: %v %+v %v", bad, ev, err)
	}
	// Two pops of one role at once: one holds it.
	in := SwapIntent{Kind: SwapKindPop, By: "master", Nonce: NewIntentNonce()}
	if err := b.BeginSwap(ctx, "docs", in); err != nil {
		t.Fatal(err)
	}
	in.Nonce = NewIntentNonce()
	if err := b.BeginSwap(ctx, "docs", in); !errors.Is(err, ErrSwapInProgress) {
		t.Fatalf("two pops hold one role: %v", err)
	}
	if got := SwapKindWord(SwapKindPop); got != "pop" {
		t.Fatalf("a pop is called %q", got)
	}
}
