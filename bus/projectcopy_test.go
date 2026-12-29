package bus

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/netbja/agent-bus-monitor/broker"
)

// project-admin §2.3: {p}:project-copy tells two puttings of one life apart. It
// is drawn once for the id it was read with, and never replaced.

const (
	copyA = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	copyB = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
)

func lifeTest(t *testing.T) *Bus {
	t.Helper()
	b := dialTest(t)
	t.Cleanup(func() {
		b.r.Del(context.Background(), DispatchKey(b.project), ProjectIDKey(b.project), ProjectCopyKey(b.project))
	})
	return b
}

func TestALifeIsClaimedOnce(t *testing.T) {
	b, ctx := lifeTest(t), context.Background()
	if l, err := b.Life(ctx); l != (Life{}) || err != nil {
		t.Fatalf("of a name with no key: %+v %v", l, err)
	}
	if id, err := b.ClaimLife(ctx, "../../other"); err == nil || id != "" {
		t.Fatalf("a proposal of another form was claimed: %q", id)
	}
	if id, err := b.ClaimLife(ctx, idA); id != idA || err != nil {
		t.Fatalf("claim: %q %v", id, err)
	}
	if id, err := b.ClaimLife(ctx, idB); id != idA || err != nil {
		t.Fatalf("a second claim gives %q %v, want the first id", id, err)
	}
	if l, err := b.Life(ctx); l != (Life{ID: idA}) || err != nil {
		t.Fatalf("read: %+v %v", l, err)
	}
}

// SEC-T11: whoever claims and draws first, all have one id and one copy.
func TestTwoCreationsAtOnceAreOneLife(t *testing.T) {
	b, ctx := lifeTest(t), context.Background()
	got := make([]Life, 2)
	var wg sync.WaitGroup
	for i, l := range []Life{{idA, copyA}, {idB, copyB}} {
		wg.Go(func() {
			id, err := b.ClaimLife(ctx, l.ID)
			if err != nil {
				t.Error(err)
				return
			}
			c, err := b.DrawCopy(ctx, "", id, l.Copy)
			if err != nil {
				t.Error(err)
			}
			got[i] = Life{id, c}
		})
	}
	wg.Wait()
	if l, err := b.Life(ctx); got[0] != got[1] || got[0] != l || l.ID == "" || l.Copy == "" || err != nil {
		t.Fatalf("%+v and %+v, the broker holds %+v (%v)", got[0], got[1], l, err)
	}
}

func TestACopyIsDrawnForTheIDReadAndUnderTheLease(t *testing.T) {
	b, ctx := lifeTest(t), context.Background()
	none := func(what string) {
		t.Helper()
		if l, err := b.Life(ctx); l.Copy != "" || err != nil {
			t.Fatalf("%s wrote the copy %q (%v)", what, l.Copy, err)
		}
	}
	if err := b.r.Set(ctx, ProjectIDKey(b.project), idA, 0).Err(); err != nil {
		t.Fatal(err)
	}
	if c, err := b.DrawCopy(ctx, "", idB, copyA); !errors.Is(err, ErrOtherProject) || c != "" {
		t.Fatalf("for another id: %q %v", c, err)
	}
	if c, err := b.DrawCopy(ctx, "", "", copyA); !errors.Is(err, ErrOtherProject) || c != "" {
		t.Fatalf("read with no id, one is there now: %q %v", c, err)
	}
	if _, err := b.DrawCopy(ctx, "", idA, "x"); err == nil {
		t.Fatal("a copy of another form was drawn")
	}
	if c, err := b.DrawCopy(ctx, "tok", idA, copyA); !errors.Is(err, ErrNotHolder) || c != "" {
		t.Fatalf("a dispatcher without the lease: %q %v", c, err)
	}
	none("a refused draw")
	lease(t, b, "tok")
	if c, err := b.DrawCopy(ctx, "tok", idA, copyA); c != copyA || err != nil {
		t.Fatalf("under the lease: %q %v", c, err)
	}
	if c, err := b.DrawCopy(ctx, "", idA, copyB); c != copyA || err != nil {
		t.Fatalf("a second draw gives %q %v, want the first", c, err)
	}
	if d, err := b.r.TTL(ctx, ProjectCopyKey(b.project)).Result(); err != nil || d >= 0 {
		t.Fatalf("the copy expires: %v %v", d, err)
	}
}

// A project with keys and no id yet gets its copy all the same (the update
// that brings the mark), and the claim that follows keeps it.
func TestACopyDrawnBeforeTheIDIsKeptByTheClaim(t *testing.T) {
	b, ctx := lifeTest(t), context.Background()
	if c, err := b.DrawCopy(ctx, "", "", copyA); c != copyA || err != nil {
		t.Fatalf("%q %v", c, err)
	}
	if id, err := b.ClaimLife(ctx, idA); id != idA || err != nil {
		t.Fatalf("%q %v", id, err)
	}
	if l, err := b.Life(ctx); l != (Life{idA, copyA}) || err != nil {
		t.Fatalf("%+v %v", l, err)
	}
}

// What cannot be read is an error, never "no id" nor "no copy".
func TestALifeThatCannotBeReadIsNoneOfNothing(t *testing.T) {
	b, ctx := lifeTest(t), context.Background()
	for _, k := range []string{ProjectIDKey(b.project), ProjectCopyKey(b.project)} {
		if err := b.r.Set(ctx, k, "../../etc", 0).Err(); err != nil {
			t.Fatal(err)
		}
		if l, err := b.Life(ctx); !errors.Is(err, ErrMalformedProjectID) || l != (Life{}) {
			t.Errorf("%s malformed: %+v %v", k, l, err)
		}
		b.r.Del(ctx, k)
	}
	if err := b.r.HSet(ctx, ProjectIDKey(b.project), "a", "b").Err(); err != nil {
		t.Fatal(err)
	}
	if l, err := b.Life(ctx); !errors.Is(err, broker.ErrWrongType) || l != (Life{}) {
		t.Errorf("another type: %+v %v", l, err)
	}
	gone, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := b.Life(gone); err == nil {
		t.Error("an unread broker is no error")
	}
}

// The id and the copy are the dispatcher's: neither keeps a deleted project
// alive.
func TestAProjectOfItsIDAndCopyAloneHasNoKey(t *testing.T) {
	b, ctx := lifeTest(t), context.Background()
	if _, err := b.DrawCopy(ctx, "", "", copyA); err != nil {
		t.Fatal(err)
	}
	if has, err := b.HasKeysBesidesDispatch(ctx); has || err != nil {
		t.Fatalf("%v %v", has, err)
	}
	for role, may := range map[string]bool{ACLDispatcher: true, ACLAgent: false, ACLMaster: false, ACLConcierge: false} {
		if got := strings.Contains(strings.Join(ACLRules(role), " ")+" ", ":project-copy "); got != may {
			t.Errorf("%s writes the copy: %v, want %v", role, got, may)
		}
	}
}

// The delete takes a copy drawn after its scan, and a backup holds none: an
// older build's restore would write it, and two brokers would show one copy.
func TestADeleteTakesTheCopyAndADumpLeavesIt(t *testing.T) {
	b, ctx := lifeTest(t), context.Background()
	if err := b.r.MSet(ctx, ProjectIDKey(b.project), idA, ProjectCopyKey(b.project), copyA, b.project+":restored", "x").Err(); err != nil {
		t.Fatal(err)
	}
	d, err := DumpProject(ctx, OnRedis(b.r), b.project)
	if err != nil || d.ID != idA {
		t.Fatalf("dump: %q %v", d.ID, err)
	}
	for _, k := range d.Keys {
		if k.Key == ProjectCopyKey(b.project) {
			t.Error("the dump holds the copy")
		}
	}
	if len(d.Keys) != 2 {
		t.Errorf("%d keys dumped, want 2", len(d.Keys))
	}
	b.r.Del(ctx, ProjectCopyKey(b.project))
	beforeQuietScript = func() { b.r.Set(ctx, ProjectCopyKey(b.project), copyB, 0) }
	defer func() { beforeQuietScript = nil }()
	if n, left, err := DeleteProjectIfQuiet(ctx, OnRedis(b.r), b.project); n != 3 || len(left) != 0 || err != nil {
		t.Fatalf("delete: %d %q %v", n, left, err)
	}
}
