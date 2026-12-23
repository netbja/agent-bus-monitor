package broker

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestChangeCheck(t *testing.T) {
	keep := AppendOptions{Keep: KeepActivity}
	good := Change{
		Guards: []Guard{NotAfter(time.Now()), ValueIs("dispatch", "t"), FieldAbsent("gate:coder", "x")},
		Writes: []Write{Append("cmd", keep, F("a", "b")), Put("board", Ref(0), T("v")), Add("ideas", "seq", 1), Set("pause", Join(T("i"), Ref(2)), 0)},
	}
	if err := good.Check(); err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]Change{
		"a guard's key":          {Guards: []Guard{Absent("a b")}},
		"a write's key":          {Writes: []Write{Drop("*")}},
		"an empty key":           {Writes: []Write{Drop("")}},
		"a ref to itself":        {Writes: []Write{Put("m", T("f"), Ref(0))}},
		"a ref to a later one":   {Writes: []Write{Put("m", T("f"), Ref(1)), Add("m", "n", 1)}},
		"a ref to a put":         {Writes: []Write{Put("m", T("f"), T("v")), Put("m", T("g"), Ref(0))}},
		"a ref in an entry":      {Writes: []Write{Append("j", keep, Pair{"a", Ref(3)})}},
		"put then add":           {Writes: []Write{Put("m", T("f"), T("x")), Add("m", "f", 1)}},
		"add twice":              {Writes: []Write{Add("m", "f", 1), Add("m", "f", 1)}},
		"a huge add":             {Writes: []Write{Add("m", "f", 1<<60)}},
		"an empty entry":         {Writes: []Write{Append("j", keep)}},
		"no retention":           {Writes: []Write{Append("j", AppendOptions{}, F("a", "b"))}},
		"no expiry":              {Writes: []Write{Expire("m", 0)}},
		"an expiry rounded to 0": {Writes: []Write{Set("v", T("x"), time.Microsecond)}},
	} {
		if err := c.Check(); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: %v, want ErrInvalid", name, err)
		}
	}
}

func TestObjectJSON(t *testing.T) {
	o, err := ObjectOf(map[string]any{"title": `a "b" <c>`, "n": 1790000000123456, "none": []string{}, "at": 0})
	if err != nil {
		t.Fatal(err)
	}
	o["at"] = Now()
	want := Text{{Text: `{"at":`}, {Kind: PartNow}, {Text: `,"n":1790000000123456,"none":[],"title":"a \"b\" \u003cc\u003e"}`}}
	got := o.JSON()
	if len(got) != len(want) {
		t.Fatalf("%+v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("part %d: %+v, want %+v", i, got[i], want[i])
		}
	}
	if got := Array(T("1"), T("2")).plain(); got != "[1,2]" {
		t.Fatal(got)
	}
	if got := Array().plain(); got != "[]" {
		t.Fatal(got)
	}
}

func TestRetry(t *testing.T) {
	ctx := context.Background()
	n := 0
	if err := Retry(ctx, func() error {
		if n++; n < 4 {
			return &Conflict{Guard: 1}
		}
		return nil
	}); err != nil || n != 4 {
		t.Fatalf("%v after %d tries", err, n)
	}
	other := errors.New("other")
	n = 0
	if err := Retry(ctx, func() error { n++; return other }); err != other || n != 1 {
		t.Fatalf("%v after %d tries", err, n)
	}
	n = 0
	if err := Retry(ctx, func() error { n++; return ErrConflict }); !errors.Is(err, ErrContended) || n != retryTries {
		t.Fatalf("%v after %d tries", err, n)
	}
	gone, cancel := context.WithCancel(ctx)
	if err := Retry(gone, func() error { cancel(); return ErrConflict }); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}
