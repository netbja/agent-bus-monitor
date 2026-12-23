package broker

import (
	"encoding/json"
	"regexp"
	"sort"
	"strings"
)

// Text is a string to write, some parts of which only the broker knows when it
// writes: its time, or the result of an earlier write of the same Change.
type Text []Part

// Part is one piece of a Text.
type Part struct {
	Kind PartKind
	Text string // PartText
	Ref  int    // PartRef: the index of the write in Change.Writes
}

// PartKind is what a Part stands for.
type PartKind int

const (
	PartText PartKind = iota
	PartNow
	PartRef
)

// T is a plain text.
func T(s string) Text { return Text{{Text: s}} }

// Now is the broker's time when it writes, in ms since the epoch.
func Now() Text { return Text{{Kind: PartNow}} }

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

// canBe reports whether t may read s once the broker knows its parts: a time
// is digits, a result an entry's id or a number.
func (t Text) canBe(s string) bool {
	if len(t) == 1 && t[0].Kind == PartText {
		return t[0].Text == s
	}
	var b strings.Builder
	b.WriteString(`\A`)
	for _, p := range t {
		if p.Kind == PartText {
			b.WriteString(regexp.QuoteMeta(p.Text))
		} else {
			b.WriteString(`-?[0-9]+(-[0-9]+)?`)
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
	var m map[string]json.RawMessage
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, err
	}
	o := make(Object, len(m))
	for k, r := range m {
		o[k] = T(string(r))
	}
	return o, nil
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

// String is s as a JSON string.
func String(s string) Text {
	raw, _ := json.Marshal(s) // a string always marshals
	return T(string(raw))
}
