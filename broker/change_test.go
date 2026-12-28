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
	// A field named by a result that cannot be the one added to.
	for name, c := range map[string]Change{
		"another word":            {Writes: []Write{Add("s", "n", 1), Put("m", Join(T("i"), Ref(0)), T("x")), Add("m", "seq", 1)}},
		"another record":          {Writes: []Write{Add("s", "n", 1), Put("m", Ref(0), T("x")), Add("o", "1", 1)}},
		"a literal pattern":       {Writes: []Write{Put("m", Join(T("a.c"), Now()), T("x")), Add("m", "abc1", 1)}},
		"a byte no pattern takes": {Writes: []Write{Put("m", T("\xff"), T("x")), Add("m", "n", 1)}},
		"a time has digits":       {Writes: []Write{Put("m", Join(T("seq"), Now()), T("x")), Put("m", Join(T("seq"), Seconds()), T("x")), Add("m", "seq", 1)}},
		"a number is there":       {Writes: []Write{Add("s", "n", 1), Put("m", Join(T("i"), Ref(0)), T("x")), Add("m", "i", 1)}},
		"an id is there":          {Writes: []Write{Append("j", keep, F("a", "b")), Put("m", Join(T("i"), Ref(0)), T("x")), Add("m", "i", 1), Add("m", "i17", 1)}},
		"a number is no id":       {Writes: []Write{Add("s", "n", 1), Put("m", Join(T("i"), Ref(0)), T("x")), Add("m", "i17-0", 1)}},
		"the add first":           {Writes: []Write{Add("m", "1", 1), Put("m", Ref(0), T("x"))}},
	} {
		if err := c.Check(); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	for name, c := range map[string]Change{
		"a guard's key":                     {Guards: []Guard{Absent("a b")}},
		"a write's key":                     {Writes: []Write{Drop("*")}},
		"an empty key":                      {Writes: []Write{Drop("")}},
		"a ref to itself":                   {Writes: []Write{Put("m", T("f"), Ref(0))}},
		"a ref to a later one":              {Writes: []Write{Put("m", T("f"), Ref(1)), Add("m", "n", 1)}},
		"a ref to a put":                    {Writes: []Write{Put("m", T("f"), T("v")), Put("m", T("g"), Ref(0))}},
		"a ref in an entry":                 {Writes: []Write{Append("j", keep, Pair{"a", Ref(3)})}},
		"put then add":                      {Writes: []Write{Put("m", T("f"), T("x")), Add("m", "f", 1)}},
		"add twice":                         {Writes: []Write{Add("m", "f", 1), Add("m", "f", 1)}},
		"put by a result, then add":         {Writes: []Write{Add("s", "n", 1), Put("m", Ref(0), T("x")), Add("m", "1", 1)}},
		"put by an id, then add":            {Writes: []Write{Append("j", keep, F("a", "b")), Put("m", Join(T("i"), Ref(0)), T("x")), Add("m", "i17-0", 1)}},
		"put by a negative, then add":       {Writes: []Write{Add("s", "n", -1), Put("m", Join(T("i"), Ref(0)), T("x")), Add("m", "i-1", 1)}},
		"put by the time, then add":         {Writes: []Write{Put("m", Join(T("a.c|"), Now(), T("|")), T("x")), Add("m", "a.c|1790000000000|", 1)}},
		"put by a later time, then add":     {Writes: []Write{Put("m", Later(time.Hour), T("x")), Add("m", "1790000000000", 1)}},
		"put by the seconds, then add":      {Writes: []Write{Put("m", Join(T("s"), Seconds()), T("x")), Add("m", "s1790000000", 1)}},
		"put by a link left out, then add":  {Writes: []Write{Append("j", AppendOptions{Keep: KeepAll, Chain: true}, F("a", "b")), Put("m", Join(T("i"), Ref(0)), T("x")), Add("m", "i", 1)}},
		"put by a link, then add":           {Writes: []Write{Append("j", AppendOptions{Keep: KeepAll, Chain: true}, F("a", "b")), Put("m", Join(T("i"), Ref(0)), T("x")), Add("m", "i17-0", 1)}},
		"an unknown part in a field":        {Writes: []Write{Put("m", Text{{Kind: 99, Text: "n"}}, T("x"))}},
		"an unknown part in a value":        {Writes: []Write{Set("v", Text{{Kind: 99, Text: "n"}}, 0)}},
		"an unknown part in an entry":       {Writes: []Write{Append("j", keep, Pair{"a", Text{{Kind: -1}}})}},
		"an add named by a result":          {Writes: []Write{Add("s", "n", 1), {Kind: WriteAdd, Key: "m", Field: Ref(0), N: 1}}},
		"an add in two parts":               {Writes: []Write{{Kind: WriteAdd, Key: "m", Field: Text{{Text: "a"}, {Text: "b"}}, N: 1}}},
		"an add with no field":              {Writes: []Write{{Kind: WriteAdd, Key: "m", N: 1}}},
		"a huge add":                        {Writes: []Write{Add("m", "f", 1<<60)}},
		"an empty entry":                    {Writes: []Write{Append("j", keep)}},
		"no retention":                      {Writes: []Write{Append("j", AppendOptions{}, F("a", "b"))}},
		"kept for no time":                  {Writes: []Write{Append("j", AppendOptions{Keep: KeepFor}, F("a", "b"))}},
		"an age not asked for":              {Writes: []Write{Append("j", AppendOptions{Keep: KeepEvents, For: time.Hour}, F("a", "b"))}},
		"an entry with no whole id":         {Writes: []Write{RemoveEntry("j", "17")}},
		"an entry whose ms is past 63 bits": {Writes: []Write{RemoveEntry("j", "9223372036854775808-0")}},
		"an entry whose n is past 63 bits":  {Writes: []Write{RemoveEntry("j", "0-9223372036854775808")}},
		"a reader with no name":             {Writes: []Write{OpenReader("j", "", "0-0")}},
		"a reader placed by a word":         {Writes: []Write{OpenReader("j", "r", "$")}},
		"a reader moved to half an id":      {Writes: []Write{MoveReader("j", "r", "17")}},
		"a reader dropped, unnamed":         {Writes: []Write{DropReader("j", "")}},
		"half an id settled":                {Writes: []Write{Settle("j", "r", "17")}},
		"names of no prefix":                {Guards: []Guard{NamesAre("", nil)}},
		"an entry named by a result":        {Writes: []Write{Append("j", keep, F("a", "b")), {Kind: WriteRemoveEntry, Key: "j", Value: Ref(0)}}},
		"the last none":                     {Writes: []Write{Append("j", AppendOptions{Keep: KeepLast}, F("a", "b"))}},
		"a number not asked for":            {Writes: []Write{Append("j", AppendOptions{Keep: KeepEvents, Last: 5}, F("a", "b"))}},
		"no expiry if none":                 {Writes: []Write{ExpireIfNone("m", 0)}},
		"older than nothing":                {Writes: []Write{RemoveOlder("d", 0)}},
		"no expiry":                         {Writes: []Write{Expire("m", 0)}},
		"an expiry rounded to 0":            {Writes: []Write{Set("v", T("x"), time.Microsecond)}},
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

// A member is read as what it is, or as nothing; what is not touched is written
// back as it was, a number of 17 digits included.
func TestObjectReaders(t *testing.T) {
	const raw = `{"s":"a\u00e9","n":12345678901234567,"f":1.5,"b":true,"nul":null,"o":{"x":1},"l":[1,{"y":"z"},"w"],"unknown":{"deep":[1e3]}}`
	o, err := ParseObject(raw)
	if err != nil {
		t.Fatal(err)
	}
	if o.Str("s") != "aé" || o.Int("n") != 12345678901234567 || !o.Bool("b") || o.Obj("o").Int("x") != 1 {
		t.Fatalf("%v", o)
	}
	if o.Str("n") != "" || o.Int("s") != 0 || o.Int("f") != 0 || o.Bool("s") || o.Obj("l") != nil || o.List("o") != nil || o.Obj("none") != nil {
		t.Fatal("a member read as another type")
	}
	if !o.Has("s") || o.Has("nul") || o.Has("none") {
		t.Fatal("Has")
	}
	if l := o.List("l"); len(l) != 3 || l[1].plain() != `{"y":"z"}` {
		t.Fatalf("%v", l)
	}
	if l := o.Objs("l"); len(l) != 1 || l[0].Str("y") != "z" {
		t.Fatalf("%v", l)
	}
	o["s"] = Quoted(T("1-2"))
	o["n2"] = Int(-3)
	back, err := ParseObject(o.JSON().plain())
	if err != nil || back["unknown"].plain() != `{"deep":[1e3]}` || back["n"].plain() != "12345678901234567" || back.Str("s") != "1-2" || back.Int("n2") != -3 {
		t.Fatalf("%v %v", back, err)
	}
	for _, bad := range []string{"", "null", "[]", `"x"`, "{"} {
		if _, err := ParseObject(bad); err == nil {
			t.Errorf("%q read as an object", bad)
		}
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

// The prefix of a listing is no record: no engine may take it for one its caller
// writes.
func TestNamesAreOnlyRead(t *testing.T) {
	if g := NamesAre("gate:", []Record{{Key: "gate:a"}, {Key: "gate:b"}}); !g.ReadOnly || g.Value != "gate:a\ngate:b" {
		t.Fatalf("%+v", g)
	}
}
