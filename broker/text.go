package broker

import (
	"encoding/json"
	"errors"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Text is a string to write, some parts of which only the broker knows when it
// writes: its time, or the result of an earlier write of the same Change.
type Text []Part

// Part is one piece of a Text.
type Part struct {
	Kind PartKind `json:"kind,omitzero"`
	Text string   `json:"text,omitzero"` // PartText
	Ref  int      `json:"ref,omitzero"`  // PartRef: the index of the write in Change.Writes
	Add  int64    `json:"add,omitzero"`  // PartNow: ms added to the time
}

// PartKind is what a Part stands for.
type PartKind int

const (
	PartText PartKind = iota
	PartNow
	PartRef
	PartSeconds
)

// T is a plain text.
func T(s string) Text { return Text{{Text: s}} }

// Now is the broker's time when it writes, in ms since the epoch.
func Now() Text { return Text{{Kind: PartNow}} }

// Later is d after the broker's time when it writes, in ms since the epoch.
func Later(d time.Duration) Text { return Text{{Kind: PartNow, Add: d.Milliseconds()}} }

// Seconds is the broker's time when it writes, in whole seconds since the epoch.
func Seconds() Text { return Text{{Kind: PartSeconds}} }

// Ref is the result of the write at index i of the same Change: an Append's
// entry id or an Add's new number.
func Ref(i int) Text { return Text{{Kind: PartRef, Ref: i}} }

// Join is its texts one after the other, neighbouring plain parts made one.
func Join(texts ...Text) Text {
	var out Text
	var plain strings.Builder
	flush := func() {
		if plain.Len() > 0 {
			out = append(out, Part{Text: plain.String()})
			plain.Reset()
		}
	}
	for _, t := range texts {
		for _, p := range t {
			if p.Kind == PartText {
				plain.WriteString(p.Text)
				continue
			}
			flush()
			out = append(out, p)
		}
	}
	flush()
	return out
}

// plain is t's text; its unknown parts, which no plain text holds, are marked.
func (t Text) plain() string {
	var b strings.Builder
	for _, p := range t {
		if p.Kind == PartText {
			b.WriteString(p.Text)
		} else {
			b.WriteString("\x00")
		}
	}
	return b.String()
}

// canBe reports whether t, a text of a change that makes these writes, may read
// s once the broker knows its parts.
func (t Text) canBe(s string, writes []Write) bool {
	if len(t) == 1 && t[0].Kind == PartText {
		return t[0].Text == s
	}
	var b strings.Builder
	b.WriteString(`\A`)
	for _, p := range t {
		switch {
		case p.Kind == PartText:
			b.WriteString(regexp.QuoteMeta(p.Text))
		case p.Kind != PartRef || writes[p.Ref].Kind == WriteAdd:
			b.WriteString(`-?[0-9]+`) // a time or a number
		case writes[p.Ref].Append.Chain:
			b.WriteString(`([0-9]+-[0-9]+)?`) // an id, or nothing: a link left out
		default:
			b.WriteString(`[0-9]+-[0-9]+`)
		}
	}
	b.WriteString(`\z`)
	re, err := regexp.Compile(b.String())
	return err != nil || re.MatchString(s) // a text no pattern can hold: it may
}

// Object is a JSON object whose members may hold parts only the broker knows.
// Each member is JSON itself: Now() for a time, JSON(v) for a Go value.
type Object map[string]Text

// ObjectOf is v's JSON object, every member kept as it is written, those the
// caller does not know included.
func ObjectOf(v any) (Object, error) {
	raw, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	return ParseObject(string(raw))
}

// ParseObject is raw's JSON object, every member kept as it is written.
func ParseObject(raw string) (Object, error) {
	var m map[string]json.RawMessage
	if err := json.Unmarshal([]byte(raw), &m); err != nil {
		return nil, err
	}
	if m == nil {
		return nil, errors.New("null is no object")
	}
	o := make(Object, len(m))
	for k, r := range m {
		o[k] = T(string(r))
	}
	return o, nil
}

// Has reports whether member n is there and not null.
func (o Object) Has(n string) bool { return len(o[n]) > 0 && o[n].plain() != "null" }

// Str is member n when it is a string, else "".
func (o Object) Str(n string) string { return member[string](o, n) }

// Int is member n when it is a whole number, else 0.
func (o Object) Int(n string) int64 { return member[int64](o, n) }

// Bool is member n when it is true or false, else false.
func (o Object) Bool(n string) bool { return member[bool](o, n) }

// Obj is member n when it is an object, else nil.
func (o Object) Obj(n string) Object {
	in, err := ParseObject(o[n].plain())
	if err != nil {
		return nil
	}
	return in
}

// List is member n's items when it is an array, each JSON as written, else nil.
func (o Object) List(n string) []Text {
	var out []Text
	for _, r := range member[[]json.RawMessage](o, n) {
		out = append(out, T(string(r)))
	}
	return out
}

// Objs is member n's items that are objects, when it is an array.
func (o Object) Objs(n string) []Object {
	var out []Object
	for _, r := range member[[]json.RawMessage](o, n) {
		if in, err := ParseObject(string(r)); err == nil {
			out = append(out, in)
		}
	}
	return out
}

func member[V any](o Object, n string) V {
	var v, none V
	if json.Unmarshal([]byte(o[n].plain()), &v) != nil {
		return none
	}
	return v
}

// JSON is the object's text, its members in the order of their names.
func (o Object) JSON() Text {
	names := make([]string, 0, len(o))
	for n := range o {
		names = append(names, n)
	}
	sort.Strings(names)
	parts := []Text{T("{")}
	for i, n := range names {
		if i > 0 {
			parts = append(parts, T(","))
		}
		parts = append(parts, String(n), T(":"), o[n])
	}
	return Join(append(parts, T("}"))...)
}

// Array is a JSON array of its items, each JSON itself.
func Array(items ...Text) Text {
	parts := []Text{T("[")}
	for i, it := range items {
		if i > 0 {
			parts = append(parts, T(","))
		}
		parts = append(parts, it)
	}
	return Join(append(parts, T("]"))...)
}

// Quoted is t as a JSON string, for a t that needs no escape: a Ref to an
// Append, whose id is digits and a dash.
func Quoted(t Text) Text { return Join(T(`"`), t, T(`"`)) }

// Int is n as a JSON number.
func Int(n int64) Text { return T(strconv.FormatInt(n, 10)) }

// String is s as a JSON string.
func String(s string) Text {
	raw, _ := json.Marshal(s) // a string always marshals
	return T(string(raw))
}
