package bus

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/netbja/agent-bus-monitor/broker"
)

// deliverer is delivery, forgetting and draining, of this build or of an older one.
type deliverer interface {
	DrainGoneQueue(ctx context.Context, token string, q GoneQueue) (DrainResult, error)
	forgetIfClear(ctx context.Context, token, role, own string, was RetiredAs, resolveTo string) (ForgetResult, error)
	ForgetAgent(ctx context.Context, agent string) (bool, error)
	EnsureGroup(ctx context.Context, agent string, horizon time.Duration) error
	FencedEnsureGroup(ctx context.Context, token, agent string, horizon time.Duration) error
	deliveryUpdate(ctx context.Context, agent, token string, e Event, mode, delivery string) error
	deliverOne(ctx context.Context, agent, consumer, token, floor string, keepHuman bool, block time.Duration, deliver func(Event) error) (bool, error)
}

var _, _ deliverer = (*Bus)(nil), oldBus{}

const (
	goneStart = 1766500000123457 // a macOS start: more digits than a float keeps
	goneLast  = "9999999999999-1"
	goneOwn   = `{"to_profile":"","by":"master","old_pid":42,"kind":"retire","nonce":"n1"}`
)

func deliveryTold(b *Bus, err error, v ...any) string {
	return strings.ReplaceAll(aboutNow(conductorTold(b, err, v...)), b.project, "P")
}

// deliveryStored is everyRecord with where each reader of cmd is and what it has.
func deliveryStored(b *Bus) string {
	ctx, cmd := context.Background(), StreamKey(b.project, "cmd")
	var out strings.Builder
	out.WriteString(everyRecord(b))
	for _, g := range b.r.XInfoGroups(ctx, cmd).Val() {
		at := g.LastDeliveredID
		if ms, _ := splitID(at); time.Since(time.UnixMilli(ms).Add(time.Hour)).Abs() < 20*time.Second {
			at = "an hour ago"
		}
		fmt.Fprint(&out, g.Name, " at ", at)
		for _, p := range b.r.XPendingExt(ctx, &redis.XPendingExtArgs{Stream: cmd, Group: g.Name, Start: "-", End: "+", Count: 2000}).Val() {
			fmt.Fprint(&out, " ", p.ID)
		}
	}
	return newIDs(b, out.String())
}

func deliveryRule(f func(b deliverer) (error, []any)) askRule {
	return askRule{
		func(b *Bus) string { err, v := f(oldBus{b}); return deliveryTold(b, err, v...) },
		func(b *Bus) string { err, v := f(b); return deliveryTold(b, err, v...) },
	}
}

// receiverRule is what the subscriber of token r does to its lease: whether it still
// had it, and whether that has now its whole time to live.
func receiverRule(old *redis.Script, w broker.Write, args ...any) askRule {
	ctx := context.Background()
	told := func(b *Bus, had bool, err error) string {
		return deliveryTold(b, err, had, b.r.PTTL(ctx, ReceiverKey(b.project, "coder")).Val() > receiverLease-10*time.Second)
	}
	return askRule{
		func(b *Bus) string {
			n, err := old.Run(ctx, b.r, []string{ReceiverKey(b.project, "coder")}, append([]any{"r"}, args...)...).Int()
			return told(b, n == 1, err)
		},
		func(b *Bus) string {
			err := (&receiver{b: b, lease: receiverKey("coder"), token: "r"}).held(ctx, w)
			if errors.Is(err, errReceiverLost) {
				return told(b, false, nil)
			}
			return told(b, err == nil, err)
		},
	}
}

// deliveryRules are the rules another client can come between: each decides again on
// what it then finds.
func deliveryRules(tok string) map[string]askRule {
	ctx := context.Background()
	was := &RetiredAs{PID: 42, PIDStart: goneStart, Episode: 5}
	drain := func(q GoneQueue) askRule {
		q.Agent, q.EscalateTo = "coder", "master"
		return deliveryRule(func(b deliverer) (error, []any) {
			r, err := b.DrainGoneQueue(ctx, tok, q)
			return err, []any{r.Drained, r.Tie, r.Acked, r.EscID, r.Resolved}
		})
	}
	forget := func(tok, own string, was RetiredAs, to string) askRule {
		return deliveryRule(func(b deliverer) (error, []any) {
			r, err := b.forgetIfClear(ctx, tok, "coder", own, was, to)
			return err, []any{r.Forgot, r.Held, r.EscID, r.Resolved}
		})
	}
	neighbour := *was
	neighbour.PIDStart++
	later := *was
	later.Episode++
	rules := map[string]askRule{
		"drain":                         drain(GoneQueue{HighID: "4-1", Was: was, Why: "pane gone", After: time.Hour}),
		"drain all":                     drain(GoneQueue{HighID: goneLast, Was: was, Why: "pane gone", After: time.Hour}),
		"drain, not registered":         drain(GoneQueue{HighID: goneLast, Why: "not registered", After: time.Hour}),
		"drain to the pending one":      drain(GoneQueue{HighID: "1-1", Was: was, Why: "pane gone", After: time.Millisecond}),
		"drain to before all":           drain(GoneQueue{HighID: "0-5", Was: was, Why: "pane gone", After: time.Millisecond}),
		"drain to no id":                drain(GoneQueue{HighID: "4", Was: was, Why: "pane gone", After: time.Millisecond}),
		"drain of the next start":       drain(GoneQueue{HighID: "4-1", Was: &neighbour, Why: "pane gone", After: time.Hour}),
		"forget":                        forget(tok, goneOwn, *was, "master"),
		"forget, unfenced":              forget("", goneOwn, *was, ""),
		"forget, another's intent":      forget(tok, strings.Replace(goneOwn, "n1", "n2", 1), *was, "master"),
		"forget of the next start":      forget(tok, goneOwn, neighbour, "master"),
		"forget of a later declaration": forget("", goneOwn, later, ""),
		// All it has, whatever it is. Of no journal the older one made a failure, once all
		// was removed.
		"leave": deliveryRule(func(b deliverer) (error, []any) {
			had, err := b.ForgetAgent(ctx, "coder")
			if err != nil && strings.Contains(err.Error(), "requires the key to exist") {
				err = nil
			}
			return err, []any{had}
		}),
		"renew":   receiverRule(oldRenewReceiver, broker.Expire(receiverKey("coder"), receiverLease), receiverLease.Milliseconds()),
		"release": receiverRule(oldReleaseReceiver, broker.Drop(receiverKey("coder"))),
		"a reader": deliveryRule(func(b deliverer) (error, []any) {
			return b.FencedEnsureGroup(ctx, tok, "coder", time.Hour), nil
		}),
		"a reader from the start": deliveryRule(func(b deliverer) (error, []any) {
			return b.FencedEnsureGroup(ctx, tok, "coder", 100*365*24*time.Hour), nil
		}),
		"a reader of another, unfenced": deliveryRule(func(b deliverer) (error, []any) { return b.EnsureGroup(ctx, "foureyes", time.Hour), nil }),
	}
	for _, mode := range []string{"attempt", "finish", "skip"} {
		for _, task := range []string{"t1", "t2", ""} {
			for _, again := range []bool{false, true} {
				rules[fmt.Sprint(mode, " ", task, " ", again)] = deliveryRule(func(b deliverer) (error, []any) {
					how := map[string]string{"attempt": "uncertain", "finish": "output_written", "skip": "expired"}[mode]
					return b.deliveryUpdate(ctx, "coder", "r", Event{ID: "1-1", Task: task, Recovered: again}, mode, how), nil
				})
			}
		}
	}
	return rules
}

// deliveryStates are what the rules meet: an agent gone with one entry pending and one
// unread, one retired with nothing left, and each with one thing changed.
func deliveryStates() map[string]agentState {
	type fields = map[string]string
	cmd := func(id, target, ref string, more ...string) entry {
		e := entry{id, map[string]any{"from": "master", "target": target, "type": CmdDirective, "ref": ref, "command": "do <" + id + ">", "text_complete": "yes"}}
		for i := 0; i < len(more); i += 2 {
			e.text[more[i]] = more[i+1]
		}
		return e
	}
	request := func(id, thread, target, from, state string) string {
		return fmt.Sprintf(`{"state":%q,"owner":"docs","n":1234567,"request":{"id":%q,"thread":%q,"target":%q,"from":%q,"attempts":3,"note":"é"}}`, state, id, thread, target, from)
	}
	const registered = `{"state":"idle","ts":5,"pid":42,"pid_start":1766500000123457}`
	gone := func() agentState {
		return agentState{
			values: fields{"dispatch": "tok", "receiver:coder": "r", "armed:coder": "1"},
			maps: map[string]map[string]string{
				"agents": {"coder": registered, "docs": "{}"}, "usage": {"coder": "{}", "docs": "{}"}, "checkback": {"coder": "{}"}, "helpers": {"coder": "{}", "docs": "{}"},
				"resume": {"coder": "{}"}, "held": {"coder": "{}"}, "asks": {"open:docs": "1-1"}, "quota": {LoginHoldField("coder"): "1", ResolvedMark("docs"): "3-1"},
				"wake:coder":   {"state": "deferred", "tries": "2", "escalated": "true", "esc_id": "3-1", "high_id": "4-1", "later": "x"},
				"board":        {"t0": `{"owner":"coder","state":"done"}`, "t9": request("8-8", "8-8", "docs", "master", "review")},
				"gate:docs":    {"r1": "master|x"},
				"missions:chg": {"m1": `{"state":"checking","current":{"agent":"docs"}}`, "m2": `{"state":"done","current":{"agent":"coder"}}`, "m3": `{"state":"requested"}`},
			},
			journals: map[string][]entry{"cmd": {cmd("1-1", "coder", "7-7", "task", "t1"), cmd("2-1", "docs", "", "human", "yes"), cmd("3-1", "master", ""), cmd("4-1", "coder", ""), cmd("4-2", "docs", "")}},
			read:     2,
		}
	}
	retired := func() agentState {
		s := gone()
		s.values["swap:coder"] = goneOwn
		s.read, s.acked = 5, 5
		return s
	}
	out := map[string]agentState{"nothing yet": {values: fields{"dispatch": "tok", "receiver:coder": "r"}, read: -1}, "gone": gone(), "retired": retired()}
	each := func(name string, change func(s *agentState)) {
		for base, s := range map[string]agentState{"gone": gone(), "retired": retired()} {
			change(&s)
			out[base+", "+name] = s
		}
	}
	set := func(name, k, f, v string) {
		each(name, func(s *agentState) {
			if s.maps[k] == nil {
				s.maps[k] = fields{}
			}
			s.maps[k][f] = v
		})
	}
	unset := func(name, k, f string) {
		each(name, func(s *agentState) {
			if delete(s.maps[k], f); len(s.maps[k]) == 0 {
				delete(s.maps, k)
			}
		})
	}
	each("another's leases", func(s *agentState) { s.values["dispatch"], s.values["receiver:coder"] = "other", "other" })
	each("no leases", func(s *agentState) { delete(s.values, "dispatch"); delete(s.values, "receiver:coder") })
	each("another's intent", func(s *agentState) { s.values["swap:coder"] = `{"kind":"reload"}` })
	unset("not registered", "agents", "coder")
	set("registered as another", "agents", "coder", strings.Replace(registered, "42", "43", 1))
	set("registered since", "agents", "coder", strings.Replace(registered, `"ts":5`, `"ts":6`, 1))
	set("registered as no JSON", "agents", "coder", "{")
	set("an open ask", "asks", "open:coder", "1-1")
	set("a task", "board", "t2", `{"owner":"coder","state":"any word"}`)
	set("a task of no JSON", "board", "t2", "{")
	set("a request to it", "board", "t1", request("1-1", "1-1", "coder", "master", "todo"))
	set("a request to it done", "board", "t1", request("1-1", "1-1", "coder", "master", "done"))
	set("a request sent again", "board", "t1", request("9-1", "1-1", "coder", "master", "todo"))
	set("a request of it", "board", "t2", request("8-1", "8-1", "docs", "coder", "review"))
	set("a request on its entry", "board", "t2", request("8-1", "4-1", "docs", "master", "review"))
	set("a request on its thread", "board", "t2", request("7-7", "8-1", "docs", "master", "review"))
	set("a gate on it", "gate:coder", "r2", "docs|x")
	set("a gate by it", "gate:docs", "r2", "coder|x")
	set("a gate by it alone", "gate:foureyes", "r2", "coder")
	unset("no gate", "gate:docs", "r1")
	set("a mission of it", "missions:chg", "m3", `{"state":"delivered","current":{"agent":"coder"}}`)
	set("a mission of no JSON", "missions:new", "m", "{")
	each("no missions", func(s *agentState) { delete(s.maps, "missions:chg") })
	each("no wake", func(s *agentState) { delete(s.maps, "wake:coder") })
	set("no escalation", "wake:coder", "esc_id", "")
	set("escalated anew", "wake:coder", "esc_id", "3-9")
	set("told already", "quota", ResolvedMark("coder"), "3-1")
	set("told of another", "quota", ResolvedMark("coder"), "2-9")
	each("no reader", func(s *agentState) { s.read, s.acked = -1, 0 })
	each("nothing read", func(s *agentState) { s.read, s.acked = 0, 0 })
	each("all pending", func(s *agentState) { s.read, s.acked = 5, 0 })
	each("one pending", func(s *agentState) { s.read, s.acked = 5, 1 })
	each("all acknowledged", func(s *agentState) { s.acked = s.read })
	each("a body gone", func(s *agentState) { s.acked, s.trimmed = 0, []string{"1-1"} })
	add := func(name string, e entry) {
		each(name, func(s *agentState) { s.journals["cmd"] = append(s.journals["cmd"], e) })
	}
	add("the person's", cmd("5-2", "coder", "", "human", "yes"))
	add("one that wakes nobody", cmd("5-3", "coder", "", "wake", "no"))
	add("one to another", cmd("5-4", "docs", ""))
	add("a newer", cmd("5-5", "coder", ""))
	now := strconv.FormatInt(agentTimes.UnixMilli(), 10) + "-0"
	add("a young one", cmd(now, "coder", ""))
	add("a young one that wakes nobody", cmd(now+"1", "coder", "", "wake", "no"))
	return out
}

// Each rule, on every state, tells its caller and stores what the old script did; so
// it does when another client makes that state between its read and its write: a drain
// on the states of an agent gone, a forget on those of one retired, and the others on
// the states that they read.
func TestDeliveryLikeTheOldScripts(t *testing.T) {
	var all sideBySide
	alone, families := map[string]func(*Bus){}, map[string]map[string]func(*Bus){}
	for name, s := range deliveryStates() {
		alone[name] = s.set
		base, change, _ := strings.Cut(name, ", ")
		in := []string{base}
		if strings.Contains("another's leases, no leases, no reader, nothing read, a request to it, a request sent again, a task of no JSON", cmp.Or(change, "no reader")) {
			in = append(in, "others")
		}
		for _, f := range in {
			if families[f] == nil {
				families[f] = map[string]func(*Bus){}
			}
			families[f][name] = s.set
		}
	}
	rules := map[string]map[string]askRule{"gone": {}, "retired": {}, "others": {}}
	for name, r := range deliveryRules("tok") {
		family := map[string]string{"drain": "gone", "leave": "gone", "forget": "retired"}[strings.FieldsFunc(name, func(r rune) bool { return r == ' ' || r == ',' })[0]]
		rules[cmp.Or(family, "others")][name] = r
	}
	for family, rs := range rules {
		all.run(t, family, rs, families[family], deliveryStored)
	}
	for name, set := range alone {
		all.run(t, "alone", deliveryRules("tok"), map[string]func(*Bus){name: set}, deliveryStored)
	}
	all.atLeast(t, 20000, 5000, 5000)
}

// So does delivery itself, entry after entry, and forgetting an agent whatever it has.
func TestDeliverOneLikeTheOldScripts(t *testing.T) {
	ctx, was, is, n := context.Background(), dialMerge(t), dialMerge(t), 0
	states := deliveryStates()
	for _, base := range []string{"gone", "retired"} {
		for name, more := range map[string]map[string]string{"expired": {"expires_at": "5"}, "not expired": {"expires_at": "9999999999999"}, "a challenge": {"type": CmdChallenge, "ref": "r2"}} {
			s := states[base]
			s.journals = map[string][]entry{"cmd": slices.Clone(s.journals["cmd"])}
			e := s.journals["cmd"][0]
			e.text = maps.Clone(e.text)
			for k, v := range more {
				e.text[k] = v
			}
			s.journals["cmd"][0] = e
			states[base+", "+name] = s
		}
		s := states[base+", a request to it"]
		s.acked, s.trimmed = 0, []string{"1-1"}
		states[base+", a request with no body"] = s
		s = states[base+", a challenge"]
		s.read, s.acked, s.maps = 0, 0, maps.Clone(s.maps)
		s.maps["gate:coder"] = map[string]string{"r2": "docs|x"}
		states[base+", an open challenge"] = s
	}
	states["only a reader"] = agentState{journals: map[string][]entry{"cmd": states["gone"].journals["cmd"]}}
	lost := errors.New("the output failed")
	for name, s := range states {
		for _, floor := range []string{"", "0", "3-1", goneLast} {
			for _, keep := range []bool{false, true} {
				for _, fails := range []error{nil, lost} {
					told := func(b *Bus, by deliverer) (out string) {
						s.set(b)
						for range 9 {
							handled, err := by.deliverOne(ctx, "coder", "c2", "r", floor, keep, -1, func(e Event) error { out += fmt.Sprintf("%+v\n", e); return fails })
							if out += deliveryTold(b, err, handled) + "\n"; err != nil || !handled {
								break
							}
						}
						return strings.ReplaceAll(out, b.project, "P")
					}
					a, z := told(was, oldBus{was}), told(is, is)
					// A lost lease is told in Go's words, a group that is not there in Redis's.
					if strings.Contains(a, "user_script") || strings.Contains(a, "NOGROUP") || strings.Contains(a, "lease lost") {
						a, z = strings.Split(a, "refused:")[0], strings.Split(z, "refused:")[0]
					}
					if n++; a != z {
						t.Errorf("%s, floor %q %v %v: told\n%s\nwant\n%s", name, floor, keep, fails, z, a)
					}
					if a, z := deliveryStored(was), deliveryStored(is); a != z {
						t.Errorf("%s, floor %q %v %v: stored\n%s\nwant\n%s", name, floor, keep, fails, z, a)
					}
				}
			}
		}
		for _, agent := range []string{"coder", "docs", "nobody"} {
			s.set(was)
			s.set(is)
			a, aerr := oldBus{was}.ForgetAgent(ctx, agent)
			if aerr != nil && strings.Contains(aerr.Error(), "requires the key to exist") {
				aerr = nil // it took no journal for a failure, once all was removed
			}
			z, zerr := is.ForgetAgent(ctx, agent)
			if a, b := deliveryStored(was), deliveryStored(is); aerr != nil || zerr != nil || a != b {
				t.Errorf("%s: forget %s %v %v: stored\n%s\nwant\n%s", name, agent, aerr, zerr, b, a)
			}
			if n++; a != z {
				t.Errorf("%s: forget %s: %v, want %v", name, agent, z, a)
			}
		}
	}
	if n < 1000 {
		t.Fatal("too few", n)
	}
}

// Many at once, this build and the older one: a queue is drained once, a retired pop
// forgotten once, and an attempt counted for each.
func TestDeliveryManyAtOnce(t *testing.T) {
	b := dialMerge(t)
	rules, states := deliveryRules("tok"), deliveryStates()
	for _, c := range []struct{ rule, state, one string }{
		{"drain", "gone", "true"}, {"forget", "retired", "true"}, {"forget, unfenced", "retired", "true"}, {"a reader from the start", "gone, no reader", ""},
		{"finish t1 false", "gone, a request to it", ""}, {"renew", "gone", ""}, {"release", "gone", "true"},
	} {
		r, s := rules[c.rule], states[c.state]
		s.set(b)
		told := make([]string, 24)
		together(len(told), func(i int) error {
			told[i] = []func(*Bus) string{r.is, r.was}[i%2](b)
			return nil
		})
		got, won := deliveryStored(b), 0
		for _, a := range told {
			if c.one != "" && strings.HasPrefix(a, c.one) {
				won++
			}
		}
		s.set(b)
		r.was(b)
		if want := deliveryStored(b); got != want || c.one != "" && won != 1 {
			t.Errorf("%s: %d callers did it, stored\n%s\nwant\n%s", c.rule, won, got, want)
		}
	}
	states["gone, a request to it"].set(b)
	for _, err := range together(24, func(i int) error {
		return []deliverer{b, oldBus{b}}[i%2].deliveryUpdate(context.Background(), "coder", "r", Event{ID: "1-1", Task: "t1"}, "attempt", "uncertain")
	}) {
		if err != nil {
			t.Error(err)
		}
	}
	if board, err := b.Board(context.Background()); err != nil || board["t1"].Request.Attempts != 27 {
		t.Errorf("attempts: %+v %v, want 27", board["t1"].Request, err)
	}
}

// Subscribers of both builds at once: one at a time has the lease, renews it and is
// handed the oldest pending entry, again and again as each fails to write it out.
func TestSubscribersTakeTurns(t *testing.T) {
	b, ctx := dialMerge(t), context.Background()
	deliveryStates()["gone, no leases"].set(b)
	key, cmd := ReceiverKey(b.project, "coder"), StreamKey(b.project, "cmd")
	first := b.r.XPendingExt(ctx, &redis.XPendingExtArgs{Stream: cmd, Group: "coder", Start: "-", End: "+", Count: 1}).Val()[0].RetryCount
	failed := errors.New("not written")
	var in atomic.Int32
	var attempts []int64
	for _, err := range together(24, func(i int) error {
		by, token := deliverer(b), ""
		renew, release := func() error { return nil }, func() error { return nil }
		if i%2 == 0 {
			rc, err := b.holdReceiver(ctx, "coder", "c", 0)
			if err != nil {
				return err
			}
			token = rc.token
			renew = func() error { return rc.held(ctx, broker.Expire(rc.lease, receiverLease)) }
			release = func() error { rc.close(); return nil }
		} else {
			by, token = oldBus{b}, fmt.Sprint("old:", i)
			for !b.r.SetNX(ctx, key, token, receiverLease).Val() {
				time.Sleep(5 * time.Millisecond)
			}
			run := func(s *redis.Script, args ...any) error {
				if n, err := s.Run(ctx, b.r, []string{key}, append([]any{token}, args...)...).Int(); err != nil || n != 1 {
					return fmt.Errorf("%d %v", n, err)
				}
				return nil
			}
			renew = func() error { return run(oldRenewReceiver, receiverLease.Milliseconds()) }
			release = func() error { return run(oldReleaseReceiver) }
		}
		if in.Add(1) != 1 {
			return errors.New("two have the lease")
		}
		if err := renew(); err != nil {
			return err
		}
		_, err := by.deliverOne(ctx, "coder", fmt.Sprint("c", i), token, "", false, -1, func(e Event) error {
			if e.ID != "1-1" || !e.Recovered {
				return fmt.Errorf("handed %+v", e)
			}
			attempts = append(attempts, e.Attempt)
			return failed
		})
		if !errors.Is(err, failed) {
			return fmt.Errorf("delivered: %v", err)
		}
		in.Add(-1)
		return release()
	}) {
		if err != nil {
			t.Error(err)
		}
	}
	var want []int64
	for i := range int64(24) {
		want = append(want, first+1+i)
	}
	if !slices.Equal(attempts, want) || b.r.Exists(ctx, key).Val() != 0 {
		t.Errorf("attempts %v, want %v", attempts, want)
	}
}

// Each role that runs a rule can do so with its own broker user, to the same end.
func TestACLDelivery(t *testing.T) {
	b, ctx := dialMerge(t), context.Background()
	dispatcher, master, agent := aclPromoteAs(t, b, ACLDispatcher), aclPromoteAs(t, b, ACLMaster), aclPromoteAs(t, b, ACLAgent)
	n := 0
	for name, r := range deliveryRules("tok") {
		as := dispatcher
		switch {
		case strings.HasPrefix(name, "attempt"), strings.HasPrefix(name, "finish"), strings.HasPrefix(name, "skip"), name == "renew", name == "release", strings.HasSuffix(name, "unfenced") && !strings.HasPrefix(name, "forget"):
			as = agent
		case name == "forget, unfenced", name == "forget of a later declaration", name == "leave":
			as = master
		}
		for state, s := range deliveryStates() {
			s.set(b)
			want := r.is(b) + "\n" + deliveryStored(b)
			s.set(b)
			if got := r.is(as) + "\n" + deliveryStored(b); got != want {
				t.Fatalf("%s on %s: as its role\n%s\nwant\n%s", name, state, got, want)
			}
			n++
		}
	}
	s := deliveryStates()["gone"]
	s.set(b)
	if had, err := master.ForgetAgent(ctx, "coder"); err != nil || !had {
		t.Errorf("master forgets: %v %v", had, err)
	}
	s.set(b)
	b.r.Del(ctx, ReceiverKey(b.project, "coder"))
	var got []string
	if _, err := agent.DrainCmd(ctx, "coder", "coder", time.Hour, func(e Event) error { got = append(got, e.ID); return nil }); err != nil || !slices.Equal(got, []string{"1-1", "4-1"}) {
		t.Errorf("an agent's drain: %v %v", got, err)
	}
	b.AcquireConductor(ctx, "tok", time.Minute)
	b.SubmitMissionOp(ctx, "master", "retry", []string{"chg/t1"})
	if op, err := dispatcher.NextMissionOp(ctx, "tok", "conductor", "c"); err != nil || op == nil {
		t.Errorf("the conductor's op: %v %v", op, err)
	}
	if n < 2600 {
		t.Fatal("too few", n)
	}
}

// A record of another type is told, and nothing is written, but for a gate or missions
// that a drain cannot read: those are ties.
func TestDeliveryRefusesAnotherType(t *testing.T) {
	b, ctx, told := dialMerge(t), context.Background(), 0
	states := deliveryStates()
	for name, r := range deliveryRules("tok") {
		state := map[string]string{"dr": "gone", "fo": "retired"}[name[:2]]
		for _, key := range []string{"dispatch", "receiver:coder", "cmd", "agents", "board", "asks", "quota", "gate:coder", "gate:docs", "missions:chg", "wake:coder", "swap:coder"} {
			states[cmp.Or(state, "gone, a request to it")].set(b)
			b.r.Del(ctx, b.project+":"+key)
			b.r.RPush(ctx, b.project+":"+key, "x")
			was := deliveryStored(b)
			got := r.is(b)
			if tie := strings.Contains(got, "an unreadable gate") || strings.Contains(got, "an unreadable mission"); strings.Contains(got, "WRONGTYPE") || tie {
				if told++; deliveryStored(b) != was {
					t.Errorf("%s, %s a list: %s, and wrote", name, key, got)
				}
				if tie != (key == "gate:docs" || key == "missions:chg") || tie && !strings.Contains(got, " P:"+key) {
					t.Errorf("%s, %s a list: %s", name, key, got)
				}
			}
		}
	}
	if told < 60 {
		t.Fatal("too few", told)
	}
}

// The bounds of a drain, at each and one past it, as the old script had them.
func TestDrainBoundsLikeTheOldScript(t *testing.T) {
	ctx, b := context.Background(), dialMerge(t)
	for _, c := range []struct {
		pending, unread, other, above int // of coder, of coder, of docs unread, of docs above the high id
		tie                           string
	}{
		{500, 0, 0, 0, ""}, {501, 0, 0, 0, "more than 500 pending entries"},
		{0, 500, 4500, 0, ""}, {1, 500, 0, 0, "more than 500 entries to judge"},
		{0, 1, 5000, 0, "more than 5000 unread entries to read"},
		{1, 0, 0, 5000, ""}, {1, 0, 0, 5001, "more than 5000 entries above the high id"},
	} {
		s := agentState{values: map[string]string{"dispatch": "tok"}, journals: map[string][]entry{}, read: c.pending}
		n := 0
		add := func(count int, target string) {
			for range count {
				n++
				s.journals["cmd"] = append(s.journals["cmd"], entry{fmt.Sprint(n, "-1"), map[string]any{"target": target}})
			}
		}
		add(c.pending, "coder")
		add(c.unread, "coder")
		add(c.other, "docs")
		high := fmt.Sprint(n, "-1")
		add(c.above, "docs")
		var got [2]DrainResult
		var stored [2]string
		for i, by := range []deliverer{oldBus{b}, b} {
			s.set(b)
			var err error
			if got[i], err = by.DrainGoneQueue(ctx, "tok", GoneQueue{Agent: "coder", HighID: high, Why: "x", EscalateTo: "master", After: time.Hour}); err != nil {
				t.Fatal(err)
			}
			stored[i] = groupLast(t, b, "coder") + fmt.Sprint(b.r.XPending(ctx, StreamKey(b.project, "cmd"), "coder").Val().Count, b.r.XLen(ctx, StreamKey(b.project, "cmd")).Val())
		}
		if got[1].Tie != c.tie || got[0].Tie != c.tie || !slices.Equal(got[0].Acked, got[1].Acked) || stored[0] != stored[1] {
			t.Errorf("%+v: %q and %q, %d and %d ids, left %s and %s", c, got[1].Tie, got[0].Tie, len(got[1].Acked), len(got[0].Acked), stored[1], stored[0])
		}
	}
}

// An entry pending past the reader's place, which was set back, is drained once.
func TestDrainWithTheReaderSetBack(t *testing.T) {
	ctx, b := context.Background(), dialMerge(t)
	var got [2]DrainResult
	var stored [2]string
	for i, by := range []deliverer{oldBus{b}, b} {
		deliveryStates()["gone"].set(b)
		b.r.XGroupSetID(ctx, StreamKey(b.project, "cmd"), "coder", "0-0")
		var err error
		if got[i], err = by.DrainGoneQueue(ctx, "tok", GoneQueue{Agent: "coder", HighID: "4-1", Was: &RetiredAs{PID: 42, PIDStart: goneStart}, Why: "x", EscalateTo: "master", After: time.Hour}); err != nil {
			t.Fatal(err)
		}
		stored[i] = deliveryStored(b)
	}
	if !slices.Equal(got[1].Acked, []string{"1-1", "2-1", "4-1"}) || !slices.Equal(got[0].Acked, got[1].Acked) || stored[0] != stored[1] {
		t.Errorf("%+v, want %+v; stored\n%s\nwant\n%s", got[1], got[0], stored[1], stored[0])
	}
}

// Between a drain's read and its write the reader can come back to as far with as many
// pending, but another one, here the person's: the drain judges that one, and refuses.
func TestDrainWithAnotherOnePending(t *testing.T) {
	ctx, b := context.Background(), dialMerge(t)
	cmd := StreamKey(b.project, "cmd")
	b.r.Set(ctx, DispatchKey(b.project), "tok", 0)
	b.r.HSet(ctx, WakeKey(b.project, "coder"), "state", "deferred")
	for _, e := range []redis.XAddArgs{{Stream: cmd, ID: "1-0", Values: []any{"target", "coder"}}, {Stream: cmd, ID: "2-0", Values: []any{"target", "coder", "human", "yes"}}} {
		b.r.XAdd(ctx, &e)
	}
	b.r.XGroupCreate(ctx, cmd, "coder", "0")
	take := func() {
		if err := b.r.XReadGroup(ctx, &redis.XReadGroupArgs{Group: "coder", Consumer: "c", Streams: []string{cmd, ">"}, Count: 1}).Err(); err != nil {
			t.Fatal(err)
		}
	}
	take()
	take()
	b.r.XAck(ctx, cmd, "coder", "2-0")
	var was string
	late := before(b, func() {
		b.r.XAck(ctx, cmd, "coder", "1-0")
		b.r.XGroupSetID(ctx, cmd, "coder", "1-0")
		take()
		was = deliveryStored(b)
	})
	got, err := late.DrainGoneQueue(ctx, "tok", GoneQueue{Agent: "coder", HighID: "2-0", Why: "x", EscalateTo: "master", After: time.Hour})
	if err != nil || got.Drained || got.Tie != "an entry from the person (2-0)" || was == "" || deliveryStored(b) != was {
		t.Errorf("%+v %v, stored\n%s\nwant\n%s", got, err, deliveryStored(b), was)
	}
}

// A gate or missions whose name the broker's interface cannot carry is a tie too.
func TestDrainTiesOnANameItCannotRead(t *testing.T) {
	ctx, b := context.Background(), dialMerge(t)
	for key, tie := range map[string]string{"gate:x y": "an unreadable gate P:gate:x y", "missions:x y": "an unreadable mission hash P:missions:x y"} {
		deliveryStates()["gone"].set(b)
		b.r.HSet(ctx, b.project+":"+key, "r", "docs|x")
		was := deliveryStored(b)
		got, err := b.DrainGoneQueue(ctx, "tok", GoneQueue{Agent: "coder", HighID: "4-1", Was: &RetiredAs{PID: 42, PIDStart: goneStart}, Why: "x", EscalateTo: "master", After: time.Hour})
		if err != nil || strings.ReplaceAll(got.Tie, b.project, "P") != tie || deliveryStored(b) != was {
			t.Errorf("%s: %+v %v", key, got, err)
		}
	}
}

// A forget says whether it removed something, not whether it once saw it.
func TestForgetTellsWhatItRemoved(t *testing.T) {
	ctx, b := context.Background(), dialMerge(t)
	forget := func(b *Bus) bool {
		had, err := b.ForgetAgent(ctx, "coder")
		if err != nil {
			t.Error(err)
		}
		return had
	}
	gone := deliveryStates()["gone"]
	gone.set(b)
	other := false
	if late := forget(before(b, func() { other = forget(b) })); late || !other {
		t.Errorf("forgotten by another meanwhile: %v, the other %v", late, other)
	}
	for name, do := range map[string]func(){
		"registered": func() { b.r.HSet(ctx, AgentsKey(b.project), "coder", "{}") },
		"a gate":     func() { b.r.HSet(ctx, GateKey(b.project, "coder"), "r", "docs|x") },
		"woken":      func() { b.r.HSet(ctx, WakeKey(b.project, "coder"), "state", "clear") },
		"armed":      func() { b.r.Set(ctx, ArmedKey(b.project, "coder"), "1", 0) },
		"subscribed": func() { b.r.Set(ctx, ReceiverKey(b.project, "coder"), "r", 0) },
		"a reader":   func() { b.r.XGroupCreate(ctx, StreamKey(b.project, "cmd"), "coder", "0") },
	} {
		if !forget(before(b, do)) || forget(b) {
			t.Errorf("%s meanwhile: not told", name)
		}
	}
	gone.set(b)
	var had atomic.Int32
	together(24, func(int) error {
		if forget(b) {
			had.Add(1)
		}
		return nil
	})
	if had.Load() != 1 {
		t.Errorf("%d of 24 forgot it", had.Load())
	}
}

// A caller with no token holds no lease, whether there is one or not.
func TestDeliveryOfNoToken(t *testing.T) {
	b, ctx := dialMerge(t), context.Background()
	s := deliveryStates()["gone, no leases"]
	for _, lease := range []string{"", "x"} {
		s.set(b)
		if lease != "" {
			b.r.Set(ctx, DispatchKey(b.project), "", 0)
			b.r.Set(ctx, ReceiverKey(b.project, "coder"), "", 0)
		}
		was := deliveryStored(b)
		if err := b.FencedEnsureGroup(ctx, "", "foureyes", time.Hour); !errors.Is(err, ErrNotHolder) {
			t.Errorf("a reader: %v", err)
		}
		if _, err := b.DrainGoneQueue(ctx, "", GoneQueue{Agent: "coder", HighID: "4-1", Why: "x", EscalateTo: "master", After: time.Hour}); err == nil {
			t.Error("drained")
		}
		if _, err := b.ForgetIfClearFenced(ctx, "", "coder", goneOwn, RetiredAs{}, "master"); err == nil {
			t.Error("forgotten")
		}
		if deliveryStored(b) != was {
			t.Error("wrote")
		}
	}
}

// A subscriber keeps its lease as long as it is there, and no longer; one whose lease
// went to another neither renews nor releases it, is handed nothing and settles nothing.
func TestReceiverLeaseIsItsHolders(t *testing.T) {
	b, ctx := dialMerge(t), context.Background()
	deliveryStates()["gone"].set(b)
	key := ReceiverKey(b.project, "coder")
	b.r.Del(ctx, key)
	rc, err := b.holdReceiver(ctx, "coder", "c", 0)
	if err != nil {
		t.Fatal(err)
	}
	if v, ttl := b.r.Get(ctx, key).Val(), b.r.PTTL(ctx, key).Val(); v != rc.token || !strings.HasPrefix(v, "c:") || ttl <= receiverLease-5*time.Second || ttl > receiverLease {
		t.Fatalf("held as %q for %s", v, ttl)
	}
	if _, err := b.holdReceiver(ctx, "coder", "d", time.Millisecond); !errors.Is(err, ErrReceiverBusy) {
		t.Fatalf("held twice: %v", err)
	}
	b.r.PExpire(ctx, key, 5*time.Second)
	if err := rc.held(ctx, broker.Expire(rc.lease, receiverLease)); err != nil || b.r.PTTL(ctx, key).Val() < 20*time.Second {
		t.Fatalf("renewed: %v, %s left", err, b.r.PTTL(ctx, key).Val())
	}
	for _, other := range []string{"", "other"} {
		b.r.Del(ctx, key)
		if other != "" {
			b.r.Set(ctx, key, other, 0)
		}
		was := deliveryStored(b)
		if err := rc.held(ctx, broker.Expire(rc.lease, receiverLease)); !errors.Is(err, errReceiverLost) {
			t.Errorf("renewed another's: %v", err)
		}
		if _, err := b.deliverOne(ctx, "coder", "c", rc.token, "", false, -1, func(Event) error { t.Error("delivered"); return nil }); fmt.Sprint(err) != errReceiverLost.Error() {
			t.Errorf("delivered: %v", err)
		}
		if err := b.finishDelivery(ctx, "coder", rc.token, Event{ID: "1-1", Task: "t1"}, true); !errors.Is(err, errReceiverLost) {
			t.Errorf("settled: %v", err)
		}
		rc.close()
		if deliveryStored(b) != was {
			t.Error("wrote")
		}
	}
	if _, err := b.holdReceiver(ctx, "coder", "c", time.Millisecond); !errors.Is(err, ErrReceiverBusy) {
		t.Fatalf("held another's: %v", err)
	}
	b.r.Del(ctx, key)
	if rc, err = b.holdReceiver(ctx, "coder", "c", 0); err != nil {
		t.Fatal(err)
	}
	rc.close()
	if n := b.r.Exists(ctx, key).Val(); n != 0 {
		t.Error("a closed one is still held")
	}
}

// The operations come one by one, those handed out before a restart first, as the old
// reader gave them.
func TestMissionOpsLikeTheOldReader(t *testing.T) {
	was, is, ctx := dialMerge(t), dialMerge(t), context.Background()
	for _, b := range []*Bus{was, is} {
		b.AcquireConductor(ctx, "tok", time.Minute)
		for i := range 40 {
			b.SubmitMissionOp(ctx, "master", "retry", []string{fmt.Sprint("chg/t", i)})
		}
		b.r.XGroupCreate(ctx, MissionOpsKey(b.project), "conductor", "0")
		b.r.XReadGroup(ctx, &redis.XReadGroupArgs{Group: "conductor", Consumer: "crashed", Streams: []string{MissionOpsKey(b.project), ">"}, Count: 3})
	}
	told := func(b *Bus, next func() []MissionOp) (out []string) {
		for {
			ops := next()
			if len(ops) == 0 {
				return out
			}
			for _, op := range ops {
				out = append(out, fmt.Sprint(op.From, op.Op, op.Args))
				if err := b.AckMissionOp(ctx, "tok", "conductor", op.ID); err != nil {
					t.Fatal(err)
				}
			}
		}
	}
	a := told(was, func() []MissionOp { ops, _ := oldBus{was}.ReadMissionOps(ctx, "conductor", "c", 0); return ops })
	z := told(is, func() []MissionOp {
		op, err := is.NextMissionOp(ctx, "tok", "conductor", "c")
		if err != nil {
			t.Fatal(err)
		}
		if op == nil {
			return nil
		}
		return []MissionOp{*op}
	})
	if len(z) != 40 || !slices.Equal(a, z) {
		t.Fatalf("%v\nwant %v", z, a)
	}
}

// A first subscribe starts at what comes next, at the start, or a horizon back for a
// person's entry, whatever the journal has.
func TestFirstSubscribeStartsWhereAsked(t *testing.T) {
	b := dialMerge(t)
	s := deliveryStates()["gone, no reader"]
	at := strconv.FormatInt(agentTimes.UnixMilli(), 10)
	s.journals["cmd"] = append(s.journals["cmd"], entry{at + "-1", map[string]any{"target": "coder", "human": "yes"}}, entry{at + "-2", map[string]any{"target": "coder"}})
	for _, c := range []struct {
		floor string
		human bool
		want  []string
	}{
		{"", false, []string{"new"}}, {"0", false, []string{"1-1", "4-1", at + "-1", at + "-2", "new"}}, {"4-1", false, []string{at + "-1", at + "-2", "new"}},
		{at + "-9", true, []string{at + "-1", "new"}}, {at + "-9", false, []string{"new"}},
	} {
		s.set(b)
		b.r.Del(context.Background(), ReceiverKey(b.project, "coder"))
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		time.AfterFunc(200*time.Millisecond, func() { b.Cmd(ctx, "master", "coder", CmdDirective, "", "last") })
		var got []string
		err := b.watchCmdDelivery(ctx, "coder", "c", c.floor, c.human, func(e Event) (bool, error) {
			if e.Message == "last" {
				e.ID = "new"
			}
			got = append(got, e.ID)
			return e.ID == "new", nil
		})
		cancel()
		if err != nil || !slices.Equal(got, c.want) {
			t.Errorf("from %q %v: %v %v, want %v", c.floor, c.human, got, err, c.want)
		}
	}
	if err := before(b, func() { t.Error("a reader already there was written") }).EnsureGroup(context.Background(), "coder", time.Hour); err != nil {
		t.Error(err)
	}
	start := time.Now()
	b.r.Set(context.Background(), ReceiverKey(b.project, "coder"), "r", 0)
	if handled, err := b.deliverOne(context.Background(), "coder", "c", "r", "", false, 300*time.Millisecond, nil); handled || err != nil || time.Since(start) < 250*time.Millisecond {
		t.Errorf("nothing to deliver: %v %v after %s", handled, err, time.Since(start))
	}
	deliveryStates()["gone"].set(b)
	var transport transportErr
	if _, err := b.deliverOne(context.Background(), "coder", "c", "other", "", false, -1, nil); !errors.As(err, &transport) {
		t.Errorf("a lost lease is no error of the transport: %v", err)
	}
}
