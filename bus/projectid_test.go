package bus

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/broker"
	"github.com/redis/go-redis/v9"
)

// project-lifecycle §2.1: {p}:project-id names the project. The dispatcher
// claims it once, under its lease; nothing replaces it.

const (
	idA = "0123456789abcdef0123456789abcdef"
	idB = "fedcba9876543210fedcba9876543210"
)

func lease(t *testing.T, b *Bus, token string) {
	t.Helper()
	if ok, err := b.AcquireDispatch(context.Background(), token, time.Minute); err != nil || !ok {
		t.Fatalf("lease: %v %v", ok, err)
	}
	t.Cleanup(func() { b.r.Del(context.Background(), DispatchKey(b.project), ProjectIDKey(b.project)) })
}

func TestTheProjectIDIsClaimedOnceUnderTheLease(t *testing.T) {
	b := dialTest(t)
	ctx := context.Background()
	if id, err := b.ProjectID(ctx); id != "" || err != nil {
		t.Fatalf("before any claim: %q %v", id, err)
	}
	if id, err := b.ClaimProjectID(ctx, "tok", idA); !errors.Is(err, ErrNotHolder) || id != "" {
		t.Fatalf("claimed without the lease: %q %v", id, err)
	}
	if n, _ := b.r.Exists(ctx, ProjectIDKey(b.project)).Result(); n != 0 {
		t.Fatal("a refused claim wrote the key")
	}
	lease(t, b, "tok")
	if _, err := b.ClaimProjectID(ctx, "tok", "../../other"); err == nil {
		t.Fatal("a proposal of another form was claimed")
	}
	if id, err := b.ClaimProjectID(ctx, "tok", idA); id != idA || err != nil {
		t.Fatalf("claim: %q %v", id, err)
	}
	if id, err := b.ClaimProjectID(ctx, "tok", idB); id != idA || err != nil {
		t.Fatalf("a second claim gives %q %v, want the first id", id, err)
	}
	if id, err := b.ProjectID(ctx); id != idA || err != nil {
		t.Fatalf("read: %q %v", id, err)
	}
	if d, err := b.r.TTL(ctx, ProjectIDKey(b.project)).Result(); err != nil || d >= 0 {
		t.Fatalf("the id expires: %v %v", d, err)
	}
}

// SEC-T11: two claims at once give one id, the same for both.
func TestTwoClaimsAtOnceGiveOneID(t *testing.T) {
	b := dialTest(t)
	lease(t, b, "tok")
	got := make([]string, 2)
	var wg sync.WaitGroup
	for i, id := range []string{idA, idB} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			var err error
			if got[i], err = b.ClaimProjectID(context.Background(), "tok", id); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if stored, _ := b.ProjectID(context.Background()); got[0] != got[1] || got[0] != stored || stored == "" {
		t.Fatalf("claims gave %q and %q, the broker holds %q", got[0], got[1], stored)
	}
}

// SEC-T09: an id of another form is never an id, never replaced, and its
// text is never repeated.
func TestAMalformedProjectIDIsNoIDAndStays(t *testing.T) {
	b := dialTest(t)
	ctx := context.Background()
	lease(t, b, "tok")
	for _, bad := range []string{"../../../etc", "", strings.ToUpper(idA), idA + "0", idA + "\n"} {
		b.r.Set(ctx, ProjectIDKey(b.project), bad, 0)
		if id, err := b.ProjectID(ctx); id != "" || !errors.Is(err, ErrMalformedProjectID) || (bad != "" && strings.Contains(err.Error(), bad)) {
			t.Errorf("%q read as %q %v", bad, id, err)
		}
		if id, err := b.HeldProjectID(ctx, "tok"); id != "" || !errors.Is(err, ErrMalformedProjectID) {
			t.Errorf("%q read under the lease as %q %v", bad, id, err)
		}
		if id, err := b.ClaimProjectID(ctx, "tok", idA); id != "" || !errors.Is(err, ErrMalformedProjectID) {
			t.Errorf("%q claimed as %q %v", bad, id, err)
		}
		if v, _ := b.r.Get(ctx, ProjectIDKey(b.project)).Result(); v != bad {
			t.Errorf("%q was replaced by %q", bad, v)
		}
	}
	b.r.Del(ctx, ProjectIDKey(b.project))
	b.r.RPush(ctx, ProjectIDKey(b.project), "x")
	if id, err := b.ProjectID(ctx); id != "" || err == nil {
		t.Errorf("a list read as %q %v", id, err)
	}
	if id, err := b.ClaimProjectID(ctx, "tok", idA); id != "" || err == nil {
		t.Errorf("a list claimed as %q %v", id, err)
	}
}

// §2.2 step 5: the lease, the id and the entries are read at once: a reader
// that is not the holder, or names another project, gets no entry.
func TestAFencedReadGivesNothingToAnotherHolderOrProject(t *testing.T) {
	b := dialTest(t)
	ctx := context.Background()
	lease(t, b, "tok")
	b.r.Set(ctx, ProjectIDKey(b.project), idA, 0)
	for _, id := range []string{"1-0", "2-0", "3-0"} {
		b.r.XAdd(ctx, &redis.XAddArgs{Stream: StreamKey(b.project, "cmd"), ID: id, Values: []string{"command", "c" + id}})
	}
	es, err := b.HeldStreamAfter(ctx, "tok", idA, "cmd", "1-0", 1)
	if err != nil || len(es) != 1 || es[0].ID != "2-0" || es[0].Fields["command"] != "c2-0" {
		t.Fatalf("the holder's read: %+v %v", es, err)
	}
	if es, err := b.HeldStreamAfter(ctx, "tok", idA, "cmd", "", 10); err != nil || len(es) != 3 {
		t.Fatalf("from the oldest: %+v %v", es, err)
	}
	if _, err := b.HeldStreamAfter(ctx, "tok", idA, "cmd extra", "", 10); err == nil {
		t.Fatal("an invalid kind was read")
	}
	if es, err := b.HeldStreamAfter(ctx, "other", idA, "cmd", "", 10); !errors.Is(err, ErrNotHolder) || es != nil {
		t.Fatalf("another holder read %+v %v", es, err)
	}
	if es, err := b.HeldStreamAfter(ctx, "tok", idB, "cmd", "", 10); !errors.Is(err, ErrOtherProject) || es != nil {
		t.Fatalf("another project read %+v %v", es, err)
	}
	b.r.Del(ctx, ProjectIDKey(b.project))
	if es, err := b.HeldStreamAfter(ctx, "tok", idA, "cmd", "", 10); !errors.Is(err, ErrOtherProject) || es != nil {
		t.Fatalf("a project with no id read %+v %v", es, err)
	}
	b.r.Del(ctx, DispatchKey(b.project))
	if _, err := b.HeldProjectID(ctx, "tok"); !errors.Is(err, ErrNotHolder) {
		t.Fatalf("no lease: %v", err)
	}
}

// §2.3: what every archived stream holds, read at once: its live ids and how
// many the broker removed, whatever removed them.
func TestHeldStreamsGivesTheLiveIDsAndWhatWasRemoved(t *testing.T) {
	b := dialTest(t)
	ctx := context.Background()
	lease(t, b, "tok")
	b.r.Set(ctx, ProjectIDKey(b.project), idA, 0)
	add := func(kind string, ids ...string) {
		for _, id := range ids {
			if err := b.r.XAdd(ctx, &redis.XAddArgs{Stream: StreamKey(b.project, kind), ID: id, Values: []string{"a", "b"}}).Err(); err != nil {
				t.Fatal(err)
			}
		}
	}
	add("cmd", "1-0", "2-0", "3-0", "4-0")
	b.r.XTrimMaxLen(ctx, StreamKey(b.project, "cmd"), 2)
	add("report", "5-0")
	add("status", "6-0", "7-0")
	b.r.XTrimMaxLen(ctx, StreamKey(b.project, "status"), 0)
	got, err := b.HeldStreams(ctx, "tok", idA, []string{"cmd", "report", "status", "notify"})
	if err != nil {
		t.Fatal(err)
	}
	for kind, want := range map[string]HeldStream{"cmd": {IDs: []string{"3-0", "4-0"}, Removed: 2, Last: "4-0"}, "report": {IDs: []string{"5-0"}, Last: "5-0"},
		"status": {Removed: 2, Last: "7-0"}, "notify": {}} {
		if h, ok := got[kind]; !ok || !slices.Equal(h.IDs, want.IDs) || h.Removed != want.Removed || h.Last != want.Last {
			t.Errorf("%s: %+v, want %+v", kind, h, want)
		}
	}
	if _, err := b.HeldStreams(ctx, "other", idA, []string{"cmd"}); !errors.Is(err, ErrNotHolder) {
		t.Errorf("another holder: %v", err)
	}
	if _, err := b.HeldStreams(ctx, "tok", idB, []string{"cmd"}); !errors.Is(err, ErrOtherProject) {
		t.Errorf("another project: %v", err)
	}
	if _, err := b.HeldStreams(ctx, "tok", idA, []string{"cmd extra"}); err == nil {
		t.Error("an invalid kind was read")
	}
	b.r.Set(ctx, StreamKey(b.project, "notify"), "no stream", 0)
	t.Cleanup(func() { b.r.Del(ctx, StreamKey(b.project, "notify"), StreamKey(b.project, "report")) })
	if _, err := b.HeldStreams(ctx, "tok", idA, []string{"cmd", "notify"}); err == nil {
		t.Error("a key of another type was read as a stream")
	}
}

// A restore ends the project's streams where the backup read them: another
// project had the name on this broker since. What is written after it, and a
// second restore, of a backup made before the project had its archive, change
// nothing to that end.
func TestARestoredProjectsStreamsEndWhereItsBackupDid(t *testing.T) {
	b := dialTest(t)
	ctx := context.Background()
	t.Cleanup(func() { DeleteProject(ctx, OnRedis(b.r), b.project) })
	kinds := []string{"cmd", "report", "notify"}
	add := func(kind, id string) {
		if err := b.r.XAdd(ctx, &redis.XAddArgs{Stream: StreamKey(b.project, kind), ID: id, Values: []string{"a", "b"}}).Err(); err != nil {
			t.Fatal(err)
		}
	}
	saved := func() []DumpedKey {
		d, err := DumpProject(ctx, OnRedis(b.r), b.project)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := DeleteProject(ctx, OnRedis(b.r), b.project); err != nil {
			t.Fatal(err)
		}
		return d.Keys
	}
	ends := func(when string) {
		t.Helper()
		lease(t, b, "tok")
		defer b.ReleaseDispatch(ctx, "tok")
		got, err := b.HeldStreams(ctx, "tok", idA, kinds)
		if err != nil {
			t.Fatal(err)
		}
		if got["cmd"].Last != "4-0" || got["report"].Last != "5-0" || got["notify"].Last != "" {
			t.Errorf("%s: %+v", when, got)
		}
	}
	add("cmd", "3-0")
	add("cmd", "4-0")
	b.r.XTrimMaxLen(ctx, StreamKey(b.project, "cmd"), 0)
	add("report", "5-0")
	b.r.Set(ctx, ProjectIDKey(b.project), idA, 0)
	keys := saved()
	for _, when := range []string{"restored", "restored again"} {
		if n, id, err := RestoreProject(ctx, OnRedis(b.r), b.project, keys, nil, ""); err != nil || n != len(keys) || id != idA {
			t.Fatalf("%s: %d keys of %d, id %q, %v", when, n, len(keys), id, err)
		}
		ends(when)
		add("cmd", "*")
		add("report", "*")
		add("notify", "*")
		ends(when + ", then written")
		keys = saved()
	}
}

// §2.3: a server that does not count the entries added cannot be asked how
// many it removed: an error, never 0 removed.
func TestAStreamWithNoEntriesAddedIsAnError(t *testing.T) {
	one := []broker.Entry{{ID: "1-0"}}
	for name, c := range map[string]struct {
		tail    broker.Found
		live    []broker.Entry
		removed int64 // -1: an error
	}{
		"an entry, none added": {broker.Found{LastID: "1-0"}, one, -1}, "emptied, none added": {broker.Found{LastID: "1-0"}, nil, -1},
		"fewer added than there are": {broker.Found{LastID: "2-0", Added: 1}, []broker.Entry{{ID: "1-0"}, {ID: "2-0"}}, -1},
		"no stream":                  {}, "one made empty": {broker.Found{LastID: "0-0"}, nil, 0}, "counted": {broker.Found{LastID: "4-0", Added: 4}, one, 3},
	} {
		h, err := heldStream(c.tail, c.live)
		if (err != nil) != (c.removed < 0) || err == nil && h.Removed != c.removed || err != nil && !strings.Contains(err.Error(), "entries-added") {
			t.Errorf("%s: %+v %v", name, h, err)
		}
	}
}

// §2.6: only the dispatcher's user writes the id; it is a record, so a
// restored project is the same project; a reset keeps it.
func TestWhoMayWriteTheProjectID(t *testing.T) {
	pattern := "~*:project-id"
	for role, want := range map[string]bool{ACLDispatcher: true, ACLMaster: false, ACLAgent: false, ACLObserver: false, ACLPing: false} {
		if got := slices.Contains(ACLRules(role), pattern); got != want {
			t.Errorf("%s writes project-id: %v, want %v", role, got, want)
		}
	}
	for _, r := range ACLRules(ACLConcierge) {
		if strings.Contains(r, "project-id") {
			t.Errorf("the concierge has %s", r)
		}
	}
	if keyKinds["project-id"] != KeyRecord {
		t.Error("project-id is not a record")
	}
	if !slices.Contains(SurvivesReset, "project-id") || slices.Contains(ResetKinds, "project-id") {
		t.Error("a reset does not name project-id as kept")
	}
}

// Where a restored project's streams ended is a restore's to say, admin's: an
// agent or a dispatcher that dropped it would show another project's words.
func TestNobodyButARestoreWritesTheRestoredMark(t *testing.T) {
	for _, role := range []string{ACLDispatcher, ACLMaster, ACLAgent, ACLConcierge, ACLObserver, ACLPing} {
		for _, r := range ACLRules(role) {
			if strings.HasPrefix(r, "~") && (r == "~*" || strings.HasSuffix(r, ":restored")) {
				t.Errorf("%s has %s", role, r)
			}
		}
	}
	if c, _ := ClassOf("demo", RestoredKey("demo")); c != KeyRecord {
		t.Errorf("the mark is %s: another restore would lose it", c)
	}
}

// A deleted project's old dispatcher may leave only its id: that is no
// project to come back to.
func TestTheProjectIDAloneIsNoProject(t *testing.T) {
	b := dialTest(t)
	ctx := context.Background()
	b.r.Set(ctx, ProjectIDKey(b.project), idA, 0)
	t.Cleanup(func() { b.r.Del(ctx, ProjectIDKey(b.project)) })
	if has, err := b.HasKeysBesidesDispatch(ctx); has || err != nil {
		t.Errorf("project-id counts as a project's key: %v %v", has, err)
	}
	names, err := ProjectNames(ctx, OnRedis(b.r))
	if err != nil || slices.Contains(names, b.project) {
		t.Errorf("project-id alone lists the project: %v", err)
	}
}

// §2.6: an id claimed between the delete's scan and its script goes with the
// project: it never passes to the next one.
func TestADeleteTakesAnIDClaimedAfterItsScan(t *testing.T) {
	c, p, ctx := quietWorld(t)
	b, _ := Open(OnRedis(c), p)
	beforeQuietScript = func() {
		if ok, err := b.AcquireDispatch(ctx, "tok", time.Minute); err != nil || !ok {
			t.Fatalf("lease: %v %v", ok, err)
		}
		if _, err := b.ClaimProjectID(ctx, "tok", idA); err != nil {
			t.Fatal(err)
		}
		if err := b.ReleaseDispatch(ctx, "tok"); err != nil {
			t.Fatal(err)
		}
	}
	if _, left, err := DeleteProjectIfQuiet(ctx, OnRedis(c), p); err != nil || len(left) != 0 {
		t.Fatalf("left %v %v", left, err)
	}
	if id, err := b.ProjectID(ctx); id != "" || err != nil {
		t.Fatalf("the deleted project's id stays: %q %v", id, err)
	}
}
