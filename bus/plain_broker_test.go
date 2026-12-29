package bus

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/broker"
)

// plain is the family as both builds have it.
type plain interface {
	putSnapshot(ctx context.Context, agent string, next AgentSnapshot, identityOnly bool) error
	updateSnapshot(ctx context.Context, agent string, change func(old *AgentSnapshot) (AgentSnapshot, error)) error
	RecordResume(ctx context.Context, agent string, chain []ProcID, profile, session string) error
	ResumeOf(ctx context.Context, agent string) (*ResumeRecord, error)
	ResumeRecords(ctx context.Context) (map[string]ResumeRecord, error)
	ModelRecords(ctx context.Context, profile string) (*ModelYes, *ModelFollow, error)
	PutModelFollow(ctx context.Context, profile string, f ModelFollow) error
	ServerFloor(ctx context.Context) (string, error)
	Pilot(ctx context.Context, driver string, ttl time.Duration) error
	ReleasePilot(ctx context.Context) error
	PilotDriver(ctx context.Context) (string, error)
	Arm(ctx context.Context, agent, consumer string, ttl time.Duration) error
	Disarm(ctx context.Context, agent string) error
	ArmedAgents(ctx context.Context) (map[string]string, error)
	ResolveChallenge(ctx context.Context, agent, ref string) error
	OpenChallenges(ctx context.Context, agent string) (map[string]string, error)
	Agents(ctx context.Context) (map[string]AgentSnapshot, error)
}

var _, _ plain = (*Bus)(nil), oldBus{}

// plainRule is f as each build tells it, the broker's times left out.
func plainRule(f func(b plain) (any, error)) askRule {
	tell := func(b *Bus, p plain) string {
		v, err := f(p)
		if err != nil && strings.Contains(err.Error(), "WRONGTYPE") {
			err = errors.New("another type")
		}
		raw, _ := json.Marshal(v)
		return serviceTime.ReplaceAllString(unnamed(b, told(err, string(raw))), "THEN")
	}
	return askRule{func(b *Bus) string { return tell(b, oldBus{b}) }, func(b *Bus) string { return tell(b, b) }}
}

var plainProc = ProcID{4242, 9007199254740993} // a start past what a float64 holds

// plainRules are the family's: those that write what they read first, and the rest.
func plainRules() (races, rest map[string]askRule) {
	ctx := context.Background()
	write := func(f func(b plain) error) askRule {
		return plainRule(func(b plain) (any, error) { return nil, f(b) })
	}
	put := func(next AgentSnapshot, bind bool) askRule {
		return write(func(b plain) error { return b.putSnapshot(ctx, "coder", next, bind) })
	}
	change := func(c func(old *AgentSnapshot) (AgentSnapshot, error)) askRule {
		return write(func(b plain) error { return b.updateSnapshot(ctx, "coder", c) })
	}
	resume := func(profile string, chain ...ProcID) askRule {
		return write(func(b plain) error { return b.RecordResume(ctx, "coder", chain, profile, resumeSession) })
	}
	races = map[string]askRule{
		"status":             put(AgentSnapshot{State: "idle", Message: "done é", TS: 50}, false),
		"status, proved":     put(AgentSnapshot{State: "working", TS: 50, PID: plainProc.PID, PIDStart: plainProc.Start, Pane: "p"}, false),
		"status, late":       put(AgentSnapshot{State: "idle", TS: 1}, false),
		"bind":               put(AgentSnapshot{PID: 7, PIDStart: 8, Pane: "q", IdentTS: 60, Model: "m"}, true),
		"proof":              change(proveChange("coder", plainProc.PID, plainProc.Start, resumeSession, 30)),
		"turn":               change(turnChange("idle", plainProc.PID, plainProc.Start, 70)),
		"resume":             resume("", ProcID{1, 2}, plainProc),
		"resume, profile":    resume("opus", plainProc),
		"resume, another":    resume("", ProcID{plainProc.PID, plainProc.Start - 1}),
		"resume, no process": resume("", ProcID{0, 0}, ProcID{4242, 0}, ProcID{0, 5}),
		"resolve":            write(func(b plain) error { return b.ResolveChallenge(ctx, "coder", "r1") }),
	}
	rest = map[string]askRule{
		"resolve, none":   write(func(b plain) error { return b.ResolveChallenge(ctx, "coder", "r9") }),
		"resume of":       plainRule(func(b plain) (any, error) { return b.ResumeOf(ctx, "coder") }),
		"resumes":         plainRule(func(b plain) (any, error) { return b.ResumeRecords(ctx) }),
		"models":          plainRule(func(b plain) (any, error) { y, f, err := b.ModelRecords(ctx, "opus"); return []any{y, f}, err }),
		"models, no name": plainRule(func(b plain) (any, error) { y, f, err := b.ModelRecords(ctx, "../x"); return []any{y, f}, err }),
		"follow":          write(func(b plain) error { return b.PutModelFollow(ctx, "opus", ModelFollow{"i2", "", "b é"}) }),
		"floor":           plainRule(func(b plain) (any, error) { return b.ServerFloor(ctx) }),
		"pilot":           write(func(b plain) error { return b.Pilot(ctx, "master", 90*time.Second) }),
		"pilot, for good": write(func(b plain) error { return b.Pilot(ctx, "master", 0) }),
		"pilot, nobody":   write(func(b plain) error { return b.Pilot(ctx, "", time.Minute) }),
		"release":         write(func(b plain) error { return b.ReleasePilot(ctx) }),
		"driver":          plainRule(func(b plain) (any, error) { return b.PilotDriver(ctx) }),
		"arm":             write(func(b plain) error { return b.Arm(ctx, "coder", "h:1", time.Minute) }),
		"disarm":          write(func(b plain) error { return b.Disarm(ctx, "coder") }),
		"armed":           plainRule(func(b plain) (any, error) { return b.ArmedAgents(ctx) }),
		"gates":           plainRule(func(b plain) (any, error) { return b.OpenChallenges(ctx, "coder") }),
		"agents":          plainRule(func(b plain) (any, error) { return b.Agents(ctx) }),
	}
	return races, rest
}

func plainStates() map[string]agentState {
	type fields = map[string]string
	snap := func(state string, ts int64, more string) string {
		return fmt.Sprintf(`{"state":%q,"message":"m","ts":%d,"pid":%d,"pid_start":%d,"pane":"p","ident_ts":%d%s}`, state, ts, plainProc.PID, plainProc.Start, ts, more)
	}
	work := func() agentState {
		return agentState{read: -1,
			values: fields{"pilot": "coord", "armed:coder": "h:0", "armed:docs": "d", "receiver:foureyes": "host:7:tok", "receiver:kimi": "alone", "armedness": "no lease"},
			maps: map[string]fields{
				"agents":     {"coder": snap("working", 10, ""), "docs": `{"state":"idle"}`, "bad": "{"},
				"resume":     {"coder": `{"session":"` + resumeSession + `","profile":"","at":5}`, "docs": `{"session":"x"}`, "Bad": `{"session":"` + resumeSession + `","profile":"","at":5}`},
				"gate:coder": {"r1": "docs|é", "r2": "foureyes|y"}, "modelyes:opus": {"id": "i1", "floor": "f", "by": "p"}, "modelfollow:opus": {"id": "i0", "floor": "f0", "base": "b0", "more": "kept"},
			}}
	}
	out := map[string]agentState{"nothing": {read: -1}, "at work": work()}
	each := func(name string, change func(s *agentState)) { s := work(); change(&s); out[name] = s }
	agent := func(name, v string) { each(name, func(s *agentState) { s.maps["agents"]["coder"] = v }) }
	agent("idle", snap("idle", 20, ""))
	agent("later", snap("working", 90, `,"model":"old","ident_session":"`+resumeSession+`","ident_session_at":30`))
	agent("by a turn", snap("working", 90, `,"auto":"turn"`))
	agent("another process", `{"state":"working","ts":10,"pid":4242,"pid_start":5}`)
	agent("no process", `{"state":"working","ts":10}`)
	agent("a process with no start", `{"state":"working","ts":10,"pid":4242}`)
	agent("a start of no process", `{"state":"working","ts":10,"pid_start":5}`)
	for _, v := range []string{"", "null", "[]", "{", `{"pid":"x"}`} {
		agent("a snapshot "+strconv.Quote(v), v)
	}
	each("not there", func(s *agentState) { delete(s.maps["agents"], "coder") })
	each("another agent moved", func(s *agentState) { s.maps["agents"]["docs"] = `{"state":"working"}` })
	each("one gate", func(s *agentState) { delete(s.maps["gate:coder"], "r2") })
	each("the gate another's", func(s *agentState) { s.maps["gate:coder"]["r1"] = "kimi|z" })
	each("no gate", func(s *agentState) { delete(s.maps, "gate:coder") })
	each("no id", func(s *agentState) {
		s.maps["modelyes:opus"] = fields{"floor": "f"}
		s.maps["modelfollow:opus"]["id"] = ""
	})
	for i, v := range []string{`{"session":"` + resumeSession + `","argv":["x"]}`, `{"session":"../x","profile":""}`, `{"session":"` + resumeSession + `","profile":"A B"}`, "{"} {
		each(fmt.Sprint("a resume of no use ", i), func(s *agentState) { s.maps["resume"]["coder"] = v })
	}
	return out
}

func plainStored(b *Bus) string {
	return serviceTime.ReplaceAllString(unnamed(b, everyRecord(b)), "THEN")
}

// Each rule, on every state, tells its caller and stores what the plain commands did;
// so does one that writes what it read, when another client makes any other state in
// between.
func TestPlainLikeBefore(t *testing.T) {
	var all sideBySide
	sets := map[string]func(*Bus){}
	for name, s := range plainStates() {
		sets[name] = s.set
	}
	races, rest := plainRules()
	all.run(t, "races", races, sets, plainStored)
	for name, set := range sets {
		all.run(t, "rest", rest, map[string]func(*Bus){name: set}, plainStored)
	}
	all.atLeast(t, 4500, 2000, 2000)
}

// Many at once, half of them the older build: every agent's entry is its own last one,
// a turn is taken once and a gate closed once.
func TestPlainManyAtOnce(t *testing.T) {
	b, ctx := dialMerge(t), context.Background()
	builds := []plain{b, oldBus{b}}
	for range 10 {
		plainStates()["at work"].set(b)
		const n = 24
		gates := make([]error, n)
		for i, err := range together(n, func(i int) error {
			p := builds[i%2]
			gates[i] = p.ResolveChallenge(ctx, "coder", "r1")
			if err := p.putSnapshot(ctx, fmt.Sprint("a", i), AgentSnapshot{State: "idle", TS: int64(i + 1)}, false); err != nil {
				return err
			}
			if i%4 < 2 {
				return p.putSnapshot(ctx, "coder", AgentSnapshot{PID: 7, PIDStart: 8, Pane: "q", IdentTS: 60}, true)
			}
			return p.putSnapshot(ctx, "coder", AgentSnapshot{State: "idle", Message: "last", TS: int64(20 + i)}, false)
		}) {
			if err != nil {
				t.Fatal(i, err)
			}
		}
		if won := count(gates, func(err error) bool { return err == nil }); won != 1 {
			t.Fatalf("the gate was closed %d times", won)
		}
		as, err := b.Agents(ctx)
		if c := as["coder"]; err != nil || c.PID != 7 || c.IdentTS != 60 || c.State != "idle" || c.TS != 20+n-1 {
			t.Fatalf("%+v %v", c, err)
		}
		for i := range n {
			if as[fmt.Sprint("a", i)].TS != int64(i+1) {
				t.Fatalf("a%d lost: %+v", i, as)
			}
		}
	}
	plainStates()["at work"].set(b)
	turns := together(24, func(i int) error {
		return builds[i%2].updateSnapshot(ctx, "coder", turnChange("idle", plainProc.PID, plainProc.Start, 70))
	})
	if won := count(turns, func(err error) bool { return err == nil }); won != 1 || count(turns, func(err error) bool { return errors.Is(err, ErrNoFlip) }) != 23 {
		t.Fatalf("%d turns: %v", won, turns)
	}
}

// A resume is recorded for the process verified when it is written, not before.
func TestResumeOnTheProcessOfThen(t *testing.T) {
	b, ctx := dialMerge(t), context.Background()
	for _, then := range []string{"another process", "not there", "later"} {
		plainStates()["at work"].set(b)
		b.r.Del(ctx, ResumeKey(b.project))
		err := before(b, plainStates()[then].set1(b)).RecordResume(ctx, "coder", []ProcID{plainProc}, "opus", resumeSession)
		r, _ := b.ResumeOf(ctx, "coder")
		if kept := then == "later"; kept != (err == nil) || !kept && !errors.Is(err, ErrNotProved) || kept != (r != nil && r.Profile == "opus") {
			t.Errorf("%s: %v %+v", then, err, r)
		}
	}
}

// set1 changes the agents alone to s's.
func (s agentState) set1(b *Bus) func() {
	return func() {
		b.r.Del(context.Background(), AgentsKey(b.project))
		b.r.HSet(context.Background(), AgentsKey(b.project), s.maps["agents"])
	}
}

// Each user of the broker may do what it could with the plain commands, no less and no
// more.
func TestACLPlain(t *testing.T) {
	b := dialMerge(t)
	races, rest := plainRules()
	maps.Copy(rest, races)
	did := map[string]bool{}
	outcome := func(told string) string { // a user with no right is told so at another command
		if strings.HasPrefix(told, "refused") {
			return "refused"
		}
		return told
	}
	for _, role := range []string{ACLDispatcher, ACLBusmon, ACLMaster, ACLAgent, ACLConcierge, ACLObserver} {
		as := aclPromoteAs(t, b, role)
		for name, r := range rest {
			for _, state := range []string{"nothing", "at work", "one gate", "no id"} {
				s := plainStates()[state]
				s.set(b)
				was := outcome(r.was(as)) + "\n" + plainStored(b)
				s.set(b)
				is := outcome(r.is(as)) + "\n" + plainStored(b)
				if is != was {
					t.Errorf("%s on %s, as %s:\n%s\nwant\n%s", name, state, role, is, was)
				}
				did[role+" "+name] = did[role+" "+name] || !strings.HasPrefix(is, "refused")
			}
		}
	}
	for what, want := range map[string]bool{"master pilot": true, "agent pilot": false, "agent status": true, "agent resume": true, "master resolve": true, "busmon armed": true,
		"observer armed": true, "observer models": true, "observer agents": true, "observer resolve": false, "observer status": false} {
		if did[what] != want {
			t.Errorf("%s: %v", what, did[what])
		}
	}
}

// What the interface refuses, a lease that ends as it is listed, and records of
// another type.
func TestPlainAtTheEdges(t *testing.T) {
	b, ctx := dialMerge(t), context.Background()
	plainStates()["at work"].set(b)
	for _, ttl := range []time.Duration{-time.Second, time.Microsecond} {
		if err := b.Pilot(ctx, "x", ttl); !errors.Is(err, broker.ErrInvalid) {
			t.Errorf("a pilot for %v: %v", ttl, err)
		}
	}
	if d, err := b.PilotDriver(ctx); d != "coord" || err != nil {
		t.Errorf("%q %v", d, err)
	}
	b.r.Set(ctx, b.project+":armed:a b", "x", 0)
	if m, err := b.ArmedAgents(ctx); err != nil || len(m) != 4 {
		t.Errorf("%v %v", m, err)
	}
	b.r.PExpire(ctx, ArmedKey(b.project, "docs"), time.Millisecond)
	listed := &listThen{b.k, func() { time.Sleep(5 * time.Millisecond) }}
	late := *b
	late.k = listed
	if m, err := late.ArmedAgents(ctx); err != nil || len(m) != 3 || m["docs"] != "" {
		t.Errorf("%v %v", m, err)
	}
	for k, f := range map[string]func() error{
		"agents":            func() error { return b.putSnapshot(ctx, "coder", AgentSnapshot{State: "idle"}, false) },
		"gate:coder":        func() error { return b.ResolveChallenge(ctx, "coder", "r1") },
		"pilot":             func() error { _, err := b.PilotDriver(ctx); return err },
		"receiver:foureyes": func() error { _, err := b.ArmedAgents(ctx); return err },
	} {
		plainStates()["at work"].set(b)
		b.r.Del(ctx, b.project+":"+k)
		b.r.SAdd(ctx, b.project+":"+k, "m")
		if err := f(); !errors.Is(err, broker.ErrWrongType) || b.r.SCard(ctx, b.project+":"+k).Val() != 1 {
			t.Errorf("%s of another type: %v", k, err)
		}
	}
	var v any
	if err := relayReadBack(ctx, b, "handoff", "coder", &v); err == nil || !strings.Contains(err.Error(), "no field coder") {
		t.Errorf("a record that is not there read back: %v", err)
	}
}

// listThen calls then after each List.
type listThen struct {
	broker.Broker
	then func()
}

func (l *listThen) List(ctx context.Context, prefix string) ([]broker.Record, error) {
	rs, err := l.Broker.List(ctx, prefix)
	l.then()
	return rs, err
}
