package bus

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
)

// agentRules are the agents' rules, as this build and an older one have them.
type agentRules interface {
	DeclareHandoff(ctx context.Context, agent, reportID string, who AgentIdent) (Handoff, error)
	FencedDeleteHandoff(ctx context.Context, token, agent string, h Handoff) error
	FencedReserveClear(ctx context.Context, token, agent string, h Handoff) (int64, bool, error)
	ParkIntent(ctx context.Context, role, reportID string, who AgentIdent, by, build string) (Park, error)
	FencedParkStop(ctx context.Context, token, role string, p Park) ([]string, error)
	FencedParkDone(ctx context.Context, token, role string, p Park) error
	BeginAutoRetire(ctx context.Context, token, role, nonce string, oldStart uint64, ev SwapEvent) (string, error)
	AutoRetireHeld(ctx context.Context, token, role, nonce string) (bool, error)
	EndAutoRetire(ctx context.Context, token, role, nonce string) error
	FencedLogSwap(ctx context.Context, token string, e SwapEvent) error
	FencedRetireSwap(ctx context.Context, token string, e SwapEvent) error
	BeginAutoPop(ctx context.Context, token, nonce string, a AutoPopBegin) error
	EndAutoPop(ctx context.Context, token, role, nonce string, started bool, reason string) error
	RefuseAutoPop(ctx context.Context, token, role, nonce, reason string) error
	AutoPopEnded(ctx context.Context, token, role, id string) error
	AutoPopDecline(ctx context.Context, token, role, reason, trigger string, waiting int) error
	AutoPopRegistered(ctx context.Context, token, role string) error
	BeginSelfRepair(ctx context.Context, token, role, nonce string, ev SwapEvent) error
	BeginRebootRelaunch(ctx context.Context, token, role, nonce string, ev SwapEvent) error
	BeginParkWake(ctx context.Context, token, role, nonce string, ev SwapEvent) error
	SelfRepairHeld(ctx context.Context, token, role, nonce string) (bool, error)
	EndSelfRepair(ctx context.Context, token, role, nonce string) error
	LogWouldRelaunch(ctx context.Context, token string, ev SwapEvent) error
	FinishSelfRepairOwing(ctx context.Context, token, nonce string, ev SwapEvent, owed string) error
	MarkCrashLoop(ctx context.Context, token, role string) (bool, error)
	ResetSelfRepair(ctx context.Context, role string) (bool, error)
	AckSelfRepairOwed(ctx context.Context, token string, o Owed) error
	RenewSwap(ctx context.Context, role string, in SwapIntent) error
	EndOwnSwap(ctx context.Context, role string, in SwapIntent) error
	BeginSwap(ctx context.Context, role string, in SwapIntent, ev ...SwapEvent) error
	LogSwap(ctx context.Context, e SwapEvent) error
	FinishSwap(ctx context.Context, e SwapEvent, fb *FallbackRecord) error
	FinishReload(ctx context.Context, e SwapEvent) error
	RetireSwap(ctx context.Context, e SwapEvent) error
	CloseGate(ctx context.Context, agent, ref, meta, by, note string, person bool) (bool, error)
	CloseReviewGates(ctx context.Context, reviewer, author, subject, ref string) ([]string, error)
	OpenChallenge(ctx context.Context, agent, ref, meta string) error
}

var _, _ agentRules = (*Bus)(nil), oldBus{}

// agentRule is do by either build, what it tells with its times of now by name.
func agentRule(do func(b agentRules) (error, []any)) askRule {
	tell := func(b *Bus, by agentRules) string {
		err, v := do(by)
		return aboutNow(conductorTold(b, err, v...))
	}
	return askRule{func(b *Bus) string { return tell(b, oldBus{b}) }, func(b *Bus) string { return tell(b, b) }}
}

type entry struct {
	id   string
	text map[string]any
}

// agentState is a state of the agents' records. Of the cmd journal coder has read
// the first read entries, or has no reader when that is -1, and acknowledged the
// first acked; trimmed are entries it was handed and that are gone.
type agentState struct {
	values      map[string]string
	maps        map[string]map[string]string
	journals    map[string][]entry
	read, acked int
	trimmed     []string
}

func (s agentState) set(b *Bus) {
	ctx, p := context.Background(), b.project+":"
	pipe := b.r.TxPipeline()
	pipe.Del(ctx, append(b.r.Keys(ctx, p+"*").Val(), p+"none")...)
	for k, v := range s.values {
		pipe.Set(ctx, p+k, v, 0)
	}
	for k, h := range s.maps {
		pipe.HSet(ctx, p+k, h)
	}
	for k, es := range s.journals {
		for _, e := range es {
			pipe.XAdd(ctx, &redis.XAddArgs{Stream: p + k, ID: e.id, Values: e.text})
		}
	}
	if s.read >= 0 {
		pipe.XGroupCreateMkStream(ctx, p+"cmd", "coder", "0")
	}
	if s.read > 0 {
		pipe.XReadGroup(ctx, &redis.XReadGroupArgs{Group: "coder", Consumer: "c", Streams: []string{p + "cmd", ">"}, Count: int64(s.read)})
	}
	for _, e := range s.journals["cmd"][:max(0, s.acked)] {
		pipe.XAck(ctx, p+"cmd", "coder", e.id)
	}
	if len(s.trimmed) > 0 {
		pipe.XDel(ctx, p+"cmd", s.trimmed...)
	}
	if _, err := pipe.Exec(ctx); err != nil {
		panic(err)
	}
}

// agentFamily is some rules and the states they can meet.
type agentFamily struct {
	rules  map[string]askRule
	states map[string]agentState
}

// sets makes each state; those met alone are left to the rules run alone.
func (f agentFamily) sets() map[string]func(*Bus) {
	out := map[string]func(*Bus){}
	for name, s := range f.states {
		if !strings.HasSuffix(name, leaseLost) && name != reportOfAnother {
			out[name] = s.set
		}
	}
	return out
}

// Two kinds of state a rule meets alone: with each of the others its lease is lost,
// and an entry of a journal, once there, has the same fields for good.
const reportOfAnother = "declared, the report of another"
const leaseLost = ", the lease lost"

var (
	agentSelf  = AgentIdent{PID: 42, PIDStart: 1766500000123457, Session: "session-0001", Client: "claude-code"}
	agentHand  = Handoff{Report: "5-1", Session: agentSelf.Session, PID: 42, PIDStart: agentSelf.PIDStart, At: 77}
	agentPark  = Park{PID: 42, PIDStart: agentSelf.PIDStart, At: 77}
	agentSwap  = SwapIntent{ToProfile: "b", By: "master", OldPID: 42, Nonce: "n1"}
	agentText  = `do <it> & "é"`
	agentTimes = time.Now() // when the fixtures' times are from, far from the tests' own
)

// agentMs is a time ago, agentID an entry's id then. A state's times are an hour or
// more from every limit the rules know, so none passes one while the tests run: what
// is recent is an hour ahead.
func agentMs(ago time.Duration) string {
	return strconv.FormatInt(agentTimes.Add(-ago).UnixMilli(), 10)
}
func agentID(ago time.Duration, n int) string { return agentMs(ago) + "-" + strconv.Itoa(n) }

const agentRegistered = `{"state":"idle","pid":42,"pid_start":1766500000123457,"ident_session":"session-0001","later":{"x":"<"}}`

// agentFamilies are the rules as called with tok, the holder's lease being "tok".
func agentFamilies(tok string) map[string]agentFamily {
	ctx := context.Background()
	type fields = map[string]string
	ready := func(more ...func(*agentState)) agentState {
		s := agentState{values: fields{"dispatch": "tok"}, maps: map[string]map[string]string{"agents": {"coder": agentRegistered, "docs": "{}"}},
			journals: map[string][]entry{"report": {{"5-1", map[string]any{"agent": "coder"}}, {"5-2", map[string]any{"agent": "foureyes"}}}}, read: -1}
		for _, f := range more {
			f(&s)
		}
		return s
	}
	value := func(k, v string) func(*agentState) { return func(s *agentState) { s.values[k] = v } }
	field := func(k, f, v string) func(*agentState) {
		return func(s *agentState) {
			if s.maps[k] == nil {
				s.maps[k] = fields{}
			}
			s.maps[k][f] = v
		}
	}
	only := func(k string, h fields) func(*agentState) {
		return func(s *agentState) {
			if s.maps[k] = h; h == nil {
				delete(s.maps, k)
			}
		}
	}
	with := func(states map[string]agentState) map[string]agentState {
		out := map[string]agentState{"nothing yet": ready(), "another's lease": ready(value("dispatch", "other")), "no lease": ready(func(s *agentState) { delete(s.values, "dispatch") })}
		for name, s := range states {
			out[name] = s
			lost := s
			lost.values = maps.Clone(s.values)
			lost.values["dispatch"] = "other"
			out[name+leaseLost] = lost
		}
		return out
	}
	intent := func(kind, nonce string) string {
		return `{"kind":"` + kind + `","nonce":"` + nonce + `","by":"dispatch"}`
	}

	// The hand-off.
	handoff := agentFamily{map[string]askRule{
		"declare": agentRule(func(b agentRules) (error, []any) {
			h, err := b.DeclareHandoff(ctx, "coder", "5-1", agentSelf)
			return err, []any{h}
		}),
		"declare on another's report": agentRule(func(b agentRules) (error, []any) {
			h, err := b.DeclareHandoff(ctx, "coder", "5-2", agentSelf)
			return err, []any{h}
		}),
		"delete": agentRule(func(b agentRules) (error, []any) { return b.FencedDeleteHandoff(ctx, tok, "coder", agentHand), nil }),
		"reserve": agentRule(func(b agentRules) (error, []any) {
			at, ok, err := b.FencedReserveClear(ctx, tok, "coder", agentHand)
			return err, []any{at, " ", ok}
		}),
		"reserve one of tomorrow": agentRule(func(b agentRules) (error, []any) {
			h := agentHand
			h.At = agentTimes.Add(24 * time.Hour).UnixMilli()
			at, ok, err := b.FencedReserveClear(ctx, tok, "coder", h)
			return err, []any{at, " ", ok}
		}),
	}, map[string]agentState{}}
	declared := field("handoff", "coder", `{"report":"5-1","session":"session-0001","pid":42,"pid_start":1766500000123457,"at":77,"later":1}`)
	status := func(n int) func(*agentState) {
		return func(s *agentState) {
			for i := range n {
				s.journals["status"] = append(s.journals["status"], entry{fmt.Sprintf("9-%d", i+1), map[string]any{"agent": "coder", "state": "working"}})
			}
		}
	}
	for name, s := range map[string]agentState{
		"declared":                          ready(declared),
		"declared, statuses":                ready(declared, status(3)),
		"declared, cleared before":          ready(declared, status(1), field("quota", "clear:coder", "session-0000|5|5-1|0-0|0")),
		"cleared already":                   ready(declared, status(1), field("quota", "clear:coder", "session-0001|5|5-1|0-0|0")),
		"another session cleared, longer":   ready(declared, field("quota", "clear:coder", "session-00012|5|5-1|0-0|0")),
		"declared, the report gone":         ready(declared, func(s *agentState) { delete(s.journals, "report") }),
		reportOfAnother:                     ready(declared, func(s *agentState) { s.journals["report"] = []entry{{"5-1", map[string]any{"agent": "docs"}}} }),
		"declared again":                    ready(field("handoff", "coder", `{"report":"5-1","at":78}`)),
		"declared with another report":      ready(field("handoff", "coder", `{"report":"5-2","at":77}`)),
		"declared with no time":             ready(field("handoff", "coder", `{"report":"5-1"}`)),
		"declared, REPORT":                  ready(field("handoff", "coder", `{"REPORT":"5-1","at":77}`)),
		"declared for tomorrow":             ready(field("handoff", "coder", `{"report":"5-1","at":`+strconv.FormatInt(agentTimes.Add(24*time.Hour).UnixMilli(), 10)+`}`)),
		"a corrupt hand-off":                ready(field("handoff", "coder", "{")),
		"another process":                   ready(field("agents", "coder", strings.Replace(agentRegistered, "123457", "123458", 1))),
		"another session":                   ready(field("agents", "coder", strings.Replace(agentRegistered, "0001", "0002", 1))),
		"a corrupt registration":            ready(field("agents", "coder", "[")),
		"a registration of capitals":        ready(field("agents", "coder", strings.Replace(agentRegistered, `"pid"`, `"PID"`, 1))),
		"no registration":                   ready(only("agents", nil)),
		"declared, the registration a list": ready(declared, field("agents", "coder", "[]")),
	} {
		handoff.states[name] = s
	}
	handoff.states = with(handoff.states)

	// The park.
	stop := func(p Park) askRule {
		return agentRule(func(b agentRules) (error, []any) {
			held, err := b.FencedParkStop(ctx, tok, "coder", p)
			return err, []any{strings.Join(held, "; ")}
		})
	}
	intentTo := func(report string, who AgentIdent) askRule {
		return agentRule(func(b agentRules) (error, []any) {
			p, err := b.ParkIntent(ctx, "coder", report, who, ParkByIdle, "v1.2-3")
			return err, []any{p}
		})
	}
	other := agentSelf
	other.PID = 43
	later := agentPark
	later.At = 78
	park := agentFamily{map[string]askRule{"intent": intentTo("5-1", agentSelf), "intent on another's report": intentTo("5-2", agentSelf), "intent of another process": intentTo("5-1", other),
		"stop": stop(agentPark), "stop of a later intent": stop(later),
		"done": agentRule(func(b agentRules) (error, []any) { return b.FencedParkDone(ctx, tok, "coder", agentPark), nil })}, map[string]agentState{}}
	const parked = `{"session":"session-0001","profile":"","client":"c","build":"b","report":"5-1","pid":42,"pid_start":1766500000123457,"at":77,"by":"self"`
	resume := field("resume", "coder", `{"session":"session-0001","profile":"fast","at":1}`)
	asked := field("park", "coder", parked+`}`)
	stopping := field("park", "coder", parked+`,"stopping":true,"later":"<"}`)
	cmds := func(read, acked int, trimmed ...string) func(*agentState) {
		return func(s *agentState) {
			s.read, s.acked, s.trimmed = read, acked, trimmed
			to := func(target string, more ...any) map[string]any {
				m := map[string]any{"from": "master", "target": target, "type": CmdDirective, "command": "x"}
				for i := 0; i < len(more); i += 2 {
					m[more[i].(string)] = more[i+1]
				}
				return m
			}
			s.journals["cmd"] = []entry{{agentID(25*time.Hour, 1), to("coder")}, {agentID(25*time.Hour, 2), to("docs")}, {agentID(23*time.Hour, 1), to("coder", "wake", "no")},
				{agentID(23*time.Hour, 2), to("coder")}, {agentID(time.Hour, 1), to("docs")}, {agentID(time.Hour, 2), to("coder")}, {agentID(time.Hour, 3), to("coder", "wake", "yes")}}
		}
	}
	for name, more := range map[string][]func(*agentState){
		"":                              nil,
		", no cmd read":                 {cmds(-1, 0)},
		", a reader of nothing":         {cmds(0, 0)},
		", some read":                   {cmds(4, 0)},
		", some read, acknowledged":     {cmds(4, 4)},
		", all read":                    {cmds(7, 0)},
		", all read, one left":          {cmds(7, 6)},
		", all read, acknowledged":      {cmds(7, 7)},
		", the last ones trimmed":       {cmds(7, 5, agentID(time.Hour, 2), agentID(time.Hour, 3))},
		", old ones trimmed":            {cmds(2, 0, agentID(25*time.Hour, 1), agentID(25*time.Hour, 2))},
		", another's read ones trimmed": {cmds(5, 4, agentID(time.Hour, 1))},
		", a request accepted":          {field("board", "t1", `{"state":"accepted","request":{"target":"coder"}}`), field("board", "t0", "{")},
		", another's request accepted":  {field("board", "t1", `{"state":"accepted","request":{"target":"docs"}}`), field("board", "t2", `{"state":"done","request":{"target":"coder"}}`), field("board", "t3", `{"state":"accepted"}`)},
	} {
		park.states["ready"+name] = ready(append(more, resume)...)
		park.states["asked"+name] = ready(append(more, resume, asked)...)
		park.states["stopping"+name] = ready(append(more, resume, stopping)...)
	}
	for name, s := range map[string]agentState{
		"ready, another process":        ready(resume, field("agents", "coder", `{"pid":43,"pid_start":1766500000123457,"ident_session":"session-0001"}`)),
		"ready, the report gone":        ready(resume, func(s *agentState) { delete(s.journals, "report") }),
		"asked, another process":        ready(asked, field("agents", "coder", `{"pid":43,"pid_start":1766500000123457}`)),
		"asked, another start":          ready(asked, field("agents", "coder", `{"pid":42,"pid_start":1766500000123458}`)),
		"asked, no registration":        ready(asked, only("agents", nil)),
		"asked, a corrupt registration": ready(asked, field("agents", "coder", "{")),
		"stopping, another process":     ready(stopping, field("agents", "coder", `{"pid":43}`)),
		"parked":                        ready(field("park", "coder", parked+`,"stopping":true,"parked":true}`)),
		"asked later":                   ready(field("park", "coder", strings.Replace(parked, `"at":77`, `"at":78`, 1)+`,"stopping":true}`)),
		"a corrupt park":                ready(field("park", "coder", "x")),
		"the resume of another session": ready(field("resume", "coder", `{"session":"session-0002","profile":""}`)),
		"a resume of its own profile":   ready(field("resume", "coder", `{"session":"session-0001","profile":""}`)),
		"a resume with no profile":      ready(field("resume", "coder", `{"session":"session-0001"}`)),
		"a resume of a bad profile":     ready(field("resume", "coder", `{"session":"session-0001","profile":"A b"}`)),
		"a resume of a number":          ready(field("resume", "coder", `{"session":"session-0001","profile":7}`)),
		"a corrupt resume":              ready(field("resume", "coder", "{")),
	} {
		park.states[name] = s
	}
	park.states = with(park.states)

	// The dispatcher's start of a pop.
	begin := func(f func(*AutoPopBegin)) askRule {
		a := AutoPopBegin{Role: "coder", Profile: "fast", AutoPop: "any", Live: []string{"docs", "docs"}, LiveMax: 3, TriggerID: "7-7", TriggerType: CmdDirective, Sender: "master", Waiting: 2}
		if f != nil {
			f(&a)
		}
		return agentRule(func(b agentRules) (error, []any) { return b.BeginAutoPop(ctx, tok, "n1", a), nil })
	}
	pop := agentFamily{map[string]askRule{
		"begin": begin(nil), "begin, off": begin(func(a *AutoPopBegin) { a.AutoPop = "" }), "begin, registered": begin(func(a *AutoPopBegin) { a.Registered = true }),
		"begin, one live at most": begin(func(a *AutoPopBegin) { a.LiveMax = 1 }), "begin, registered, off": begin(func(a *AutoPopBegin) { a.Registered, a.AutoPop = true, "" }),
		"begin of a bad sender": begin(func(a *AutoPopBegin) { a.Sender, a.Live = "A b", nil }),
		"end started":           agentRule(func(b agentRules) (error, []any) { return b.EndAutoPop(ctx, tok, "coder", "n1", true, ""), nil }),
		"end failed":            agentRule(func(b agentRules) (error, []any) { return b.EndAutoPop(ctx, tok, "coder", "n1", false, agentText), nil }),
		"end refused":           agentRule(func(b agentRules) (error, []any) { return b.RefuseAutoPop(ctx, tok, "coder", "n1", agentText), nil }),
		"ended":                 agentRule(func(b agentRules) (error, []any) { return b.AutoPopEnded(ctx, tok, "coder", "8-8"), nil }),
		"declined": agentRule(func(b agentRules) (error, []any) {
			return b.AutoPopDecline(ctx, tok, "coder", agentText, "7-7", 3), nil
		}),
		"registered": agentRule(func(b agentRules) (error, []any) { return b.AutoPopRegistered(ctx, tok, "coder"), nil }),
	}, map[string]agentState{}}
	hours := func(n int) string {
		var out []string
		for i := n; i > 0; i-- {
			out = append(out, agentMs(time.Duration(i)*time.Hour))
		}
		return strings.Join(out, ",")
	}
	running := fields{"run:coder": "n1", "pend:coder": agentMs(-time.Hour), "starts:coder": hours(2) + "," + agentMs(-time.Hour), "fails:coder": "1", "rec:coder": "{}", "run:docs": "n2"}
	again := maps.Clone(running)
	again["starts:coder"] = running["pend:coder"]
	noPend := maps.Clone(running)
	delete(noPend, "pend:coder")
	noStarts := maps.Clone(running)
	delete(noStarts, "starts:coder")
	for name, h := range map[string]fields{
		"started before":          {"starts:coder": hours(3), "fails:docs": "9"},
		"started a day before":    {"starts:coder": agentMs(25*time.Hour) + ",x,," + agentMs(23*time.Hour)},
		"started just now":        {"starts:coder": agentMs(-time.Hour)},
		"started eight times":     {"starts:coder": hours(8)},
		"started seven times":     {"starts:coder": hours(7)},
		"failed once":             {"fails:coder": "1"},
		"failed twice":            {"fails:coder": "2"},
		"another starting":        {"pend:security": agentMs(-time.Hour)},
		"two others starting":     {"pend:security": agentMs(-time.Hour), "pend:archi": agentMs(-time.Hour), "pend:docs": agentMs(-time.Hour), "pend:coder": agentMs(-time.Hour)},
		"others starting long":    {"pend:security": agentMs(time.Hour), "pend:archi": "x", "pend:": agentMs(-time.Hour), "run:archi": agentMs(-time.Hour)},
		"running":                 running,
		"running, its only start": again,
		"running, begun never":    noPend,
		"running, no starts":      noStarts,
	} {
		pop.states[name] = ready(only("autopop", h))
	}
	for name, s := range map[string]agentState{
		"held by the person":         ready(field("pophold", "coder", "{}")),
		"another held":               ready(field("pophold", "docs", "{}")),
		"a swap's intent":            ready(value("swap:coder", intent("", "n9"))),
		"running, its intent":        ready(only("autopop", running), value("swap:coder", intent(SwapKindAutoPop, "n1"))),
		"running, another's intent":  ready(only("autopop", running), value("swap:coder", intent(SwapKindAutoPop, "n2"))),
		"running, a retire's intent": ready(only("autopop", running), value("swap:coder", intent(SwapKindRetire, "n1"))),
		"running, a corrupt intent":  ready(only("autopop", running), value("swap:coder", "{")),
	} {
		pop.states[name] = s
	}
	pop.states = with(pop.states)

	// The self-repair.
	ev := SwapEvent{Role: "coder", By: "dispatch", OldPID: 42, OldPane: "p1", Episode: "42:7", Reason: agentText}
	finish := func(event, owed string) askRule {
		e := ev
		e.Event = event
		return agentRule(func(b agentRules) (error, []any) { return b.FinishSelfRepairOwing(ctx, tok, "n1", e, owed), nil })
	}
	repair := agentFamily{map[string]askRule{
		"begin":               agentRule(func(b agentRules) (error, []any) { return b.BeginSelfRepair(ctx, tok, "coder", "n1", ev), nil }),
		"begin, reboot":       agentRule(func(b agentRules) (error, []any) { return b.BeginRebootRelaunch(ctx, tok, "coder", "n1", ev), nil }),
		"begin, a parked one": agentRule(func(b agentRules) (error, []any) { return b.BeginParkWake(ctx, tok, "coder", "n1", ev), nil }),
		"held": agentRule(func(b agentRules) (error, []any) {
			ok, err := b.SelfRepairHeld(ctx, tok, "coder", "n1")
			return err, []any{ok}
		}),
		"end":                agentRule(func(b agentRules) (error, []any) { return b.EndSelfRepair(ctx, tok, "coder", "n1"), nil }),
		"would":              agentRule(func(b agentRules) (error, []any) { return b.LogWouldRelaunch(ctx, tok, ev), nil }),
		"finish, relaunched": finish(SwapRelaunched, ""), "finish, failed": finish(SwapFailed, ""), "finish, failed, owed": finish(SwapFailed, agentText), "finish, warning, owed": finish(SwapWarning, "x"),
		"crash loop": agentRule(func(b agentRules) (error, []any) {
			ok, err := b.MarkCrashLoop(ctx, tok, "coder")
			return err, []any{ok}
		}),
		"reset": agentRule(func(b agentRules) (error, []any) { ok, err := b.ResetSelfRepair(ctx, "coder"); return err, []any{ok} }),
		"ack": agentRule(func(b agentRules) (error, []any) {
			return b.AckSelfRepairOwed(ctx, tok, Owed{Role: "coder", ID: "3-3", Field: "owed:coder:3-3", Value: agentText}), nil
		}),
	}, map[string]agentState{}}
	many := func(n int, item func(i int) string) string {
		var out []string
		for i := range n {
			out = append(out, item(i))
		}
		return strings.Join(out, ",")
	}
	for name, h := range map[string]fields{
		"attempts":        {"attempts:coder": agentMs(25*time.Hour) + ",r" + agentMs(25*time.Hour) + "," + agentMs(23*time.Hour) + ",r" + agentMs(time.Hour) + ",x,,rr5"},
		"many attempts":   {"attempts:coder": many(attemptsHardMax, func(i int) string { return agentMs(time.Hour) })},
		"failures":        {"failed:coder": "1:1,,2:2", "attempts:docs": "5", "failed:docs": "3:3"},
		"many failures":   {"failed:coder": many(selfRepairListMax, func(i int) string { return fmt.Sprintf("%d:1", i) })},
		"no failure left": {"failed:coder": ""},
		"a crash loop":    {"crashloop:coder": "5", "attempts:coder": "5", "failed:coder": "1:1", "crashloop:docs": "6"},
		"owed":            {"owed:coder:3-3": agentText, "owed:coder:3-4": agentText},
		"owed another":    {"owed:coder:3-3": "y"},
	} {
		repair.states[name] = ready(only("selfrepair", h))
	}
	for name, s := range map[string]agentState{
		"its intent":                 ready(value("swap:coder", intent(SwapKindSelfRepair, "n1"))),
		"its intent, failures":       ready(value("swap:coder", intent(SwapKindSelfRepair, "n1")), field("selfrepair", "failed:coder", "1:1")),
		"another's intent":           ready(value("swap:coder", intent(SwapKindSelfRepair, "n2"))),
		"a retire's intent":          ready(value("swap:coder", intent(SwapKindRetire, "n1"))),
		"an intent of KIND":          ready(value("swap:coder", `{"KIND":"self-repair","nonce":"n1"}`)),
		"a corrupt intent":           ready(value("swap:coder", "{")),
		"no registration":            ready(only("agents", nil)),
		"no registration, an intent": ready(only("agents", nil), value("swap:coder", intent(SwapKindSelfRepair, "n1"))),
	} {
		repair.states[name] = s
	}
	repair.states = with(repair.states)

	// The swap, the retire and the gates.
	reload := agentSwap
	reload.Kind = SwapKindReload
	swapEnd := SwapEvent{Role: "coder", ToProfile: "b", By: "master", Reason: agentText, NewPID: 43}
	retired := SwapEvent{Role: "coder", Event: SwapRetire, By: "dispatch", OldPID: 42, Forgot: "true"}
	swap := agentFamily{map[string]askRule{
		"renew":          agentRule(func(b agentRules) (error, []any) { return b.RenewSwap(ctx, "coder", agentSwap), nil }),
		"end":            agentRule(func(b agentRules) (error, []any) { return b.EndOwnSwap(ctx, "coder", agentSwap), nil }),
		"begin":          agentRule(func(b agentRules) (error, []any) { return b.BeginSwap(ctx, "coder", agentSwap), nil }),
		"begin a reload": agentRule(func(b agentRules) (error, []any) { return b.BeginSwap(ctx, "coder", reload, swapEnd), nil }),
		"log": agentRule(func(b agentRules) (error, []any) {
			e := swapEnd
			e.Event = SwapWarning
			return b.LogSwap(ctx, e), nil
		}),
		"finish": agentRule(func(b agentRules) (error, []any) {
			return b.FinishSwap(ctx, swapEnd, &FallbackRecord{OwnProfile: "a", Profile: "b", Reason: agentText, Since: 5}), nil
		}),
		"finish, back":   agentRule(func(b agentRules) (error, []any) { return b.FinishSwap(ctx, swapEnd, nil), nil }),
		"retire":         agentRule(func(b agentRules) (error, []any) { return b.RetireSwap(ctx, retired), nil }),
		"retire, fenced": agentRule(func(b agentRules) (error, []any) { return b.FencedRetireSwap(ctx, tok, retired), nil }),
		"log, fenced":    agentRule(func(b agentRules) (error, []any) { return b.FencedLogSwap(ctx, tok, retired), nil }),
		"auto-retire": agentRule(func(b agentRules) (error, []any) {
			v, err := b.BeginAutoRetire(ctx, tok, "coder", "n1", 7, retired)
			return err, []any{v}
		}),
		"auto-retire, held": agentRule(func(b agentRules) (error, []any) {
			ok, err := b.AutoRetireHeld(ctx, tok, "coder", "n1")
			return err, []any{ok}
		}),
		"auto-retire, end": agentRule(func(b agentRules) (error, []any) { return b.EndAutoRetire(ctx, tok, "coder", "n1"), nil }),
		"reloaded":         agentRule(func(b agentRules) (error, []any) { return b.FinishReload(ctx, swapEnd), nil }),
		"a verdict": agentRule(func(b agentRules) (error, []any) {
			closed, err := b.CloseReviewGates(ctx, "coder", "docs", "x", "r1")
			return err, []any{closed}
		}),
		"challenge": agentRule(func(b agentRules) (error, []any) { return b.OpenChallenge(ctx, "coder", "r1", "docs|"+agentText), nil }),
		"challenge by no name": agentRule(func(b agentRules) (error, []any) {
			return b.OpenChallenge(ctx, "coder", "r1", "A b|x"), nil
		}),
		"close a gate": agentRule(func(b agentRules) (error, []any) {
			ok, err := b.CloseGate(ctx, "coder", "r1", "docs|x", "master", agentText, false)
			return err, []any{ok}
		}),
		"close a gate by hand": agentRule(func(b agentRules) (error, []any) {
			ok, err := b.CloseGate(ctx, "coder", "r1", "docs|x", "person", "", true)
			return err, []any{ok}
		}),
	}, map[string]agentState{}}
	fallen := field("fallback", "coder", `{"profile":"b"}`)
	for name, s := range map[string]agentState{
		"its intent":                 ready(value("swap:coder", agentSwap.Encode())),
		"its intent, fallen back":    ready(value("swap:coder", agentSwap.Encode()), fallen, field("fallback", "docs", "{}")),
		"its intent, said otherwise": ready(value("swap:coder", `{"by":"master","nonce":"n1"}`)),
		"a retire's intent":          ready(value("swap:coder", intent(SwapKindRetire, "n1"))),
		"another retire's intent":    ready(value("swap:coder", intent(SwapKindRetire, "n2"))),
		"a repair's intent":          ready(value("swap:coder", intent(SwapKindSelfRepair, "n1"))),
		"a corrupt intent":           ready(value("swap:coder", "x")),
		"docs swapped":               ready(value("swap:docs", "{}")),
		"fallen back":                ready(fallen),
		"no registration":            ready(only("agents", nil)),
		"no registration, an intent": ready(only("agents", nil), value("swap:coder", "{}")),
		"a gate":                     ready(only("gate:coder", fields{"r1": "docs|x", "r2": "docs|y"})),
		"a gate changed":             ready(only("gate:coder", fields{"r1": "docs|z"})),
		"its last gate":              ready(only("gate:coder", fields{"r1": "docs|x"})),
	} {
		swap.states[name] = s
	}
	swap.states = with(swap.states)
	return map[string]agentFamily{"handoff": handoff, "park": park, "pop": pop, "repair": repair, "swap": swap}
}

var (
	auditSum   = regexp.MustCompile(`\b(hash|prev):[0-9a-f]*`)
	owedID     = regexp.MustCompile(`\b(owed:\w+:NOW)-\d+`)
	rebootTime = regexp.MustCompile(`\br(\d{13})\b`)
)

// agentStored is everyRecord with what else the time is in by name: a reboot's time in
// a list, the entry a failure is owed for, and the sums of the audit, whose chain is checked instead.
func agentStored(b *Bus) string {
	c, err := b.AuditVerify(context.Background())
	s := owedID.ReplaceAllString(auditSum.ReplaceAllString(everyRecord(b), "$1"), "$1")
	return rebootTime.ReplaceAllStringFunc(s, func(m string) string { return "r" + aboutNow(m[1:]) }) + fmt.Sprint("audit ", c.Reason, err)
}

// Each rule of the agents, on every state it can meet, tells its caller and stores
// what the old script did; so it does when another client makes that state between its
// read and its write.
func TestAgentsLikeTheOldScripts(t *testing.T) {
	var all sideBySide
	for family, f := range agentFamilies("tok") {
		delete(f.rules, "a verdict") // it reads the gates first in both, below
		t.Run(family, func(t *testing.T) { all.run(t, family, f.rules, f.sets(), agentStored) })
	}
	all.atLeast(t, 30000, 12000, 12000)
}

// A record of another type is told, and then nothing is written: a script had by then
// written what came before it.
func TestAgentsRefuseAnotherType(t *testing.T) {
	b, ctx, told := dialMerge(t), context.Background(), 0
	states := map[string][]string{"handoff": {"declared, statuses"}, "park": {"ready, all read, acknowledged", "asked", "stopping"}, "pop": {"nothing yet", "running, its intent"},
		"repair": {"nothing yet", "its intent, failures", "owed"}, "swap": {"nothing yet", "its intent", "a gate", "a retire's intent"}}
	for family, f := range agentFamilies("tok") {
		for rule, r := range f.rules {
			for _, state := range states[family] {
				for _, key := range []string{"dispatch", "agents", "handoff", "report", "quota", "status", "board", "cmd", "resume", "park", "swap:coder", "swap:docs", "swaps", "autopop", "pophold", "selfrepair", "fallback", "gate:coder", "audit"} {
					f.states[state].set(b)
					b.r.Del(ctx, b.project+":"+key)
					b.r.RPush(ctx, b.project+":"+key, "x")
					was := everyRecord(b)
					if got := r.is(b); strings.Contains(got, "WRONGTYPE") {
						if told++; everyRecord(b) != was {
							t.Errorf("%s, %s on %s, %s a list: %s, and wrote", family, rule, state, key, got)
						}
					}
				}
			}
		}
	}
	if told < 300 {
		t.Fatal("too few", told)
	}
}

// A gate opened again under the same ref while a verdict closes it is kept, with what
// it now says.
func TestVerdictKeepsAGateOpenedAgain(t *testing.T) {
	b, ctx := dialMerge(t), context.Background()
	f := agentFamilies("tok")["swap"]
	f.states["a gate"].set(b)
	closed, err := before(b, func() { f.states["a gate changed"].set(b) }).CloseReviewGates(ctx, "coder", "docs", "x", "r1")
	if open, oerr := b.OpenChallenges(ctx, "coder"); err != nil || oerr != nil || len(closed) != 0 || !maps.Equal(open, map[string]string{"r1": "docs|z"}) {
		t.Fatalf("closed %v, open %v, %v %v", closed, open, err, oerr)
	}
}

// The same with no other client, on the states left out above too, and for a caller
// with no token: the guard it would make is no lease at all.
func TestAgentsAlone(t *testing.T) {
	was, is := dialMerge(t), dialMerge(t)
	for _, tok := range []string{"tok", ""} {
		for family, f := range agentFamilies(tok) {
			t.Run(family, func(t *testing.T) {
				for rule, r := range f.rules {
					for state, s := range f.states {
						s.set(was)
						s.set(is)
						a, z := r.was(was), r.is(is)
						if a != z {
							t.Errorf("%q: %s, %s on %s: told %q, want %q", tok, family, rule, state, z, a)
						}
						if a, z := agentStored(was), agentStored(is); a != z {
							t.Errorf("%q: %s, %s on %s: stored\n%s\nwant\n%s", tok, family, rule, state, z, a)
						}
					}
				}
			})
		}
	}
}

// Each rule has the rights it needs under broker.acl, as every role that calls it: it
// tells that role what it tells one with all rights. The old script of an auto-pop did
// not: it asked to write the person's hold, which the dispatcher may only read.
func TestACLAgentsRulesAsTheirRoles(t *testing.T) {
	b := dialMerge(t)
	as := map[string]*Bus{}
	for _, role := range []string{ACLDispatcher, ACLAgent, ACLMaster, ACLBusmon} {
		as[role] = aclPromoteAs(t, b, role)
	}
	callers := map[string][]string{"renew": {ACLBusmon, ACLDispatcher}, "reset": {ACLMaster, ACLBusmon}, "end": {ACLAgent, ACLMaster, ACLDispatcher}}
	for _, rule := range []string{"declare", "declare on another's report", "intent", "intent on another's report", "intent of another process", "begin", "begin a reload", "log", "finish",
		"finish, back", "retire", "reloaded", "a verdict", "challenge", "challenge by no name", "close a gate", "close a gate by hand"} {
		callers[rule] = []string{ACLAgent, ACLMaster}
	}
	for family, f := range agentFamilies("tok") {
		for rule, r := range f.rules {
			roles := callers[rule]
			if roles == nil || family == "pop" || family == "repair" && rule != "reset" {
				roles = []string{ACLDispatcher}
			}
			for state, set := range f.sets() {
				set(b)
				want := r.is(b)
				for _, role := range roles {
					set(b)
					if got := r.is(as[role]); got != want {
						t.Errorf("%s, %s on %s as %s: %q, want %q", family, rule, state, role, got, want)
					}
				}
			}
		}
	}
	f := agentFamilies("tok")["pop"]
	f.states["nothing yet"].set(b)
	if got := f.rules["begin"].was(as[ACLDispatcher]); !strings.Contains(got, "NOPERM") {
		t.Errorf("the old script began as the dispatcher: %s", got)
	}
}

// Eight callers of each rule at once, half of them an older build's, on every state:
// they are told and store what the old script tells and stores for eight one after the
// other.
func TestAgentsManyAtOnce(t *testing.T) {
	const callers = 8
	turn, once := dialMerge(t), dialMerge(t)
	for family, f := range agentFamilies("tok") {
		t.Run(family, func(t *testing.T) {
			for rule, r := range f.rules {
				for state, set := range f.sets() {
					var a, z [callers]string
					set(turn)
					for i := range a {
						a[i] = r.was(turn)
					}
					set(once)
					together(callers, func(i int) error {
						if i%2 == 0 {
							z[i] = r.was(once)
						} else {
							z[i] = r.is(once)
						}
						return nil
					})
					slices.Sort(a[:])
					slices.Sort(z[:])
					if a != z {
						t.Errorf("%s, %s on %s: told\n%q, want\n%q", family, rule, state, z, a)
					}
					if a, z := agentStored(turn), agentStored(once); a != z {
						t.Errorf("%s, %s on %s: stored\n%s\nwant\n%s", family, rule, state, z, a)
					}
				}
			}
		})
	}
}

// What a day, ten minutes, a swap's time and the horizon count, to the millisecond, as
// the scripts did.
func TestAgentsTimesToTheMillisecond(t *testing.T) {
	b, ctx := dialMerge(t), context.Background()
	now := time.UnixMilli(1766500000123)
	ago := func(d time.Duration, ms int64) string { return strconv.FormatInt(now.Add(-d).UnixMilli()+ms, 10) }
	at := *b
	at.k = &readAt{b.k, now}
	hand := func(ms int64) string {
		h := agentHand
		h.At = now.UnixMilli() + ms
		agentState{values: map[string]string{"dispatch": "tok"}, maps: map[string]map[string]string{"handoff": {"coder": fmt.Sprintf(`{"report":"5-1","at":%d}`, h.At)}},
			journals: map[string][]entry{"report": {{"5-1", map[string]any{"agent": "coder"}}}}, read: -1}.set(b)
		_, ok, err := at.FencedReserveClear(ctx, "tok", "coder", h)
		return fmt.Sprint(ok, err)
	}
	pop := func(h map[string]string) string {
		agentState{values: map[string]string{"dispatch": "tok"}, maps: map[string]map[string]string{"autopop": h}, read: -1}.set(b)
		return fmt.Sprint(at.BeginAutoPop(ctx, "tok", "n1", AutoPopBegin{Role: "coder", Profile: "fast", AutoPop: "any", LiveMax: 1, TriggerID: "7-7", TriggerType: CmdDirective}))
	}
	kept := func(ms int64) string {
		agentState{values: map[string]string{"dispatch": "tok"}, maps: map[string]map[string]string{"agents": {"coder": "{}"}, "selfrepair": {"attempts:coder": ago(24*time.Hour, ms)}}, read: -1}.set(b)
		err := at.BeginSelfRepair(ctx, "tok", "coder", "n1", SwapEvent{By: "dispatch"})
		return fmt.Sprint(strings.Count(b.r.HGet(ctx, SelfRepairKey(b.project), "attempts:coder").Val(), ","), err)
	}
	waits := func(ms int64) string {
		agentState{maps: map[string]map[string]string{"agents": {"coder": agentRegistered}, "resume": {"coder": `{"session":"session-0001","profile":""}`}},
			journals: map[string][]entry{"report": {{"5-1", map[string]any{"agent": "coder"}}}, "cmd": {{ago(DefaultHorizon, ms) + "-0", map[string]any{"target": "coder"}}}}, read: -1}.set(b)
		_, err := at.ParkIntent(ctx, "coder", "5-1", agentSelf, ParkBySelf, "")
		return fmt.Sprint(errors.Is(err, ErrParkRefused))
	}
	day := strings.Repeat(ago(24*time.Hour, 1)+",", AutoPopDayMax-1)
	for name, c := range map[string][2]string{
		"a hand-off of this millisecond":  {hand(0), "true <nil>"},
		"a hand-off of the next":          {hand(1), "false " + ErrHandoffNotOwnReport.Error()},
		"a start pending 3 minutes":       {pop(map[string]string{"pend:docs": ago(SwapTTL, 0)}), "<nil>"},
		"a start pending a bit less":      {pop(map[string]string{"pend:docs": ago(SwapTTL, 1)}), "auto-pop declined: 1 pops live, the limit is 1"},
		"started 10 minutes ago":          {pop(map[string]string{"starts:coder": ago(AutoPopSpacing, 0)}), "<nil>"},
		"started a bit less ago":          {pop(map[string]string{"starts:coder": ago(AutoPopSpacing, 1)}), "auto-pop declined: started within 10 minutes"},
		"a day's starts, one a day ago":   {pop(map[string]string{"starts:coder": day + ago(24*time.Hour, 0)}), "<nil>"},
		"a day's starts, one a bit after": {pop(map[string]string{"starts:coder": day + ago(24*time.Hour, 1)}), fmt.Sprintf("auto-pop declined: %d starts in 24 h, the most a day allows", AutoPopDayMax)},
		"an attempt a day ago":            {kept(0), "0 <nil>"},
		"an attempt a bit less ago":       {kept(1), "1 <nil>"},
		"an entry of the horizon":         {waits(0), "true"},
		"an entry before the horizon":     {waits(-1), "false"},
	} {
		if c[0] != c[1] {
			t.Errorf("%s: %s, want %s", name, c[0], c[1])
		}
	}
}

// A process and its neighbour past 2^53, which a float64 takes for one, are two: a stop
// or an end meant for the one never touches the other's record.
func TestAgentsTellNeighbourStartsApart(t *testing.T) {
	b, ctx := dialMerge(t), context.Background()
	const start = 1<<53 + 1
	who := AgentIdent{PID: 42, PIDStart: start, Session: agentSelf.Session}
	near := who
	near.PIDStart--
	set := func(registered, parked uint64, marks string) {
		agentState{values: map[string]string{"dispatch": "tok"}, maps: map[string]map[string]string{
			"agents": {"coder": fmt.Sprintf(`{"pid":42,"pid_start":%d,"ident_session":"session-0001"}`, registered)},
			"resume": {"coder": `{"session":"session-0001","profile":""}`},
			"park":   {"coder": fmt.Sprintf(`{"at":77,"pid":42,"pid_start":%d%s}`, parked, marks)}},
			journals: map[string][]entry{"report": {{"5-1", map[string]any{"agent": "coder"}}}}, read: -1}.set(b)
	}
	mine, other := Park{PID: 42, PIDStart: start, At: 77}, Park{PID: 42, PIDStart: start - 1, At: 77}
	for name, c := range map[string]struct {
		registered, parked uint64
		marks, want        string
		do                 func(agentRules) (error, []any)
	}{
		"its own stop": {start, start, "", "[]", func(by agentRules) (error, []any) {
			h, err := by.FencedParkStop(ctx, "tok", "coder", mine)
			return err, []any{h}
		}},
		"a stale stop": {start, start, "", "[another park intent]", func(by agentRules) (error, []any) {
			h, err := by.FencedParkStop(ctx, "tok", "coder", other)
			return err, []any{h}
		}},
		"a stop, the neighbour registered": {start - 1, start, "", "[another process is registered]", func(by agentRules) (error, []any) {
			h, err := by.FencedParkStop(ctx, "tok", "coder", mine)
			return err, []any{h}
		}},
		"its own end": {start, start, `,"stopping":true`, "", func(by agentRules) (error, []any) { return by.FencedParkDone(ctx, "tok", "coder", mine), nil }},
		"a stale end": {start, start, `,"stopping":true`, "refused: " + ErrParkNotStopping.Error(), func(by agentRules) (error, []any) { return by.FencedParkDone(ctx, "tok", "coder", other), nil }},
		"the neighbour's intent": {start, start, "", "refused: " + ErrParkNotVerified.Error(), func(by agentRules) (error, []any) {
			_, err := by.ParkIntent(ctx, "coder", "5-1", near, ParkBySelf, "")
			return err, nil
		}},
		"the neighbour's hand-off": {start, start, "", "refused: " + ErrHandoffNotVerified.Error(), func(by agentRules) (error, []any) {
			_, err := by.DeclareHandoff(ctx, "coder", "5-1", near)
			return err, nil
		}},
	} {
		set(c.registered, c.parked, c.marks)
		if got := agentRule(c.do).is(b); got != c.want {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
}

// An empty nonce is no run's: with none there it is told at once, as by the script.
func TestAutoPopEndOfNoNonce(t *testing.T) {
	b, ctx := dialMerge(t), context.Background()
	for name, end := range map[string]func(*Bus) error{
		"started": func(b *Bus) error { return b.EndAutoPop(ctx, "tok", "coder", "", true, "") },
		"failed":  func(b *Bus) error { return b.EndAutoPop(ctx, "tok", "coder", "", false, "x") },
		"refused": func(b *Bus) error { return b.RefuseAutoPop(ctx, "tok", "coder", "", "x") },
	} {
		agentState{values: map[string]string{"dispatch": "tok"}, read: -1}.set(b)
		was := everyRecord(b)
		once := *b
		once.k = &beforeApply{Broker: b.k, do: func() { t.Errorf("%s: it tried to write", name) }}
		if err := end(&once); !errors.Is(err, ErrNotOwnIntent) || everyRecord(b) != was {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// A stop and an end asked again leave the record as it was written, byte for byte.
func TestParkAskedAgainWritesNothing(t *testing.T) {
	b, ctx := dialMerge(t), context.Background()
	const raw = `{ "stopping":true, "parked":true, "at":77, "pid":42, "pid_start":1766500000123457 }`
	agentState{values: map[string]string{"dispatch": "tok"}, maps: map[string]map[string]string{"agents": {"coder": agentRegistered}, "park": {"coder": raw}}, read: -1}.set(b)
	held, err := b.FencedParkStop(ctx, "tok", "coder", agentPark)
	if derr := b.FencedParkDone(ctx, "tok", "coder", agentPark); err != nil || derr != nil || len(held) != 0 {
		t.Fatal(held, err, derr)
	}
	if got := b.r.HGet(ctx, ParkKey(b.project), "coder").Val(); got != raw {
		t.Fatalf("rewritten: %s", got)
	}
}

// Every rule that takes a role's intent, at once and by both builds, with challenges
// of that role: one takes it.
func TestAgentsTakeOneIntent(t *testing.T) {
	b, ctx := dialMerge(t), context.Background()
	took := map[string]int{}
	for round := range 40 {
		agentState{values: map[string]string{"dispatch": "tok"}, maps: map[string]map[string]string{"agents": {"coder": agentRegistered}}, read: -1}.set(b)
		var kinds [20]string
		errs := together(len(kinds), func(i int) error {
			by, nonce := agentRules(b), "n"+strconv.Itoa(i)
			if (i+round)%2 == 0 {
				by = oldBus{b}
			}
			ev := SwapEvent{Role: "coder", By: "dispatch", OldPID: 42}
			switch k := (i / 2) % 6; k {
			case 0:
				kinds[i] = "swap"
				return by.BeginSwap(ctx, "coder", SwapIntent{ToProfile: "b", By: "master", Nonce: nonce})
			case 1:
				kinds[i] = "repair"
				return by.BeginSelfRepair(ctx, "tok", "coder", nonce, ev)
			case 2:
				kinds[i] = "reboot"
				return by.BeginRebootRelaunch(ctx, "tok", "coder", nonce, ev)
			case 3:
				kinds[i] = "pop"
				return by.BeginAutoPop(ctx, "tok", nonce, AutoPopBegin{Role: "coder", Profile: "fast", AutoPop: "any", LiveMax: 3, TriggerID: "7-7", TriggerType: CmdDirective, Sender: "master"})
			case 4:
				kinds[i] = "retire"
				ev.Event = SwapRetire
				_, err := by.BeginAutoRetire(ctx, "tok", "coder", nonce, 7, ev)
				return err
			default:
				kinds[i] = "challenge"
				return by.OpenChallenge(ctx, "coder", nonce, "docs|x")
			}
		})
		var holder string
		for i, err := range errs {
			if err == nil && kinds[i] != "challenge" {
				if holder != "" {
					t.Fatalf("two took it: %v %v", kinds, errs)
				}
				holder = "n" + strconv.Itoa(i)
				took[kinds[i]]++
			}
		}
		if in, held, err := b.SwapIntentOf(ctx, "coder"); err != nil || !held || in.Nonce != holder {
			t.Fatalf("%+v %v %v, want %s", in, held, err, holder)
		}
	}
	t.Log(took)
}

// Many roles' starts at once, by both builds, are never more than the limit of live
// ones, and each start refused is recorded.
func TestAutoPopLiveMaxManyAtOnce(t *testing.T) {
	b, ctx := dialMerge(t), context.Background()
	for range 20 {
		agentState{values: map[string]string{"dispatch": "tok"}, read: -1}.set(b)
		errs := together(16, func(i int) error {
			by, a := agentRules(b), AutoPopBegin{Role: "r" + strconv.Itoa(i), Profile: "fast", AutoPop: "any", Live: []string{"docs"}, LiveMax: 4, TriggerID: "7-7", TriggerType: CmdDirective, Sender: "master"}
			if i%2 == 0 {
				by = oldBus{b}
			}
			return by.BeginAutoPop(ctx, "tok", "n", a)
		})
		if n := count(errs, func(err error) bool { return err == nil }); n != 3 {
			t.Fatalf("%d started: %v", n, errs)
		}
		for i, err := range errs {
			st, rerr := b.AutoPop(ctx, "r"+strconv.Itoa(i))
			if want := map[bool]string{true: AutoPopStarted, false: AutoPopDeclined}[err == nil]; rerr != nil || st.Record.State != want {
				t.Fatalf("r%d: %+v %v, want %s", i, st, rerr, want)
			}
		}
	}
}
