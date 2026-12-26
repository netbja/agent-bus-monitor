package bus

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/broker"
	"github.com/redis/go-redis/v9"
)

// askState is the asks, master's open promotion, the asks it used and the person's
// proofs, as a test sets them.
type askState struct {
	asks, promote map[string]string
	used          []string
	proofs        map[string]map[string]string
}

const askSha, askSha2 = "4aa07cdd0123456789abcdef0123456789abcdef", "5bb07cdd0123456789abcdef0123456789abcdef"

func (s askState) set(b *Bus) {
	ctx, p := context.Background(), b.project
	pipe := b.r.TxPipeline()
	pipe.Del(ctx, AsksKey(p), StreamKey(p, "cmd"), PromoteOpenKey(p), PromoteUsedKey(p), DrainYesKey(p, "1-1"), RetroYesKey(p, "t", 1, "1-1"), PromoteYesKey(p, "5-1"))
	for k, h := range map[string]map[string]string{AsksKey(p): s.asks, PromoteOpenKey(p): s.promote} {
		if len(h) > 0 {
			pipe.HSet(ctx, k, h)
		}
	}
	for k, h := range s.proofs {
		pipe.HSet(ctx, p+":"+k, h)
		pipe.PExpire(ctx, p+":"+k, time.Minute)
	}
	for _, m := range s.used {
		pipe.ZAdd(ctx, PromoteUsedKey(p), redis.Z{Score: float64(time.Now().UnixMilli()), Member: m})
	}
	if _, err := pipe.Exec(ctx); err != nil {
		panic(err)
	}
}

func jsonOf(v any) string { j, _ := json.Marshal(v); return string(j) }

// askStates are the records a rule can meet, by name. The ask at hand is 1-1, and
// 5-1 for a promotion.
func askStates() map[string]askState {
	def := func(from string, qs ...string) string {
		d := AskDef{From: from, Title: "t"}
		for _, id := range qs {
			d.Questions = append(d.Questions, q(id, strings.ToUpper(id), "Yes", "No"))
		}
		return jsonOf(d)
	}
	said, closed := `{"choice":"Yes","by":"charlie","at":3}`, `{"withdrawn":true,"by":"coder","text":"x","at":3}`
	later := strconv.FormatInt(time.Now().Add(time.Hour).UnixMilli(), 10)
	with := func(from askState, f ...string) askState {
		s := askState{asks: maps.Clone(from.asks), promote: maps.Clone(from.promote), proofs: from.proofs, used: from.used}
		for i := 0; i < len(f); i += 2 {
			if s.asks[f[i]] = f[i+1]; f[i+1] == "" {
				delete(s.asks, f[i])
			}
		}
		return s
	}
	of := func(from string) askState {
		return with(askState{asks: map[string]string{}}, "1-1", def(from, "p1", "b"), "1-1|q", "p1,b", "1-1|s", "open", "open:"+from, "1-1")
	}
	open := of("coder")
	replaced := with(open, "1-1|s", "replaced", "1-1|r", "1-2", "1-1|c", "p1", "1-1|e", later, "1-2", def("coder", "p1", "c"), "1-2|q", "p1,c", "1-2|s", "open", "open:coder", "1-2")
	promotion := func(change ...string) askState {
		s := with(askState{asks: map[string]string{}}, "5-1", jsonOf(promoteAskDef(askSha)), "5-1|q", PromoteQID(askSha), "5-1|s", "open", "open:master", "5-1")
		s.promote = map[string]string{"ask": "5-1", "sha": askSha, "count": "3", "check": "ok\nfine", "at": "7"}
		for i := 0; i < len(change); i += 2 {
			if s.promote[change[i]] = change[i+1]; change[i+1] == "" {
				delete(s.promote, change[i])
			}
		}
		return s
	}
	yes := func(s askState, sha, choice string, used ...string) askState {
		s = with(s, "5-1|s", "answered", "5-1|e", later, "5-1|a|"+PromoteQID(askSha), `{"choice":"yes","by":"charlie","at":8}`, "open:master", "")
		s.proofs, s.used = map[string]map[string]string{"promoteyes:5-1": {"qid": PromoteQID(askSha), "choice": choice, "by": "charlie", "at": "8", "sha": sha}}, used
		return s
	}
	unproven := yes(promotion(), askSha, "yes")
	unproven.proofs = nil
	drained := with(of(UpdaterSender), "1-1|a|p1", said, "1-1|a|b", said, "1-1|s", "answered", "1-1|e", later, "open:"+UpdaterSender, "")
	drained.proofs = map[string]map[string]string{"drainyes:1-1": {"qid": "p1", "choice": "Yes", "by": "charlie", "at": "3"}}
	return map[string]askState{
		"none": {}, "open": open,
		"one answered":                              with(open, "1-1|a|p1", said),
		"the other answered":                        with(open, "1-1|a|b", said),
		"one closed by its agent":                   with(open, "1-1|a|b", closed),
		"both closed":                               with(open, "1-1|a|b", closed, "1-1|a|p1", closed, "1-1|s", "withdrawn", "1-1|e", later, "open:coder", ""),
		"answered":                                  with(open, "1-1|a|p1", said, "1-1|a|b", said, "1-1|s", "answered", "1-1|e", later, "open:coder", ""),
		"answered, its expiry past":                 with(open, "1-1|a|p1", said, "1-1|s", "answered", "1-1|e", "9", "open:coder", ""),
		"open beside expired ones":                  with(open, "0-1", def("coder", "z"), "0-1|q", "z", "0-1|s", "answered", "0-1|a|z", said, "0-1|e", "9", "0-2", "{}", "0-2|e", "8", "0-3", "{}", "0-3|e", "x"),
		"the slot names a closed one":               with(open, "1-1|s", "withdrawn", "1-1|e", later),
		"the slot names another":                    with(open, "open:coder", "1-7", "1-7", def("coder", "b"), "1-7|q", "b", "1-7|s", "open"),
		"the slot is another's":                     with(open, "open:coder", "", "open:coder2", "1-1"),
		"a state of a later build":                  with(open, "1-1|s", "PARKED"),
		"no definition":                             with(open, "1-1", ""),
		"a definition no JSON":                      with(open, "1-1", "{"),
		"its questions gone":                        with(open, "1-1|q", ""),
		"replaced":                                  replaced,
		"replaced, then answered":                   with(replaced, "1-2|a|p1", said, "1-2|a|c", said, "1-2|s", "answered", "1-2|e", later, "open:coder", ""),
		"replaced twice":                            with(replaced, "1-2|s", "replaced", "1-2|r", "1-3", "1-2|e", later, "1-3|s", "open", "open:coder", "1-3"),
		"replaced by one gone":                      with(replaced, "1-2", "", "1-2|s", "", "1-2|q", "", "open:coder", ""),
		"the slot names another, one question left": with(open, "open:coder", "1-7", "1-7", def("coder", "b"), "1-7|q", "b", "1-7|s", "open", "1-1|a|b", said),
		"the updater's slot names a closed one":     with(drained, "open:"+UpdaterSender, "1-1"),
		"agentbus's own":                            of(SystemSender), "the updater's": of(UpdaterSender), "the updater's, answered": drained, "a retro's": of(RetroSender),
		"a promotion": promotion(), "a promotion of another ask": promotion("ask", "5-2"), "a promotion of another sha": promotion("sha", askSha2),
		"a promotion gone": promotion("ask", "", "sha", "", "count", "", "check", "", "at", ""), "a promotion with no ask": promotion("ask", ""),
		"a promotion answered":     yes(promotion(), askSha, "yes"),
		"a promotion used":         yes(promotion(), askSha, "yes", "5-1"),
		"a promotion, one used":    yes(promotion("count", "4"), askSha, "yes", "5-0"),
		"a promotion, another yes": yes(promotion(), askSha2, "yes"), "a promotion, a no": yes(promotion(), askSha, "no"), "a promotion with no proof": unproven,
	}
}

// askRule is one rule of the family: as the builds before the broker interface ran
// it, its script and what is needed of the Go around it, and as it is now.
type askRule struct{ was, is func(b *Bus) string }

// askMarks are the words Go gives the old scripts' marks.
var askMarks = map[string]string{"ASK_OPEN": askOpenWhy, "ASK_NOT_OPEN": askNotOpenWhy, "ASK_REPLACED": askReplacedWhy, "ASK_GONE": askGoneWhy, "ASK_ANSWERED": askAnsweredWhy,
	"ASK_NO_QUESTION": askNoQuestionWhy, "ASK_WITHDRAWN": askWithdrawnWhy, "ASK_NOT_YOURS": askNotYoursWhy, "ASK_NOT_PROMOTION": askNoPromotion, "ASK_NOT_ANSWERED": "the ask is not answered"}

func askTold(b *Bus, err error, v ...any) string {
	if err == nil {
		return newIDs(b, fmt.Sprint(v...))
	}
	if i := strings.Index(err.Error(), "ASK_"); i >= 0 {
		mark := strings.Fields(err.Error()[i:])[0]
		if why, ok := askMarks[mark]; ok {
			err = askRefused(why)
		} else {
			err = askRefused(strings.TrimPrefix(mark, "ASK_"))
		}
	}
	if i := strings.Index(err.Error(), "PROMOTE_"); i >= 0 {
		_, why, _ := strings.Cut(err.Error()[i:], " ")
		err = fmt.Errorf("%w: %s", ErrPromoteNoApproval, why)
	}
	return "refused: " + err.Error()
}

// newIDs is s with the ids of b's cmd entries by their rank: no two projects give the same.
func newIDs(b *Bus, s string) string {
	es, _ := b.r.XRange(context.Background(), StreamKey(b.project, "cmd"), "-", "+").Result()
	for i, e := range es {
		s = strings.ReplaceAll(s, e.ID, fmt.Sprintf("NEW%d", i))
	}
	return s
}

func wasAsked(b *Bus, def AskDef, replaces string) (string, string, error) {
	ctx := context.Background()
	var carried, ids []string
	if replaces != "" {
		raw, err := b.r.HGet(ctx, AsksKey(b.project), replaces).Result()
		if err == redis.Nil {
			return "", "", askRefused(askGoneWhy)
		}
		var old AskDef
		if err := json.Unmarshal([]byte(raw), &old); err != nil {
			return "", "", err
		}
		for _, q := range def.Questions {
			for _, o := range old.Questions {
				if o.ID == q.ID && !SameQuestion(o, q) {
					return "", "", fmt.Errorf("question %q changed wording: give it a new id", q.ID)
				} else if o.ID == q.ID {
					carried = append(carried, q.ID)
				}
			}
		}
	}
	for _, q := range def.Questions {
		ids = append(ids, q.ID)
	}
	res, err := askCreate.Run(ctx, b.r, planKeys(b, "asks", "cmd"), streamMaxLen, def.From, def.Title, jsonOf(def), strings.Join(ids, ","), replaces,
		strings.Join(carried, ","), askRetention.Milliseconds()).StringSlice()
	if err != nil {
		return "", "", err
	}
	return res[0], res[1], nil
}

func wasAnswered(b *Bus, askID, qid, choice, text string, p *proof) (string, int64, error) {
	ctx, by := context.Background(), "charlie"
	raw, err := b.r.HGet(ctx, AsksKey(b.project), askID).Result()
	if err == redis.Nil {
		return "", 0, askRefused(askGoneWhy)
	}
	var def AskDef
	if err := json.Unmarshal([]byte(raw), &def); err != nil {
		return "", 0, err
	}
	a, reply, err := def.answered(qid, by, choice, text)
	if err != nil {
		return "", 0, err
	}
	target, wake := def.From, ""
	switch def.From {
	case SystemSender, UpdaterSender:
		target, wake = PeopleTarget, "no"
	case RetroSender:
		target = RetroAnswerTo
	}
	keys, digest, sha := planKeys(b, "asks", "cmd"), "", ""
	if p != nil {
		keys, digest, sha = append(keys, b.project+":"+string(p.key)), p.digest, p.sha
		if p.sha != "" {
			keys = append(keys, PromoteOpenKey(b.project))
		}
	}
	res, err := askAnswer.Run(ctx, b.r, keys, streamMaxLen, askID, qid, jsonOf(a), by, def.From, reply, askRetention.Milliseconds(), target, wake, a.Value(),
		askRetention.Milliseconds(), by, digest, sha).Slice()
	if err != nil {
		return "", 0, err
	}
	return res[0].(string), res[1].(int64), nil
}

func askRules() map[string]askRule {
	ctx := context.Background()
	rules := map[string]askRule{}
	asked := func(name string, def AskDef, replaces string) {
		rules[name] = askRule{func(b *Bus) string {
			id, state, err := wasAsked(b, def, replaces)
			return askTold(b, err, id, " ", state)
		}, func(b *Bus) string {
			id, state, err := b.Ask(ctx, def, replaces)
			return askTold(b, err, id, " ", state)
		}}
	}
	p1, bq, d := q("p1", "P1", "Yes", "No"), q("b", "B", "Yes", "No"), q("d", "D", "Yes")
	asked("a new ask", AskDef{From: "coder", Title: "n", Questions: []AskQuestion{p1, d}}, "")
	asked("a new ask of another", AskDef{From: "coder2", Title: "n", Questions: []AskQuestion{p1}}, "")
	asked("a replacement", AskDef{From: "coder", Title: "n", Task: "x", Questions: []AskQuestion{d, p1}}, "1-1")
	asked("a replacement of one question", AskDef{From: "coder", Title: "n", Questions: []AskQuestion{p1}}, "1-1")
	asked("a replacement of both", AskDef{From: "coder", Title: "n", Questions: []AskQuestion{bq, p1}}, "1-1")
	asked("a replacement by another", AskDef{From: "coder2", Title: "n", Questions: []AskQuestion{p1}}, "1-1")
	asked("a replacement, reworded", AskDef{From: "coder", Title: "n", Questions: []AskQuestion{q("b", "B", "Yes", "Never")}}, "1-1")
	drain := AskDef{From: UpdaterSender, Title: "n", Questions: []AskQuestion{d}}
	rules["the drain ask"] = askRule{func(b *Bus) string {
		open := b.r.HGet(ctx, AsksKey(b.project), "open:"+UpdaterSender).Val()
		if b.r.HGet(ctx, AsksKey(b.project), open+"|s").Val() != "open" {
			open = ""
		}
		id, _, err := wasAsked(b, drain, open)
		return askTold(b, err, id)
	}, func(b *Bus) string {
		id, err := b.OpenDrainAsk(ctx, drain)
		return askTold(b, err, id)
	}}

	answer := func(name, qid, choice, text string, p *proof) {
		id := "1-1"
		if p != nil && p.sha != "" {
			id = "5-1"
		}
		rules[name] = askRule{func(b *Bus) string {
			id, left, err := wasAnswered(b, id, qid, choice, text, p)
			return askTold(b, err, id, " ", left)
		}, func(b *Bus) string {
			id, left, err := b.answer(ctx, id, qid, "charlie", choice, text, p)
			return askTold(b, err, id, " ", left)
		}}
	}
	answer("an answer", "p1", "Yes", "", nil)
	answer("an answer to the other", "b", "No", "", nil)
	answer("an answer in words", "p1", "", ` as "you" <like> é `, nil)
	answer("no option", "p1", "Maybe", "", nil)
	answer("no question", "zz", "Yes", "", nil)
	answer("a question the replacement alone has", "c", "Yes", "", nil)
	answer("a proven answer", "p1", "Yes", "", &proof{key: "drainyes:1-1"})
	answer("a retro's yes", "p1", "Yes", "", &proof{key: "retroyes:t-p1-1-1", digest: "d1"})
	answer("a promotion's yes", PromoteQID(askSha), "yes", "", &proof{key: "promoteyes:5-1", sha: askSha})
	for _, agent := range []string{"coder", "coder2", UpdaterSender} {
		rules["withdrawn by "+agent] = askRule{func(b *Bus) string {
			return askTold(b, askWithdraw.Run(ctx, b.r, planKeys(b, "asks"), "1-1", agent, askRetention.Milliseconds()).Err())
		}, func(b *Bus) string { return askTold(b, b.Withdraw(ctx, agent, "1-1")) }}
		for _, qid := range []string{"p1", "b", "zz"} {
			rules[qid+" closed by "+agent] = askRule{func(b *Bus) string {
				n, err := askWithdrawQuestion.Run(ctx, b.r, planKeys(b, "asks", "cmd"), "1-1", agent, qid, `said "so"`, askRetention.Milliseconds(), streamMaxLen).Int()
				return askTold(b, err, n)
			}, func(b *Bus) string {
				n, err := b.WithdrawQuestion(ctx, agent, "1-1", qid, `said "so"`)
				return askTold(b, err, n)
			}}
		}
	}
	rules["the drain ask kept"] = askRule{func(b *Bus) string {
		raw, err := b.r.HGet(ctx, AsksKey(b.project), "1-1").Result()
		var def AskDef
		if err == redis.Nil {
			err = askRefused(askGoneWhy)
		} else {
			err = json.Unmarshal([]byte(raw), &def)
		}
		if err != nil {
			return askTold(b, fmt.Errorf("ask 1-1: %w", err))
		}
		if def.From != UpdaterSender {
			return askTold(b, fmt.Errorf("ask 1-1 is %s's, not updater's", def.From))
		}
		return askTold(b, keepAnswered.Run(ctx, b.r, planKeys(b, "asks", "drainyes:1-1"), "1-1", askRetention.Milliseconds()).Err())
	}, func(b *Bus) string { return askTold(b, b.KeepDrainAsk(ctx, "1-1")) }}
	rules["a promotion consumed"] = askRule{func(b *Bus) string {
		res, err := promoteConsume.Run(ctx, b.r, planKeys(b, "promote:open", "promote:used"), askSha, "5-1", PromoteUsedKeep.Milliseconds(), PromoteYesKey(b.project, "5-1")).StringSlice()
		if err != nil {
			return askTold(b, err)
		}
		return askTold(b, nil, res[0], res[1], res[2])
	}, func(b *Bus) string {
		rec, err := b.PromotionApproved(ctx, "master", askSha, "5-1")
		return askTold(b, err, strconv.Itoa(rec.Count), strings.Join(rec.Check, "\n"), strconv.FormatInt(rec.At, 10))
	}}
	return rules
}

// askStored is what b's project holds of the family and of the cmd stream, the
// times of now by name. An ask past its expiry counts as gone when the rule told a
// refusal: the old scripts removed it then too, and the rule that refuses writes
// nothing.
func askStored(b *Bus, told string) string {
	ctx, p := context.Background(), b.project
	var out strings.Builder
	asks := b.r.HGetAll(ctx, AsksKey(p)).Val()
	if strings.HasPrefix(told, "refused") {
		gone, _ := askRows(asks).expired(time.Now().UnixMilli())
		for _, f := range gone {
			delete(asks, f)
		}
	}
	for f, v := range asks {
		asks[f] = sameJSON(v)
	}
	fmt.Fprintln(&out, "asks", asks)
	fmt.Fprintln(&out, "open", b.r.HGetAll(ctx, PromoteOpenKey(p)).Val(), "used", b.r.ZRange(ctx, PromoteUsedKey(p), 0, -1).Val())
	for _, k := range []string{DrainYesKey(p, "1-1"), RetroYesKey(p, "t", 1, "1-1"), PromoteYesKey(p, "5-1")} {
		fmt.Fprintln(&out, "proof", b.r.HGetAll(ctx, k).Val(), "for", b.r.PTTL(ctx, k).Val().Round(time.Minute))
	}
	for _, e := range b.r.XRange(ctx, StreamKey(p, "cmd"), "-", "+").Val() {
		fmt.Fprintln(&out, e.ID, e.Values)
	}
	return aboutNow(newIDs(b, out.String()))
}

// Each rule, on every state of the asks it can meet: it tells its caller, and
// stores, what the old script did. So it does when another client makes that state
// between its read and its write: it ends as the old script would, run after it.
func TestAsksLikeTheOldScripts(t *testing.T) {
	rules, states := askRules(), askStates()
	stated := slices.Sorted(maps.Keys(states))
	type pair struct{ was, is *Bus }
	free := make(chan pair, 4)
	for range cap(free) {
		free <- pair{dialMerge(t), dialMerge(t)}
	}
	var n, late, done atomic.Int64
	var all sync.WaitGroup
	for _, name := range slices.Sorted(maps.Keys(rules)) {
		on := <-free
		all.Go(func() {
			defer func() { free <- on }()
			r := rules[name]
			for _, first := range stated {
				for _, then := range stated {
					states[first].set(on.is)
					b, met := on.is, first
					if first != then {
						b = before(on.is, func() { met = then; states[then].set(on.is) })
					}
					z := r.is(b)
					states[met].set(on.was)
					a := r.was(on.was)
					// Past its expiry, an ask is gone for every check, not for the last ones alone.
					gone := met == "answered, its expiry past" && strings.HasPrefix(a, "refused") && z == "refused: ask refused: "+askGoneWhy
					if a != z && !gone {
						t.Errorf("%s on %s, then %s: told %q, want %q", name, first, then, z, a)
					}
					if a, z := askStored(on.was, a), askStored(on.is, z); a != z {
						t.Errorf("%s on %s, then %s: stored\n%s\nwant\n%s", name, first, then, z, a)
					}
					n.Add(1)
					if !strings.HasPrefix(z, "refused") {
						done.Add(1)
					}
					if met == then && first != then {
						late.Add(1)
					}
				}
			}
		})
	}
	all.Wait()
	if n.Load() < 25000 || late.Load() < 3000 || done.Load() < 1000 {
		t.Fatalf("only %d cases, %d changed meanwhile, %d done", n.Load(), late.Load(), done.Load())
	}
	t.Logf("%d cases, %d changed meanwhile, %d done", n.Load(), late.Load(), done.Load())
}

// A rule that refuses writes nothing, an ask past its expiry included.
func TestARefusedAskRuleWritesNothing(t *testing.T) {
	b := dialMerge(t)
	refused := 0
	for name, r := range askRules() {
		for state, s := range askStates() {
			s.set(b)
			was := askStored(b, "")
			if strings.HasPrefix(r.is(b), "refused") {
				refused++
				if is := askStored(b, ""); is != was {
					t.Errorf("%s on %s: refused, and it wrote\n%s\nwas\n%s", name, state, is, was)
				}
			}
		}
	}
	if refused < 300 {
		t.Fatalf("only %d refusals", refused)
	}
}

// An ask past its expiry is not listed, whether or not a rule has removed it: after
// a refusal of the old script or of the rule, the list is the same.
func TestAsksListsNoneExpired(t *testing.T) {
	was, is := dialMerge(t), dialMerge(t)
	ctx := context.Background()
	list := func(b *Bus) (ids []string) {
		t.Helper()
		asks, err := b.Asks(ctx)
		if err != nil {
			t.Fatal(err)
		}
		for _, a := range asks {
			ids = append(ids, a.ID)
		}
		return ids
	}
	for state, want := range map[string][]string{"answered, its expiry past": nil, "open beside expired ones": {"0-3", "1-1"}} {
		askStates()[state].set(was)
		askStates()[state].set(is)
		if got := list(is); !slices.Equal(got, want) {
			t.Errorf("%s, before any rule: listed %v, want %v", state, got, want)
		}
		if err := askWithdraw.Run(ctx, was.r, planKeys(was, "asks"), "7-7", "coder", askRetention.Milliseconds()).Err(); err == nil {
			t.Fatal("the old script withdrew a missing ask")
		}
		if err := is.Withdraw(ctx, "coder", "7-7"); !errors.Is(err, ErrAskRefused) {
			t.Fatalf("a missing ask withdrawn: %v", err)
		}
		if a, z := list(was), list(is); !slices.Equal(a, want) || !slices.Equal(z, want) {
			t.Errorf("%s, after a refusal: listed %v, by the old script %v, want %v", state, z, a, want)
		}
	}
}

// An ask that expires between the read and the write is gone for the rule, as for a
// script run then: an answer is not sent on to the ask that replaced it.
func TestAnAskExpiresBeforeTheWrite(t *testing.T) {
	b, ctx := dialMerge(t), context.Background()
	askStates()["replaced"].set(b)
	end := time.Now().Add(300 * time.Millisecond)
	b.r.HSet(ctx, AsksKey(b.project), "1-1|e", end.UnixMilli(), "0-1", "{}", "0-1|e", end.Add(time.Hour).UnixMilli())
	reached := false
	late := before(b, func() { reached = true; time.Sleep(time.Until(end) + 20*time.Millisecond) })
	if id, _, err := late.Answer(ctx, "1-1", "p1", "charlie", "Yes", ""); !errors.Is(err, ErrAskRefused) || !strings.Contains(err.Error(), askGoneWhy) {
		t.Fatalf("answered %q: %v", id, err)
	}
	if !reached {
		t.Fatal("the answer never came to its write")
	}
	if b.r.HExists(ctx, AsksKey(b.project), "1-2|a|p1").Val() || cmdLen(t, b) != 0 {
		t.Fatal("the replacement was answered")
	}
}

// Many at once, this build and older ones: one ask is opened, one answer is taken,
// one replacement supersedes, one yes is used, and nothing else is written.
func TestAsksManyAtOnce(t *testing.T) {
	b, ctx := dialMerge(t), context.Background()
	const each = 24
	once := func(what string, state askState, entries int64, is, was func() error) {
		t.Helper()
		state.set(b)
		var all sync.WaitGroup
		var won atomic.Int64
		for i := range each {
			do := is
			if i%2 == 1 {
				do = was
			}
			all.Go(func() {
				if err := do(); err == nil {
					won.Add(1)
				} else if told := askTold(b, err); !strings.Contains(told, "refused: ask refused") && !strings.Contains(told, ErrPromoteNoApproval.Error()) {
					t.Errorf("%s: %s", what, told)
				}
			})
		}
		all.Wait()
		if n := b.r.XLen(ctx, StreamKey(b.project, "cmd")).Val(); won.Load() != 1 || n != entries {
			t.Errorf("%s: %d won, %d entries, want 1 and %d", what, won.Load(), n, entries)
		}
	}
	def := AskDef{From: "coder", Title: "n", Questions: []AskQuestion{q("p1", "P1", "Yes", "No"), q("d", "D", "Yes")}}
	states := askStates()
	for _, replaces := range []string{"", "1-1"} {
		s := states["one answered"]
		if replaces == "" {
			s = askState{}
		}
		once("asked, replacing "+replaces, s, 1, func() error { _, _, err := b.Ask(ctx, def, replaces); return err }, func() error { _, _, err := wasAsked(b, def, replaces); return err })
	}
	once("answered", states["open"], 1, func() error { _, _, err := b.Answer(ctx, "1-1", "p1", "charlie", "Yes", ""); return err },
		func() error { _, _, err := wasAnswered(b, "1-1", "p1", "No", "", nil); return err })
	once("a promotion used", states["a promotion answered"], 0, func() error { _, err := b.PromotionApproved(ctx, "master", askSha, "5-1"); return err },
		func() error {
			return promoteConsume.Run(ctx, b.r, planKeys(b, "promote:open", "promote:used"), askSha, "5-1", PromoteUsedKeep.Milliseconds(), PromoteYesKey(b.project, "5-1")).Err()
		})
}

// mergeYes is a project whose person said yes to merge PR 42, which is ready.
func mergeYes(t *testing.T) (b *Bus, ref string, at int64) {
	t.Helper()
	b = dialMerge(t)
	maReady(t, b, maItem(42, maH, true))
	ref, _, err := b.TypedMergeApproval(context.Background(), "charlie", 42, maH)
	if err != nil {
		t.Fatal(err)
	}
	_, nonce, _ := mergeRefParts(ref)
	at, _ = b.r.HGet(context.Background(), MergeYesKey(b.project, 42, nonce), "at").Int64()
	return b, ref, at
}

// A yes to merge is used once, by this build or an older one, and what another
// client does between the check and the use counts: used meanwhile, or past its end.
func TestMergeYesUsedOnce(t *testing.T) {
	ctx, max := context.Background(), time.Hour
	b, ref, at := mergeYes(t)
	was := func(at int64) (int, error) {
		return mergeConsume.Run(ctx, b.r, []string{MergeUsedKey(b.project)}, ref, at, max.Milliseconds(), MergeUsedKeep.Milliseconds()).Int()
	}
	var all sync.WaitGroup
	var won atomic.Int64
	for range 12 {
		all.Go(func() {
			if _, err := b.MergeApproved(ctx, "master", 42, maH, ref, max); err == nil {
				won.Add(1)
			} else if !errors.Is(err, ErrMergeApprovalUsed) {
				t.Error(err)
			}
		})
		all.Go(func() {
			if n, err := was(at); n == 1 {
				won.Add(1)
			} else if err != nil {
				t.Error(err)
			}
		})
	}
	all.Wait()
	if won.Load() != 1 {
		t.Fatalf("one yes used %d times", won.Load())
	}

	b, ref, at = mergeYes(t)
	b.r.ZAdd(ctx, MergeUsedKey(b.project), redis.Z{Score: 5, Member: "merge:1:old"}, redis.Z{Score: float64(time.Now().UnixMilli() - 1000), Member: "merge:2:new"})
	if _, err := before(b, func() { was(at) }).MergeApproved(ctx, "master", 42, maH, ref, max); !errors.Is(err, ErrMergeApprovalUsed) {
		t.Fatalf("used meanwhile: %v", err)
	}
	b.r.ZRem(ctx, MergeUsedKey(b.project), ref)
	short := time.Duration(time.Now().UnixMilli()-at)*time.Millisecond + 300*time.Millisecond
	if _, err := before(b, func() { time.Sleep(400 * time.Millisecond) }).MergeApproved(ctx, "master", 42, maH, ref, short); !errors.Is(err, ErrMergeApprovalExpired) {
		t.Fatalf("ended meanwhile: %v", err)
	}
	b.r.ZAdd(ctx, MergeUsedKey(b.project), redis.Z{Score: 5, Member: "merge:1:old"})
	if _, err := b.MergeApproved(ctx, "master", 42, maH, ref, max); err != nil {
		t.Fatal(err)
	}
	// The use is dated, and trims what is past its keep.
	if m := b.r.ZRange(ctx, MergeUsedKey(b.project), 0, -1).Val(); !slices.Equal(m, []string{"merge:2:new", ref}) {
		t.Fatalf("used %v", m)
	}
	if s := b.r.ZScore(ctx, MergeUsedKey(b.project), ref).Val(); time.Since(time.UnixMilli(int64(s))).Abs() > time.Minute {
		t.Fatalf("used at %v", s)
	}
	// One past its end is told so, whatever the merge queue's state.
	b.r.Del(ctx, MergeQueueKey(b.project))
	if _, err := b.MergeApproved(ctx, "master", 42, maH, ref, time.Nanosecond); !errors.Is(err, ErrMergeApprovalExpired) {
		t.Fatalf("ended: %v", err)
	}
}

// A promotion's use trims what is past its keep too; a ref no ask can have is no approval.
func TestPromotionUsedTrims(t *testing.T) {
	b, ctx := dialMerge(t), context.Background()
	askStates()["a promotion answered"].set(b)
	b.r.ZAdd(ctx, PromoteUsedKey(b.project), redis.Z{Score: 5, Member: "1-0"}, redis.Z{Score: float64(time.Now().UnixMilli() - 1000), Member: "2-0"})
	if _, err := b.PromotionApproved(ctx, "master", askSha, "no id"); !errors.Is(err, ErrPromoteNoApproval) {
		t.Fatalf("no id: %v", err)
	}
	if _, err := b.PromotionApproved(ctx, "master", askSha, "5-1"); err != nil {
		t.Fatal(err)
	}
	if m := b.r.ZRange(ctx, PromoteUsedKey(b.project), 0, -1).Val(); !slices.Equal(m, []string{"2-0", "5-1"}) {
		t.Fatalf("used %v", m)
	}
}

// Both proofs of a guardrail yes are written, or neither.
func TestYesProofsAreWrittenTogether(t *testing.T) {
	b, ctx := dialMerge(t), context.Background()
	var c broker.Change
	yesProof(&c, "mergeyes:pr1-a", maH, "charlie")
	yesProof(&c, "guardyes:pr1-a", maH, "charlie")
	for _, k := range []string{"mergeyes:pr1-a", "guardyes:pr1-a"} {
		b.r.Del(ctx, b.project+":mergeyes:pr1-a", b.project+":guardyes:pr1-a")
		b.r.HSet(ctx, b.project+":"+k, "head", maH2)
		if _, err := b.k.Apply(ctx, c); !errors.Is(err, broker.ErrConflict) {
			t.Fatalf("%s there: %v", k, err)
		}
		if n := b.r.Exists(ctx, b.project+":mergeyes:pr1-a", b.project+":guardyes:pr1-a").Val(); n != 1 || b.r.HGet(ctx, b.project+":"+k, "head").Val() != maH2 {
			t.Fatalf("%s there: %d proofs", k, n)
		}
	}
}

// An observer reads the asks and the open promotion.
func TestAsksReadByAnObserver(t *testing.T) {
	b, ctx := dialMerge(t), context.Background()
	askStates()["a promotion"].set(b)
	o := observerOf(t, b)
	if all, err := o.Asks(ctx); err != nil || len(all) != 1 || all[0].State != "open" {
		t.Errorf("asks %+v %v", all, err)
	}
	if rec, ok, err := o.PromoteOpen(ctx); err != nil || !ok || rec.Ask != "5-1" {
		t.Errorf("promotion %+v %v %v", rec, ok, err)
	}
}
