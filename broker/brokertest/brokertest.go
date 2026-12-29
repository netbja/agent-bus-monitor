// Package brokertest is what every broker.Broker must do, whatever its engine:
// one suite, run on Redis (broker/redisbroker) and on the native broker. A case
// that holds for one engine alone stays in that engine's own tests.
package brokertest

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	. "github.com/netbja/agent-bus-monitor/broker"
)

// Engine is an empty project on the engine under test, with what the tests do
// behind the eight operations, for want of an operation that does it.
type Engine interface {
	Broker
	Project() string
	// OpenReader makes a journal's reader, at its start.
	OpenReader(t *testing.T, journal Key, reader string)
	// Pending is what reader was handed and has not acknowledged, oldest first.
	Pending(t *testing.T, journal Key, reader string) []Pending
	// RemoveEntries takes entries out of a journal, pending or not.
	RemoveEntries(t *testing.T, journal Key, ids ...string)
	// AppendAt adds an entry under an id of the test's choice, the journal's first.
	AppendAt(t *testing.T, journal Key, id string, fields map[string]string)
	// Left is the time to k's expiry, 0 when it has none.
	Left(t *testing.T, k Key) time.Duration
}

// Pending is one entry handed out and not acknowledged.
type Pending struct {
	ID, Consumer string
	Attempt      int64
}

// Run runs the suite. open makes a project of its own for each case, and removes
// it at the end of its test.
func Run(t *testing.T, open func(t *testing.T) Engine) {
	for _, c := range []struct {
		name string
		run  func(*testing.T, Engine)
	}{
		{"Hello", testHello},
		{"Get", testGet},
		{"ApplyGuards", testApplyGuards},
		{"UnchangedSeesEveryChangeOfAJournal", testUnchangedSeesEveryChangeOfAJournal},
		{"Entries", testEntries},
		{"SpanAndTail", testSpanAndTail},
		{"TailOfALoss", testTailOfALoss},
		{"Readers", testReaders},
		{"Empty", testEmpty},
		{"RemoveEntry", testRemoveEntry},
		{"ReaderIs", testReaderIs},
		{"ReaderWrites", testReaderWrites},
		{"NamesAre", testNamesAre},
		{"TimesOfTheChange", testTimesOfTheChange},
		{"Chain", testChain},
		{"Retentions", testRetentions},
		{"NotAfterHoldsAtItsOwnMillisecond", testNotAfterHoldsAtItsOwnMillisecond},
		{"ApplyWrites", testApplyWrites},
		{"ApplyRefusedWritesNothing", testApplyRefusedWritesNothing},
		{"Read", testRead},
		{"TakeAndAck", testTakeAndAck},
		{"AckOfWhatIsNotPending", testAckOfWhatIsNotPending},
		{"TakeWantsItsLeaseLongEnough", testTakeWantsItsLeaseLongEnough},
		{"Expiry", testExpiry},
		{"ExpireIfNone", testExpireIfNone},
		{"SetsAndLists", testSetsAndLists},
		{"DatedSets", testDatedSets},
		{"UnchangedSeesEveryChangeOfAList", testUnchangedSeesEveryChangeOfAList},
		{"OtherTypes", testOtherTypes},
		{"TextIsKept", testTextIsKept},
		{"IDsGrow", testIDsGrow},
		{"AClockThatWentBack", testAClockThatWentBack},
		{"OneWinner", testOneWinner},
		{"ACapHolds", testACapHolds},
		{"RetryLosesNothing", testRetryLosesNothing},
		{"ReadersAreApart", testReadersAreApart},
		{"TakeWaits", testTakeWaits},
		{"AckIsWhole", testAckIsWhole},
		{"UnknownGuard", testUnknownGuard},
		{"Cancelled", testCancelled},
		{"List", testList},
		{"Export", testExport},
		{"NamesAreNotErrors", testNamesAreNotErrors},
	} {
		t.Run(c.name, func(t *testing.T) { c.run(t, open(t)) })
	}
}

var ctx = context.Background()

func apply(t *testing.T, b Engine, c Change) Applied {
	t.Helper()
	done, err := b.Apply(ctx, c)
	if err != nil {
		t.Fatal(err)
	}
	return done
}

func get(t *testing.T, b Engine, reads ...Read) Snapshot {
	t.Helper()
	s, err := b.Get(ctx, reads...)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// journal is every entry of k.
func journal(t *testing.T, b Engine, k Key) []Entry {
	t.Helper()
	es, err := b.Read(ctx, ReadRequest{Range: &Range{Journal: k}})
	if err != nil {
		t.Fatal(err)
	}
	return es
}

var keep = AppendOptions{Keep: KeepActivity}

// seed is one record of each type.
func seed(t *testing.T, b Engine) {
	t.Helper()
	apply(t, b, Change{Writes: []Write{
		Set("lease", T("tok"), time.Minute), Set("plain", T("v"), 0),
		Put("m", T("f"), T("v")), Put("m", T("n"), T("7")), Put("m", T("word"), T("abc")),
		Append("j", keep, F("a", "1")),
	}})
}

var takeCmd = TakeRequest{Journal: "cmd", Reader: "coder", Consumer: "c1", Lease: ValueIs("lease", "tok")}

// pendingOne is journal cmd with one entry pending with coder, lease held.
func pendingOne(t *testing.T, b Engine, lease time.Duration) string {
	t.Helper()
	id := apply(t, b, Change{Writes: []Write{Set("lease", T("tok"), lease), Append("cmd", keep, F("command", "go"))}}).Results[1]
	b.OpenReader(t, "cmd", "coder")
	if first, err := b.Take(ctx, takeCmd); err != nil || first == nil || first.ID != id {
		t.Fatalf("%+v %v", first, err)
	}
	return id
}

func testHello(t *testing.T, b Engine) {
	h, err := b.Hello(ctx)
	if err != nil || h.Protocol != Protocol || h.Project != b.Project() || time.Since(h.Time).Abs() > time.Minute {
		t.Fatalf("%+v %v", h, err)
	}
}

func testGet(t *testing.T, b Engine) {
	seed(t, b)
	s := get(t, b, Value("plain"), Value("none"), Fields("m", "f", "zz"), All("m"), All("none"), Tail("j"), Tail("none"))
	if time.Since(s.Time).Abs() > time.Minute {
		t.Fatalf("time %v", s.Time)
	}
	f := s.Found
	if !f[0].Exists || f[0].Value != "v" || f[1].Exists {
		t.Fatalf("values %+v %+v", f[0], f[1])
	}
	if !reflect.DeepEqual(f[2].Fields, map[string]string{"f": "v"}) || len(f[3].Fields) != 3 || f[3].Rev == "" {
		t.Fatalf("maps %+v %+v", f[2], f[3])
	}
	if len(f[4].Fields) != 0 || f[4].Rev != "" || f[6].Last != nil || f[6].Rev != "" {
		t.Fatalf("absent %+v %+v", f[4], f[6])
	}
	if f[5].Last == nil || f[5].Last.Fields["a"] != "1" || f[5].Last.Journal != "j" {
		t.Fatalf("tail %+v", f[5])
	}
	if one := get(t, b, All("m")); !reflect.DeepEqual(one.Found[0], f[3]) {
		t.Fatalf("alone %+v, with others %+v", one.Found[0], f[3])
	}
	for _, r := range []Read{Value("m"), All("plain"), Tail("m")} {
		if _, err := b.Get(ctx, r); !errors.Is(err, ErrWrongType) {
			t.Errorf("%+v: %v, want ErrWrongType", r, err)
		}
		if _, err := b.Get(ctx, Value("plain"), r); !errors.Is(err, ErrWrongType) {
			t.Errorf("%+v beside another: %v, want ErrWrongType", r, err)
		}
	}
	if _, err := b.Get(ctx, Value("a b")); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
}

// Every guard, holding and not, ReadOnly and not; a change it refuses writes nothing, and says
// which guard it was.
func testApplyGuards(t *testing.T, b Engine) {
	seed(t, b)
	s := get(t, b, All("m"), Tail("j"), All("none"), Tail("none"), Value("plain"), Value("none"))
	m, j := s.Found[0].Rev, s.Found[1].Rev
	for i, c := range []struct {
		g  Guard
		ok bool
	}{
		{ValueIs("lease", "tok"), true}, {ValueIs("lease", "other"), false}, {ValueIs("none", ""), false},
		{ValueIsFor("lease", "tok", 30*time.Second), true}, {ValueIsFor("lease", "tok", 2*time.Minute), false},
		{Absent("none"), true}, {Absent("m"), false}, {Present("m"), true}, {Present("none"), false},
		{NoExpiry("plain"), true}, {NoExpiry("m"), true}, {NoExpiry("none"), true}, {NoExpiry("lease"), false},
		{ValueWas("plain", s.Found[4]), true}, {ValueWas("plain", s.Found[5]), false}, {ValueWas("none", s.Found[5]), true}, {ValueWas("none", s.Found[4]), false},
		{FieldIs("m", "f", "v"), true}, {FieldIs("m", "f", "w"), false}, {FieldIs("m", "zz", ""), false}, {FieldIs("none", "f", "v"), false},
		{FieldAbsent("m", "zz"), true}, {FieldAbsent("none", "f"), true}, {FieldAbsent("m", "f"), false},
		{FieldPresent("m", "f"), true}, {FieldPresent("m", "zz"), false},
		{FieldWas("m", "f", map[string]string{"f": "v"}), true}, {FieldWas("m", "f", nil), false}, {FieldWas("m", "zz", nil), true},
		{Unchanged("m", m), true}, {Unchanged("m", "x"), false}, {Unchanged("none", s.Found[2].Rev), true}, {Unchanged("none", s.Found[3].Rev), true}, {Unchanged("m", s.Found[2].Rev), false}, {Unchanged("m", ""), false},
		{Unchanged("j", j), true}, {Unchanged("j", ""), false},
		{EntryPresent("j", s.Found[1].Last.ID), true}, {EntryPresent("j", "1-1"), false}, {EntryPresent("none", "1-1"), false},
		{ReaderIs("j", "coder", ""), true}, {ReaderIs("none", "coder", ""), true}, {ReaderIs("j", "coder", "0-0 0"), false},
		{NotAfter(time.Now().Add(time.Minute)), true}, {NotAfter(time.Now().Add(-time.Minute)), false},
	} {
		for _, g := range []Guard{c.g, c.g.Reading()} {
			f := fmt.Sprintf("w%d %v", i, g.ReadOnly)
			_, err := b.Apply(ctx, Change{Guards: []Guard{Present("m"), g}, Writes: []Write{Put("out", T(f), T("x"))}})
			if c.ok && err != nil {
				t.Errorf("%+v: %v", g, err)
			}
			var conflict *Conflict
			if !c.ok && (!errors.Is(err, ErrConflict) || !errors.As(err, &conflict) || conflict.Guard != 1) {
				t.Errorf("%+v: %v, want a conflict on guard 1", g, err)
			}
			if _, wrote := get(t, b, All("out")).Found[0].Fields[f]; wrote != c.ok {
				t.Errorf("%+v: wrote %v", g, wrote)
			}
		}
	}
}

// A set holds a member once, a list its items in order; each goes with its last one.
func testSetsAndLists(t *testing.T, b Engine) {
	apply(t, b, Change{Writes: []Write{AddMember("s", "7"), AddMember("s", "7:person"), AddMember("s", "7"), RemoveMember("s", "never"), RemoveMember("none", "7"),
		Push("l", T("a")), Push("l", Join(T("at "), Now())), Push("l", T("b")), Push("l", T("a")), RemoveItem("l", "never"), RemoveItem("none", "a")}})
	s := get(t, b, Members("s"), Items("l"), Members("none"), Items("none"))
	if m := s.Found[0].Members; !reflect.DeepEqual(m, map[string]bool{"7": true, "7:person": true}) {
		t.Fatalf("members %v", m)
	}
	if l := s.Found[1]; len(l.Items) != 4 || l.Items[0] != "a" || !strings.HasPrefix(l.Items[1], "at 1") || l.Items[2] != "b" || l.Items[3] != "a" || l.Rev == "" {
		t.Fatalf("items %+v", l)
	}
	if len(s.Found[2].Members) != 0 || len(s.Found[3].Items) != 0 || s.Found[3].Rev != "" {
		t.Fatalf("absent %+v", s.Found[2:])
	}
	if recs, err := b.List(ctx, ""); err != nil || !reflect.DeepEqual(recs, []Record{{Key: "l", Type: TypeList}, {Key: "s", Type: TypeSet}}) {
		t.Fatalf("%v %v", recs, err)
	}
	members := s.Found[0].Members
	for _, c := range []struct {
		g  Guard
		ok bool
	}{
		{HasMember("s", "7"), true}, {HasMember("s", "8"), false}, {HasMember("none", "7"), false},
		{NotMember("s", "8"), true}, {NotMember("s", "7"), false}, {NotMember("none", "7"), true},
		{MemberWas("s", "7", members), true}, {MemberWas("s", "8", members), true}, {MemberWas("s", "7", nil), false}, {MemberWas("s", "8", map[string]bool{"8": true}), false},
	} {
		if _, err := b.Apply(ctx, Change{Guards: []Guard{c.g}}); c.ok && err != nil || !c.ok && !errors.Is(err, ErrConflict) {
			t.Errorf("%+v: %v", c.g, err)
		}
	}
	apply(t, b, Change{Writes: []Write{RemoveMember("s", "7"), RemoveItem("l", "a")}})
	if s := get(t, b, Members("s"), Items("l")); !reflect.DeepEqual(s.Found[0].Members, map[string]bool{"7:person": true}) || len(s.Found[1].Items) != 2 || s.Found[1].Items[1] != "b" {
		t.Fatalf("%+v", s.Found)
	}
	apply(t, b, Change{Writes: []Write{RemoveMember("s", "7:person"), RemoveItem("l", s.Found[1].Items[1]), RemoveItem("l", "b")}})
	apply(t, b, Change{Guards: []Guard{Absent("s"), Absent("l")}, Writes: []Write{Push("l", T("new")), AddMember("s", "new"), Drop("s")}})
	if s := get(t, b, Members("s"), Items("l")); len(s.Found[0].Members) != 0 || !slices.Equal(s.Found[1].Items, []string{"new"}) {
		t.Fatalf("made again: %+v", s.Found)
	}
}

// A dated set keeps a member's first time, and goes with its last one.
func testDatedSets(t *testing.T, b Engine) {
	apply(t, b, Change{Guards: []Guard{NotMember("d", "a")}, Writes: []Write{RemoveOlder("d", time.Hour), AddDated("d", "a"), AddDated("d", "b")}})
	if recs, err := b.List(ctx, ""); err != nil || !reflect.DeepEqual(recs, []Record{{Key: "d", Type: TypeDated}}) {
		t.Fatalf("%v %v", recs, err)
	}
	for _, c := range []struct {
		g  Guard
		ok bool
	}{{HasMember("d", "a"), true}, {HasMember("d", "c"), false}, {NotMember("d", "c"), true}, {NotMember("d", "a"), false}} {
		for _, g := range []Guard{c.g, c.g.Reading()} {
			if _, err := b.Apply(ctx, Change{Guards: []Guard{g}}); c.ok && err != nil || !c.ok && !errors.Is(err, ErrConflict) {
				t.Errorf("%+v: %v", g, err)
			}
		}
	}
	time.Sleep(60 * time.Millisecond)
	apply(t, b, Change{Writes: []Write{AddDated("d", "a"), AddDated("d", "c"), RemoveOlder("d", time.Hour)}})
	apply(t, b, Change{Guards: []Guard{HasMember("d", "a"), HasMember("d", "b"), HasMember("d", "c")}})
	// The change's own additions are of its time: only the first two are older.
	apply(t, b, Change{Writes: []Write{AddDated("d", "a"), AddDated("d", "e"), RemoveMember("none", "x"), RemoveOlder("d", 50*time.Millisecond)}})
	apply(t, b, Change{Guards: []Guard{NotMember("d", "a"), NotMember("d", "b"), HasMember("d", "e")}})
	time.Sleep(5 * time.Millisecond)
	apply(t, b, Change{Writes: []Write{RemoveOlder("d", time.Millisecond)}})
	apply(t, b, Change{Guards: []Guard{Absent("d")}})
}

// A list's state is its items and their order.
func testUnchangedSeesEveryChangeOfAList(t *testing.T, b Engine) {
	for _, c := range []struct {
		name   string
		change []Write
	}{
		{"nothing", nil},
		{"made", []Write{Push("l", T("a")), Push("l", T("bc")), Push("l", T("d"))}},
		{"nothing, of three", nil},
		{"an item more", []Write{Push("l", T("e"))}},
		{"an item less", []Write{RemoveItem("l", "a")}},
		{"another order", []Write{RemoveItem("l", "bc"), Push("l", T("bc"))}},
		{"cut elsewhere", []Write{Drop("l"), Push("l", T("d")), Push("l", T("eb")), Push("l", T("c"))}},
		{"nothing, after a removal of none", []Write{RemoveItem("l", "a")}},
		{"dropped", []Write{Drop("l")}},
	} {
		rev := get(t, b, Items("l")).Found[0].Rev
		apply(t, b, Change{Writes: c.change})
		_, err := b.Apply(ctx, Change{Guards: []Guard{Unchanged("l", rev)}})
		if same := strings.HasPrefix(c.name, "nothing"); same && err != nil || !same && !errors.Is(err, ErrConflict) {
			t.Errorf("%s: %v", c.name, err)
		}
	}
}

// A set or a list where another type is, or the other way round, is refused for
// what it is, and nothing is written.
func testOtherTypes(t *testing.T, b Engine) {
	seed(t, b)
	apply(t, b, Change{Writes: []Write{AddMember("s", "x"), Push("l", T("x")), AddDated("d", "x")}})
	for _, r := range []Read{Members("m"), Members("l"), Items("j"), Items("s"), All("s"), Value("l"), Members("d"), All("d"), Span("m"), Reader("m", "coder"), Reader("s", "coder"), Tail("m")} {
		if _, err := b.Get(ctx, r); !errors.Is(err, ErrWrongType) {
			t.Errorf("%+v: %v", r, err)
		}
	}
	for _, g := range []Guard{HasMember("m", "f"), NotMember("l", "x"), FieldIs("s", "x", ""), Unchanged("s", ""), Unchanged("d", ""), FieldIs("d", "x", ""), ReaderIs("m", "coder", "")} {
		if _, err := b.Apply(ctx, Change{Guards: []Guard{g}}); !errors.Is(err, ErrWrongType) {
			t.Errorf("%+v: %v", g, err)
		}
	}
	for _, w := range []Write{AddMember("m", "x"), RemoveMember("l", "x"), Push("s", T("x")), RemoveItem("m", "x"), Put("s", T("f"), T("v")), Append("l", keep, F("a", "b")), AddDated("s", "x"), AddDated("m", "x"), RemoveOlder("s", time.Hour), AddMember("d", "x"), RemoveMember("d", "x"), Put("d", T("f"), T("v"))} {
		if _, err := b.Apply(ctx, Change{Writes: []Write{Put("out", T("f"), T("v")), w}}); !errors.Is(err, ErrWrongType) {
			t.Errorf("%+v: %v", w, err)
		}
	}
	// A type made in the same change counts too, and a removal makes none.
	for _, two := range [][]Write{{Push("out", T("x")), AddMember("out", "x")}, {AddMember("out", "x"), Push("out", T("x"))}, {AddDated("out", "x"), AddMember("out", "x")}} {
		if _, err := b.Apply(ctx, Change{Writes: two}); !errors.Is(err, ErrWrongType) {
			t.Error(err)
		}
	}
	if _, err := b.Apply(ctx, Change{Guards: []Guard{Absent("out")}}); err != nil {
		t.Errorf("something was written: %v", err)
	}
	apply(t, b, Change{Writes: []Write{RemoveMember("out", "x"), RemoveItem("out", "x"), RemoveOlder("out", time.Hour), Put("out", T("f"), T("v"))}})
}

// A journal's state is its last id, its length and the entries ever added: the
// last id alone would miss an earlier entry's removal. Go and the script name it
// alike.
func testUnchangedSeesEveryChangeOfAJournal(t *testing.T, b Engine) {
	var ids []string
	add := func() {
		ids = append(ids, apply(t, b, Change{Writes: []Write{Append("j", AppendOptions{Keep: KeepAll}, F("a", "1"))}}).Results[0])
	}
	for range 6 {
		add()
	}
	for _, c := range []struct {
		name   string
		change func()
	}{
		{"nothing", func() {}},
		{"an entry more", add},
		{"an earlier entry removed", func() { b.RemoveEntries(t, "j", ids[2]) }},
		{"the last entry removed", func() { b.RemoveEntries(t, "j", ids[len(ids)-1]) }},
		{"one added, one removed", func() { add(); b.RemoveEntries(t, "j", ids[1]) }},
		{"emptied", func() { b.RemoveEntries(t, "j", ids...) }},
		{"nothing, of an empty one", func() {}},
		{"dropped", func() { apply(t, b, Change{Writes: []Write{Drop("j")}}) }},
	} {
		rev := get(t, b, Tail("j")).Found[0].Rev
		c.change()
		_, err := b.Apply(ctx, Change{Guards: []Guard{Unchanged("j", rev)}, Writes: []Write{Put("out", T("f"), T(c.name))}})
		if same := strings.HasPrefix(c.name, "nothing"); same && err != nil || !same && !errors.Is(err, ErrConflict) {
			t.Errorf("%s: %v", c.name, err)
		}
	}
	if f := get(t, b, Tail("j")).Found[0]; f.Rev != "" || f.Last != nil {
		t.Fatalf("dropped: %+v", f)
	}
}

// Entries are found by id, those that left the journal are not; an entry
// removed after the read refuses the change that needs it.
func testEntries(t *testing.T, b Engine) {
	done := apply(t, b, Change{Writes: []Write{Append("j", keep, F("a", "1")), Append("j", keep, F("a", "2"))}})
	first, second := done.Results[0], done.Results[1]
	s := get(t, b, Entries("j", second, "1-1", first), Entries("none", first), Value("none"))
	if e := s.Found[0].Entries; len(e) != 2 || e[first].Fields["a"] != "1" || e[second].Fields["a"] != "2" || e[first].Journal != "j" {
		t.Fatalf("%+v", e)
	}
	if len(s.Found[1].Entries) != 0 {
		t.Fatalf("%+v", s.Found[1])
	}
	b.RemoveEntries(t, "j", first)
	if _, err := b.Apply(ctx, Change{Guards: []Guard{EntryPresent("j", first)}, Writes: []Write{Set("out", T("x"), 0)}}); !errors.Is(err, ErrConflict) {
		t.Fatalf("%v, want a conflict", err)
	}
	if _, err := b.Get(ctx, Entries("j")); !errors.Is(err, ErrInvalid) {
		t.Fatalf("no id: %v", err)
	}
}

// An entry removed is gone alone, its id never given again, and its reader is told
// the id. One not there, or of no journal, is no change; another type is refused.
func testRemoveEntry(t *testing.T, b Engine) {
	var added []string
	for i := range 3 {
		added = append(added, apply(t, b, Change{Writes: []Write{Append("j", keep, F("a", strconv.Itoa(i)))}}).Results[0])
	}
	b.OpenReader(t, "j", "r")
	apply(t, b, Change{Writes: []Write{Set("lease", T("me"), 0)}})
	req := TakeRequest{Journal: "j", Reader: "r", Consumer: "c", Lease: ValueIs("lease", "me")}
	if got, err := b.Take(ctx, req); err != nil || got == nil {
		t.Fatal(got, err)
	}
	rev := get(t, b, Tail("j")).Found[0].Rev
	apply(t, b, Change{Writes: []Write{RemoveEntry("j", "1-1"), RemoveEntry("j", "9223372036854775807-9223372036854775807"), RemoveEntry("none", added[0])}})
	apply(t, b, Change{Guards: []Guard{Unchanged("j", rev), Absent("none")}, Writes: []Write{RemoveEntry("j", added[0]), RemoveEntry("j", added[0])}})
	if got := ids(journal(t, b, "j")); !slices.Equal(got, added[1:]) {
		t.Fatalf("left %v of %v", got, added)
	}
	if got, err := b.Take(ctx, req); err != nil || got == nil || got.ID != added[0] || got.Fields != nil {
		t.Fatalf("taken again: %+v %v", got, err)
	}
	if _, err := b.Apply(ctx, Change{Guards: []Guard{Unchanged("j", rev)}, Writes: []Write{Drop("j")}}); !errors.Is(err, ErrConflict) {
		t.Fatalf("%v, want a conflict", err)
	}
	apply(t, b, Change{Writes: []Write{RemoveEntry("j", added[1]), RemoveEntry("j", added[2])}})
	if f := get(t, b, Tail("j")).Found[0]; f.LastID != added[2] || f.Added != 3 || f.Last != nil {
		t.Fatalf("emptied: %+v", f)
	}
	apply(t, b, Change{Writes: []Write{Put("m", T("f"), T("v"))}})
	if _, err := b.Apply(ctx, Change{Writes: []Write{RemoveEntry("m", added[0])}}); !errors.Is(err, ErrWrongType) {
		t.Fatalf("of a map: %v", err)
	}
}

// A reader is made where asked, once; moved, it keeps what it was handed; settled,
// it has that entry no more; dropped, it is gone with all of it. The writes on one
// that is not there do nothing, and none of them changes the journal.
func testReaderWrites(t *testing.T, b Engine) {
	write := func(w ...Write) { t.Helper(); apply(t, b, Change{Writes: w}) }
	is := func(what, cursor string, pending ...string) {
		t.Helper()
		f := get(t, b, Reader("j", "r")).Found[0]
		if f.Cursor != cursor || !slices.Equal(f.Pending, pending) {
			t.Fatalf("%s: at %q with %v, want %q with %v", what, f.Cursor, f.Pending, cursor, pending)
		}
	}
	write(MoveReader("j", "r", "5-5"), DropReader("j", "r"), Settle("j", "r", "5-5"))
	if recs, err := b.List(ctx, ""); err != nil || len(recs) != 0 {
		t.Fatalf("a write on no journal made one: %v %v", recs, err)
	}
	write(OpenReader("j", "r", "5-5"))
	is("on no journal", "5-5")
	write(Append("j", keep, F("a", "0")), Append("j", keep, F("a", "1")), Append("j", keep, F("a", "2")), Set("lease", T("me"), 0))
	var ids []string
	for _, e := range journal(t, b, "j") {
		ids = append(ids, e.ID)
	}
	write(OpenReader("j", "r", ids[2]), OpenReader("j", "late", ids[1]))
	is("opened again", "5-5")
	take := func(reader string) string {
		t.Helper()
		got, err := b.Take(ctx, TakeRequest{Journal: "j", Reader: reader, Consumer: "c", Lease: ValueIs("lease", "me")})
		if err != nil {
			t.Fatal(err)
		}
		if got == nil {
			return ""
		}
		return got.ID
	}
	if got := take("late"); got != ids[2] {
		t.Fatalf("one placed after %s was handed %s", ids[1], got)
	}
	take("r")
	is("handed one", ids[0], ids[0])
	rev, at := get(t, b, Tail("j")).Found[0].Rev, get(t, b, Reader("j", "r")).Found[0].Rev
	write(MoveReader("j", "r", ids[1]), MoveReader("j", "none", ids[1]), Settle("j", "none", ids[0]), Settle("j", "r", ids[1]), DropReader("j", "none"))
	is("moved", ids[1], ids[0])
	if f := get(t, b, Reader("j", "late")).Found[0]; f.Cursor != ids[2] || !slices.Equal(f.Pending, ids[2:]) {
		t.Fatalf("another one moved with it: %+v", f)
	}
	if _, err := b.Apply(ctx, Change{Guards: []Guard{ReaderIs("j", "r", at)}}); !errors.Is(err, ErrConflict) {
		t.Fatalf("moved, still as it was: %v", err)
	}
	write(Settle("j", "r", ids[0]), Settle("j", "r", ids[0]))
	is("settled", ids[1])
	if got := take("r"); got != ids[2] {
		t.Fatalf("moved past %s, handed %s", ids[1], got)
	}
	write(DropReader("j", "r"))
	is("dropped", "")
	if f := get(t, b, Reader("j", "late")).Found[0]; f.Cursor != ids[2] || !slices.Equal(f.Pending, ids[2:]) {
		t.Fatalf("another one dropped or settled with it: %+v", f)
	}
	write(OpenReader("j", "r", "0-0"))
	is("made again", "0-0")
	apply(t, b, Change{Guards: []Guard{Unchanged("j", rev), ReaderIs("j", "late", get(t, b, Reader("j", "late")).Found[0].Rev)}})
	write(Put("m", T("f"), T("v")))
	for _, w := range []Write{OpenReader("m", "r", "0-0"), MoveReader("m", "r", "0-0"), DropReader("m", "r"), Settle("m", "r", "0-0")} {
		if _, err := b.Apply(ctx, Change{Writes: []Write{Put("out", T("f"), T("v")), w}}); !errors.Is(err, ErrWrongType) || len(get(t, b, All("out")).Found[0].Fields) != 0 {
			t.Fatalf("%s of a map: %v", w.Kind, err)
		}
	}
}

// NamesAre holds while the keys under its prefix are those listed, whatever their
// records say.
func testNamesAre(t *testing.T, b Engine) {
	list := func() []Record {
		recs, err := b.List(ctx, "gate:")
		if err != nil {
			t.Fatal(err)
		}
		return recs
	}
	none := list()
	apply(t, b, Change{Guards: []Guard{NamesAre("gate:", none)}, Writes: []Write{Put("gate:a", T("f"), T("1")), Put("gate:b", T("f"), T("1")), Put("gates", T("f"), T("1"))}})
	two := list()
	if len(two) != 2 {
		t.Fatal(two)
	}
	holds := func(recs []Record) bool {
		t.Helper()
		_, err := b.Apply(ctx, Change{Guards: []Guard{NamesAre("gate:", recs)}})
		if err != nil && !errors.Is(err, ErrConflict) {
			t.Fatal(err)
		}
		return err == nil
	}
	apply(t, b, Change{Writes: []Write{Put("gate:a", T("f"), T("2")), Put("other", T("f"), T("1"))}})
	if !holds(two) || holds(none) || holds(two[:1]) {
		t.Fatal("two there: want them, and not fewer")
	}
	apply(t, b, Change{Writes: []Write{Drop("gate:b"), Put("gate:c", T("f"), T("1"))}})
	if holds(two) || !holds(list()) {
		t.Fatal("one replaced by another")
	}
	apply(t, b, Change{Writes: []Write{Drop("gate:c")}})
	if holds(two) {
		t.Fatal("one gone")
	}
	apply(t, b, Change{Writes: []Write{Drop("gate:a")}})
	if holds(two) || !holds(none) {
		t.Fatal("all gone")
	}
}

// Later and Seconds are the time of the change, the one Applied gives.
// A journal whole, and its count of entries ever added, which no removal lowers.
func testSpanAndTail(t *testing.T, b Engine) {
	var added []string
	for i := range 5 {
		added = append(added, apply(t, b, Change{Writes: []Write{Append("j", AppendOptions{Keep: KeepAll}, F("a", strconv.Itoa(i)))}}).Results[0])
	}
	b.RemoveEntries(t, "j", added[1], added[4])
	s := get(t, b, Span("j"), Tail("j"), Span("none"), Tail("none"))
	if es := s.Found[0].Span; !slices.Equal(ids(es), []string{added[0], added[2], added[3]}) || es[1].Fields["a"] != "2" || es[1].Journal != "j" {
		t.Errorf("%+v", es)
	}
	if f := s.Found[1]; f.LastID != added[4] || f.Added != 5 || f.Last == nil || f.Last.ID != added[3] {
		t.Errorf("%+v", f)
	}
	if !reflect.DeepEqual(s.Found[2:], []Found{{}, {}}) {
		t.Errorf("no journal: %+v", s.Found[2:])
	}
	b.RemoveEntries(t, "j", added...)
	if f := get(t, b, Tail("j")).Found[0]; f.LastID != added[4] || f.Added != 5 || f.Last != nil {
		t.Errorf("emptied: %+v", f)
	}
}

// A journal says what it holds and what it lost: how many entries, the oldest, and
// the highest one removed by its id, which neither a retention nor Empty is.
func testTailOfALoss(t *testing.T, b Engine) {
	is := func(what string, length, added int64, first, removed string) {
		t.Helper()
		if f := get(t, b, Tail("j")).Found[0]; f.Length != length || f.Added != added || f.FirstID != first || f.Removed != removed {
			t.Fatalf("%s: %+v", what, f)
		}
	}
	var ids []string
	add := func(o AppendOptions) {
		ids = append(ids, apply(t, b, Change{Writes: []Write{Append("j", o, F("a", "b"))}}).Results[0])
	}
	for range 5 {
		add(AppendOptions{Keep: KeepAll})
	}
	is("whole", 5, 5, ids[0], "0-0")
	apply(t, b, Change{Writes: []Write{RemoveEntry("j", ids[3])}})
	is("one removed", 4, 5, ids[0], ids[3])
	apply(t, b, Change{Writes: []Write{RemoveEntry("j", ids[0]), RemoveEntry("j", "9223372036854775807-0")}})
	is("an older one, and one never there", 3, 5, ids[1], ids[3])
	time.Sleep(20 * time.Millisecond)
	add(AppendOptions{Keep: KeepFor, For: 10 * time.Millisecond})
	is("kept for a time", 1, 6, ids[5], ids[3])
	apply(t, b, Change{Writes: []Write{Empty("j")}})
	is("emptied", 0, 6, "", ids[3])
	add(AppendOptions{Keep: KeepAll})
	is("added since", 1, 7, ids[6], ids[3])
}

// Where every reader is: its cursor, how many entries it has not acknowledged and
// how many it was never handed.
func testReaders(t *testing.T, b Engine) {
	if s := get(t, b, Readers("cmd")); !reflect.DeepEqual(s.Found[0], Found{}) {
		t.Errorf("no journal: %+v", s.Found[0])
	}
	first := pendingOne(t, b, time.Minute) // coder's
	if s := get(t, b, Readers("cmd")); !reflect.DeepEqual(s.Found[0].Readers, []ReaderAt{{Name: "coder", Cursor: first, Pending: 1}}) {
		t.Errorf("one: %+v", s.Found[0])
	}
	b.OpenReader(t, "cmd", "archi")
	apply(t, b, Change{Writes: []Write{Append("cmd", keep, F("command", "go")), Append("cmd", keep, F("command", "on"))}})
	want := []ReaderAt{{Name: "archi", Cursor: "0-0", Ahead: 3}, {Name: "coder", Cursor: first, Pending: 1, Ahead: 2}}
	if s := get(t, b, Readers("cmd"), Tail("cmd")); !reflect.DeepEqual(s.Found[0], Found{Readers: want}) || s.Found[1].Length != 3 {
		t.Errorf("two: %+v", s.Found)
	}
	apply(t, b, Change{Writes: []Write{Append("other", keep, F("a", "b")), Put("m", T("f"), T("v"))}})
	if s := get(t, b, Readers("other")); !reflect.DeepEqual(s.Found[0], Found{}) {
		t.Errorf("no reader: %+v", s.Found[0])
	}
	if _, err := b.Get(ctx, Readers("m")); !errors.Is(err, ErrWrongType) {
		t.Errorf("of a map: %v", err)
	}
}

// A journal emptied is one still: its last id, its count, its readers and what they
// have pending stay.
func testEmpty(t *testing.T, b Engine) {
	first := pendingOne(t, b, time.Minute)
	last := apply(t, b, Change{Writes: []Write{Append("cmd", keep, F("command", "go"))}}).Results[0]
	rev := get(t, b, Tail("cmd")).Found[0].Rev
	if got := apply(t, b, Change{Writes: []Write{Empty("cmd"), Empty("cmd"), Empty("none")}}).Results; !slices.Equal(got, []string{"2", "0", "0"}) {
		t.Fatalf("took %v", got)
	}
	s := get(t, b, Tail("cmd"), Reader("cmd", "coder"), Span("cmd"))
	if f := s.Found[0]; f.LastID != last || f.Added != 2 || f.Last != nil || f.Rev == rev || len(s.Found[2].Span) != 0 {
		t.Errorf("%+v", s.Found)
	}
	if f := s.Found[1]; f.Cursor != first || !slices.Equal(f.Pending, []string{first}) {
		t.Errorf("its reader: %+v", f)
	}
	if got, err := b.Take(ctx, takeCmd); err != nil || got == nil || got.ID != first || got.Fields != nil {
		t.Errorf("taken again: %+v %v", got, err)
	}
	rev = get(t, b, Tail("cmd")).Found[0].Rev
	apply(t, b, Change{Writes: []Write{Empty("cmd")}}) // it was empty: no change
	apply(t, b, Change{Guards: []Guard{Unchanged("cmd", rev), Absent("none")}, Writes: []Write{Put("m", T("f"), T("v"))}})
	if _, err := b.Apply(ctx, Change{Writes: []Write{Append("j", keep, F("a", "b")), Empty("m")}}); !errors.Is(err, ErrWrongType) {
		t.Fatalf("of a map: %v", err)
	}
	if es := journal(t, b, "j"); len(es) != 0 {
		t.Errorf("a change refused wrote %v", es)
	}
}

// A reader's state is where it is and what it has not acknowledged: every hand-out
// and every ack changes it, another reader's do not.
func testReaderIs(t *testing.T, b Engine) {
	if f := get(t, b, Reader("cmd", "coder")).Found[0]; !reflect.DeepEqual(f, Found{}) {
		t.Errorf("no journal: %+v", f)
	}
	first := pendingOne(t, b, time.Minute)
	b.OpenReader(t, "cmd", "master")
	second := apply(t, b, Change{Writes: []Write{Append("cmd", keep, F("command", "go"))}}).Results[0]
	take := func(reader string) func() {
		return func() {
			req := takeCmd
			req.Reader = reader
			if _, err := b.Take(ctx, req); err != nil {
				t.Fatal(err)
			}
		}
	}
	ack := func(id string) func() {
		return func() {
			if err := b.Ack(ctx, AckRequest{Journal: "cmd", Reader: "coder", ID: id}); err != nil {
				t.Fatal(err)
			}
		}
	}
	for _, c := range []struct {
		name    string
		change  func()
		same    bool
		cursor  string
		pending []string
	}{
		{"nothing", func() {}, true, first, []string{first}},
		{"another reader's hand-out", take("master"), true, first, []string{first}},
		{"a pending one handed out again", take("coder"), true, first, []string{first}},
		{"an entry removed", func() { b.RemoveEntries(t, "cmd", first) }, true, first, []string{first}},
		{"an ack", ack(first), false, first, nil},
		{"a hand-out", take("coder"), false, second, []string{second}},
		{"the last ack", ack(second), false, second, nil},
	} {
		rev := get(t, b, Reader("cmd", "coder")).Found[0].Rev
		c.change()
		if _, err := b.Apply(ctx, Change{Guards: []Guard{ReaderIs("cmd", "coder", rev)}}); c.same && err != nil || !c.same && !errors.Is(err, ErrConflict) {
			t.Errorf("%s: %v", c.name, err)
		}
		if f := get(t, b, Reader("cmd", "coder")).Found[0]; f.Cursor != c.cursor || !slices.Equal(f.Pending, c.pending) {
			t.Errorf("%s: %+v", c.name, f)
		}
	}
	// As far, and as many pending, but another one: the cursor went back and both
	// entries were handed out again.
	third := apply(t, b, Change{Writes: []Write{Append("cmd", keep, F("command", "go"))}}).Results[0]
	move := func(id string) { apply(t, b, Change{Writes: []Write{MoveReader("cmd", "coder", id)}}) }
	take("coder")()
	was := get(t, b, Reader("cmd", "coder")).Found[0]
	move(first)
	take("coder")() // third again, pending still
	ack(third)()
	take("coder")()
	move(third)
	now := get(t, b, Reader("cmd", "coder")).Found[0]
	if was.Cursor != third || now.Cursor != third || !slices.Equal(was.Pending, []string{third}) || !slices.Equal(now.Pending, []string{second}) {
		t.Fatalf("was %+v, now %+v", was, now)
	}
	if _, err := b.Apply(ctx, Change{Guards: []Guard{ReaderIs("cmd", "coder", was.Rev)}}); !errors.Is(err, ErrConflict) {
		t.Errorf("another one pending: %v", err)
	}
	if _, err := b.Apply(ctx, Change{Guards: []Guard{ReaderIs("cmd", "coder", now.Rev)}}); err != nil {
		t.Errorf("as it is now: %v", err)
	}
	if s := get(t, b, Reader("cmd", "nobody"), Reader("cmd", "master")); !reflect.DeepEqual(s.Found[0], Found{}) || s.Found[1].Cursor != first {
		t.Errorf("%+v", s.Found)
	}
	if _, err := b.Get(ctx, Read{Key: "cmd", What: ReadReader}); !errors.Is(err, ErrInvalid) {
		t.Errorf("no name: %v", err)
	}
}

func testTimesOfTheChange(t *testing.T, b Engine) {
	done := apply(t, b, Change{Writes: []Write{Put("m", T("now"), Now()), Put("m", T("later"), Later(90*time.Second)), Put("m", T("sec"), Seconds())}})
	at := done.Time.UnixMilli()
	want := map[string]string{"now": strconv.FormatInt(at, 10), "later": strconv.FormatInt(at+90000, 10), "sec": strconv.FormatInt(at/1000, 10)}
	if got := get(t, b, All("m")).Found[0].Fields; !reflect.DeepEqual(got, want) {
		t.Fatalf("%v, want %v", got, want)
	}
}

// A chained append links to the entry before it; one that cannot be written is
// left out, and the change it goes with stands.
func testChain(t *testing.T, b Engine) {
	opts := AppendOptions{Keep: KeepFor, For: time.Hour, Chain: true}
	line := func() Write { return Append("trail", opts, F("action", "a"), Pair{Name: "note", Value: T("x\ny")}) }
	for range 3 {
		if done := apply(t, b, Change{Writes: []Write{line()}}); done.Results[0] == "" {
			t.Fatal("no link")
		}
	}
	links, err := b.Read(ctx, ReadRequest{Range: &Range{Journal: "trail"}})
	if err != nil || len(links) != 3 {
		t.Fatalf("%v %v", links, err)
	}
	prev := ""
	for i, l := range links {
		sum := sha1.Sum([]byte(strings.Join([]string{prev, l.Fields["at"], "a", "x\ny"}, "\n")))
		if want := hex.EncodeToString(sum[:]); l.Fields["prev"] != prev || l.Fields["hash"] != want {
			t.Fatalf("link %d: %v, want prev %q hash %q", i, l.Fields, prev, want)
		}
		prev = l.Fields["hash"]
	}
	apply(t, b, Change{Writes: []Write{Set("broken", T("no journal"), 0)}})
	done := apply(t, b, Change{Writes: []Write{Append("broken", opts, F("action", "a")), Put("out", T("f"), T("v"))}})
	if done.Results[0] != "" || get(t, b, All("out")).Found[0].Fields["f"] != "v" {
		t.Fatalf("%+v", done)
	}
}

// KeepFor drops what is older than its age; KeepActivity, KeepEvents and
// KeepReadings keep about their numbers, KeepLast the one given, the newest; KeepAll
// keeps all.
func testRetentions(t *testing.T, b Engine) {
	b.AppendAt(t, "aged", "1000-0", map[string]string{"a": "old"})
	for range 2 {
		apply(t, b, Change{Writes: []Write{Append("aged", AppendOptions{Keep: KeepFor, For: time.Hour}, F("a", "new"))}})
	}
	if left := journal(t, b, "aged"); len(left) != 2 || left[0].Fields["a"] != "new" {
		t.Fatalf("%v", left)
	}
	for _, c := range []struct {
		keep  Retention
		about int
		last  int64
	}{{KeepActivity, 1000, 0}, {KeepEvents, 10000, 0}, {KeepReadings, 2000, 0}, {KeepLast, 700, 700}} {
		k := Key("kept:" + string(c.keep))
		for range c.about/100 + 5 {
			writes := slices.Repeat([]Write{Append(k, AppendOptions{Keep: KeepAll}, F("a", "1"))}, 100)
			apply(t, b, Change{Writes: writes})
		}
		if n := len(journal(t, b, k)); n != c.about+500 {
			t.Fatalf("%d entries under KeepAll, want %d", n, c.about+500)
		}
		last := apply(t, b, Change{Writes: []Write{Append(k, AppendOptions{Keep: c.keep, Last: c.last}, F("a", "2"))}}).Results[0]
		got := journal(t, b, k)
		if n := len(got); n < c.about || n > c.about+200 || got[n-1].ID != last {
			t.Errorf("%s: %d entries kept, want about %d, the last one %s", c.keep, n, c.about, last)
		}
	}
	// The largest number there is keeps all, and what goes with it is written.
	for i := range 2 {
		apply(t, b, Change{Writes: []Write{Put("m", T("f"), T(strconv.Itoa(i))), Append("most", AppendOptions{Keep: KeepLast, Last: math.MaxInt64}, F("a", "1"))}})
	}
	if n := len(journal(t, b, "most")); n != 2 || get(t, b, All("m")).Found[0].Fields["f"] != "1" {
		t.Fatalf("%d entries under the largest number", n)
	}
}

// NotAfter holds at its own millisecond and no later: "before t" is t less one.
func testNotAfterHoldsAtItsOwnMillisecond(t *testing.T, b Engine) {
	held, refused := false, false
	for end := time.Now().Add(20 * time.Second); !(held && refused); {
		if time.Now().After(end) {
			t.Fatalf("never met the edge: held at it %v, refused just after it %v", held, refused)
		}
		limit := get(t, b, Value("none")).Time.Truncate(time.Millisecond)
		done, err := b.Apply(ctx, Change{Guards: []Guard{NotAfter(limit)}})
		switch {
		case err == nil && done.Time.Equal(limit):
			held = true
		case err == nil && done.Time.After(limit):
			t.Fatalf("held at %v, after %v", done.Time, limit)
		case errors.Is(err, ErrConflict):
			if now := get(t, b, Value("none")).Time; !now.After(limit) {
				t.Fatalf("refused at %v, not after %v", now, limit)
			}
			refused = true
		case err != nil:
			t.Fatal(err)
		}
	}
}

func testApplyWrites(t *testing.T, b Engine) {
	seed(t, b)
	done := apply(t, b, Change{Writes: []Write{
		Add("m", "n", 5), Add("fresh", "n", -2),
		Append("j", keep, F("a", "2"), Pair{Name: "at", Value: Now()}, Pair{Name: "n", Value: Ref(0)}),
		Put("m", Join(T("id:"), Ref(2)), Join(Ref(0), T("|"), Now())),
		Remove("m", "word"), Remove("m", "never"),
		Set("lease", T("next"), time.Hour), Expire("fresh", time.Hour), Drop("plain"), Drop("never"),
		Drop("retyped"), Put("retyped", T("f"), T("v")),
	}})
	if done.Results[0] != "12" || done.Results[1] != "-2" || done.Results[3] != "" || time.Since(done.Time).Abs() > time.Minute {
		t.Fatalf("%+v", done)
	}
	id, now := done.Results[2], strconv.FormatInt(done.Time.UnixMilli(), 10)
	s := get(t, b, All("m"), Tail("j"), Value("lease"), Value("plain"), All("fresh"))
	if want := map[string]string{"f": "v", "n": "12", "id:" + id: "12|" + now}; !reflect.DeepEqual(s.Found[0].Fields, want) {
		t.Fatalf("m %v, want %v", s.Found[0].Fields, want)
	}
	if e := s.Found[1].Last; e.ID != id || !reflect.DeepEqual(e.Fields, map[string]string{"a": "2", "at": now, "n": "12"}) {
		t.Fatalf("j %+v", e)
	}
	if s.Found[2].Value != "next" || s.Found[3].Exists || s.Found[4].Fields["n"] != "-2" {
		t.Fatalf("%+v", s.Found[2:])
	}
	for _, k := range []Key{"lease", "fresh"} {
		if ttl := b.Left(t, k); ttl < 50*time.Minute || ttl > time.Hour {
			t.Errorf("%s expires in %v", k, ttl)
		}
	}
	// A value with no expiry given loses the one it had, as SET does.
	apply(t, b, Change{Writes: []Write{Set("lease", T("x"), 0)}})
	if ttl := b.Left(t, "lease"); ttl != 0 {
		t.Errorf("expires in %v", ttl)
	}
}

// Whatever the last write
// does wrong, the first ones are not there.
func testApplyRefusedWritesNothing(t *testing.T, b Engine) {
	seed(t, b)
	for name, c := range map[string]struct {
		last Write
		want error
	}{
		"put on a value":        {Put("plain", T("f"), T("v")), ErrWrongType},
		"remove on a journal":   {Remove("j", "f"), ErrWrongType},
		"add on a value":        {Add("plain", "f", 1), ErrWrongType},
		"set on a map":          {Set("m", T("v"), 0), ErrWrongType},
		"append on a map":       {Append("m", keep, F("a", "b")), ErrWrongType},
		"append on a made map":  {Append("out", keep, F("a", "b")), ErrWrongType},
		"add on a word":         {Add("m", "word", 1), ErrNotNumber},
		"an unknown retention":  {Append("j", AppendOptions{Keep: "?"}, F("a", "b")), ErrInvalid},
		"an entry too large":    {Append("j", keep, slices.Repeat([]Pair{F("a", "b")}, 1001)...), ErrInvalid},
		"a write no one knows":  {Write{Kind: "?", Key: "m"}, ErrInvalid},
		"a reference to a word": {Put("m", T("f"), Ref(0)), ErrInvalid},
	} {
		before := get(t, b, All("m"), Tail("j"), Value("plain"))
		_, err := b.Apply(ctx, Change{Writes: []Write{Put("out", T("f"), T("v")), Append("j", keep, F("a", "x")), Drop("plain2"), c.last}})
		if !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", name, err, c.want)
		}
		after := get(t, b, All("m"), Tail("j"), Value("plain"))
		if !reflect.DeepEqual(before.Found, after.Found) || len(get(t, b, All("out")).Found[0].Fields) != 0 {
			t.Errorf("%s: something was written", name)
		}
	}
	// A number no engine adds to is refused before the writes, not by them.
	for v, ok := range map[string]bool{"01": false, "007": false, "-0": false, "-01": false, "00": false, "+1": false, " 1": false, "1.0": false, "": false, "-": false,
		"1234567890123456": false, "0": true, "-7": true, "10": true, "123456789012345": true} {
		apply(t, b, Change{Writes: []Write{Put("nums", T("n"), T(v)), Drop("out")}})
		_, err := b.Apply(ctx, Change{Writes: []Write{Put("out", T("f"), T("v")), Add("nums", "n", 1)}})
		if ok && err != nil || !ok && !errors.Is(err, ErrNotNumber) {
			t.Errorf("add to %q: %v", v, err)
		}
		if wrote := len(get(t, b, All("out")).Found[0].Fields) != 0; wrote != ok {
			t.Errorf("add to %q: the write before it done: %v", v, wrote)
		}
	}
	// An Add on a field an earlier Put named by a result: no engine could tell
	// before writing.
	if _, err := b.Apply(ctx, Change{Writes: []Write{Add("fresh", "seq", 1), Put("fresh2", Ref(0), T("bad")), Add("fresh2", "1", 1)}}); !errors.Is(err, ErrInvalid) {
		t.Errorf("an add on a field just put: %v", err)
	}
	// A part no engine knows.
	if _, err := b.Apply(ctx, Change{Writes: []Write{Put("fresh", Text{{Kind: 99, Text: "n"}}, T("bad")), Add("fresh", "n", 1)}}); !errors.Is(err, ErrInvalid) {
		t.Errorf("an unknown part: %v", err)
	}
	if got := get(t, b, All("fresh"), All("fresh2")).Found; len(got[0].Fields)+len(got[1].Fields) != 0 {
		t.Errorf("written %v", got)
	}
	// A guard on a record of another type is an error, not a conflict to retry.
	if _, err := b.Apply(ctx, Change{Guards: []Guard{ValueIs("m", "v")}}); !errors.Is(err, ErrWrongType) || errors.Is(err, ErrConflict) {
		t.Fatal(err)
	}
}

func testRead(t *testing.T, b Engine) {
	var j []string
	for range 5 {
		j = append(j, apply(t, b, Change{Writes: []Write{Append("j", keep, F("a", "1"))}}).Results[0])
	}
	k := apply(t, b, Change{Writes: []Write{Append("k", keep, F("a", "1"))}}).Results[0]
	for name, c := range map[string]struct {
		r    ReadRequest
		want []string
	}{
		"all":            {ReadRequest{After: []From{{Journal: "j"}}}, j},
		"after":          {ReadRequest{After: []From{{Journal: "j", ID: j[1]}}}, j[2:]},
		"after, limited": {ReadRequest{After: []From{{Journal: "j", ID: j[1]}}, Limit: 2}, j[2:4]},
		"two journals":   {ReadRequest{After: []From{{Journal: "j", ID: j[3]}, {Journal: "k"}}}, []string{j[4], k}},
		"nothing new":    {ReadRequest{After: []From{{Journal: "j", ID: j[4]}}}, nil},
		"no journal":     {ReadRequest{After: []From{{Journal: "none"}}}, nil},
		"one entry":      {ReadRequest{Range: &Range{Journal: "j", First: j[2], Last: j[2]}}, j[2:3]},
		"to the end":     {ReadRequest{Range: &Range{Journal: "j", First: j[3]}}, j[3:]},
		"range, limited": {ReadRequest{Range: &Range{Journal: "j"}, Limit: 1}, j[:1]},
		"newest":         {ReadRequest{Newest: "j", Limit: 2}, j[3:]},
	} {
		got, err := b.Read(ctx, c.r)
		if err != nil || !slices.Equal(ids(got), c.want) {
			t.Errorf("%s: %v %v, want %v", name, ids(got), err, c.want)
		}
	}
	for _, r := range []ReadRequest{{}, {Newest: "j"}, {Newest: "j", Limit: 1, Wait: time.Second}, {Newest: "j", Limit: 1, Range: &Range{Journal: "j"}}} {
		if _, err := b.Read(ctx, r); !errors.Is(err, ErrInvalid) {
			t.Errorf("%+v: %v", r, err)
		}
	}
	// A wait ends with nothing after its time, or with the entry that came.
	start := time.Now()
	if got, err := b.Read(ctx, ReadRequest{After: []From{{Journal: "j", ID: j[4]}}, Wait: 50 * time.Millisecond}); err != nil || got != nil || time.Since(start) < 40*time.Millisecond {
		t.Fatalf("%v %v after %v", got, err, time.Since(start))
	}
	go func() {
		time.Sleep(30 * time.Millisecond)
		b.Apply(ctx, Change{Writes: []Write{Append("j", keep, F("a", "late"))}})
	}()
	if got, err := b.Read(ctx, ReadRequest{After: []From{{Journal: "j", ID: j[4]}}, Wait: 5 * time.Second}); err != nil || len(got) != 1 || got[0].Fields["a"] != "late" {
		t.Fatalf("%v %v", got, err)
	}
}

func ids(es []Entry) (out []string) {
	for _, e := range es {
		out = append(out, e.ID)
	}
	return out
}

// An entry taken stays pending until it is acknowledged, is handed out again
// under the lease alone, and is told missing when its body was removed.
func testTakeAndAck(t *testing.T, b Engine) {
	apply(t, b, Change{Writes: []Write{Set("lease", T("tok"), time.Minute)}})
	id := apply(t, b, Change{Writes: []Write{Append("cmd", keep, F("command", "go"), F("target", "coder"))}}).Results[0]
	b.OpenReader(t, "cmd", "coder")
	req := TakeRequest{Journal: "cmd", Reader: "coder", Consumer: "c1", Lease: ValueIs("lease", "tok")}
	first, err := b.Take(ctx, req)
	if err != nil || first == nil || first.ID != id || first.Again || first.Attempt != 1 || first.Fields["command"] != "go" {
		t.Fatalf("%+v %v", first, err)
	}
	req.Consumer = "c2"
	again, err := b.Take(ctx, req)
	if err != nil || again == nil || again.ID != id || !again.Again || again.Attempt != 2 || !reflect.DeepEqual(again.Fields, first.Fields) {
		t.Fatalf("%+v %v", again, err)
	}
	lost := req
	lost.Lease = ValueIs("lease", "other")
	if _, err := b.Take(ctx, lost); !errors.Is(err, ErrConflict) {
		t.Fatalf("a take without the lease: %v", err)
	}
	pending := func() int { return len(b.Pending(t, "cmd", "coder")) }
	ack := AckRequest{Journal: "cmd", Reader: "coder", ID: id, Change: Change{
		Guards: []Guard{ValueIs("lease", "other")}, Writes: []Write{Put("task", T("state"), T("read"))}}}
	if err := b.Ack(ctx, ack); !errors.Is(err, ErrConflict) || pending() != 1 || len(get(t, b, All("task")).Found[0].Fields) != 0 {
		t.Fatalf("an ack without the lease: %v, %d pending", err, pending())
	}
	ack.Change.Guards[0] = ValueIs("lease", "tok")
	if err := b.Ack(ctx, ack); err != nil || pending() != 0 || get(t, b, All("task")).Found[0].Fields["state"] != "read" {
		t.Fatalf("%v, %d pending", err, pending())
	}
	if none, err := b.Take(ctx, req); none != nil || err != nil {
		t.Fatalf("%+v %v", none, err)
	}
	// The body goes while the entry is pending: the id is still handed out.
	id = apply(t, b, Change{Writes: []Write{Append("cmd", keep, F("command", "gone"))}}).Results[0]
	if _, err := b.Take(ctx, req); err != nil {
		t.Fatal(err)
	}
	b.RemoveEntries(t, "cmd", id)
	for range 2 {
		missing, err := b.Take(ctx, req)
		if err != nil || missing == nil || missing.ID != id || missing.Fields != nil || !missing.Again {
			t.Fatalf("%+v %v", missing, err)
		}
	}
	if err := b.Ack(ctx, AckRequest{Journal: "cmd", Reader: "coder", ID: id}); err != nil || pending() != 0 {
		t.Fatalf("%v, %d pending", err, pending())
	}
}

// An ack of an id that is malformed, or not pending with that reader, is
// refused, and writes nothing of its change.
func testAckOfWhatIsNotPending(t *testing.T, b Engine) {
	id := pendingOne(t, b, time.Minute)
	unread := apply(t, b, Change{Writes: []Write{Append("cmd", keep, F("command", "later"))}}).Results[0]
	ms, _, _ := strings.Cut(id, "-")
	ack := func(id string, guards ...Guard) error {
		return b.Ack(ctx, AckRequest{Journal: "cmd", Reader: "coder", ID: id, Change: Change{Guards: guards, Writes: []Write{Put("task", T("state"), T("read"))}}})
	}
	for name, c := range map[string]struct {
		id   string
		want error
	}{
		"a word": {"bad", ErrInvalid}, "half an id": {ms, ErrInvalid}, "an end": {"+", ErrInvalid}, "three parts": {id + "-1", ErrInvalid},
		"a number too large": {"99999999999999999999-0", ErrInvalid}, "a sign": {"-" + ms + "-0", ErrInvalid},
		"never delivered": {unread, ErrNotPending}, "no such entry": {"1-1", ErrNotPending},
	} {
		if err := ack(c.id); !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", name, err, c.want)
		}
	}
	if n := len(b.Pending(t, "cmd", "coder")); n != 1 || len(get(t, b, All("task")).Found[0].Fields) != 0 {
		t.Fatalf("%d pending, task %v", n, get(t, b, All("task")).Found[0].Fields)
	}
	if err := ack(id); err != nil {
		t.Fatal(err)
	}
	apply(t, b, Change{Writes: []Write{Remove("task", "state")}})
	if err := ack(id); !errors.Is(err, ErrNotPending) || errors.Is(err, ErrConflict) || len(get(t, b, All("task")).Found[0].Fields) != 0 {
		t.Fatalf("acknowledged twice: %v", err)
	}
	if err := ack(id, ValueIs("lease", "other")); !errors.Is(err, ErrConflict) {
		t.Fatalf("a guard is told first: %v", err)
	}
}

// A lease guard's time left is checked where the entry is claimed.
func testTakeWantsItsLeaseLongEnough(t *testing.T, b Engine) {
	id := pendingOne(t, b, 10*time.Second)
	req := takeCmd
	req.Consumer, req.Lease = "c2", ValueIsFor("lease", "tok", 30*time.Second)
	if got, err := b.Take(ctx, req); !errors.Is(err, ErrConflict) {
		t.Fatalf("10 s left of the 30 asked: %+v %v", got, err)
	}
	if p := b.Pending(t, "cmd", "coder"); len(p) != 1 || p[0].Consumer != "c1" || p[0].Attempt != 1 {
		t.Fatalf("claimed all the same: %+v", p)
	}
	req.Lease = ValueIsFor("lease", "tok", 5*time.Second)
	for attempt := int64(2); attempt < 4; attempt++ {
		if got, err := b.Take(ctx, req); err != nil || got == nil || got.ID != id || got.Attempt != attempt {
			t.Fatalf("%+v %v, want attempt %d", got, err, attempt)
		}
	}
	if p := b.Pending(t, "cmd", "coder"); len(p) != 1 || p[0].Consumer != "c2" {
		t.Fatalf("not claimed for c2: %+v", p)
	}
}

// A record past its time is absent, for a read, a listing, a guard and a write.
func testExpiry(t *testing.T, b Engine) {
	apply(t, b, Change{Writes: []Write{Set("v", T("x"), 80*time.Millisecond), Put("m", T("f"), T("1")), Expire("m", 80*time.Millisecond), Put("kept", T("f"), T("1"))}})
	apply(t, b, Change{Writes: []Write{Put("m", T("g"), T("2"))}}) // a field more leaves the expiry
	if ttl := b.Left(t, "m"); ttl <= 0 || ttl > 80*time.Millisecond {
		t.Fatalf("m expires in %v", ttl)
	}
	time.Sleep(120 * time.Millisecond)
	if s := get(t, b, Value("v"), All("m")); s.Found[0].Exists || len(s.Found[1].Fields) != 0 || s.Found[1].Rev != "" {
		t.Fatalf("%+v", s.Found)
	}
	if recs, err := b.List(ctx, ""); err != nil || !reflect.DeepEqual(recs, []Record{{Key: "kept", Type: TypeMap}}) {
		t.Fatalf("%v %v", recs, err)
	}
	if _, err := b.Apply(ctx, Change{Guards: []Guard{ValueIs("v", "x")}}); !errors.Is(err, ErrConflict) {
		t.Fatalf("a lease past its time: %v", err)
	}
	// The next record of that name is a new one, of another type if need be, with no expiry.
	apply(t, b, Change{Guards: []Guard{Absent("v"), NoExpiry("v"), ValueWas("v", Found{}), Absent("m"), FieldAbsent("m", "f")}, Writes: []Write{Put("v", T("f"), T("new")), Put("m", T("h"), T("3"))}})
	if s := get(t, b, All("v"), All("m")); s.Found[0].Fields["f"] != "new" || !reflect.DeepEqual(s.Found[1].Fields, map[string]string{"h": "3"}) {
		t.Fatalf("%+v", s.Found)
	}
	if v, m := b.Left(t, "v"), b.Left(t, "m"); v != 0 || m != 0 {
		t.Fatalf("they expire in %v and %v", v, m)
	}
}

// ExpireIfNone sets an expiry once: a later one does not move it.
func testExpireIfNone(t *testing.T, b Engine) {
	for _, c := range []struct {
		w    Write
		most time.Duration
	}{{ExpireIfNone("m", time.Hour), time.Hour}, {ExpireIfNone("m", 2*time.Hour), time.Hour}, {Expire("m", 2*time.Hour), 2 * time.Hour}} {
		apply(t, b, Change{Writes: []Write{Add("m", "n", 1), c.w}})
		if left := b.Left(t, "m"); left <= c.most-time.Minute || left > c.most {
			t.Fatalf("after %s of %v it expires in %v, want %v", c.w.Kind, c.w.Expiry, left, c.most)
		}
	}
	apply(t, b, Change{Writes: []Write{ExpireIfNone("none", time.Hour)}}) // no record, no error
	if len(get(t, b, All("none")).Found[0].Fields) != 0 {
		t.Fatal("it made a record")
	}
}

// Any UTF-8 text comes back as it was written, in a value, a field's name and
// value, and an entry.
func testTextIsKept(t *testing.T, b Engine) {
	for _, s := range []string{"", " ", "a\nb\r\n", `"\\<>&'`, "\x00\x01\x7f", "é 漢 🙂 \u2028\ufeff\ufffd", "{\"a\":[]}", strings.Repeat("x", 1<<20)} {
		apply(t, b, Change{Writes: []Write{Set("v", T(s), 0), Drop("m"), Put("m", T(s), T(s)), Append("j", keep, F("a", s))}})
		f := get(t, b, Value("v"), All("m"), Tail("j")).Found
		v, ok := f[1].Fields[s]
		if f[0].Value != s || !f[0].Exists || !ok || v != s || f[2].Last.Fields["a"] != s {
			t.Errorf("%.20q did not come back", s)
		}
		apply(t, b, Change{Guards: []Guard{ValueIs("v", s), FieldIs("m", s, s)}})
	}
}

// Ids grow within a journal, in one change and from one to the next, and a Read
// after one gives those that follow, in order.
func testIDsGrow(t *testing.T, b Engine) {
	var want []string
	for range 5 {
		want = append(want, apply(t, b, Change{Writes: slices.Repeat([]Write{Append("j", keep, F("a", "1"))}, 12)}).Results...)
	}
	if got := ids(journal(t, b, "j")); !slices.Equal(got, want) {
		t.Fatalf("%v, want %v", got, want)
	}
	for i, id := range want {
		got, err := b.Read(ctx, ReadRequest{After: []From{{Journal: "j", ID: id}}})
		if err != nil || !slices.Equal(ids(got), want[i+1:]) {
			t.Fatalf("after %s: %v %v", id, ids(got), err)
		}
	}
}

// An id never goes back, even when the broker's clock did: here the last entry
// is an hour ahead of it.
func testAClockThatWentBack(t *testing.T, b Engine) {
	ahead := strconv.FormatInt(time.Now().Add(time.Hour).UnixMilli(), 10)
	b.AppendAt(t, "j", ahead+"-5", map[string]string{"a": "1"})
	for _, want := range []string{ahead + "-6", ahead + "-7"} {
		done := apply(t, b, Change{Writes: []Write{Append("j", AppendOptions{Keep: KeepAll}, F("a", "1"))}})
		if got := done.Results[0]; got != want {
			t.Fatalf("%s, want %s", got, want)
		}
		if now := get(t, b, All("m")).Time; done.Time.After(now) || now.Sub(done.Time) > time.Minute {
			t.Fatalf("applied at %v, want the broker's time, %v", done.Time, now)
		}
	}
}

// together calls f n times at once, and waits for all.
func together(n int, f func(i int)) {
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := range n {
		wg.Add(1)
		go func() { defer wg.Done(); <-start; f(i) }()
	}
	close(start)
	wg.Wait()
}

// A hundred callers on one guard: one change is done, whole, the others are told.
func testOneWinner(t *testing.T, b Engine) {
	apply(t, b, Change{Writes: []Write{Put("m", T("owner"), T("none"))}})
	errs := make([]error, 100)
	together(len(errs), func(i int) {
		_, errs[i] = b.Apply(ctx, Change{Guards: []Guard{FieldIs("m", "owner", "none")}, Writes: []Write{Put("m", T("owner"), T(strconv.Itoa(i))), Append("j", keep, F("by", strconv.Itoa(i)))}})
	})
	won := -1
	for i, err := range errs {
		if err == nil && won >= 0 {
			t.Fatalf("%d and %d both won", won, i)
		} else if err == nil {
			won = i
		} else if !errors.Is(err, ErrConflict) {
			t.Fatal(err)
		}
	}
	got := journal(t, b, "j")
	if won < 0 || len(got) != 1 || got[0].Fields["by"] != strconv.Itoa(won) || get(t, b, All("m")).Found[0].Fields["owner"] != strconv.Itoa(won) {
		t.Fatalf("winner %d, entries %v", won, got)
	}
}

// Two writers one below a cap, each with a field of its own: Unchanged lets one by.
func testACapHolds(t *testing.T, b Engine) {
	apply(t, b, Change{Writes: []Write{Put("m", T("a"), T("1"))}})
	rev := get(t, b, All("m")).Found[0].Rev
	errs := make([]error, 2)
	together(2, func(i int) {
		_, errs[i] = b.Apply(ctx, Change{Guards: []Guard{Unchanged("m", rev)}, Writes: []Write{Put("m", T("new"+strconv.Itoa(i)), T("1"))}})
	})
	if (errs[0] == nil) == (errs[1] == nil) || len(get(t, b, All("m")).Found[0].Fields) != 2 {
		t.Fatalf("%v, %v", errs, get(t, b, All("m")).Found[0].Fields)
	}
}

// Read, decide, apply under Retry loses no step, and an Add needs none.
func testRetryLosesNothing(t *testing.T, b Engine) {
	apply(t, b, Change{Writes: []Write{Put("m", T("n"), T("0"))}})
	together(8, func(int) {
		for range 10 {
			if err := Retry(ctx, func() error {
				s, err := b.Get(ctx, All("m"))
				if err != nil {
					return err
				}
				n, _ := strconv.Atoi(s.Found[0].Fields["n"])
				_, err = b.Apply(ctx, Change{Guards: []Guard{Unchanged("m", s.Found[0].Rev)}, Writes: []Write{Put("m", T("n"), T(strconv.Itoa(n+1))), Add("sum", "n", 1)}})
				return err
			}); err != nil {
				t.Error(err)
			}
		}
	})
	if f := get(t, b, All("m"), All("sum")).Found; f[0].Fields["n"] != "80" || f[1].Fields["n"] != "80" {
		t.Fatalf("%v %v, want 80", f[0].Fields, f[1].Fields)
	}
}

// Each reader gets every entry, in order, and acknowledges for itself alone.
func testReadersAreApart(t *testing.T, b Engine) {
	pendingOne(t, b, time.Minute)
	b.OpenReader(t, "cmd", "master")
	for range 3 {
		apply(t, b, Change{Writes: []Write{Append("cmd", keep, F("command", "go"))}})
	}
	want := ids(journal(t, b, "cmd"))
	for _, reader := range []string{"coder", "master"} {
		req := takeCmd
		req.Reader = reader
		var got []string
		for {
			e, err := b.Take(ctx, req)
			if err != nil {
				t.Fatal(err)
			}
			if e == nil {
				break
			}
			got = append(got, e.ID)
			if err := b.Ack(ctx, AckRequest{Journal: "cmd", Reader: reader, ID: e.ID}); err != nil {
				t.Fatal(err)
			}
		}
		if !slices.Equal(got, want) {
			t.Fatalf("%s got %v, want %v", reader, got, want)
		}
	}
	unknown := takeCmd
	unknown.Reader = "nobody"
	if e, err := b.Take(ctx, unknown); err == nil {
		t.Fatalf("a reader never opened got %+v", e)
	}
}

// A Take that waits ends with nothing after its time, or with the entry that
// comes, which one alone of a reader's waiting consumers gets.
func testTakeWaits(t *testing.T, b Engine) {
	apply(t, b, Change{Writes: []Write{Set("lease", T("tok"), time.Minute), Append("cmd", keep, F("command", "old"))}})
	b.OpenReader(t, "cmd", "coder")
	old, err := b.Take(ctx, takeCmd)
	if err != nil || old == nil {
		t.Fatalf("%+v %v", old, err)
	}
	if err := b.Ack(ctx, AckRequest{Journal: "cmd", Reader: "coder", ID: old.ID}); err != nil {
		t.Fatal(err)
	}
	req, start := takeCmd, time.Now()
	req.Wait = 50 * time.Millisecond
	if e, err := b.Take(ctx, req); e != nil || err != nil || time.Since(start) < 40*time.Millisecond {
		t.Fatalf("%+v %v after %v", e, err, time.Since(start))
	}
	var id string
	got := make([]*Taken, 3)
	together(4, func(i int) {
		if i == 3 {
			time.Sleep(50 * time.Millisecond)
			done, err := b.Apply(ctx, Change{Writes: []Write{Append("cmd", keep, F("command", "go"))}})
			if err != nil {
				t.Error(err)
				return
			}
			id = done.Results[0]
			return
		}
		req := takeCmd
		req.Consumer, req.Wait = "c"+strconv.Itoa(i), 500*time.Millisecond
		var err error
		if got[i], err = b.Take(ctx, req); err != nil {
			t.Error(err)
		}
	})
	got = slices.DeleteFunc(got, func(e *Taken) bool { return e == nil })
	if len(got) != 1 || got[0].ID != id || got[0].Attempt != 1 || got[0].Again || got[0].Fields["command"] != "go" {
		t.Fatalf("%+v, want %s once", got, id)
	}
}

// An ack and its writes are one: a write that fails leaves the entry pending.
func testAckIsWhole(t *testing.T, b Engine) {
	id := pendingOne(t, b, time.Minute)
	ack := AckRequest{Journal: "cmd", Reader: "coder", ID: id, Change: Change{Writes: []Write{Put("out", T("f"), T("v")), Put("lease", T("f"), T("v"))}}}
	if err := b.Ack(ctx, ack); !errors.Is(err, ErrWrongType) {
		t.Fatalf("%v, want ErrWrongType", err)
	}
	if p := b.Pending(t, "cmd", "coder"); len(p) != 1 || len(get(t, b, All("out")).Found[0].Fields) != 0 {
		t.Fatalf("pending %v, written %v", p, get(t, b, All("out")).Found[0].Fields)
	}
	// Two acks at once: one is told it came second, and its writes are not done.
	errs := make([]error, 2)
	together(2, func(i int) {
		errs[i] = b.Ack(ctx, AckRequest{Journal: "cmd", Reader: "coder", ID: id, Change: Change{Writes: []Write{Add("out", "n", 1)}}})
	})
	if (errs[0] == nil) == (errs[1] == nil) || !errors.Is(errors.Join(errs...), ErrNotPending) || get(t, b, All("out")).Found[0].Fields["n"] != "1" {
		t.Fatalf("%v, %v", errs, get(t, b, All("out")).Found[0].Fields)
	}
}

// A guard the engine does not know is refused, never skipped: the writes would
// be done unguarded.
func testUnknownGuard(t *testing.T, b Engine) {
	_, err := b.Apply(ctx, Change{Guards: []Guard{{Kind: "?", Key: "m"}}, Writes: []Write{Put("out", T("f"), T("v"))}})
	if !errors.Is(err, ErrInvalid) || len(get(t, b, All("out")).Found[0].Fields) != 0 {
		t.Fatalf("%v, written %v", err, get(t, b, All("out")).Found[0].Fields)
	}
}

// A context ended before the call stops every operation, with its own error.
func testCancelled(t *testing.T, b Engine) {
	id := pendingOne(t, b, time.Minute)
	ack := AckRequest{Journal: "cmd", Reader: "coder", ID: id, Change: Change{Writes: []Write{Put("out", T("f"), T("v"))}}}
	gone, cancel := context.WithCancel(ctx)
	cancel()
	for name, call := range map[string]func() error{
		"hello":  func() error { _, err := b.Hello(gone); return err },
		"get":    func() error { _, err := b.Get(gone, All("m")); return err },
		"list":   func() error { _, err := b.List(gone, ""); return err },
		"read":   func() error { _, err := b.Read(gone, ReadRequest{Newest: "cmd", Limit: 1}); return err },
		"apply":  func() error { _, err := b.Apply(gone, Change{Writes: []Write{Put("out", T("f"), T("v"))}}); return err },
		"take":   func() error { _, err := b.Take(gone, takeCmd); return err },
		"ack":    func() error { return b.Ack(gone, ack) },
		"export": func() error { _, err := b.Export(gone); return err },
	} {
		if err := call(); !errors.Is(err, context.Canceled) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if len(get(t, b, All("out")).Found[0].Fields) != 0 {
		t.Error("an apply or an ack was done all the same")
	}
	if p := b.Pending(t, "cmd", "coder"); len(p) != 1 || p[0].ID != id {
		t.Errorf("pending %v, want %s", p, id)
	}
	// Only its context was wrong with that ack.
	if err := b.Ack(ctx, ack); err != nil || len(b.Pending(t, "cmd", "coder")) != 0 {
		t.Errorf("the same ack, not cancelled: %v", err)
	}
}

// A list is in the order of the keys, and of those its prefix begins.
func testList(t *testing.T, b Engine) {
	seed(t, b)
	apply(t, b, Change{Writes: []Write{Set("plain:2", T("v"), 0)}})
	j, lease, m := Record{Key: "j", Type: TypeJournal}, Record{Key: "lease", Type: TypeValue}, Record{Key: "m", Type: TypeMap}
	plain, plain2 := Record{Key: "plain", Type: TypeValue}, Record{Key: "plain:2", Type: TypeValue}
	for prefix, want := range map[string][]Record{"": {j, lease, m, plain, plain2}, "pl": {plain, plain2}, "plain:": {plain2}, "lain": nil} {
		if got, err := b.List(ctx, prefix); err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("%q: %v %v, want %v", prefix, got, err, want)
		}
	}
	if got, err := b.List(ctx, "*"); !errors.Is(err, ErrInvalid) {
		t.Errorf("an invalid prefix: %v %v", got, err)
	}
}

// An export names every record, its type and whether it expires. What Data
// holds is the engine's own.
func testExport(t *testing.T, b Engine) {
	seed(t, b)
	c, err := b.Export(ctx)
	if err != nil || time.Since(c.Time).Abs() > time.Minute {
		t.Fatalf("at %v: %v", c.Time, err)
	}
	var got []Copied
	for _, rec := range c.Records {
		got = append(got, Copied{Record: rec.Record, Expires: rec.Expires})
	}
	want := []Copied{{Record: Record{Key: "j", Type: TypeJournal}}, {Record: Record{Key: "lease", Type: TypeValue}, Expires: true},
		{Record: Record{Key: "m", Type: TypeMap}}, {Record: Record{Key: "plain", Type: TypeValue}}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("%+v, want %+v", got, want)
	}
}

// An error's kind never comes from a name the caller chose, though the text
// may hold it.
func testNamesAreNotErrors(t *testing.T, b Engine) {
	id := pendingOne(t, b, time.Minute)
	for _, name := range []string{"WRONGTYPE", "NOPERM", "No permissions", "BROKER_INVALID", "BROKER_NOTNUMBER", "BROKER_NOTPENDING", "BROKER_LEASE"} {
		apply(t, b, Change{Writes: []Write{Put("m", T(name), T("abc"))}})
		if _, err := b.Apply(ctx, Change{Writes: []Write{Add("m", name, 1)}}); !errors.Is(err, ErrNotNumber) {
			t.Errorf("add to the field %q: %v, want ErrNotNumber", name, err)
		}
		b.OpenReader(t, "cmd", name)
		if err := b.Ack(ctx, AckRequest{Journal: "cmd", Reader: name, ID: id}); !errors.Is(err, ErrNotPending) {
			t.Errorf("ack by the reader %q: %v, want ErrNotPending", name, err)
		}
	}
}
