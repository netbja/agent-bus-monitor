package broker

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Change is what Apply does: every write if every guard holds, none otherwise.
type Change struct {
	Guards []Guard `json:"guards,omitzero"`
	Writes []Write `json:"writes,omitzero"`
}

// Applied is a Change that was done: its time, and each write's result: an
// Append's entry id, an Add's new number, "" for the others.
type Applied struct {
	Time    time.Time `json:"time,omitzero"`
	Results []string  `json:"results,omitzero"`
}

// Guard is a condition checked in the same step as the writes. Build it with
// the functions below.
type Guard struct {
	Kind  GuardKind     `json:"kind,omitzero"`
	Key   Key           `json:"key,omitzero"`
	Field string        `json:"field,omitzero"`
	Value string        `json:"value,omitzero"`
	Left  time.Duration `json:"left,omitzero"`
	Time  time.Time     `json:"time,omitzero"`
	// ReadOnly: the caller may read Key and perhaps not write it. The guard holds
	// or fails as without it; an engine with rights a record asks for no more
	// than the read.
	ReadOnly bool `json:"readOnly,omitzero"`
}

// Reading is g on a record its caller may only read (ReadOnly).
func (g Guard) Reading() Guard {
	g.ReadOnly = true
	return g
}

// GuardKind is a Guard's condition.
type GuardKind string

const (
	GuardValue     GuardKind = "value"
	GuardAbsent    GuardKind = "absent"
	GuardPresent   GuardKind = "present"
	GuardField     GuardKind = "field"
	GuardNoField   GuardKind = "nofield"
	GuardHasField  GuardKind = "hasfield"
	GuardUnchanged GuardKind = "unchanged"
	GuardNotAfter  GuardKind = "notafter"
	GuardEntry     GuardKind = "entry"
	GuardNoExpiry  GuardKind = "noexpiry"
	GuardMember    GuardKind = "member"
	GuardNoMember  GuardKind = "nomember"
	GuardReader    GuardKind = "reader"
	GuardNames     GuardKind = "names"
)

// ValueIs: the value record k holds v. A lease check is this guard.
func ValueIs(k Key, v string) Guard { return Guard{Kind: GuardValue, Key: k, Value: v} }

// ValueIsFor is ValueIs, with at least left before k expires.
func ValueIsFor(k Key, v string, left time.Duration) Guard {
	return Guard{Kind: GuardValue, Key: k, Value: v, Left: left}
}

// ValueWas: the value record k is as found, read before: the same value, or still
// absent.
func ValueWas(k Key, found Found) Guard {
	if found.Exists {
		return ValueIs(k, found.Value)
	}
	return Absent(k)
}

// Absent: there is no record k.
func Absent(k Key) Guard { return Guard{Kind: GuardAbsent, Key: k} }

// Present: there is a record k.
func Present(k Key) Guard { return Guard{Kind: GuardPresent, Key: k} }

// NoExpiry: the record k, if there is one, does not expire.
func NoExpiry(k Key) Guard { return Guard{Kind: GuardNoExpiry, Key: k} }

// FieldIs: field f of the map k holds v.
func FieldIs(k Key, f, v string) Guard { return Guard{Kind: GuardField, Key: k, Field: f, Value: v} }

// FieldAbsent: the map k has no field f.
func FieldAbsent(k Key, f string) Guard { return Guard{Kind: GuardNoField, Key: k, Field: f} }

// FieldPresent: the map k has a field f.
func FieldPresent(k Key, f string) Guard { return Guard{Kind: GuardHasField, Key: k, Field: f} }

// FieldWas: field f of k is as fields has it, read before: the same value, or
// still absent.
func FieldWas(k Key, f string, fields map[string]string) Guard {
	if v, ok := fields[f]; ok {
		return FieldIs(k, f, v)
	}
	return FieldAbsent(k, f)
}

// Unchanged: the map, journal or list k is as it was when rev was read: nothing
// added, changed, moved or removed.
func Unchanged(k Key, rev Rev) Guard {
	return Guard{Kind: GuardUnchanged, Key: k, Value: string(rev)}
}

// EntryPresent: the journal k still holds the entry id.
func EntryPresent(k Key, id string) Guard { return Guard{Kind: GuardEntry, Key: k, Value: id} }

// HasMember: m is in the set k, dated or not.
func HasMember(k Key, m string) Guard { return Guard{Kind: GuardMember, Key: k, Value: m} }

// NotMember: m is not in the set k, dated or not.
func NotMember(k Key, m string) Guard { return Guard{Kind: GuardNoMember, Key: k, Value: m} }

// MemberWas: m is in the set k, or not, as in members, read before.
func MemberWas(k Key, m string, members map[string]bool) Guard {
	if members[m] {
		return HasMember(k, m)
	}
	return NotMember(k, m)
}

// ReaderIs: the reader of the journal k is as it was when rev was read: nothing
// handed out nor acknowledged, or still not there.
func ReaderIs(k Key, reader string, rev Rev) Guard {
	return Guard{Kind: GuardReader, Key: k, Field: reader, Value: string(rev)}
}

// NamesAre: the records whose key starts with prefix are those of recs, as List
// gave them: none added, none gone.
func NamesAre(prefix Key, recs []Record) Guard {
	names := make([]string, len(recs))
	for i, r := range recs {
		names[i] = string(r.Key)
	}
	return Guard{Kind: GuardNames, Key: prefix, Value: strings.Join(names, "\n")}.Reading()
}

// NotAfter: the broker's time is t or earlier, in whole milliseconds. It holds at
// t itself: "before t" is NotAfter(t-1ms).
func NotAfter(t time.Time) Guard { return Guard{Kind: GuardNotAfter, Time: t} }

// Write is one write of a Change. Build it with the functions below.
type Write struct {
	Kind   WriteKind     `json:"kind,omitzero"`
	Key    Key           `json:"key,omitzero"`
	Field  Text          `json:"field,omitzero"`
	Value  Text          `json:"value,omitzero"`
	N      int64         `json:"n,omitzero"`
	Expiry time.Duration `json:"expiry,omitzero"`
	Append AppendOptions `json:"append,omitzero"`
	Entry  []Pair        `json:"entry,omitzero"`
}

// WriteKind is what a Write does.
type WriteKind string

const (
	WritePut          WriteKind = "put"
	WriteRemove       WriteKind = "remove"
	WriteAdd          WriteKind = "add"
	WriteSet          WriteKind = "set"
	WriteDrop         WriteKind = "drop"
	WriteExpire       WriteKind = "expire"
	WriteExpireIfNone WriteKind = "expireifnone"
	WriteAppend       WriteKind = "append"
	WriteAddMember    WriteKind = "addmember"
	WriteRemoveMember WriteKind = "removemember"
	WritePush         WriteKind = "push"
	WriteRemoveItem   WriteKind = "removeitem"
	WriteAddDated     WriteKind = "adddated"
	WriteRemoveOlder  WriteKind = "removeolder"
	WriteRemoveEntry  WriteKind = "removeentry"
	WriteEmpty        WriteKind = "empty"
	WriteOpenReader   WriteKind = "openreader"
	WriteMoveReader   WriteKind = "movereader"
	WriteDropReader   WriteKind = "dropreader"
	WriteSettle       WriteKind = "settle"
)

// Put sets field f of the map k.
func Put(k Key, f, v Text) Write { return Write{Kind: WritePut, Key: k, Field: f, Value: v} }

// Remove removes field f of the map k; an absent one is no error.
func Remove(k Key, f string) Write { return Write{Kind: WriteRemove, Key: k, Field: T(f)} }

// Add adds n to the whole number in field f of the map k, 0 when absent.
func Add(k Key, f string, n int64) Write { return Write{Kind: WriteAdd, Key: k, Field: T(f), N: n} }

// Set sets the value record k, expiring after expiry when it is not 0.
func Set(k Key, v Text, expiry time.Duration) Write {
	return Write{Kind: WriteSet, Key: k, Value: v, Expiry: expiry}
}

// Drop deletes the record k, whatever it holds; an absent one is no error.
func Drop(k Key) Write { return Write{Kind: WriteDrop, Key: k} }

// Expire makes the record k expire after d.
func Expire(k Key, d time.Duration) Write { return Write{Kind: WriteExpire, Key: k, Expiry: d} }

// ExpireIfNone makes the record k expire after d, unless it has an expiry already.
func ExpireIfNone(k Key, d time.Duration) Write {
	return Write{Kind: WriteExpireIfNone, Key: k, Expiry: d}
}

// Append adds an entry to the journal k.
func Append(k Key, o AppendOptions, entry ...Pair) Write {
	return Write{Kind: WriteAppend, Key: k, Append: o, Entry: entry}
}

// AddMember puts m in the set k; one already there is no error.
func AddMember(k Key, m string) Write { return Write{Kind: WriteAddMember, Key: k, Value: T(m)} }

// RemoveMember takes m out of the set k; an absent one is no error.
func RemoveMember(k Key, m string) Write { return Write{Kind: WriteRemoveMember, Key: k, Value: T(m)} }

// AddDated puts m in the dated set k, at the broker's time; one already there
// keeps its own.
func AddDated(k Key, m string) Write { return Write{Kind: WriteAddDated, Key: k, Value: T(m)} }

// RemoveOlder takes out of the dated set k the members put there age ago or before.
func RemoveOlder(k Key, age time.Duration) Write {
	return Write{Kind: WriteRemoveOlder, Key: k, Expiry: age}
}

// Push adds an item at the end of the list k.
func Push(k Key, item Text) Write { return Write{Kind: WritePush, Key: k, Value: item} }

// RemoveItem takes every item that reads item out of the list k; none is no error.
func RemoveItem(k Key, item string) Write {
	return Write{Kind: WriteRemoveItem, Key: k, Value: T(item)}
}

// RemoveEntry takes the entry id out of the journal k; one not there is no error.
func RemoveEntry(k Key, id string) Write { return Write{Kind: WriteRemoveEntry, Key: k, Value: T(id)} }

// Empty takes every entry out of the journal k, which keeps its readers, what they
// have pending and its last id. Its result is how many there were; an absent
// journal has none.
func Empty(k Key) Write { return Write{Kind: WriteEmpty, Key: k} }

// OpenReader makes a reader of the journal k, and k when it is not there, placed
// after the id from: Take then hands it the entries past it. One already there stays
// where it is.
func OpenReader(k Key, reader, from string) Write {
	return Write{Kind: WriteOpenReader, Key: k, Field: T(reader), Value: T(from)}
}

// MoveReader places the reader of k after the id to. What it was handed stays pending.
// One not there is no error.
func MoveReader(k Key, reader, to string) Write {
	return Write{Kind: WriteMoveReader, Key: k, Field: T(reader), Value: T(to)}
}

// DropReader takes the reader out of k, with what it was handed. One not there is no
// error.
func DropReader(k Key, reader string) Write {
	return Write{Kind: WriteDropReader, Key: k, Field: T(reader)}
}

// Settle takes the entry id off those the reader of k was handed and has not
// acknowledged. One that is not among them is no error, where Ack refuses it.
func Settle(k Key, reader, id string) Write {
	return Write{Kind: WriteSettle, Key: k, Field: T(reader), Value: T(id)}
}

// AppendOptions is how an entry is kept.
type AppendOptions struct {
	Keep Retention `json:"keep,omitzero"` // required
	// For is KeepFor's age, at least a millisecond.
	For time.Duration `json:"for,omitzero"`
	// Last is about how many entries KeepLast keeps, at least one.
	Last int64 `json:"last,omitzero"`
	// Chain makes the entry a link of an audit: the broker adds its time (at),
	// the hash of the entry before it (prev) and its own (hash), the SHA-1 of
	// prev, at and the entry's values, one a line. A trail never stops the act it
	// records: a link that cannot be written is left out, its result "", and the
	// change's other writes stand.
	Chain bool `json:"chain,omitzero"`
}

// Retention names how long a journal keeps its entries. The broker knows what
// each name means; a caller gives a number of entries, or an age, only where it is
// the person's own setting.
type Retention string

const (
	KeepActivity Retention = "activity" // the activity journals: a recent window
	KeepAll      Retention = "all"      // until something removes them
	KeepEvents   Retention = "events"   // the dispatcher's events: a longer window
	KeepReadings Retention = "readings" // the quota readings: some days of them
	KeepFor      Retention = "for"      // an age, AppendOptions.For: the person's own setting
	KeepLast     Retention = "last"     // a number of entries, AppendOptions.Last: the person's own setting
)

// Pair is one field of an entry.
type Pair struct {
	Name  string `json:"name,omitzero"`
	Value Text   `json:"value,omitzero"`
}

// F is the Pair of a plain text.
func F(name, value string) Pair { return Pair{name, T(value)} }

// Check reports a Change no broker can run: an invalid key, an unknown part, a
// Ref to a write that is not an earlier Append or Add, an Add on a field written
// earlier in it, or on one an earlier Put may name once its Now and Ref parts
// are known. Every Apply calls it first, so such a change is refused before any
// write.
func (c Change) Check() error {
	bad := func(format string, a ...any) error {
		return &Error{Kind: ErrInvalid, Text: "broker: " + fmt.Sprintf(format, a...)}
	}
	for i, g := range c.Guards {
		if g.Kind != GuardNotAfter && !g.Key.Valid() {
			return bad("guard %d: invalid key %q", i, g.Key)
		}
	}
	written := map[Key][]Text{} // the fields put or added so far
	for i, w := range c.Writes {
		if !w.Key.Valid() {
			return bad("write %d: invalid key %q", i, w.Key)
		}
		texts := []Text{w.Field, w.Value}
		for _, p := range w.Entry {
			texts = append(texts, p.Value)
		}
		for _, t := range texts {
			for _, p := range t {
				if p.Kind < PartText || p.Kind > PartSeconds {
					return bad("write %d: unknown part %d", i, p.Kind)
				}
				if p.Kind != PartRef {
					continue
				}
				if p.Ref < 0 || p.Ref >= i || c.Writes[p.Ref].Kind != WriteAppend && c.Writes[p.Ref].Kind != WriteAdd {
					return bad("write %d refers to write %d, which gives no result before it", i, p.Ref)
				}
			}
		}
		switch w.Kind {
		case WriteAdd:
			if len(w.Field) != 1 || w.Field[0].Kind != PartText {
				return bad("write %d adds to a field that is no plain text", i)
			}
			for _, f := range written[w.Key] {
				if f.canBe(w.Field[0].Text, c.Writes) {
					return bad("write %d adds to field %q, which a write before it in the same change may have put", i, w.Field[0].Text)
				}
			}
			written[w.Key] = append(written[w.Key], w.Field)
			if w.N > maxAdd || w.N < -maxAdd {
				return bad("write %d adds too large a number", i)
			}
		case WritePut:
			written[w.Key] = append(written[w.Key], w.Field)
		case WriteExpire, WriteExpireIfNone, WriteRemoveOlder:
			if w.Expiry < time.Millisecond {
				return bad("write %d: an expiry or an age under a millisecond", i)
			}
		case WriteSet:
			if w.Expiry != 0 && w.Expiry < time.Millisecond {
				return bad("write %d: an expiry under a millisecond", i)
			}
		case WriteRemoveEntry:
			if len(w.Value) != 1 || w.Value[0].Kind != PartText || !wholeID(w.Value[0].Text) {
				return bad("write %d removes %q, which is no entry id", i, w.Value.plain())
			}
		case WriteOpenReader, WriteMoveReader, WriteDropReader, WriteSettle:
			if len(w.Field) != 1 || w.Field[0].Kind != PartText || w.Field[0].Text == "" {
				return bad("write %d names no reader", i)
			}
			if w.Kind != WriteDropReader && (len(w.Value) != 1 || w.Value[0].Kind != PartText || !wholeID(w.Value[0].Text)) {
				return bad("write %d: %q is no entry id", i, w.Value.plain())
			}
		case WriteAppend:
			if len(w.Entry) == 0 {
				return bad("write %d appends an empty entry", i)
			}
			if w.Append.Keep == "" {
				return bad("write %d appends with no retention", i)
			}
			if w.Append.Keep == KeepFor && w.Append.For < time.Millisecond || w.Append.Keep != KeepFor && w.Append.For != 0 {
				return bad("write %d: %q kept for %v", i, w.Append.Keep, w.Append.For)
			}
			if w.Append.Keep == KeepLast && w.Append.Last < 1 || w.Append.Keep != KeepLast && w.Append.Last != 0 {
				return bad("write %d: %q keeps %d entries", i, w.Append.Keep, w.Append.Last)
			}
		}
	}
	return nil
}

var idRE = regexp.MustCompile(`^([0-9]{1,19})-([0-9]{1,19})$`)

// wholeID is whether s is a whole entry id, each part within the 63 bits every
// engine holds.
func wholeID(s string) bool {
	m := idRE.FindStringSubmatch(s)
	if m == nil {
		return false
	}
	_, err1 := strconv.ParseInt(m[1], 10, 64)
	_, err2 := strconv.ParseInt(m[2], 10, 64)
	return err1 == nil && err2 == nil
}

// maxAdd bounds an Add, so a sum is always exact in every engine.
const maxAdd = 1_000_000_000_000
