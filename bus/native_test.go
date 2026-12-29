package bus

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/broker"
	"github.com/netbja/agent-bus-monitor/broker/sqlitebroker"
)

func nativeStore(t *testing.T, first ...broker.Write) *sqlitebroker.Store {
	t.Helper()
	path := filepath.Join(t.TempDir(), "demo.db")
	if err := sqlitebroker.Create(path, "demo", first...); err != nil {
		t.Fatal(err)
	}
	k, err := sqlitebroker.Open(path, "demo")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { k.Close() })
	return k
}

// What an earlier restore said of the journals holds after another one, and only
// the last one is this one.
func TestPrepareRestoredTwice(t *testing.T) {
	ctx := context.Background()
	k := nativeStore(t, broker.Append("cmd", broker.AppendOptions{Keep: broker.KeepAll}, broker.F("a", "1")))
	b, err := OpenNative(k, "demo", "here")
	if err != nil {
		t.Fatal(err)
	}
	first, err := PrepareRestored(ctx, k, "demo", false)
	if err != nil || first.ID != "" || !slices.Equal(first.Kept, []string{"demo:cmd"}) {
		t.Fatalf("%+v %v", first, err)
	}
	mark := func() map[string]string {
		s, err := k.Get(ctx, broker.All("restored"))
		if err != nil {
			t.Fatal(err)
		}
		return s.Found[0].Fields
	}
	was := mark()
	if _, err := k.Apply(ctx, broker.Change{Writes: []broker.Write{broker.Append("cmd", broker.AppendOptions{Keep: broker.KeepAll}, broker.F("a", "2"))}}); err != nil {
		t.Fatal(err)
	}
	second, err := PrepareRestored(ctx, k, "demo", false)
	if err != nil {
		t.Fatal(err)
	}
	if is := mark(); was["demo:cmd"] == "" || is["demo:cmd"] != was["demo:cmd"] || is["at"] != was["at"] {
		t.Errorf("%v, then %v", was, is)
	}
	for restore, want := range map[string]bool{first.Restore: false, second.Restore: true} {
		if got, err := b.RestoredBy(ctx, restore); err != nil || got != want {
			t.Errorf("%s: %v %v", restore, got, err)
		}
	}
}

func TestPrepareRestoredRefusesAnID(t *testing.T) {
	good := nativeStore(t, broker.Set("project-id", broker.T(strings.Repeat("a", 32)), time.Hour))
	if c, err := PrepareRestored(context.Background(), good, "demo", true); !errors.Is(err, ErrMalformedProjectID) || c.ID != "" {
		t.Errorf("one that expires: %+v %v", c, err)
	}
	k := nativeStore(t, broker.Set("project-id", broker.T("../.."), 0))
	if _, err := PrepareRestored(context.Background(), k, "demo", false); !errors.Is(err, ErrMalformedProjectID) {
		t.Error(err)
	}
	if id, err := NativeID(context.Background(), k); id != "" || err != nil {
		t.Errorf("%q %v", id, err)
	}
}

// gone answers as the broker does for a project it has not.
type gone struct{ broker.Broker }

func (gone) Get(context.Context, ...broker.Read) (broker.Snapshot, error) {
	return broker.Snapshot{}, broker.ErrNoProject
}
func (gone) List(context.Context, string) ([]broker.Record, error) { return nil, broker.ErrNoProject }

// A project that is not there is an empty one, and a rule that still speaks Redis
// says so rather than answer for another broker.
func TestOpenNative(t *testing.T) {
	ctx := context.Background()
	b, err := OpenNative(gone{}, "demo", "/run/broker.sock")
	if err != nil {
		t.Fatal(err)
	}
	if l, err := b.Life(ctx); err != nil || l != (Life{}) {
		t.Errorf("%+v %v", l, err)
	}
	if held, err := b.LeaseHeld(ctx); err != nil || held != "" {
		t.Errorf("%q %v", held, err)
	}
	if as, err := b.Agents(ctx); err != nil || len(as) != 0 {
		t.Errorf("%v %v", as, err)
	}
	if any, err := b.HasKeysBesidesDispatch(ctx); err != nil || any {
		t.Errorf("%v %v", any, err)
	}
	if _, err := b.Persistence(ctx); err == nil || !strings.Contains(err.Error(), "still needs Redis") {
		t.Errorf("%v", err)
	}
	if b.Address() != "/run/broker.sock" {
		t.Error(b.Address())
	}
	if _, err := OpenNative(gone{}, "../x", ""); err == nil {
		t.Error("a name that is none")
	}

	k := nativeStore(t, broker.Set("conductor", broker.T("tok"), 0), broker.Put("agents", broker.T("coder"), broker.T(`{"pid":7}`)))
	if b, err = OpenNative(k, "demo", ""); err != nil {
		t.Fatal(err)
	}
	if held, err := b.LeaseHeld(ctx); err != nil || held != "demo:conductor" {
		t.Errorf("%q %v", held, err)
	}
	if as, err := b.Agents(ctx); err != nil || as["coder"].PID != 7 {
		t.Errorf("%v %v", as, err)
	}
	if any, err := b.HasKeysBesidesDispatch(ctx); err != nil || !any {
		t.Errorf("%v %v", any, err)
	}
}

// With what runs, a restore still leaves what expires and the copy's name: an old
// lease would keep the services out, and two copies would share a name.
func TestPrepareRestoredWithRuntime(t *testing.T) {
	ctx := context.Background()
	k := nativeStore(t, broker.Set("dispatch", broker.T("tok"), time.Hour), broker.Set("project-copy", broker.T("c"), 0),
		broker.Set("pause", broker.T("x"), 0))
	c, err := PrepareRestored(ctx, k, "demo", true)
	if err != nil || !slices.Equal(c.Kept, []string{"demo:pause"}) {
		t.Fatalf("%+v %v", c, err)
	}
	s, err := k.Get(ctx, broker.Value("dispatch"), broker.Value("project-copy"), broker.Value("pause"))
	if err != nil || s.Found[0].Exists || s.Found[1].Exists || !s.Found[2].Exists {
		t.Errorf("%+v %v", s.Found, err)
	}
}

func (gone) Read(context.Context, broker.ReadRequest) ([]broker.Entry, error) {
	return nil, broker.ErrNoProject
}

// The live tail of a project that is not there ends and says so: an empty answer
// at once, where it waits for one, would have it ask again without a pause.
func TestTailOfAnAbsentNativeProject(t *testing.T) {
	b, err := OpenNative(gone{}, "demo", "")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := b.Tail(ctx, "$", []string{"cmd"}, func(Event) { t.Error("an entry") }); !errors.Is(err, broker.ErrNoProject) {
		t.Errorf("%v", err)
	}
	if es, _, err := b.Recent(ctx, []string{"cmd"}, 5); err != nil || len(es) != 0 { // no wait: an empty one
		t.Errorf("%v %v", es, err)
	}
}
