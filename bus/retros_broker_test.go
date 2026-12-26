package bus

import (
	"context"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
)

// retroState is the retros, the rejected list, the asks and the person's typed reply
// to p1, as a test sets them.
type retroState struct {
	filed, list, asks map[string]string
	said              string
}

func (s retroState) set(b *Bus) {
	ctx, p := context.Background(), b.project
	pipe := b.r.TxPipeline()
	pipe.Del(ctx, append(b.r.Keys(ctx, p+":*").Val(), p+":none")...)
	for k, h := range map[string]map[string]string{RetrosKey(p): s.filed, RetroRejectedKey(p): s.list, AsksKey(p): s.asks} {
		if len(h) > 0 {
			pipe.HSet(ctx, k, h)
		}
	}
	if s.said != "" {
		pipe.XAdd(ctx, &redis.XAddArgs{Stream: StreamKey(p, "cmd"), ID: "2-1", Values: map[string]string{"from": "charlie", "target": "master", "type": CmdReply, "ref": "1-1",
			"command": "x", "human": "yes", "typed": "yes", "said": s.said, "qid": "p1", "text_complete": "yes"}})
	}
	if _, err := pipe.Exec(ctx); err != nil {
		panic(err)
	}
}

// retroDay is the start of the day a cap counts from.
var retroDay = time.Now().Add(-time.Hour).UnixMilli()

// retroStates are the records a rule can meet, by name. The retro at hand is t, with
// the rows "one" and "two" and the ask 1-1; o is another.
func retroStates() map[string]retroState {
	rec := func(task, state string, at int64, outcomes ...string) string {
		r := retroRec(task, "one", "two")
		r.State, r.CreatedAt = state, at
		if state != RetroQueued {
			r.AskID = "1-1"
		}
		for i, o := range outcomes {
			r.Outcomes = append(r.Outcomes, RetroOutcome{N: i + 1, Outcome: o})
		}
		return jsonOf(r)
	}
	file := retroRec("t", "one").Rows[0].File
	one, two := rejectedHashField(file, "one"), rejectedHashField(file, "two")
	later := strconv.FormatInt(time.Now().Add(time.Hour).UnixMilli(), 10)
	words, no := `{"text":"yes, apply it","by":"charlie","at":3}`, `{"choice":"no","by":"charlie","at":3}`
	asked := func(p1, p2 string) map[string]string {
		a := map[string]string{"1-1": jsonOf(retroAskDef(retroRec("t", "one", "two"), 1)), "1-1|q": "p1,p2", "1-1|s": "answered", "1-1|e": later}
		for f, v := range map[string]string{"1-1|a|p1": p1, "1-1|a|p2": p2} {
			if v != "" {
				a[f] = v
			}
		}
		return a
	}
	of := func(filed string, asks map[string]string, list ...string) retroState {
		s := retroState{filed: map[string]string{"t": filed}, list: map[string]string{}, asks: asks}
		for i := 0; i < len(list); i += 2 {
			s.list[list[i]] = list[i+1]
		}
		return s
	}
	and := func(s retroState, filed ...string) retroState {
		s.filed = maps.Clone(s.filed)
		for i := 0; i < len(filed); i += 2 {
			s.filed[filed[i]] = filed[i+1]
		}
		return s
	}
	typed := func(s retroState, said string) retroState { s.said = said; return s }
	routed := rec("t", RetroRouted, 5, OutcomeRejected, OutcomeRejected)
	open := of(rec("t", RetroOpen, 5), asked(words, no))
	// Today, and a minute old: aboutNow names a time of the last 20 seconds, and one that
	// got older than that between two reads would differ.
	now := time.Now().Add(-time.Minute).UnixMilli()
	return map[string]retroState{
		"none": {}, "queued": of(rec("t", RetroQueued, 5), nil), "no JSON": of("{", nil),
		"another":                             {filed: map[string]string{"o": rec("o", RetroClosed, 5)}},
		"another today":                       {filed: map[string]string{"o": rec("o", RetroClosed, now)}},
		"another today, and no JSON":          {filed: map[string]string{"o": rec("o", RetroClosed, now), "x": "{"}},
		"a rejection that is a record":        {filed: map[string]string{"rej|a|b": rec("o", RetroClosed, now)}},
		"open, its ask gone, a typed no":      typed(of(rec("t", RetroOpen, 5), nil), "no"),
		"open, an answer no JSON, a typed no": typed(of(rec("t", RetroOpen, 5), asked("{", no)), "no"),
		"another today, its time a string":    {filed: map[string]string{"o": `{"created_at":"` + strconv.FormatInt(now, 10) + `"}`}},
		"another today, of a later build":     {filed: map[string]string{"o": fmt.Sprintf(`{"task":{"name":"o"},"rows":"r2","created_at":%d}`, now)}},
		"another today, under another name":   {filed: map[string]string{"o": fmt.Sprintf(`{"CREATED_AT":%d}`, now)}},
		"another today, spaces in its time":   {filed: map[string]string{"o": fmt.Sprintf(`{"created_at":" %d "}`, now)}},
		"another today, its time a fraction":  {filed: map[string]string{"o": fmt.Sprintf(`{"created_at":%d.5}`, now)}},
		"another, its time no number":         {filed: map[string]string{"o": `{"created_at":"today"}`, "o2": `{"created_at":null}`, "o3": `[]`, "o4": `7`, "o5": `{}`}},
		"another at the day's start":          {filed: map[string]string{"o": rec("o", RetroClosed, retroDay)}},
		"an earlier one, no outcome":          and(of(rec("t", RetroRouted, 5), nil), "rej|"+one, "t#1"),
		"an earlier one of no valid name":     {filed: map[string]string{"T T": rec("T T", RetroRouted, 5, OutcomeRejected, OutcomeRejected), "rej|" + one: "T T#1"}},
		"two today":                           {filed: map[string]string{"o": rec("o", RetroClosed, now), "o2": rec("o2", RetroClosed, now)}},
		"its lesson rejected":                 {list: map[string]string{two: "o#1", "moved": "9"}},
		"its lesson rejected, not moved":      {list: map[string]string{one: "o#1"}},
		"an earlier release's rejection":      {filed: map[string]string{"rej|" + two: "o#2", "o": rec("o", RetroClosed, 5, OutcomeLater, OutcomeRejected)}},
		"one written after the move":          {filed: map[string]string{"rej|" + two: "o#2"}, list: map[string]string{"moved": "9"}},
		"open, answered":                      open,
		"open, a queued one behind":           and(open, "o", rec("o", RetroQueued, 6)),
		"open, a slot taken":                  and(retroState{filed: open.filed, asks: with(asked(words, no), "open:retro", "1-3", "1-3|s", "open", "1-3", "{}")}, "o", rec("o", RetroQueued, 6)),
		"open, one not answered":              of(rec("t", RetroOpen, 5), asked("", no)),
		"open, one closed":                    of(rec("t", RetroOpen, 5), asked(`{"withdrawn":true,"by":"retro","at":3}`, no)),
		"open, an answer no JSON":             of(rec("t", RetroOpen, 5), asked("{", no)),
		"open, both no":                       of(rec("t", RetroOpen, 5), asked(no, no)),
		"open, none no":                       of(rec("t", RetroOpen, 5), asked(words, words)),
		"open, its ask gone":                  of(rec("t", RetroOpen, 5), nil),
		"open, its ask still open":            of(rec("t", RetroOpen, 5), with(asked(words, ""), "1-1|s", "open", "open:retro", "1-1")),
		"routed":                              of(routed, asked(words, no), one, "t#1", two, "t#2", "moved", "9"),
		"routed, its rejection another's":     of(routed, asked(words, no), one, "o#1", "moved", "9"),
		"routed, its rejection an empty":      of(routed, asked(words, no), one, "", "moved", "9"),
		"routed, not on the list":             of(routed, asked(words, no), "moved", "9"),
		"routed, recorded to confirm":         of(rec("t", RetroRouted, 5, OutcomeToConfirm, OutcomeRejected), asked(words, no), one, "t#1", "moved", "9"),
		"routed, no outcome":                  of(rec("t", RetroRouted, 5), asked(words, no), one, "t#1", "moved", "9"),
		"routed, by an earlier release":       and(of(routed, asked(words, no)), "rej|"+one, "t#1", "rej|"+two, "t#2"),
		"the same, a value on the list":       and(of(routed, asked(words, no), one, "o#7"), "rej|"+one, "t#1", "rej|"+two, "t#2"),
		"routed, an earlier one forged":       and(of(routed, asked(words, no)), "rej|"+one, "t#2", "rej|"+two, "t#3", "rej|AGENTS.md|x", "t#1", "rej|a|b", "t", "rej|c|d", "T T#1", "rej|e|f", "o#1", "rej|g", "t#0"),
		"routed, an earlier one no longer":    and(of(rec("t", RetroOpen, 5, OutcomeRejected, OutcomeRejected), asked(words, no)), "rej|"+one, "t#1"),
		"closed":                              of(rec("t", RetroClosed, 5, OutcomeRejected, OutcomeRejected), asked(words, no), one, "t#1", "moved", "9"),
	}
}

// with is m with the pairs f set in it.
func with(m map[string]string, f ...string) map[string]string {
	for i := 0; i < len(f); i += 2 {
		m[f[i]] = f[i+1]
	}
	return m
}

func retroTold(b *Bus, err error, v ...any) string {
	if err != nil {
		// The old build meant to say this, but looked for its mark at the start of
		// Redis's reply, which begins with ERR when the reply is one word.
		if err.Error() == "ERR RETRO_EXISTS" {
			return "refused: retro: t has a retro filed already (agentbus retro show t)"
		}
		return "refused: " + newIDs(b, err.Error())
	}
	return aboutNow(newIDs(b, fmt.Sprint(v...)))
}

// retroRules are the family's rules, as the builds before the broker interface ran
// them and as they are now.
func retroRules() map[string]askRule {
	ctx := context.Background()
	rules := map[string]askRule{
		"moved":  {func(b *Bus) string { return retroTold(b, wasMoveRejected(b, ctx)) }, func(b *Bus) string { return retroTold(b, b.moveRejected(ctx)) }},
		"closed": {func(b *Bus) string { return retroTold(b, wasRetroClose(b, ctx, "t", 7)) }, func(b *Bus) string { return retroTold(b, b.RetroClose(ctx, "t", 7)) }},
		"routed": {func(b *Bus) string { next, err := wasRetroRoute(b, ctx, "t"); return retroTold(b, err, next) },
			func(b *Bus) string { next, err := b.RetroRoute(ctx, "t"); return retroTold(b, err, next) }},
	}
	for name, limit := range map[string]int{"proposed": 0, "proposed, one a day": 1, "proposed, two a day": 2} {
		rules[name] = askRule{func(b *Bus) string {
			r, err := wasRetroPropose(b, ctx, retroRec("t", "One", "two"), limit, retroDay)
			return retroTold(b, err, jsonOf(r))
		}, func(b *Bus) string {
			r, err := b.RetroPropose(ctx, retroRec("t", "One", "two"), limit, retroDay)
			return retroTold(b, err, jsonOf(r))
		}}
	}
	for n := range 4 {
		rules["unrejected "+strconv.Itoa(n)] = askRule{func(b *Bus) string { return retroTold(b, wasRetroUnreject(b, ctx, "t", n)) },
			func(b *Bus) string { return retroTold(b, b.RetroUnreject(ctx, "t", n)) }}
	}
	return rules
}

// inSeconds are the two times that the retros' rules store in seconds: the move's
// mark, and updated in the board's entry of the request a route sends.
var inSeconds = regexp.MustCompile(`(\bmoved:|"updated":)(\d+)\b`)

// retroStored is what b's project holds of the family and what its rules send.
func retroStored(b *Bus) string {
	ctx, p := context.Background(), b.project
	var out strings.Builder
	fmt.Fprintln(&out, "list", b.r.HGetAll(ctx, RetroRejectedKey(p)).Val())
	for _, k := range []string{RetrosKey(p), AsksKey(p), BoardKey(p)} {
		h := b.r.HGetAll(ctx, k).Val()
		for f, v := range h {
			h[f] = sameJSON(v)
		}
		fmt.Fprintln(&out, k[len(p):], h)
	}
	for _, e := range b.r.XRange(ctx, StreamKey(p, "cmd"), "-", "+").Val() {
		fmt.Fprintln(&out, e.ID, e.Values)
	}
	return inSeconds.ReplaceAllStringFunc(aboutNow(newIDs(b, out.String())), func(m string) string {
		p := inSeconds.FindStringSubmatch(m)
		if at, _ := strconv.ParseInt(p[2], 10, 64); at > time.Now().Unix()-20 && at <= time.Now().Unix() {
			return p[1] + "NOW IN SECONDS"
		}
		return m
	})
}

// What a rule stores is compared the same on either side of a second.
func TestRetroRouteAcrossASecond(t *testing.T) {
	was, is := dialMerge(t), dialMerge(t)
	route, state := retroRules()["routed"], retroStates()["open, both no"]
	state.set(is)
	route.is(is)
	time.Sleep(time.Until(time.Now().Truncate(time.Second).Add(time.Second + time.Millisecond)))
	state.set(was)
	route.was(was)
	if a, z := retroStored(was), retroStored(is); a != z || !strings.Contains(z, `"updated":NOW IN SECONDS`) {
		t.Fatalf("stored\n%s\nwant\n%s", z, a)
	}
}

// Each rule, on every state of the retros it can meet: it tells its caller, and
// stores, what the old scripts did. So it does when another client makes that state
// between its read and its first write, but for the route: that one is several
// changes, now as before.
func TestRetrosLikeTheOldScripts(t *testing.T) {
	rules, states := retroRules(), retroStates()
	type pair struct{ was, is *Bus }
	free := make(chan pair, 4)
	for range cap(free) {
		free <- pair{dialMerge(t), dialMerge(t)}
	}
	moved := func(s string) bool { return states[s].list[retroRejectedMoved] != "" }
	file := retroRec("t", "one").Rows[0].File
	var n, late, done atomic.Int64
	var all sync.WaitGroup
	for name, r := range rules {
		for first := range states {
			on := <-free
			all.Go(func() {
				defer func() { free <- on }()
				for then := range states {
					if name == "routed" && first != then {
						continue
					}
					if strings.HasPrefix(name, "unrejected") && moved(first) && !moved(then) {
						continue // the move, once done, stays so, and unreject makes it first
					}
					states[first].set(on.is)
					b, met := on.is, first
					if first != then {
						b = before(on.is, func() { met = then; states[then].set(on.is) })
					}
					z := r.is(b)
					states[met].set(on.was)
					a := r.was(on.was)
					// A lesson an earlier release rejected is refused for that first, as one
					// on the list always was; the script looked at the task and the cap before.
					filed := states[met].filed
					legacy := filed[rejectedField(file, "one")]+filed[rejectedField(file, "two")] != ""
					if a != z && !(legacy && strings.HasPrefix(a, "refused") && strings.Contains(z, "repeats a rejected proposal")) {
						t.Errorf("%s on %s, then %s: told %q, want %q", name, first, then, z, a)
					}
					if a, z := retroStored(on.was), retroStored(on.is); a != z {
						t.Errorf("%s on %s, then %s: stored\n%s\nwant\n%s", name, first, then, z, a)
					}
					n.Add(1)
					if met != first {
						late.Add(1)
					}
					if !strings.HasPrefix(z, "refused") {
						done.Add(1)
					}
				}
			})
		}
	}
	all.Wait()
	t.Logf("%d cases, %d changed meanwhile, %d done", n.Load(), late.Load(), done.Load())
	if n.Load() < 8000 || late.Load() < 4000 || done.Load() < 1000 {
		t.Fatal("too few")
	}
}

// Many at once, this build and older ones: a day's cap holds, one retro is filed for
// a task, and no change of a record is lost.
func TestRetrosManyAtOnce(t *testing.T) {
	b, ctx := dialMerge(t), context.Background()
	at := func(each int, do func(i int, old bool)) {
		var all []chan struct{}
		for i := range each {
			c := make(chan struct{})
			all = append(all, c)
			go func() { defer close(c); do(i, i%2 == 1) }()
		}
		for _, c := range all {
			<-c
		}
	}
	filed := make([]bool, 24)
	at(len(filed), func(i int, old bool) {
		r := retroRec(fmt.Sprintf("m%d", i/2), "lesson "+strconv.Itoa(i))
		propose := b.RetroPropose
		if old {
			propose = func(ctx context.Context, r RetroRecord, cap int, since int64) (RetroRecord, error) {
				return wasRetroPropose(b, ctx, r, cap, since)
			}
		}
		_, err := propose(ctx, r, 5, 1)
		filed[i] = err == nil
	})
	won := 0
	for _, ok := range filed {
		if ok {
			won++
		}
	}
	if all, err := b.retros(ctx); err != nil || len(all) != 5 || won != 5 {
		t.Fatalf("%d filed, %d told so, under a cap of 5: %v", len(all), won, err)
	}
	b.r.HSet(ctx, RetrosKey(b.project), "n", jsonOf(retroRec("n", "one")))
	told := make([]bool, 24)
	at(len(told), func(i int, old bool) {
		note := func(r *RetroRecord) error { r.Notes = append(r.Notes, "NOTE"+strconv.Itoa(i)+";"); return nil }
		var err error
		if old {
			_, err = wasRetroUpdate(b, ctx, "n", note)
		} else {
			err = b.retroUpdate(ctx, "n", note)
			if err != nil {
				t.Errorf("this build: %v", err)
			}
		}
		told[i] = err == nil
	})
	rec, err := b.Retro(ctx, "n")
	if err != nil {
		t.Fatal(err)
	}
	for i, ok := range told {
		if slices.Contains(rec.Notes, "NOTE"+strconv.Itoa(i)+";") != ok {
			t.Errorf("note %d: told %v, kept %v", i, ok, !ok)
		}
	}
}

// A retro's evidence is looked for in each stream it may cite, and an observer reads
// the rejected list.
func TestRetroReads(t *testing.T) {
	b, ctx := dialMerge(t), context.Background()
	for _, k := range []string{EventsKey(b.project), VerdictsKey(b.project), StreamKey(b.project, "cmd"), StreamKey(b.project, "report"), StreamKey(b.project, "notify"), StreamKey(b.project, "status")} {
		id, err := b.r.XAdd(ctx, &redis.XAddArgs{Stream: k, Values: map[string]string{"a": "b"}}).Result()
		if err != nil {
			t.Fatal(err)
		}
		if ok, err := b.EntryExists(ctx, id); err != nil || !ok {
			t.Errorf("%s in %s: %v %v", id, k, ok, err)
		}
		b.r.XDel(ctx, k, id)
		if ok, err := b.EntryExists(ctx, id); err != nil || ok {
			t.Errorf("%s removed from %s: %v %v", id, k, ok, err)
		}
	}
	if ok, err := b.EntryExists(ctx, "x"); ok || err != nil {
		t.Errorf("no id: %v %v", ok, err)
	}
	retroStates()["the same, a value on the list"].set(b)
	for who, r := range map[string]*Bus{"the default user": b, "an observer": observerOf(t, b)} {
		if rows, err := r.RetroRejected(ctx, ""); err != nil || len(rows) != 2 || rows[0].From != "o#7" || rows[1].From != "t#2" {
			t.Errorf("%s: %+v %v", who, rows, err)
		}
	}
}

// The kept ask settles an outcome; the person's typed reply does once the ask is gone.
func TestRetroOutcomesOfAGoneAsk(t *testing.T) {
	b, ctx := dialMerge(t), context.Background()
	for state, want := range map[string]string{"open, its ask gone, a typed no": OutcomeRejected, "open, its ask gone": OutcomeUnanswered,
		"open, an answer no JSON, a typed no": OutcomeUnanswered, "open, one closed": OutcomeUnanswered, "open, answered": OutcomeToConfirm} {
		retroStates()[state].set(b)
		if out, err := b.RetroOutcomes(ctx, "t"); err != nil || len(out) != 2 || out[0].Outcome != want {
			t.Errorf("%s: %+v %v, want %s", state, out, err, want)
		}
	}
}
