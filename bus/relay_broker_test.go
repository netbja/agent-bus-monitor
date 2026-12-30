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
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/netbja/agent-bus-monitor/broker"
)

const (
	relaySession = "0199d2b4-1c2e-7a00-9a1b-0123456789ab"
	relayTask    = `{"id_hash":"aaaaaaaaaaaaaaaa","type":"shell","status":"running"}`
	relayEntryID = "9-1" // the outbox entry every rule answers
)

// relayRules are the entries a reviewer can write, by what they ask.
func relayRules() map[string]OutboxEntry {
	type args = map[string]string
	out := map[string]OutboxEntry{"args that are none": {Verb: "report", Bad: "its args are not a JSON object of strings"}}
	add := func(name, verb string, a args) { out[name] = OutboxEntry{Verb: verb, Args: a} }
	verdict := func(name, decision, ref string, more args) {
		a := args{"subject": "s1", "author": "coder", "decision": decision, "ref": ref, "message": agentText}
		maps.Copy(a, more)
		add(name, "verdict", a)
	}
	head := args{"head": relayHead}
	verdict("approve", "approve", "2-1", head)
	verdict("approve the older", "approve", "1-1", head)
	verdict("approve the newer", "approve", "3-1", head)
	verdict("approve with no head", "approve", "2-1", nil)
	verdict("approve another subject", "approve", "2-1", args{"head": relayHead, "subject": "s2"})
	verdict("approve another's work", "approve", "2-1", args{"head": relayHead, "author": "docs"})
	verdict("approve nothing", "approve", "8-8", head)
	verdict("reject", "reject", "2-1", args{"findings": `["logic"]`, "message": "é\nb"})
	verdict("reject with bad findings", "reject", "2-1", args{"findings": `{`})
	verdict("inconclusive", Inconclusive, "2-1", head)
	add("close a gate", "gate-close", args{"agent": "coder", "ref": "4-1", "note": agentText})
	add("close another's gate", "gate-close", args{"agent": relayOwner, "ref": "2-1", "note": "x"})
	add("close no gate", "gate-close", args{"agent": "coder", "ref": "8-8", "note": "x"})
	add("report", "report", args{"message": agentText})
	add("report to two", "report", args{"message": "# é\nbody <&>", "to": "master,coder", "needs": "read", "kind": ReportAuto})
	add("report to no name", "report", args{"message": "x", "to": "master,Bad Name"})
	add("reply to a cmd", "reply", args{"ref": "2-1", "target": "coder", "message": agentText})
	add("reply to a cmd of a thread", "reply", args{"ref": "4-2", "target": "coder", "message": "x"})
	add("reply to a report", "reply", args{"ref": "5-2", "target": "master", "message": "x"})
	add("reply to its own report", "reply", args{"ref": "5-1", "target": "master", "message": "x"})
	add("reply on a thread", "reply", args{"ref": "7-7", "target": "master", "message": "x"})
	add("reply to another's", "reply", args{"ref": "4-1", "target": "coder", "message": "x"})
	status := func(name, state, pid, start, boot string) {
		add(name, "status", args{"state": state, "message": agentText, "pid": pid, "pid_start": start, "boot_id": boot, "pane": "t-claimed", "client": "codex", "session": "s"})
	}
	status("status", "working", "4242", "99", "boot-1")
	status("status idle", "idle", "4242", "99", "boot-1")
	status("status of no process", "blocked", "", "", "")
	status("status of another boot", "working", "4242", "99", "boot-2")
	status("status of another's process", "working", "5000", "7", "boot-1")
	status("status of no state", "asleep", "", "", "")
	add("turn idle", "turn", args{"state": "idle", "pid": "4242", "pid_start": "99"})
	add("turn working", "turn", args{"state": "working", "pid": "4242", "pid_start": "99"})
	add("prove", "prove-session", args{"pid": "4242", "pid_start": "99", "session": relaySession, "at": "50"})
	add("hand off", "handoff", args{"report": "5-1", "pid": "4242", "pid_start": "99", "session": relaySession})
	add("hand off of another session", "handoff", args{"report": "5-1", "pid": "4242", "pid_start": "99", "session": strings.Replace(relaySession, "0199", "0198", 1)})
	add("hand off on another's report", "handoff", args{"report": "5-2", "pid": "4242", "pid_start": "99", "session": relaySession})
	add("check back", "checkback", args{"what": " Waiting <on> CI", "for": "10m"})
	add("check back too soon", "checkback", args{"what": "x", "for": "1us"})
	add("no check-back", "checkback", args{"clear": "yes"})
	add("background", "background", args{"text": agentText, "for": "30m"})
	add("background too long", "background", args{"text": "x", "for": "25h"})
	add("no background", "background", args{"clear": "yes"})
	add("tasks", "bgtasks", args{"start": "99", "record": `{"event":"Stop","pid":4242,"mono":9,"tasks":[` + relayTask + `,` + strings.Replace(relayTask, "aaaa", "bbbb", 1) + `]}`})
	add("no tasks", "bgtasks", args{"start": "99", "record": `{"event":"Stop","pid":4242}`})
	add("tasks not clean", "bgtasks", args{"start": "99", "record": `{"event":"Stop","pid":4242,"tasks":[{"id_hash":"x"}]}`})
	add("tasks dropped", "bgtasks", args{"start": "99", "pid": "4242", "drop": "yes"})
	add("helpers", "helpers", args{"record": `{"state":"on"}`})
	add("helpers of no state", "helpers", args{"record": `{"state":"x"}`})
	add("usage", "usage", args{"snapshot": `{"model":"m<","ts":1766500000123457}`})
	add("resume", "resume", args{"session": relaySession, "profile": "codex", "chain": "7:7,4242:99"})
	add("resume another's", "resume", args{"session": relaySession, "chain": "5000:7"})
	add("resume of a neighbour", "resume", args{"session": relaySession, "chain": "4243:99,4242:98"})
	mark := func(name, mode, delivery string, more args) {
		a := args{"inbox_id": "6-1", "cmd_id": "2-1", "task": "t1", "mode": mode, "delivery": delivery}
		maps.Copy(a, more)
		add(name, "delivery", a)
	}
	mark("attempt", "attempt", "uncertain", nil)
	mark("attempt again", "attempt", "uncertain", args{"recovered": "1"})
	mark("written", "finish", "output_written", nil)
	mark("missing", "finish", "missing", nil)
	mark("skip", "skip", "expired", nil)
	mark("written, no task", "finish", "output_written", args{"task": ""})
	mark("written, another cmd", "finish", "output_written", args{"cmd_id": "3-1"})
	add("a request", "request", args{"task": "x"})
	add("a context", "context", nil)
	add("no verb", "", nil)
	for name, e := range out {
		e.ID, e.Owner = relayEntryID, relayOwner
		out[name] = e
	}
	return out
}

// relayStates are the records the rules meet: one with all there is, and others with
// one thing of it changed or gone.
func relayStates() map[string]agentState {
	type fields = map[string]string
	cmd := func(id, from, target, typ, ref string) entry {
		return entry{id, map[string]any{"from": from, "target": target, "type": typ, "ref": ref, "command": "x", "text_complete": "yes"}}
	}
	gate := func(from, subject string) string { return FormatGateMeta(from, subject, "review") }
	const request = `{"state":"review","n":12345678901234567,"later":{"x":"<"},"request":{"id":"2-1","target":"reviewer-codex","from":"coder","attempts":3,"note":"é"}}`
	const registered = `{"state":"working","ts":5,"pid":4242,"pid_start":99,"boot_id":"boot-1","client":"codex","ident_session":"` + relaySession + `","ident_session_at":7}`
	all := func() agentState {
		return agentState{
			values: fields{"dispatch": "tok"},
			maps: map[string]map[string]string{
				"agents":                   {relayOwner: registered, "coder": `{"state":"working","pid":5000,"pid_start":7,"client":"claude-code"}`},
				"gate:" + relayOwner:       {"1-1": gate("coder", "s1"), "2-1": gate("coder", "s1"), "3-1": gate("coder", "s1"), "3-2": gate(ConductorAgent, "s1"), "3-3": gate("coder", "s2")},
				"gate:coder":               {"4-1": gate(relayOwner, "s1")},
				"handoff":                  {relayOwner: `{"report":"5-1"}`, "coder": "{}"},
				"checkback":                {relayOwner: `{"due_ms":9,"what":"waiting <on> ci","set_id":8,"count":2,"first_set_id":7,"norm":"waiting <on> ci"}`},
				"background:" + relayOwner: {"text": "old", "since": "5", "by": "x", "later": "1"},
				"board":                    {"t1": request},
			},
			journals: map[string][]entry{
				"cmd": {cmd("1-1", "coder", relayOwner, CmdChallenge, "1-1"), cmd("2-1", "coder", relayOwner, CmdChallenge, "2-1"), cmd("3-1", "coder", relayOwner, CmdChallenge, "3-1"),
					cmd("4-1", relayOwner, "coder", CmdChallenge, "4-1"), cmd("4-2", "master", relayOwner, CmdDirective, "7-7")},
				"report":              {{"5-1", map[string]any{"agent": relayOwner, "to": "x"}}, {"5-2", map[string]any{"agent": "master", "to": "coder," + relayOwner}}},
				"inbox:" + relayOwner: {{"6-1", map[string]any{"cmd_id": "2-1", "target": relayOwner}}},
			}, read: -1}
	}
	out := map[string]agentState{"nothing yet": {values: fields{"dispatch": "tok"}, read: -1}, "all": all()}
	with := func(name string, change func(s *agentState)) {
		s := all()
		change(&s)
		out[name] = s
	}
	set := func(name, k, f, v string) {
		with(name, func(s *agentState) {
			if s.maps[k] == nil {
				s.maps[k] = fields{}
			}
			s.maps[k][f] = v
		})
	}
	gone := func(name, k, f string) {
		with(name, func(s *agentState) {
			if delete(s.maps[k], f); len(s.maps[k]) == 0 {
				delete(s.maps, k)
			}
		})
	}
	with("another's lease", func(s *agentState) { s.values["dispatch"] = "other" })
	with("no lease", func(s *agentState) { delete(s.values, "dispatch") })
	set("answered", "outbox:"+relayOwner+":result", relayEntryID, `{"state":"refused","text":"before","at":"5"}`)
	set("another answered", "outbox:"+relayOwner+":result", "9-2", `{"state":"applied","text":"","at":"5"}`)
	gone("the gate closed", "gate:"+relayOwner, "2-1")
	set("the gate opened again", "gate:"+relayOwner, "2-1", gate("coder", "s1")+" again")
	set("the gate of another subject", "gate:"+relayOwner, "2-1", gate("coder", "s2"))
	gone("the older gate closed", "gate:"+relayOwner, "1-1")
	set("the older gate opened again", "gate:"+relayOwner, "1-1", gate("coder", "s1")+" again")
	gone("the gate it opened closed", "gate:coder", "4-1")
	set("the gate it opened, another's", "gate:coder", "4-1", gate("master", "s1"))
	gone("not registered", "agents", relayOwner)
	set("registered as another process", "agents", relayOwner, strings.Replace(registered, "99", "98", 1))
	set("registered, idle", "agents", relayOwner, strings.Replace(registered, "working", "idle", 1))
	set("registered as no JSON", "agents", relayOwner, "{")
	gone("no check-back", "checkback", relayOwner)
	set("a check-back on another", "checkback", relayOwner, `{"what":"x","count":1,"first_set_id":7,"norm":"x"}`)
	set("a check-back of no JSON", "checkback", relayOwner, "{")
	bg := "bgtasks:" + relayOwner + ":4242-99"
	with("tasks seen", func(s *agentState) {
		s.values[bg] = `{"pid":4242,"tasks":[` + strings.Replace(relayTask, "{", `{"first_seen":77,`, 1) + `]}`
	})
	with("tasks of another", func(s *agentState) {
		s.values[bg] = `{"pid":4243,"tasks":[` + strings.Replace(relayTask, "{", `{"first_seen":77,`, 1) + `]}`
	})
	with("tasks of no JSON", func(s *agentState) { s.values[bg] = `{` })
	gone("no request", "board", "t1")
	set("a request to another", "board", "t1", strings.Replace(request, relayOwner, "foureyes", 1))
	set("a request sent again", "board", "t1", strings.Replace(request, "2-1", "3-1", 1))
	set("a request with no attempt", "board", "t1", strings.Replace(request, `"attempts":3,`, "", 1))
	set("a task that is no request", "board", "t1", `{"state":"todo"}`)
	set("a task of no JSON", "board", "t1", "{")
	return out
}

// relayer is the relay of this build, or of an older one.
type relayer interface {
	Relay(ctx context.Context, token string, e OutboxEntry, host HostProc) (RelayResult, error)
	FencedPruneOutbox(ctx context.Context, token, role string, keep time.Duration) (int, error)
	FillInbox(ctx context.Context, token, role, scanned string) (string, int, error)
}

var _, _ relayer = (*Bus)(nil), oldBus{}

// relayNow is s with the ids just given to verdicts and reports, and the time a
// check-back of ten minutes is due, by name.
func relayNow(s string) string {
	s = relayDue.ReplaceAllStringFunc(s, func(m string) string {
		due, _ := strconv.ParseInt(relayDue.FindStringSubmatch(m)[1], 10, 64)
		return `"due_ms":10min after ` + aboutNow(strconv.FormatInt(due-(10*time.Minute).Milliseconds(), 10))
	})
	return relayNamed.ReplaceAllString(s, "NOW")
}

var (
	relayNamed = regexp.MustCompile(`\bNOW-\d+`)
	relayDue   = regexp.MustCompile(`"due_ms":(\d{13})`)
)

func relayStored(b *Bus) string { return relayNow(agentStored(b)) }

func relayTold(b *Bus, r RelayResult, err error) string {
	return relayNow(aboutNow(newIDs(b, told(err, r.State, ": ", r.Text))))
}

// Each entry, on each state, is answered and applied as the old script did. So it is
// when another client makes another of the states between the plan and the write: the
// old plan of the first state then meets the second. A plan that refuses needs no more
// than the lease and no answer yet: it meets the states that change those.
func TestRelayLikeTheOldScripts(t *testing.T) {
	ctx, rules, states := context.Background(), relayRules(), relayStates()
	var n, late, done atomic.Int64
	type pair struct{ was, is *Bus }
	free := make(chan pair, 4)
	for range cap(free) {
		free <- pair{dialMerge(t), dialMerge(t)}
	}
	var all sync.WaitGroup
	for name, e := range rules {
		for first := range states {
			on := <-free
			all.Go(func() {
				defer func() { free <- on }()
				was, is := on.was, on.is
				states[first].set(was)
				plan, err := oldBus{was}.relayPlan(ctx, e, relayHost)
				if err != nil {
					t.Error(err)
				}
				for then := range states {
					if plan.Refuse != "" && !slices.Contains([]string{first, "all", "another's lease", "no lease", "answered"}, then) {
						continue
					}
					states[first].set(is)
					b, changed := is, false
					if first != then {
						b = before(is, func() { changed = true; states[then].set(is) })
					}
					r, err := b.Relay(ctx, "tok", e, relayHost)
					z := relayTold(is, r, err)

					states[first].set(was)
					r, answered, err := oldBus{was}.RelayResultOf(ctx, relayOwner, relayEntryID)
					if err != nil {
						t.Error(err)
					}
					if !answered {
						plan, perr := oldBus{was}.relayPlan(ctx, e, relayHost)
						if perr != nil {
							t.Error(perr)
						}
						if changed {
							states[then].set(was)
						}
						r, err = oldBus{was}.applyRelay(ctx, "tok", e, plan)
					}
					if a := relayTold(was, r, err); a != z {
						t.Errorf("%s on %s, then %s: told %q, want %q", name, first, then, z, a)
					}
					if a, z := relayStored(was), relayStored(is); a != z {
						t.Errorf("%s on %s, then %s: stored\n%s\nwant\n%s", name, first, then, z, a)
					}
					n.Add(1)
					if changed {
						late.Add(1)
					}
					if strings.HasPrefix(z, RelayApplied) {
						done.Add(1)
					}
				}
			})
		}
	}
	all.Wait()
	if t.Logf("%d cases, %d changed meanwhile, %d applied", n.Load(), late.Load(), done.Load()); n.Load() < 28000 || late.Load() < 25000 || done.Load() < 18000 {
		t.Fatal("too few")
	}
}

// Eight relays of one entry at once, half of them an older build's: it is applied once,
// and all are told the one answer.
func TestRelayManyAtOnce(t *testing.T) {
	ctx, turn, once := context.Background(), dialMerge(t), dialMerge(t)
	for name, e := range relayRules() {
		for state, s := range relayStates() {
			s.set(turn)
			r, err := oldBus{turn}.Relay(ctx, "tok", e, relayHost)
			a := relayTold(turn, r, err)
			s.set(once)
			var z [8]string
			together(len(z), func(i int) error {
				by := relayer(once)
				if i%2 == 0 {
					by = oldBus{once}
				}
				r, err := by.Relay(ctx, "tok", e, relayHost)
				z[i] = relayTold(once, r, err)
				return nil
			})
			for i := range z {
				if z[i] != a {
					t.Errorf("%s on %s: %d was told %q, want %q", name, state, i, z[i], a)
				}
			}
			if a, z := relayStored(turn), relayStored(once); a != z {
				t.Errorf("%s on %s: stored\n%s\nwant\n%s", name, state, z, a)
			}
		}
	}
}

// Many different entries at once lose nothing: of the verdicts on one challenge one is
// recorded, and every report is written with its notice.
func TestRelayManyEntriesAtOnce(t *testing.T) {
	b, ctx := dialMerge(t), context.Background()
	relayStates()["all"].set(b)
	const n = 24
	var applied atomic.Int64
	for _, err := range together(n, func(i int) error {
		e := relayRules()["approve"]
		if i%2 == 0 {
			e = relayRules()["report to two"]
		}
		e.ID = fmt.Sprintf("10-%d", i)
		by := relayer(b)
		if i%4 < 2 {
			by = oldBus{b}
		}
		r, err := by.Relay(ctx, "tok", e, relayHost)
		if e.Verb == "verdict" && r.State == RelayApplied {
			applied.Add(1)
		}
		return err
	}) {
		if err != nil {
			t.Error(err)
		}
	}
	notices := 0
	for _, c := range cmdEntries(t, b) {
		if c["type"] == CmdDirective && c["from"] == relayOwner {
			notices++
		}
	}
	reports := b.r.XLen(ctx, StreamKey(b.project, "report")).Val()
	if v := ledger(t, b); applied.Load() != 1 || len(v) != 1 || reports != 2+n/2 || notices != n || b.r.HLen(ctx, OutboxResultKey(b.project, relayOwner)).Val() != n {
		t.Fatalf("%d applied, %d verdicts, %d reports, %d notices", applied.Load(), len(v), reports, notices)
	}
	if c, err := b.AuditVerify(ctx); err != nil || !c.OK {
		t.Fatalf("audit %+v %v", c, err)
	}
}

// Whoever has no token is no holder, of no lease or of an empty one.
func TestRelayOfNoToken(t *testing.T) {
	b, ctx := dialMerge(t), context.Background()
	for _, state := range []string{"all", "no lease"} {
		relayStates()[state].set(b)
		was := everyRecord(b)
		for name, e := range relayRules() {
			if _, err := b.Relay(ctx, "", e, relayHost); !errors.Is(err, ErrNotHolder) {
				t.Errorf("%s on %s: %v", name, state, err)
			}
		}
		if _, err := b.FencedPruneOutbox(ctx, "", relayOwner, 0); !errors.Is(err, ErrNotHolder) {
			t.Errorf("prune on %s: %v", state, err)
		}
		if _, _, err := b.FillInbox(ctx, "", relayOwner, ""); !errors.Is(err, ErrNotHolder) {
			t.Errorf("fill on %s: %v", state, err)
		}
		if everyRecord(b) != was {
			t.Errorf("written on %s", state)
		}
	}
}

// The relay has the rights it needs as the dispatcher, under broker.acl.
func TestACLRelayAsTheDispatcher(t *testing.T) {
	b, ctx := dialMerge(t), context.Background()
	as := aclPromoteAs(t, b, ACLDispatcher)
	for name, e := range relayRules() {
		for state, s := range relayStates() {
			var got [2]string
			for i, by := range []*Bus{b, as} {
				s.set(b)
				r, err := by.Relay(ctx, "tok", e, relayHost)
				got[i] = relayTold(b, r, err) + "\n" + relayStored(b)
			}
			if got[0] != got[1] {
				t.Errorf("%s on %s: as the dispatcher\n%s\nwant\n%s", name, state, got[1], got[0])
			}
		}
	}
	relayStates()["all"].set(b)
	if _, n, err := as.FillInbox(ctx, "tok", relayOwner, ""); err != nil || n != 2 {
		t.Errorf("fill: %d %v", n, err)
	}
	b.r.XAdd(ctx, &redis.XAddArgs{Stream: OutboxKey(b.project, relayOwner), ID: relayEntryID, Values: []string{"verb", "x"}})
	if n, _, err := as.OutboxBacklog(ctx, relayOwner); err != nil || n != 1 {
		t.Errorf("backlog: %d %v", n, err)
	}
	if es, _, err := as.OutboxAfter(ctx, relayOwner, "0-0", 5); err != nil || len(es) != 1 {
		t.Errorf("outbox: %v %v", es, err)
	}
	b.r.HSet(ctx, OutboxResultKey(b.project, relayOwner), relayEntryID, `{}`)
	if n, err := as.FencedPruneOutbox(ctx, "tok", relayOwner, time.Hour); err != nil || n != 1 {
		t.Errorf("prune: %d %v", n, err)
	}
	if err := as.WaitOutboxes(ctx, map[string]string{relayOwner: ""}, "", time.Millisecond); err != nil {
		t.Errorf("wait: %v", err)
	}
}

// A reviewer's own user, which may run no script, writes its outbox and reads its
// answer; it writes no other's outbox.
func TestACLReviewerSendsAndIsAnswered(t *testing.T) {
	b, ctx := dialMerge(t), context.Background()
	c := revClientAs(t, b.r, b.project, relayOwner)
	as, err := Open(OnRedis(c), b.project)
	if err != nil {
		t.Fatal(err)
	}
	id, err := as.SendOutbox(ctx, relayOwner, "report", map[string]string{"message": agentText})
	if err != nil {
		t.Fatal(err)
	}
	es, last, err := b.OutboxAfter(ctx, relayOwner, "0-0", 5)
	if err != nil || last != id || len(es) != 1 || es[0].Verb != "report" || es[0].Args["message"] != agentText {
		t.Fatalf("%+v %s %v", es, last, err)
	}
	b.r.XAdd(ctx, &redis.XAddArgs{Stream: OutboxKey(b.project, relayOwner), Values: []string{"verb", "report"}})
	b.r.XAdd(ctx, &redis.XAddArgs{Stream: OutboxKey(b.project, relayOwner), Values: []string{"verb", "report", "args", "{"}})
	if es, _, err := b.OutboxAfter(ctx, relayOwner, id, 5); err != nil || len(es) != 2 || es[0].Bad != "" || es[1].Bad == "" {
		t.Fatalf("no args, then bad ones: %+v %v", es, err)
	}
	if _, ok, err := as.AwaitRelay(ctx, relayOwner, id, 0); ok || err != nil {
		t.Fatalf("before its answer: %v %v", ok, err)
	}
	b.r.HSet(ctx, OutboxResultKey(b.project, relayOwner), id, `{"state":"applied","text":"t","at":"5"}`)
	if r, ok, err := as.AwaitRelay(ctx, relayOwner, id, 0); !ok || err != nil || r != (RelayResult{RelayApplied, "t", "5"}) {
		t.Fatalf("%+v %v %v", r, ok, err)
	}
	if _, err := as.SendOutbox(ctx, "foureyes", "report", nil); !errors.Is(err, broker.ErrDenied) {
		t.Fatalf("another's outbox: %v", err)
	}
}

// A record of another type is told, the entry stays unanswered, and nothing is written:
// the script had by then written what came before it.
func TestRelayRefusesAnotherType(t *testing.T) {
	b, ctx, n := dialMerge(t), context.Background(), 0
	keys := []string{"dispatch", "agents", "gate:" + relayOwner, "gate:coder", "handoff", "checkback", "background:" + relayOwner, "bgtasks:" + relayOwner + ":4242-99", "board", "cmd", "report",
		"inbox:" + relayOwner, "outbox:" + relayOwner + ":result", "outbox:" + relayOwner, "status", "verdicts", "usage", "helpers", "resume"}
	do := map[string]func() error{
		"prune": func() error { _, err := b.FencedPruneOutbox(ctx, "tok", relayOwner, 0); return err },
		"fill":  func() error { _, _, err := b.FillInbox(ctx, "tok", relayOwner, ""); return err },
	}
	for name, e := range relayRules() {
		do[name] = func() error { _, err := b.Relay(ctx, "tok", e, relayHost); return err }
	}
	for name, f := range do {
		for _, k := range keys {
			relayStates()["all"].set(b)
			b.r.Del(ctx, b.project+":"+k)
			b.r.RPush(ctx, b.project+":"+k, "x")
			was := everyRecord(b)
			if err := f(); err != nil {
				if n++; !strings.Contains(err.Error(), "WRONGTYPE") || everyRecord(b) != was {
					t.Errorf("%s, %s a list: %v, or something written", name, k, err)
				}
			}
		}
	}
	if n < 150 {
		t.Fatal("too few", n)
	}
}

// A field that holds an empty text is a field all the same: the old plan took it for
// none, and its script then refused the entry for a change nobody had made.
func TestRelayOverAnEmptyField(t *testing.T) {
	b, ctx := dialMerge(t), context.Background()
	for rule, k := range map[string]string{"check back": "checkback", "status": "agents"} {
		for _, old := range []bool{true, false} {
			s := relayStates()["all"]
			s.maps[k][relayOwner] = ""
			s.set(b)
			by, want := relayer(b), RelayApplied
			if old {
				by, want = oldBus{b}, RelayRefused
			}
			if r, err := by.Relay(ctx, "tok", relayRules()[rule], relayHost); err != nil || r.State != want {
				t.Errorf("%s, old %v: %+v %v", rule, old, r, err)
			}
		}
	}
}

// A long refusal is cut in the audit between two characters, never inside one.
func TestRelayCutsALongRefusal(t *testing.T) {
	b, ctx := dialMerge(t), context.Background()
	relayStates()["all"].set(b)
	why := "x" + strings.Repeat("é", 200)
	r, err := b.applyRelay(ctx, "tok", OutboxEntry{ID: relayEntryID, Owner: relayOwner, Verb: "turn"}, relayPlan{Refuse: why})
	if err != nil || r != (RelayResult{State: RelayRefused, Text: why}) {
		t.Fatalf("%+v %v", r, err)
	}
	if al := auditLines(t, b); len(al) != 1 || al[0].Detail != why[:279] {
		t.Fatalf("%+v", al)
	}
	if got, _, err := b.RelayResultOf(ctx, relayOwner, relayEntryID); err != nil || got.Text != why || got.At == "" {
		t.Fatalf("%+v %v", got, err)
	}
	r, err = b.applyRelay(ctx, "tok", OutboxEntry{ID: "9-2", Owner: relayOwner, Verb: "turn"}, relayPlan{Refuse: "a\nb" + strings.Repeat("c", 2*AuditDetailMax)})
	if err != nil || r.Text != "a b"+strings.Repeat("c", AuditDetailMax-4)+"…" {
		t.Fatalf("%+v %v", r, err)
	}
}

// The ledger keeps about as many verdicts as the person's setting says.
func TestRelayedVerdictKeepsTheLedgersCap(t *testing.T) {
	b, ctx := dialMerge(t), context.Background()
	t.Setenv("AGENT_BUS_VERDICT_MAX", "300")
	s := relayStates()["all"]
	for i := range 900 {
		s.journals["verdicts"] = append(s.journals["verdicts"], entry{fmt.Sprintf("1-%d", i+1), map[string]any{"subject": "x"}})
	}
	s.set(b)
	if r, err := b.Relay(ctx, "tok", relayRules()["approve"], relayHost); err != nil || r.State != RelayApplied {
		t.Fatalf("%+v %v", r, err)
	}
	if n := b.r.XLen(ctx, VerdictsKey(b.project)).Val(); n < 300 || n > 500 {
		t.Fatalf("%d verdicts kept", n)
	}
}

// The largest setting there is records the verdict, as any other.
func TestRelayedVerdictUnderTheLargestCap(t *testing.T) {
	b, ctx := dialMerge(t), context.Background()
	t.Setenv("AGENT_BUS_VERDICT_MAX", "9223372036854775807")
	relayStates()["all"].set(b)
	if r, err := b.Relay(ctx, "tok", relayRules()["approve"], relayHost); err != nil || r.State != RelayApplied || len(ledger(t, b)) != 1 {
		t.Fatalf("%+v %v", r, err)
	}
}

// outboxState is an outbox of n entries, one a minute, the newest a minute old at
// now, answered but for each fifth.
func outboxState(b *Bus, n int, now time.Time) {
	s := agentState{values: map[string]string{"dispatch": "tok"}, maps: map[string]map[string]string{"outbox:" + relayOwner + ":result": {"5-5": "{}"}}, journals: map[string][]entry{}, read: -1}
	for i := n; i > 0; i-- {
		id := strconv.FormatInt(now.Add(-time.Duration(i)*time.Minute).UnixMilli(), 10) + "-0"
		s.journals["outbox:"+relayOwner] = append(s.journals["outbox:"+relayOwner], entry{id, map[string]any{"verb": "x"}})
		if i%5 != 0 {
			s.maps["outbox:"+relayOwner+":result"][id] = `{"state":"applied","text":"","at":"5"}`
		}
	}
	s.set(b)
}

// outboxLeft is the outbox and its answers, as ids.
func outboxLeft(b *Bus) string {
	ctx := context.Background()
	var ids []string
	for _, e := range b.r.XRange(ctx, OutboxKey(b.project, relayOwner), "-", "+").Val() {
		ids = append(ids, e.ID)
	}
	answers := b.r.HKeys(ctx, OutboxResultKey(b.project, relayOwner)).Val()
	slices.Sort(answers)
	return fmt.Sprint(ids, answers)
}

// The prune takes what the old script took: what is answered and old enough, of the
// thousand oldest; with the two builds at once each entry is counted by one.
func TestPruneOutboxLikeTheOldScript(t *testing.T) {
	was, is, ctx := dialMerge(t), dialMerge(t), context.Background()
	for _, c := range []struct {
		entries, minutes, want int
	}{{0, 0, 0}, {50, 100, 0}, {50, 20, 24}, {50, 0, 40}, {1301, 100, 800}, {1301, 0, 800}} {
		now := time.Now()
		outboxState(was, c.entries, now)
		outboxState(is, c.entries, now)
		keep := time.Duration(c.minutes)*time.Minute + 30*time.Second
		if c.minutes == 0 {
			keep = 0
		}
		a, err1 := oldBus{was}.FencedPruneOutbox(ctx, "tok", relayOwner, keep)
		z, err2 := is.FencedPruneOutbox(ctx, "tok", relayOwner, keep)
		if err1 != nil || err2 != nil || a != z || z != c.want || outboxLeft(was) != outboxLeft(is) {
			t.Errorf("%+v: %d %v, the script %d %v", c, z, err2, a, err1)
		}
		outboxState(is, c.entries, now)
		var sum atomic.Int64
		for _, err := range together(8, func(i int) error {
			by := relayer(is)
			if i%2 == 0 {
				by = oldBus{is}
			}
			n, err := by.FencedPruneOutbox(ctx, "tok", relayOwner, keep)
			sum.Add(int64(n))
			return err
		}) {
			if err != nil {
				t.Error(err)
			}
		}
		if c.entries <= 1000 && (int(sum.Load()) != c.want || outboxLeft(is) != outboxLeft(was)) {
			t.Errorf("%+v, eight at once: %d", c, sum.Load())
		}
	}
	outboxState(is, 50, time.Now())
	if n, err := before(is, func() { oldBus{is}.FencedPruneOutbox(ctx, "tok", relayOwner, 20*time.Minute) }).FencedPruneOutbox(ctx, "tok", relayOwner, 0); err != nil || n != 16 {
		t.Errorf("after another's prune: %d %v, want what it left", n, err)
	}
	outboxState(is, 10, time.Now())
	if _, err := is.FencedPruneOutbox(ctx, "stale", relayOwner, 0); !errors.Is(err, ErrNotHolder) {
		t.Errorf("no holder: %v", err)
	}
	left := outboxLeft(is)
	if _, err := before(is, func() { is.r.Set(ctx, DispatchKey(is.project), "other", 0) }).FencedPruneOutbox(ctx, "tok", relayOwner, 0); !errors.Is(err, ErrNotHolder) || outboxLeft(is) != left {
		t.Errorf("the lease lost meanwhile: %v", err)
	}
}

// An entry is kept until it is keep old, to the millisecond.
func TestPruneOutboxToTheMillisecond(t *testing.T) {
	b, ctx := dialMerge(t), context.Background()
	k := OutboxKey(b.project, relayOwner)
	for ago, want := range map[time.Duration]int{time.Hour + time.Millisecond: 1, time.Hour: 1, time.Hour - time.Millisecond: 0} {
		b.r.Del(ctx, k)
		b.r.Set(ctx, DispatchKey(b.project), "tok", 0)
		at := b.r.Time(ctx).Val()
		id := strconv.FormatInt(at.Add(-ago).UnixMilli(), 10) + "-7"
		b.r.XAdd(ctx, &redis.XAddArgs{Stream: k, ID: id, Values: []string{"verb", "x"}})
		b.r.HSet(ctx, OutboxResultKey(b.project, relayOwner), id, "{}")
		still := *b
		still.k = clock{b.k, at}
		if n, err := still.FencedPruneOutbox(ctx, "tok", relayOwner, time.Hour); err != nil || n != want {
			t.Errorf("%v ago: %d %v, want %d", ago, n, err, want)
		}
	}
}

// clock is a broker whose reads are all of one time.
type clock struct {
	broker.Broker
	at time.Time
}

func (c clock) Get(ctx context.Context, reads ...broker.Read) (broker.Snapshot, error) {
	got, err := c.Broker.Get(ctx, reads...)
	got.Time = c.at
	return got, err
}

// inboxStates are the cmd journal and the owner's inbox as a fill meets them.
func inboxStates() map[string]func(*Bus) {
	type step func(b *Bus, p redis.Pipeliner)
	ctx := context.Background()
	add := func(k, id string, values ...string) step {
		return func(b *Bus, p redis.Pipeliner) {
			p.XAdd(ctx, &redis.XAddArgs{Stream: b.project + ":" + k, ID: id, Values: values})
		}
	}
	cmds := func(b *Bus, p redis.Pipeliner) {
		for i, target := range []string{relayOwner, "coder", relayOwner, relayOwner, "master"} {
			add("cmd", fmt.Sprintf("%d-1", i+1), "from", "é", "target", target, "command", agentText, "cmd_id", "forged")(b, p)
		}
	}
	reader := func(at string) step {
		return func(b *Bus, p redis.Pipeliner) {
			p.XGroupCreateMkStream(ctx, StreamKey(b.project, "cmd"), relayOwner, at)
		}
	}
	copied := func(id string) step { return add("inbox:"+relayOwner, "7-"+id[:1], "cmd_id", id, "target", relayOwner) }
	many := func(b *Bus, p redis.Pipeliner) {
		for i := range 450 {
			add("cmd", fmt.Sprintf("6-%d", i+1), "target", []string{relayOwner, "x", "y"}[i%3])(b, p)
		}
	}
	out := map[string]func(*Bus){}
	for name, steps := range map[string][]step{
		"no cmd": nil, "cmds": {cmds}, "a reader at the start": {cmds, reader("0")}, "a reader past the first": {cmds, reader("1-1")}, "a reader, no cmd": {reader("0")},
		"copied to the third": {cmds, copied("3-1")}, "copied all": {cmds, copied("4-1")}, "copied, the reader behind": {cmds, copied("3-1"), reader("0")},
		"a copy of nothing": {cmds, add("inbox:"+relayOwner, "7-8", "a", "b")}, "a copy of no id": {cmds, add("inbox:"+relayOwner, "7-9", "cmd_id", "x")}, "many": {cmds, copied("1-1"), many},
		"cmds, all removed": {cmds, func(b *Bus, p redis.Pipeliner) {
			p.XDel(ctx, StreamKey(b.project, "cmd"), "1-1", "2-1", "3-1", "4-1", "5-1")
		}},
		"the last removed": {cmds, func(b *Bus, p redis.Pipeliner) { p.XDel(ctx, StreamKey(b.project, "cmd"), "5-1") }},
	} {
		out[name] = func(b *Bus) {
			p := b.r.TxPipeline()
			p.Del(ctx, append(b.r.Keys(ctx, b.project+":*").Val(), b.project+":none")...)
			p.Set(ctx, DispatchKey(b.project), "tok", 0)
			for _, s := range steps {
				s(b, p)
			}
			if _, err := p.Exec(ctx); err != nil {
				panic(err)
			}
		}
	}
	return out
}

// The inbox fill copies what the old one did, from where it did, and says so; when the
// inbox moves between its read and its write it copies nothing.
func TestFillInboxLikeTheOldScript(t *testing.T) {
	was, is, ctx, states := dialMerge(t), dialMerge(t), context.Background(), inboxStates()
	for first, set := range states {
		for _, scanned := range []string{"", "0-0", "2-1", "4-1", "5-1", "9-9"} {
			for _, tok := range []string{"tok", "other"} {
				set(was)
				set(is)
				say := func(cur string, n int, err error) string { return fmt.Sprint(cur, " ", n, " ", err) }
				a, z := say(oldBus{was}.FillInbox(ctx, tok, relayOwner, scanned)), say(is.FillInbox(ctx, tok, relayOwner, scanned))
				if tok == "other" {
					a = say(scanned, 0, ErrNotHolder) // the old one said another refusal first, or found nothing to do
				}
				if a != z || relayStored(was) != relayStored(is) {
					t.Errorf("%s, from %q, %s: %s, want %s\n%s\nwant\n%s", first, scanned, tok, z, a, relayStored(is), relayStored(was))
				}
			}
		}
		for then, change := range states {
			set(is)
			moved := false
			cur, n, err := before(is, func() {
				old := is.r.XInfoStream(ctx, InboxKey(is.project, relayOwner)).Val()
				change(is)
				now := is.r.XInfoStream(ctx, InboxKey(is.project, relayOwner)).Val()
				moved = fmt.Sprint(old) != fmt.Sprint(now)
			}).FillInbox(ctx, "tok", relayOwner, "0-0")
			if moved != errors.Is(err, errInboxMoved) || moved && (n != 0 || cur != "0-0") {
				t.Errorf("%s, then %s: %q %d %v, moved %v", first, then, cur, n, err, moved)
			}
		}
	}
	states["copied to the third"](is)
	if _, _, err := before(is, func() { is.r.Set(ctx, DispatchKey(is.project), "other", 0) }).FillInbox(ctx, "tok", relayOwner, ""); !errors.Is(err, ErrNotHolder) || is.r.XLen(ctx, InboxKey(is.project, relayOwner)).Val() != 1 {
		t.Errorf("the lease lost meanwhile: %v", err)
	}
}

// Many fills at once, of the two builds: each entry is copied once, in order.
func TestFillInboxManyAtOnce(t *testing.T) {
	b, ctx := dialMerge(t), context.Background()
	inboxStates()["many"](b)
	for range 4 {
		for _, err := range together(8, func(i int) error {
			by := relayer(b)
			if i%2 == 0 {
				by = oldBus{b}
			}
			_, _, err := by.FillInbox(ctx, "tok", relayOwner, "")
			return err
		}) {
			if err != nil && !errors.Is(err, errInboxMoved) {
				t.Error(err)
			}
		}
	}
	var want, got []string
	for _, e := range b.r.XRange(ctx, StreamKey(b.project, "cmd"), "(1-1", "+").Val() {
		if e.Values["target"] == relayOwner {
			want = append(want, e.ID)
		}
	}
	for _, e := range inbox(t, b, relayOwner)[1:] {
		got = append(got, e.Values["cmd_id"].(string))
	}
	if !slices.Equal(got, want) {
		t.Fatalf("copied %d %v, want %d", len(got), got, len(want))
	}
}

// The wait ends with an entry of an outbox or of {p}:cmd after the ids it is given;
// "" is an outbox's start, and the cmd journal's end.
func TestWaitOutboxes(t *testing.T) {
	b, ctx := dialMerge(t), context.Background()
	id := outbox(t, b, relayOwner, "x", nil)
	cmd, err := b.Cmd(ctx, "a", "b", CmdDirective, "", "x")
	if err != nil {
		t.Fatal(err)
	}
	wait := func(from map[string]string, cmd string, block time.Duration) bool {
		t.Helper()
		start := time.Now()
		if err := b.WaitOutboxes(ctx, from, cmd, block); err != nil {
			t.Fatal(err)
		}
		return time.Since(start) < block
	}
	const short, long = 60 * time.Millisecond, 20 * time.Second
	for _, c := range []struct {
		name string
		from map[string]string
		cmd  string
		ends bool
	}{
		{"nothing new", map[string]string{relayOwner: id}, cmd, false}, {"no cmd read yet", map[string]string{relayOwner: id}, "", false}, {"no outbox", nil, "0-0", false},
		{"an outbox not read", map[string]string{relayOwner: ""}, cmd, true}, {"an entry of the second", map[string]string{"foureyes": "", relayOwner: "0-0"}, cmd, true}, {"a cmd", map[string]string{relayOwner: id}, "0-0", true},
	} {
		block := short
		if c.ends {
			block = long
		}
		if got := wait(c.from, c.cmd, block); got != c.ends {
			t.Errorf("%s: ended early %v", c.name, got)
		}
	}
	for name, add := range map[string]func(){
		"an entry": func() { b.SendOutbox(ctx, relayOwner, "y", nil) }, "a cmd": func() { b.Cmd(ctx, "a", "b", CmdDirective, "", "y") }} {
		last := b.r.XRevRangeN(ctx, OutboxKey(b.project, relayOwner), "+", "-", 1).Val()[0].ID
		timer := time.AfterFunc(100*time.Millisecond, add)
		if !wait(map[string]string{relayOwner: last}, "", long) {
			t.Errorf("%s did not end the wait", name)
		}
		timer.Stop()
	}
	if err := b.WaitOutboxes(ctx, map[string]string{"Bad": ""}, "", long); err == nil {
		t.Error("a bad role waited for")
	}
}
