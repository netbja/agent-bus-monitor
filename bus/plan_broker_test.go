package bus

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
)

// planState is the plan's records as a test sets them; "" or nil is none.
type planState struct {
	plan, draft      string
	facts, unplanned map[string]string
	ignored, next    []string
}

func (s planState) set(b *Bus) {
	ctx, p := context.Background(), b.project
	pipe := b.r.TxPipeline()
	pipe.Del(ctx, PlanKey(p), PlanDraftKey(p), PlanFactsKey(p), PlanUnplannedKey(p), PlanIgnoreKey(p), PlanNextKey(p))
	for k, v := range map[string]string{PlanKey(p): s.plan, PlanDraftKey(p): s.draft} {
		if v != "" {
			pipe.Set(ctx, k, v, 0)
		}
	}
	for k, h := range map[string]map[string]string{PlanFactsKey(p): s.facts, PlanUnplannedKey(p): s.unplanned} {
		if len(h) > 0 {
			pipe.HSet(ctx, k, h)
		}
	}
	for _, m := range s.ignored {
		pipe.SAdd(ctx, PlanIgnoreKey(p), m)
	}
	for _, it := range s.next {
		pipe.RPush(ctx, PlanNextKey(p), it)
	}
	if _, err := pipe.Exec(ctx); err != nil {
		panic(err)
	}
}

const (
	planAt5  = `{"path":"p.json","commit":"c0","loaded_at":5,"tasks":["a","b"],"file":"{\"tasks\":[]}","later":"x"}`
	planAt6  = `{"path":"p.json","commit":"c1","loaded_at":6,"tasks":["a"],"file":"{}"}`
	draftOne = `{"plan":"v0","path":"d.json","commit":"c1","file":"f","build":"b","replaces":"","qid":"q","ask":"1-1","by":"master","at":5}`
	draftTwo = `{"plan":"v1","path":"d.json","commit":"c2","file":"f","build":"b","replaces":"","qid":"r","ask":"1-2","by":"master","at":6}`
)

// planStates are the records a rule can meet, by name.
func planStates() map[string]planState {
	entry := func(more string) string {
		return `{"source":"off-bus","title":"a \"fix\"","merged_at":7,"later":{"k":[1]}` + more + `}`
	}
	made := func(item, more string) string { return `{"item":"` + item + `","at":3,"by":"x"` + more + `}` }
	const person = `,"person":true`
	sorted := func(person string) string { return `,"sort":{"action":"next","by":"x","at":9` + person + `}` }
	open := planState{plan: planAt5, unplanned: map[string]string{"meta": `{"loaded_at":5,"notice":"n"}`, "pr:901": entry(`,"pr":901`), "req:other": entry(`,"pr":902`), "req:nopr": entry(``)},
		facts: map[string]string{"a": `{"pr":7,"note":"n","linked":4,"at":4,"later":"x"}`, "gone": `{"note":"of a task the plan dropped","at":1}`}}
	with := func(change func(s *planState)) planState {
		s := open
		s.facts, s.unplanned = maps.Clone(open.facts), maps.Clone(open.unplanned)
		change(&s)
		return s
	}
	by := func(person string) planState {
		return with(func(s *planState) {
			s.facts["a"] = `{"priority":"high","done":4,"head":"h","approved":"e","approved_qid":"check-1","ref":"b@c","attached":[` + made("pr:901", person) + `,` + made("req:x", "") + `]}`
			s.next = []string{made("req:x", ""), made("pr:901", person), made("req:other", person)}
			s.ignored = []string{"901", "902", "77"}
			if person != "" {
				s.ignored = append(s.ignored, "901:person", "77:person")
			}
		})
	}
	return map[string]planState{
		"no plan": {draft: draftOne}, "a plan alone": {plan: planAt5}, "listed": open,
		"listed, another plan": with(func(s *planState) { s.plan = planAt6 }), // the plan alone differs
		"done by master":       by(""), "done by the person": by(person),
		"sorted by master": with(func(s *planState) {
			s.unplanned["pr:901"], s.unplanned["req:other"] = entry(`,"pr":901`+sorted("")), entry(`,"pr":902`+sorted(""))
		}),
		"sorted by the person": with(func(s *planState) {
			s.unplanned["pr:901"], s.unplanned["req:other"] = entry(`,"pr":901`+sorted(person)), entry(`,"pr":902`+sorted(person))
			s.draft = draftTwo
		}),
		"judged for another load": with(func(s *planState) { s.plan = planAt6; s.unplanned["pr:901"] = entry(`,"pr":901` + sorted(person)) }),
		"judged before this load": with(func(s *planState) {
			s.unplanned["meta"] = `{"loaded_at":4}`
			s.unplanned["pr:901"] = entry(`,"pr":901` + sorted(person))
		}),
		"one attached, twice in the next plan": with(func(s *planState) {
			s.facts["a"] = `{"attached":[` + made("pr:901", "") + `]}`
			s.next = []string{made("pr:901", ""), "no JSON", made("pr:901", ""), made("pr:901", `,"title":"other"`)}
			s.unplanned["pr:55"], s.unplanned["pr:56"] = "no JSON", `"text"`
		}),
		"a corrupt meta":  with(func(s *planState) { s.unplanned["meta"] = "{" }),
		"corrupt entries": with(func(s *planState) { s.unplanned["pr:901"], s.unplanned["req:other"] = "{", entry(`,"sort":"master"`) }),
	}
}

// planRule is one rule of the family: as the builds before the broker interface
// ran it, script and Go around it, and as it is now. Each says what its caller is
// told.
type planRule struct {
	was, is func(b *Bus) string
	fenced  bool
}

// planMarks are the words Go gives the old scripts' marks.
var planMarks = map[string]string{"PLAN_DRAFT_CHANGED": ErrDraftChanged.Error(), "PLAN_DRAFT_RECORDED": ErrDraftRecorded.Error(),
	"PLAN_ACTIVE_CHANGED": ErrActiveChanged.Error(), "PLAN_NOT_APPROVED": ErrNotApproved.Error(), "PLAN_INPUT_CHANGED": ErrInputChanged.Error()}

func planTold(err error, v ...any) string {
	if err != nil {
		for mark, words := range planMarks {
			if strings.Contains(err.Error(), mark) {
				err = errors.New(words)
			}
		}
		if strings.Contains(err.Error(), "NOTHOLDER") {
			err = ErrNotHolder
		}
	}
	return told(err, v...)
}

func planKeys(b *Bus, names ...string) []string {
	for i, n := range names {
		names[i] = b.project + ":" + n
	}
	return names
}

func planRules() map[string]planRule {
	ctx := context.Background()
	rules := map[string]planRule{
		"load": {func(b *Bus) string {
			rec, _ := json.Marshal(PlanRecord{Path: "n.json", Commit: "c9", Tasks: []string{"a", "c"}, File: `{"x":[]}`})
			return planTold(planLoad.Run(ctx, b.r, planKeys(b, "plan", "plan:facts", "plan:ignore", "plan:draft", "plan:unplanned"), string(rec)).Err())
		}, func(b *Bus) string {
			return planTold(b.LoadPlan(ctx, "n.json", "c9", []byte(`{"x":[]}`), []string{"a", "c"}))
		}, false},
	}
	fact := func(name, task, op, value, by string, is func(b *Bus) (any, error)) {
		rules[name] = planRule{func(b *Bus) string {
			n, err := planFactSet.Run(ctx, b.r, planKeys(b, "plan", "plan:facts"), task, op, value, by).Int64()
			if err != nil && strings.Contains(err.Error(), "PLAN_NONE") {
				err = errors.New("no plan is loaded (a draft and the person's yes: agentbus plan draft <path>@<commit>, then plan load)")
			} else if err != nil && strings.Contains(err.Error(), "PLAN_TASK") {
				err = fmt.Errorf("task %q is not in the loaded plan", task)
			}
			return planTold(err, op != "prio" || n == 1)
		}, func(b *Bus) string {
			v, err := is(b)
			return planTold(err, v)
		}, false}
	}
	plain := func(err error) (any, error) { return true, err }
	head := strings.Repeat("a", 40)
	fact("link", "a", "link", "12", "", func(b *Bus) (any, error) { return plain(b.PlanLink(ctx, "a", 12)) })
	fact("link of a task gone", "zz", "link", "12", "", func(b *Bus) (any, error) { return plain(b.PlanLink(ctx, "zz", 12)) })
	fact("ref", "a", "ref", "x@"+head, "", func(b *Bus) (any, error) { return plain(b.PlanLinkRef(ctx, "a", "x@"+head)) })
	fact("done", "a", "done", "", "", func(b *Bus) (any, error) { return plain(b.PlanDone(ctx, "a")) })
	fact("done at a head", "a", "done", head, "", func(b *Bus) (any, error) { return plain(b.PlanDoneAt(ctx, "a", head)) })
	fact("done, approved", "a", "pdone", "5-5", "check-9", func(b *Bus) (any, error) { return plain(b.PlanDoneApproved(ctx, "a", "5-5", "check-9")) })
	fact("note", "b", "note", `an "é"`, "", func(b *Bus) (any, error) { return plain(b.PlanNote(ctx, "b", `an "é"`)) })
	fact("priority", "a", "prio", "high", "charlie", func(b *Bus) (any, error) { return b.SetPlanPriority(ctx, "a", "high", "charlie") })

	draft := func(name, prev string, next *PlanDraft) {
		rules[name] = planRule{func(b *Bus) string {
			rec := ""
			if next != nil {
				j, _ := json.Marshal(*next)
				rec = string(j)
			}
			return planTold(planDraftSet.Run(ctx, b.r, planKeys(b, "plan:draft"), prev, rec).Err())
		}, func(b *Bus) string {
			if next == nil {
				return planTold(b.DropPlanDraft(ctx, PlanDraft{raw: prev}))
			}
			return planTold(b.SetPlanDraft(ctx, *next, PlanDraft{raw: prev}))
		}, false}
	}
	d := &PlanDraft{Plan: "v2", Path: "e.json", Commit: "c3", File: "{}", Build: "<b>", QID: "s", Ask: "1-3", By: "architect"}
	draft("draft", "", d)
	draft("re-draft", draftOne, d)
	draft("draft dropped", draftTwo, nil)

	for _, act := range []string{SortAttach, SortNext, SortIgnore, SortUnattach, SortUnnext, SortUnignore} {
		for _, item := range []string{"pr:901", "req:other", "req:nopr", "pr:77"} {
			for _, s := range []Sort{{By: "master", Reason: "r"}, {By: "charlie", Person: true}} {
				if s.Action, s.Item = act, item; act == SortAttach || act == SortUnattach {
					s.Task = "a"
				}
				rules[act+" "+item+" by "+s.By] = planRule{func(b *Bus) string { return planTold(wasSorted(b, s)) }, func(b *Bus) string {
					changed, err := b.SortUnplanned(ctx, s)
					return planTold(err, changed)
				}, false}
			}
		}
	}
	rules["attach to a task gone"] = planRule{func(b *Bus) string {
		return planTold(wasSorted(b, Sort{Action: SortAttach, Item: "pr:1", Task: "zz", By: "charlie", Person: true}))
	}, func(b *Bus) string {
		changed, err := b.SortUnplanned(ctx, Sort{Action: SortAttach, Item: "pr:1", Task: "zz", By: "charlie", Person: true})
		return planTold(err, changed)
	}, false}

	items := []UnplannedItem{{Key: "pr:901", Source: UnplannedOffBus, PR: 901, Title: "again", MergedAt: 8}, {Key: "pr:903", Source: UnplannedOffBus, PR: 903}}
	for _, read := range []bool{true, false} {
		rules[fmt.Sprintf("a pass, forge read %v", read)] = planRule{func(b *Bus) string {
			js, _ := json.Marshal(items)
			forge := map[bool]string{true: "1", false: "0"}[read]
			return planTold(unplannedPut.Run(ctx, b.r, planKeys(b, "dispatch", "plan", "plan:unplanned"), "tok", 5, string(js), forge, "none").Err())
		}, func(b *Bus) string { return planTold(b.FencedPutUnplanned(ctx, "tok", 5, items, read, "none")) }, true}
	}
	return rules
}

// wasSorted is SortUnplanned around the old script.
func wasSorted(b *Bus, s Sort) (err error, changed bool) {
	person := map[bool]string{true: "1", false: "0"}[s.Person]
	pr, _ := strings.CutPrefix(s.Item, "pr:")
	if strings.HasPrefix(s.Item, "req:") {
		pr = "0"
	}
	var n int64
	n, err = unplannedSort.Run(context.Background(), b.r, planKeys(b, "plan", "plan:facts", "plan:ignore", "plan:next", "plan:unplanned"),
		s.Action, s.Item, s.Task, s.By, person, s.Reason, pr).Int64()
	if err == nil {
		return nil, n == 1
	}
	what := map[string]string{SortUnattach: "attached to " + s.Task, SortUnnext: "in the next plan", SortUnignore: "ignored"}[s.Action]
	for mark, words := range map[string]error{
		"PLAN_NONE": errors.New("no plan is loaded"), "PLAN_TASK": fmt.Errorf("task %q is not in the loaded plan", s.Task),
		"PLAN_PERSON_SORTED": fmt.Errorf("the person sorted %s: %w", s.Item, ErrPersonSorted), "PLAN_NO_PR": fmt.Errorf("%s: %w", s.Item, ErrSortNoPR),
		"PLAN_NOT_DONE":                    fmt.Errorf("%s is not %s: %w", s.Item, what, ErrSortNotDone),
		"PLAN_UNPLANNED_CORRUPT meta":      errors.New("plan:unplanned's meta is unreadable: its sort is unknown, nothing sorted (the next pass rewrites it)"),
		"PLAN_UNPLANNED_CORRUPT " + s.Item: fmt.Errorf("plan:unplanned's %s is unreadable: its sort is unknown, nothing sorted (the next pass rewrites it)", s.Item),
	} {
		if strings.Contains(err.Error(), mark) {
			return words, false
		}
	}
	return err, false
}

// planStored is what b's project holds of the plan, its times of now by name.
func planStored(b *Bus) string {
	ctx, p := context.Background(), b.project
	var out strings.Builder
	pipe := b.r.Pipeline()
	plan, draft := pipe.Get(ctx, PlanKey(p)), pipe.Get(ctx, PlanDraftKey(p))
	facts, unplanned := pipe.HGetAll(ctx, PlanFactsKey(p)), pipe.HGetAll(ctx, PlanUnplannedKey(p))
	next, ignored := pipe.LRange(ctx, PlanNextKey(p), 0, -1), pipe.SMembers(ctx, PlanIgnoreKey(p))
	pipe.Exec(ctx)
	fmt.Fprintf(&out, "plan %s\ndraft %s\n", sameJSON(plan.Val()), sameJSON(draft.Val()))
	for _, h := range []map[string]string{facts.Val(), unplanned.Val()} {
		for f, v := range h {
			h[f] = sameJSON(v)
		}
	}
	fmt.Fprintln(&out, "facts", facts.Val())
	fmt.Fprintln(&out, "unplanned", unplanned.Val())
	for _, it := range next.Val() {
		fmt.Fprintln(&out, "next", sameJSON(it))
	}
	slices.Sort(ignored.Val())
	fmt.Fprintln(&out, "ignored", ignored.Val())
	return aboutNow(out.String())
}

// sameJSON is s, a JSON object, its members sorted.
func sameJSON(s string) string {
	d := json.NewDecoder(strings.NewReader(s))
	d.UseNumber()
	var o map[string]any
	if d.Decode(&o) != nil {
		return s
	}
	j, _ := json.Marshal(o)
	return string(j)
}

// Each rule, on every state of the plan it can meet: it tells its caller, and
// stores, what the old script did. So it does when another client makes that state
// between its read and its write: it ends as the old script would, run after it.
func TestPlanLikeTheOldScripts(t *testing.T) {
	rules, states := planRules(), planStates()
	stated := slices.Sorted(maps.Keys(states))
	names := slices.Sorted(maps.Keys(rules))
	type pair struct{ was, is *Bus }
	free := make(chan pair, 4)
	for range cap(free) {
		free <- pair{leased(t), leased(t)}
	}
	var n, late atomic.Int64
	var all sync.WaitGroup
	for _, name := range names {
		on := <-free
		all.Go(func() {
			defer func() { free <- on }()
			for _, first := range stated {
				for _, then := range stated {
					met := likeTheOld(t, name, rules[name], on.was, on.is, states, first, then)
					if n.Add(1); met && first != then {
						late.Add(1)
					}
				}
			}
		})
	}
	all.Wait()
	if n.Load() < 5000 || late.Load() < 2000 {
		t.Fatalf("only %d cases, %d of them changed meanwhile", n.Load(), late.Load())
	}
	t.Logf("%d cases, %d changed meanwhile", n.Load(), late.Load())
}

// likeTheOld runs r on is, in state first, then another before its write, and its
// old script on was, in the state r went by. It says whether that was then.
func likeTheOld(t *testing.T, name string, r planRule, was, is *Bus, states map[string]planState, first, then string) (met bool) {
	states[first].set(is)
	b, on := is, first
	if first != then {
		b = before(is, func() { on = then; states[then].set(is) })
	}
	z := r.is(b)
	states[on].set(was)
	if a := r.was(was); a != z {
		t.Errorf("%s on %s, then %s: told %q, want %q", name, first, then, z, a)
	}
	if a, z := planStored(was), planStored(is); a != z {
		t.Errorf("%s on %s, then %s: stored\n%s\nwant\n%s", name, first, then, z, a)
	}
	return on == then
}

// draftSet makes b's project hold an approved draft of b alone over the plan of a
// and b, every id the same in every project, and gives what LoadPlanDraft hands its
// second part.
func draftSet(b *Bus) (draftLoadArgs, error) {
	ctx, p := context.Background(), b.project
	b.r.Del(ctx, BoardKey(p), VerdictsKey(p), MergeQueueKey(p), AsksKey(p), StreamKey(p, "cmd"))
	planStates()["done by master"].set(b)
	q := AskQuestion{Header: "h", Question: "q?", Options: []AskOption{{Label: "yes"}, {Label: "no"}}}
	d := PlanDraft{Plan: "v0", Path: "d.json", Commit: "c1", File: "f", Build: "b", Replaces: "p.json@c0", Ask: "1-1", By: "architect", At: 5}
	d.QID = PlanDraftQID(d.Path, []byte(d.File), []byte(d.Build), d.Replaces, nil)
	q.ID = d.QID
	put := func(v any) string { j, _ := json.Marshal(v); return string(j) }
	b.r.Set(ctx, PlanDraftKey(p), put(d), 0)
	b.r.HSet(ctx, AsksKey(p), d.Ask, put(AskDef{From: "architect", Questions: []AskQuestion{q}}), d.Ask+"|a|"+d.QID, `{"choice":"yes","by":"charlie","at":1}`)
	b.r.XAdd(ctx, &redis.XAddArgs{Stream: StreamKey(p, "cmd"), ID: "2-1", Values: map[string]any{"type": "reply", "ref": d.Ask, "qid": d.QID, "typed": "yes", "said": "yes"}})
	b.r.XAdd(ctx, &redis.XAddArgs{Stream: VerdictsKey(p), ID: "3-1", Values: map[string]any{"subject": "s"}})
	b.r.HSet(ctx, BoardKey(p), "a-impl", `{"state":"todo"}`)
	in, err := b.ReadDraftInputs(ctx, []DraftInput{{Kind: InputField, Key: BoardKey(p), Field: "a-impl"}, {Kind: InputField, Key: BoardKey(p), Field: "none"},
		{Kind: InputLastEntry, Key: VerdictsKey(p)}, {Kind: InputHashDigest, Key: MergeQueueKey(p)}, {Kind: InputHashDigest, Key: AsksKey(p)}})
	return draftLoadArgs{qid: d.QID, ask: d.Ask, path: d.Path, commit: d.Commit, file: d.File, build: d.Build, entry: "2-1", tasks: []string{"b"}, question: q, inputs: in}, err
}

// wasDraftLoaded is runPlanLoadDraft around the old script.
func wasDraftLoaded(b *Bus, a draftLoadArgs) error {
	rec, _ := json.Marshal(PlanRecord{Path: a.path, Commit: a.commit, Tasks: a.tasks, File: a.file, Approved: a.entry})
	labels := make([]string, len(a.question.Options))
	for i, o := range a.question.Options {
		labels[i] = o.Label
	}
	keys := planKeys(b, "plan", "plan:facts", "plan:ignore", "plan:draft", "asks", "cmd", "plan:unplanned")
	args := []any{a.qid, a.ask, a.path, a.file, a.build, a.entry, string(rec), a.question.Header, a.question.Question, strings.Join(labels, "\n"), "master,architect"}
	for _, x := range a.inputs {
		keys = append(keys, x.Key)
		args = append(args, x.Kind, x.Field, map[bool]string{true: "1", false: "0"}[x.Present], x.Value)
	}
	return planLoadDraft.Run(context.Background(), b.r, keys, args...).Err()
}

// An approved draft is loaded, or refused and nothing written, as the old script
// did, whatever changed since its approval was checked, or between the load's own
// read and its write.
func TestPlanLoadDraftLikeTheOldScript(t *testing.T) {
	was, is := leased(t), leased(t)
	ctx := context.Background()
	edit := func(key, field string, change func(o map[string]any)) func(b *Bus) {
		return func(b *Bus) {
			k := b.project + ":" + key
			raw := b.r.Get(ctx, k).Val()
			if field != "" {
				raw = b.r.HGet(ctx, k, field).Val()
			}
			o := map[string]any{}
			json.Unmarshal([]byte(raw), &o)
			change(o)
			j, _ := json.Marshal(o)
			if field != "" {
				b.r.HSet(ctx, k, field, j)
			} else {
				b.r.Set(ctx, k, j, 0)
			}
		}
	}
	member := func(key, field, name string, v any) func(b *Bus) {
		return edit(key, field, func(o map[string]any) { o[name] = v })
	}
	hset := func(key, field, v string) func(b *Bus) {
		return func(b *Bus) { b.r.HSet(ctx, b.project+":"+key, field, v) }
	}
	del := func(key string) func(b *Bus) { return func(b *Bus) { b.r.Del(ctx, b.project+":"+key) } }
	a, err := draftSet(is)
	if err != nil {
		t.Fatal(err)
	}
	answer := a.ask + "|a|" + a.qid
	other := a.question
	other.Question = "another?"
	loaded := 0
	noInputs := map[bool]string{true: ", no input", false: ""}
	for name, change := range map[string]func(b *Bus){
		"nothing": func(*Bus) {}, "the draft's time": member("plan:draft", "", "at", 6), "the draft's plan name": member("plan:draft", "", "plan", "x"),
		"the draft dropped": del("plan:draft"), "the draft's file": member("plan:draft", "", "file", "g"), "its build sheet": member("plan:draft", "", "build", "g"),
		"its path": member("plan:draft", "", "path", "g"), "its qid": member("plan:draft", "", "qid", "g"), "its ask": member("plan:draft", "", "ask", "1-9"),
		"its recorder": member("plan:draft", "", "by", "coder"), "its other drafter": member("plan:draft", "", "by", "master"), "what it replaces": member("plan:draft", "", "replaces", ""),
		"the plan cleared": del("plan"), "the plan loaded again": member("plan", "", "loaded_at", 9), "another plan": member("plan", "", "commit", "c7"),
		"the ask gone":     func(b *Bus) { b.r.HDel(ctx, AsksKey(b.project), a.ask) },
		"the ask's author": member("asks", a.ask, "from", "coder"), "the ask's title": member("asks", a.ask, "title", "t"),
		"the question's words":    member("asks", a.ask, "questions", []AskQuestion{other}),
		"the question twice":      member("asks", a.ask, "questions", []AskQuestion{a.question, other}),
		"the question twice, too": member("asks", a.ask, "questions", []AskQuestion{other, a.question}),
		"no question":             member("asks", a.ask, "questions", []AskQuestion{}),
		"the ask no JSON":         hset("asks", a.ask, `"x"`),
		"the answer gone":         func(b *Bus) { b.r.HDel(ctx, AsksKey(b.project), answer) },
		"the answer no":           member("asks", answer, "choice", "no"), "the answer withdrawn": member("asks", answer, "withdrawn", true),
		"the answer by the drafter": member("asks", answer, "by", "architect"), "the answer's time": member("asks", answer, "at", 2),
		"another ask":           hset("asks", "7-7", `{"from":"coder"}`),
		"the reply trimmed":     func(b *Bus) { b.r.XDel(ctx, StreamKey(b.project, "cmd"), a.entry) },
		"a board entry":         hset("board", "a-impl", `{"state":"done"}`),
		"a board entry, absent": hset("board", "none", ""),
		"another board entry":   hset("board", "z", "{}"),
		"a verdict": func(b *Bus) {
			b.r.XAdd(ctx, &redis.XAddArgs{Stream: VerdictsKey(b.project), ID: "4-1", Values: []string{"a", "b"}})
		},
		"the merge queue":          hset("mergequeue", "x", "y"),
		"a kept task's fact":       hset("plan:facts", "b", `{"note":"new"}`),
		"a dropped task's fact":    hset("plan:facts", "a", `{"note":"new"}`),
		"a fact where none was":    hset("plan:facts", "c", `{"note":"new"}`),
		"a PR ignored":             func(b *Bus) { b.r.SAdd(ctx, PlanIgnoreKey(b.project), "5") },
		"an item for the next one": func(b *Bus) { b.r.RPush(ctx, PlanNextKey(b.project), "{}") },
	} {
		for _, bare := range []bool{false, true} {
			for _, meanwhile := range []bool{false, true} {
				old, errOld := draftSet(was)
				now, errNow := draftSet(is)
				if errOld != nil || errNow != nil {
					t.Fatal(errOld, errNow)
				}
				if bare {
					old.inputs, now.inputs = nil, nil
				}
				change(was)
				b, met := is, true
				if meanwhile {
					met = false
					b = before(is, func() { met = true; change(is) })
				} else {
					change(is)
				}
				a, z := planTold(wasDraftLoaded(was, old)), planTold(b.runPlanLoadDraft(ctx, now))
				if a != z || !met {
					t.Errorf("%s%s, meanwhile %v: told %q, want %q", name, noInputs[bare], meanwhile, z, a)
				}
				if a, z := planStored(was), planStored(is); a != z {
					t.Errorf("%s%s, meanwhile %v: stored\n%s\nwant\n%s", name, noInputs[bare], meanwhile, z, a)
				}
				if !strings.HasPrefix(z, "refused") {
					loaded++
				}
			}
		}
	}
	if loaded < 20 {
		t.Fatalf("only %d loads went through", loaded)
	}
	// A reply that is no typed yes to that question.
	for _, change := range []string{"type", "ref", "qid", "typed", "said"} {
		now, err := draftSet(is)
		if err != nil {
			t.Fatal(err)
		}
		f := map[string]any{"type": "reply", "ref": now.ask, "qid": now.qid, "typed": "yes", "said": "yes", change: "x"}
		is.r.XAdd(ctx, &redis.XAddArgs{Stream: StreamKey(is.project, "cmd"), ID: "2-2", Values: f})
		now.entry = "2-2"
		if err := is.runPlanLoadDraft(ctx, now); !errors.Is(err, ErrNotApproved) {
			t.Errorf("another %s: %v", change, err)
		}
	}
}

// Many at once on one task, one list and one set, this build and older ones:
// nothing is lost, and one act done twice is told done once.
func TestPlanSortsManyAtOnce(t *testing.T) {
	b, ctx := leased(t), context.Background()
	planStates()["a plan alone"].set(b)
	const each = 16
	var all sync.WaitGroup
	var first [3]atomic.Int64
	for i := range each {
		for a, act := range []string{SortAttach, SortNext, SortIgnore} {
			s := Sort{Action: act, By: "charlie", Person: true}
			if act == SortAttach {
				s.Task = "a"
			}
			sorted := func(s Sort) (bool, error) { return b.SortUnplanned(ctx, s) }
			if i%2 == 1 {
				sorted = func(s Sort) (bool, error) { err, changed := wasSorted(b, s); return changed, err }
			}
			all.Go(func() {
				one, same := s, s
				one.Item, same.Item = fmt.Sprintf("pr:%d", i+1), "pr:999"
				if changed, err := sorted(one); err != nil || !changed {
					t.Errorf("%+v: %v %v", one, changed, err)
				}
				changed, err := sorted(same)
				if err != nil {
					t.Errorf("%+v: %v", same, err)
				}
				if changed {
					first[a].Add(1)
				}
			})
		}
	}
	all.Wait()
	facts, err1 := b.PlanFacts(ctx)
	next, err2 := b.PlanNext(ctx)
	ignored, err3 := b.PlanIgnored(ctx)
	if err := errors.Join(err1, err2, err3); err != nil {
		t.Fatal(err)
	}
	if len(facts["a"].Attached) != each+1 || len(next) != each+1 || len(ignored) != each+1 {
		t.Errorf("%d attached, %d in the next plan, %d ignored, want %d of each", len(facts["a"].Attached), len(next), len(ignored), each+1)
	}
	for a := range first {
		if n := first[a].Load(); n != 1 {
			t.Errorf("act %d on one item: done %d times", a, n)
		}
	}
}

// A pass is refused to a token that does not hold the lease, one lost between the
// read and the write included, whatever it would have written.
func TestPlanUnplannedNeedsTheLease(t *testing.T) {
	b, ctx := leased(t), context.Background()
	for name, s := range planStates() {
		s.set(b)
		was := everything(b)
		put := func(b *Bus, token string) error {
			return b.FencedPutUnplanned(ctx, token, 5, []UnplannedItem{{Key: "pr:1", Source: UnplannedOffBus}}, true, "")
		}
		if err := put(before(b, func() { b.r.Set(ctx, DispatchKey(b.project), "next", time.Minute) }), "tok"); !errors.Is(err, ErrNotHolder) {
			t.Errorf("%s, a lease lost meanwhile: %v", name, err)
		}
		b.r.Del(ctx, DispatchKey(b.project))
		if err := put(b, ""); !errors.Is(err, ErrNotHolder) {
			t.Errorf("%s, no lease and no token: %v", name, err)
		}
		if everything(b) != was {
			t.Errorf("%s: a refused pass wrote", name)
		}
		b.r.Set(ctx, DispatchKey(b.project), "tok", time.Minute)
		if err := put(b, "tok"); err != nil {
			t.Errorf("%s, the holder: %v", name, err)
		}
	}
}

// What a build after this one records about a task, and an empty list, stay as
// they are written.
func TestPlanFactsKeepWhatTheyDoNotKnow(t *testing.T) {
	b, ctx := leased(t), context.Background()
	b.r.Set(ctx, PlanKey(b.project), planAt5, 0)
	b.r.HSet(ctx, PlanFactsKey(b.project), "a", `{"later":[],"n":12345678901234567,"at":1}`)
	if err := b.PlanNote(ctx, "a", "x"); err != nil {
		t.Fatal(err)
	}
	if got := b.r.HGet(ctx, PlanFactsKey(b.project), "a").Val(); !strings.Contains(got, `"later":[]`) || !strings.Contains(got, `12345678901234567`) {
		t.Fatal(got)
	}
	b.r.HSet(ctx, PlanFactsKey(b.project), "a", "no JSON")
	if err := b.PlanDone(ctx, "a"); err == nil || b.r.HGet(ctx, PlanFactsKey(b.project), "a").Val() != "no JSON" {
		t.Fatalf("a fact that does not read was written over: %v", err)
	}
}

// An observer, who may read one record at a time, reads all of the plan.
func TestPlanReadByAnObserver(t *testing.T) {
	b, ctx := leased(t), context.Background()
	planStates()["done by the person"].set(b)
	o := observerOf(t, b)
	want, _ := b.PlanUnplanned(ctx)
	if got, err := o.PlanUnplanned(ctx); err != nil || len(got.Items) != 3 || len(want.Items) != 3 {
		t.Errorf("unplanned %+v %v", got, err)
	}
	if got, err := o.PlanNext(ctx); err != nil || len(got) != 3 {
		t.Errorf("next %v %v", got, err)
	}
	if got, err := o.PlanIgnored(ctx); err != nil || len(got) != 3 {
		t.Errorf("ignored %v %v", got, err)
	}
	if got, err := o.ReadDraftInputs(ctx, []DraftInput{{Kind: InputField, Key: PlanFactsKey(b.project), Field: "a"}, {Kind: InputHashDigest, Key: PlanFactsKey(b.project)}}); err != nil || !got[0].Present || got[1].Value == HashDigest(nil) {
		t.Errorf("inputs %v %v", got, err)
	}
}
