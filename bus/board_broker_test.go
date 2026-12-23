package bus

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math/rand/v2"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/broker"
	"github.com/redis/go-redis/v9"
)

const ordersHead = "0123456789abcdef0123456789abcdef01234567"
const ordersBase = "89abcdef0123456789abcdef0123456789abcdef"

var orderSteps = StepsJudged{N: 1, Merged: []StepMerged{{Branch: "coder/a", Head: ordersHead, Base: ordersBase}}}

// orders is a test project holding the dispatch lease "tok", and what the tests
// below do to its board behind the rules' back.
type orders struct {
	*Bus
	t *testing.T
}

func newOrders(t *testing.T) orders {
	t.Helper()
	b := ciLease(t)
	b.Status(context.Background(), "coder", "working", "", AgentIdent{Pane: "p", PID: 42, PIDStart: 1234567890123456, Session: "s"})
	return orders{b, t}
}

func (o orders) must(err error) {
	o.t.Helper()
	if err != nil {
		o.t.Fatal(err)
	}
}

func (o orders) send(task string, paths ...string) string {
	o.t.Helper()
	return o.sendTo("coder", task, paths...)
}

func (o orders) sendTo(target, task string, paths ...string) string {
	o.t.Helper()
	id, err := o.RequestPaths(context.Background(), task, "master", target, "do "+task, time.Hour, false, Provenance{Own: "a test"}, paths)
	o.must(err)
	return id
}

func (o orders) sent(task, state string) {
	o.t.Helper()
	ctx := context.Background()
	o.send(task)
	if state == "requested" {
		return
	}
	o.must(o.AcceptRequest(ctx, task, "coder"))
	switch state {
	case "review":
		o.must(o.ReviewRequestOpts(ctx, task, "coder", ReviewOpts{Branch: "coder/" + task, Commit: ordersHead, ReviewBase: ordersBase}))
	case "step":
		o.must(o.ReviewRequestOpts(ctx, task, "coder", ReviewOpts{Branch: "coder/a", Commit: ordersHead, ReviewBase: ordersBase, More: true}))
	case "blocked":
		o.must(o.BlockRequest(ctx, task, "coder", "why"))
	case "done":
		_, err := o.CompleteRequestAt(ctx, task, "coder", "ok", ordersHead, "")
		o.must(err)
	}
}

func (o orders) entry(task string) map[string]any {
	o.t.Helper()
	_, all := boardRequest(o.t, o.Bus, task)
	return all
}

// edit changes task's entry as another writer would.
func (o orders) edit(task string, change func(e, r map[string]any)) {
	o.t.Helper()
	e := o.entry(task)
	r, _ := e["request"].(map[string]any)
	change(e, r)
	raw, _ := json.Marshal(e)
	o.must(o.r.HSet(context.Background(), BoardKey(o.project), task, raw).Err())
}

// loseBody removes the cmd entry of task's request.
func (o orders) loseBody(task string) {
	o.t.Helper()
	r, _ := boardRequest(o.t, o.Bus, task)
	if n, err := o.r.XDel(context.Background(), StreamKey(o.project, "cmd"), r.ID).Result(); err != nil || n != 1 {
		o.t.Fatalf("%d %v", n, err)
	}
}

// meanwhile is o whose first Apply comes after do: what another client did
// between a rule's read and its write.
func (o orders) meanwhile(do func()) *Bus {
	b := *o.Bus
	b.k = &beforeApply{Broker: o.k, do: do}
	return &b
}

func (o orders) cmds() int64 {
	return o.r.XLen(context.Background(), StreamKey(o.project, "cmd")).Val()
}

// boardAct is one act on task "t", in the state it is done from.
type boardAct struct {
	name, from string
	do         func(ctx context.Context, b *Bus) error
	fenced     bool
}

func said(ok bool, err error) error {
	if err == nil && !ok {
		return errors.New("it wrote nothing")
	}
	return err
}

func boardActs() []boardAct {
	link := DeliveredLink{PR: 7, Head: ordersHead, Branch: "coder/t", Base: "main"}
	owner := OwnerRead{PID: 42, PIDStart: 1234567890123456}
	read := func(ctx context.Context, b *Bus) OwnerRead {
		snaps, _ := b.Agents(ctx)
		owner = OwnerReadOf(snaps, "coder")
		return owner
	}
	return []boardAct{
		{name: "accept", from: "requested", do: func(ctx context.Context, b *Bus) error { return b.AcceptRequest(ctx, "t", "coder") }},
		{name: "resume", from: "review", do: func(ctx context.Context, b *Bus) error { return b.AcceptRequest(ctx, "t", "coder") }},
		{name: "branch", from: "accepted", do: func(ctx context.Context, b *Bus) error { return b.SetWorkBranch(ctx, "t", "coder", "coder/w") }},
		{name: "note", from: "accepted", do: func(ctx context.Context, b *Bus) error { return b.NoteRequest(ctx, "t", "coder", "1-1") }},
		{name: "review", from: "accepted", do: func(ctx context.Context, b *Bus) error {
			return b.ReviewRequestOpts(ctx, "t", "coder", ReviewOpts{Branch: "coder/a", More: true, ReviewBase: ordersBase})
		}},
		{name: "block", from: "accepted", do: func(ctx context.Context, b *Bus) error { return b.BlockRequest(ctx, "t", "coder", "stuck") }},
		{name: "done", from: "accepted", do: func(ctx context.Context, b *Bus) error {
			_, err := b.CompleteRequest(ctx, "t", "coder", "ok")
			return err
		}},
		{name: "priority", from: "requested", do: func(ctx context.Context, b *Bus) error {
			return said(b.SetRequestPriority(ctx, "t", PriorityHigh, "charlie"))
		}},
		{name: "parallel", from: "accepted", do: func(ctx context.Context, b *Bus) error {
			return said(b.SetRequestParallel(ctx, "t", "master", "two areas", false, false))
		}},
		{name: "abandon", from: "step", do: func(ctx context.Context, b *Bus) error {
			_, err := b.AbandonStep(ctx, "t", "coder/a", "master", "not needed", false)
			return err
		}},
		{name: "delivered", from: "accepted", do: func(ctx context.Context, b *Bus) error {
			task, _, err := b.RecordDelivered(ctx, "pr-t", "coder", link)
			return said(task == "t", err)
		}},
		{name: "merged", from: "review", fenced: true, do: func(ctx context.Context, b *Bus) error {
			out, err := b.FencedRequestMerged(ctx, "tok", "t", "coder/t", ordersHead, "main", 1, 7)
			return said(out == MergedClosed, err)
		}},
		{name: "done merged", from: "done", fenced: true, do: func(ctx context.Context, b *Bus) error {
			return said(b.FencedRequestDoneMerged(ctx, "tok", "t", ordersHead, "main", 7))
		}},
		{name: "merged delivery", from: "delivered", fenced: true, do: func(ctx context.Context, b *Bus) error {
			return said(b.FencedRequestMergedDelivery(ctx, "tok", "t", "accepted", "coder", read(ctx, b), link))
		}},
		{name: "orphaned", from: "accepted", fenced: true, do: func(ctx context.Context, b *Bus) error {
			return said(b.FencedRequestOrphaned(ctx, "tok", "t", "accepted", "coder", read(ctx, b), nil, "gone"))
		}},
		{name: "reopen", from: "closed", do: func(ctx context.Context, b *Bus) error {
			_, err := b.ReopenRequest(ctx, "t", "master", "not finished", false)
			return err
		}},
	}
}

func (o orders) at(a boardAct) {
	o.t.Helper()
	ctx := context.Background()
	switch a.from {
	case "closed":
		o.sent("t", "review")
		_, err := o.FencedRequestMerged(ctx, "tok", "t", "coder/t", ordersHead, "main", 1, 7)
		o.must(err)
	case "delivered":
		o.sent("t", "accepted")
		_, _, err := o.RecordDelivered(ctx, "t", "coder", DeliveredLink{PR: 7, Head: ordersHead, Branch: "coder/t", Base: "main"})
		o.must(err)
	default:
		o.sent("t", a.from)
	}
}

// The entry is written back as read: a member another client adds between the
// read and the write is kept by every act, which is done once.
func TestBoardActsKeepAChangeMadeMeanwhile(t *testing.T) {
	for _, a := range boardActs() {
		t.Run(a.name, func(t *testing.T) {
			o := newOrders(t)
			o.at(a)
			before, n := o.entry("t"), o.cmds()
			b := o.meanwhile(func() {
				o.edit("t", func(e, r map[string]any) { e["newer"], r["newer"] = "kept", map[string]any{"deep": 1.5} })
			})
			if err := a.do(context.Background(), b); err != nil {
				t.Fatal(err)
			}
			after := o.entry("t")
			if after["newer"] != "kept" || !reflect.DeepEqual(after["request"].(map[string]any)["newer"], map[string]any{"deep": 1.5}) {
				t.Fatalf("lost: %v", after)
			}
			delete(after, "newer")
			delete(after["request"].(map[string]any), "newer")
			if reflect.DeepEqual(after, before) {
				t.Fatal("the act did nothing")
			}
			if sent := o.cmds() - n; sent > 1 {
				t.Fatalf("%d messages", sent)
			}
		})
	}
}

// A task dropped and sent again between the read and the write is another
// request: an agent's act is refused, and writes nothing.
func TestBoardActsRefuseAReplacedRequest(t *testing.T) {
	for _, a := range boardActs() {
		if slices.Contains([]string{"priority", "parallel", "abandon", "delivered"}, a.name) || a.fenced {
			continue // by the task's name, whatever request it holds
		}
		t.Run(a.name, func(t *testing.T) {
			o := newOrders(t)
			o.at(a)
			var again map[string]any
			b := o.meanwhile(func() {
				o.must(o.BoardDrop(context.Background(), "t"))
				o.at(a)
				again = o.entry("t")
			})
			if err := a.do(context.Background(), b); !errors.Is(err, ErrRequestReplaced) || !errors.Is(err, ErrRequestRefused) {
				t.Fatalf("%v, want ErrRequestReplaced", err)
			}
			if now := o.entry("t"); !reflect.DeepEqual(now, again) {
				t.Fatalf("changed\n%v\nto\n%v", again, now)
			}
		})
	}
}

// The dispatcher's writes hold the lease in the write itself.
func TestBoardActsRefuseALostLease(t *testing.T) {
	ctx := context.Background()
	for _, a := range boardActs() {
		if !a.fenced {
			continue
		}
		for _, when := range []string{"before", "meanwhile"} {
			t.Run(a.name+" "+when, func(t *testing.T) {
				o := newOrders(t)
				o.at(a)
				before, events := o.entry("t"), o.r.XLen(ctx, EventsKey(o.project)).Val()
				lose := func() { o.must(o.r.Set(ctx, DispatchKey(o.project), "other", time.Minute).Err()) }
				b := o.meanwhile(lose)
				if when == "before" {
					lose()
				}
				if err := a.do(ctx, b); !errors.Is(err, ErrNotHolder) {
					t.Fatalf("%v, want ErrNotHolder", err)
				}
				if now := o.entry("t"); !reflect.DeepEqual(now, before) || o.r.XLen(ctx, EventsKey(o.project)).Val() != events {
					t.Fatalf("written without the lease: %v", now)
				}
			})
		}
	}
}

// What a pass read of the owner is still so when it writes: an owner that
// registered again since is another owner.
func TestOwnedWritesRefuseARespawnMeanwhile(t *testing.T) {
	ctx := context.Background()
	for _, a := range boardActs() {
		if a.name != "merged delivery" && a.name != "orphaned" {
			continue
		}
		t.Run(a.name, func(t *testing.T) {
			o := newOrders(t)
			o.at(a)
			before := o.entry("t")
			b := o.meanwhile(func() {
				o.Status(ctx, "coder", "working", "", AgentIdent{Pane: "p", PID: 43, PIDStart: 1234567890123457, Session: "s2"})
			})
			if err := a.do(ctx, b); err == nil || err.Error() != "it wrote nothing" {
				t.Fatalf("%v", err)
			}
			if now := o.entry("t"); !reflect.DeepEqual(now, before) {
				t.Fatalf("written: %v", now)
			}
		})
	}
}

// Every guard of an accept, broken between the read and the write.
func TestAcceptGuards(t *testing.T) {
	ctx := context.Background()
	other := func(o orders, task, agent string, opts AcceptOpts) func() {
		return func() { o.must(o.AcceptRequestOpts(ctx, task, agent, opts)) }
	}
	for name, c := range map[string]struct {
		opts AcceptOpts
		do   func(o orders) func()
		want string
	}{
		"body":  {AcceptOpts{}, func(o orders) func() { return func() { o.loseBody("t") } }, "request body missing"},
		"limit": {AcceptOpts{Limit: 1}, func(o orders) func() { return other(o, "u", "coder", AcceptOpts{}) }, "wip limit reached for coder (1 of 1 accepted: u)"},
		"cap": {AcceptOpts{CoderCap: 1, Gated: []string{"coder", "coder2"}}, func(o orders) func() { return other(o, "v", "coder2", AcceptOpts{}) },
			"coder cap reached (1 of 1 accepted by check-gated roles: v (coder2))"},
		"paths":  {AcceptOpts{}, func(o orders) func() { return other(o, "v", "coder2", AcceptOpts{}) }, "paths overlap coder2's accepted request v (bus/** against bus/stream.go)"},
		"branch": {AcceptOpts{Branch: "work"}, func(o orders) func() { return other(o, "w", "coder2", AcceptOpts{Branch: "work"}) }, "branch work belongs to coder2's request w"},
	} {
		t.Run(name, func(t *testing.T) {
			o := newOrders(t)
			if name == "paths" {
				o.send("t", "bus/**")
			} else {
				o.send("t")
			}
			o.send("u")
			o.sendTo("coder2", "v", "bus/stream.go")
			o.sendTo("coder2", "w")
			err := o.meanwhile(c.do(o)).AcceptRequestOpts(ctx, "t", "coder", c.opts)
			if !errors.Is(err, ErrRequestRefused) || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("%v, want %q", err, c.want)
			}
			if e := o.entry("t"); e["state"] != "requested" {
				t.Fatalf("written: %v", e)
			}
		})
	}
	t.Run("registration", func(t *testing.T) {
		o := newOrders(t)
		o.send("t")
		b := o.meanwhile(func() {
			o.Status(ctx, "coder", "working", "", AgentIdent{Pane: "p", PID: 43, PIDStart: 1234567890123457, Session: "s2"})
		})
		o.must(b.AcceptRequest(ctx, "t", "coder"))
		if r, _ := boardRequest(t, o.Bus, "t"); r.AcceptedBy == nil || *r.AcceptedBy != (AcceptedBy{PID: 43, PIDStart: 1234567890123457, Session: "s2"}) {
			t.Fatalf("%+v", r.AcceptedBy)
		}
	})
	t.Run("recorded branch", func(t *testing.T) {
		o := newOrders(t)
		o.sent("t", "accepted")
		_, err := o.Request(ctx, "w", "master", "coder2", "", "x", time.Hour)
		o.must(err)
		err = o.meanwhile(other(o, "w", "coder2", AcceptOpts{Branch: "work"})).SetWorkBranch(ctx, "t", "coder", "work")
		if !errors.Is(err, ErrRequestRefused) || !strings.Contains(err.Error(), "belongs to coder2's request w") {
			t.Fatal(err)
		}
	})
}

// changes keeps the changes applied.
type changes struct {
	broker.Broker
	all []broker.Change
}

func (c *changes) Apply(ctx context.Context, ch broker.Change) (broker.Applied, error) {
	c.all = append(c.all, ch)
	return c.Broker.Apply(ctx, ch)
}

// A first accept holds up to the last millisecond before the deadline, and no
// later, even when the deadline passes between the read and the write.
func TestAcceptDeadline(t *testing.T) {
	ctx := context.Background()
	o := newOrders(t)
	o.send("t")
	r, _ := boardRequest(t, o.Bus, "t")
	seen := &changes{Broker: o.k}
	b := *o.Bus
	b.k = seen
	o.must(b.AcceptRequest(ctx, "t", "coder"))
	if g := seen.all[0].Guards; !slices.ContainsFunc(g, func(g broker.Guard) bool {
		return reflect.DeepEqual(g, broker.NotAfter(time.UnixMilli(r.ExpiresAt-1)))
	}) {
		t.Fatalf("guards %+v, want the deadline %d less one", g, r.ExpiresAt)
	}
	short := func(task string, ttl time.Duration) int64 {
		_, err := o.Request(ctx, task, "master", "coder", "", "x", ttl)
		o.must(err)
		r, _ := boardRequest(t, o.Bus, task)
		return r.ExpiresAt
	}
	passed := func(at int64) func() {
		return func() {
			for o.r.Time(ctx).Val().UnixMilli() < at {
				time.Sleep(time.Millisecond / 4)
			}
		}
	}
	at := short("late", 200*time.Millisecond)
	if err := o.meanwhile(passed(at)).AcceptRequest(ctx, "late", "coder"); !errors.Is(err, ErrRequestRefused) || !strings.Contains(err.Error(), "request expired") {
		t.Fatalf("accepted past its deadline: %v", err)
	}
	// Around the edge: whatever is accepted was accepted before the deadline.
	took := 0
	for i := range 60 {
		task := "edge" + strconv.Itoa(i)
		at := short(task, 8*time.Millisecond)
		passed(at - 1)()
		if err := o.AcceptRequest(ctx, task, "coder"); err == nil {
			took++
			if r, _ := boardRequest(t, o.Bus, task); r.AcceptedAt >= at {
				t.Fatalf("accepted at %d, deadline %d", r.AcceptedAt, at)
			}
		} else if !errors.Is(err, ErrRequestRefused) {
			t.Fatal(err)
		}
	}
	t.Logf("%d of 60 accepted in the last ms", took)
	// None: no deadline.
	_, err := o.Request(ctx, "never", "master", "coder", "", "x", 0)
	o.must(err)
	o.must(o.AcceptRequest(ctx, "never", "coder"))
}

// A request accepted before is taken up again, and records its branch, once its
// body left the stream and its deadline passed: only a first accept needs them.
func TestResumeNeedsNeitherBodyNorDeadline(t *testing.T) {
	ctx := context.Background()
	for _, state := range []string{"blocked", "review", "accepted"} {
		t.Run(state, func(t *testing.T) {
			o := newOrders(t)
			o.sent("t", state)
			o.loseBody("t")
			o.edit("t", func(_, r map[string]any) { r["expires_at"] = 1000 })
			o.must(o.AcceptRequestOpts(ctx, "t", "coder", AcceptOpts{Limit: 1, Branch: "coder/w"}))
			o.must(o.SetWorkBranch(ctx, "t", "coder", "coder/w2"))
			if r, e := boardRequest(t, o.Bus, "t"); e["state"] != "accepted" || r.WorkBranch != "coder/w2" {
				t.Fatalf("%v", e)
			}
		})
	}
}

// A reopen needs the body still there when it writes.
func TestReopenGuardsTheBody(t *testing.T) {
	o := newOrders(t)
	o.at(boardAct{from: "closed"})
	_, err := o.meanwhile(func() { o.loseBody("t") }).ReopenRequest(context.Background(), "t", "master", "why", false)
	if !errors.Is(err, ErrRequestRefused) || !strings.Contains(err.Error(), "request body missing") || o.entry("t")["state"] != "done" {
		t.Fatalf("%v, %v", err, o.entry("t"))
	}
}

// A body the archive holds is asked of it once however many times the rule
// runs; an archive that cannot be read is an error, never a missing body.
func TestAcceptAsksTheArchiveOnce(t *testing.T) {
	ctx := context.Background()
	o := newOrders(t)
	id := o.send("t")
	o.loseBody("t")
	asked := 0
	b := o.meanwhile(func() { o.edit("t", func(e, _ map[string]any) { e["newer"] = 1 }) })
	b.SetEntryArchive(func(_ context.Context, got string) (Event, bool, error) {
		asked++
		return Event{ID: got, Message: "do t"}, got == id, nil
	})
	o.must(b.AcceptRequest(ctx, "t", "coder"))
	if asked != 1 {
		t.Fatalf("asked %d times", asked)
	}
	o.send("u")
	o.loseBody("u")
	b.SetEntryArchive(func(context.Context, string) (Event, bool, error) { return Event{}, false, errors.New("disk") })
	if err := b.AcceptRequest(ctx, "u", "coder"); err == nil || errors.Is(err, ErrRequestRefused) || !strings.Contains(err.Error(), "try again: disk") {
		t.Fatalf("%v", err)
	}
}

// Every guard of a publication, broken between the read and the write.
func TestPublishGuards(t *testing.T) {
	ctx := context.Background()
	for name, c := range map[string]struct {
		p    publication
		do   func(o orders)
		is   func(error) bool
		sent int64 // by do
	}{
		"swap": {publication{task: "t"}, func(o orders) { o.must(o.r.Set(ctx, SwapKey(o.project, "coder"), "x", time.Minute).Err()) },
			func(err error) bool { return strings.Contains(err.Error(), "swap") }, 0},
		"task": {publication{task: "t"}, func(o orders) { o.send("t") }, func(err error) bool { return errors.Is(err, ErrTaskExists) }, 1},
		"retro": {publication{task: "t", retroOf: "built"}, func(o orders) {
			_, err := o.publish(ctx, publication{task: "first", from: "master", target: "coder2", body: "x", retroOf: "built"})
			o.must(err)
		}, func(err error) bool { return err == error(retroExists{name: "first", owner: "coder2"}) }, 1},
		"plan": {publication{task: "t", prov: "plan:p1"}, func(o orders) {
			_, err := o.publish(ctx, publication{task: "first", from: "master", target: "coder2", body: "x", prov: "plan:p1"})
			o.must(err)
		}, func(err error) bool { return strings.HasPrefix(err.Error(), "p1 has request first open") }, 1},
	} {
		t.Run(name, func(t *testing.T) {
			o := newOrders(t)
			c.p.from, c.p.target, c.p.body = "master", "coder", "mine"
			n := o.cmds()
			id, err := o.meanwhile(func() { c.do(o) }).publish(ctx, c.p)
			if err == nil || !c.is(err) || id != "" {
				t.Fatalf("%q %v", id, err)
			}
			if got := o.cmds() - n; got != c.sent {
				t.Fatalf("%d messages, want %d", got, c.sent)
			}
		})
	}
}

// A delivery is recorded on the first name that matches when it writes.
func TestRecordDeliveredPrefersTheExactTask(t *testing.T) {
	ctx := context.Background()
	o := newOrders(t)
	o.sent("t", "accepted")
	b := o.meanwhile(func() { o.sent("pr-t", "accepted") })
	task, state, err := b.RecordDelivered(ctx, "pr-t", "coder", DeliveredLink{Head: ordersHead, Branch: "b", Base: "main"})
	if err != nil || task != "pr-t" || state != "accepted" {
		t.Fatalf("%q %q %v", task, state, err)
	}
	if r, _ := boardRequest(t, o.Bus, "t"); r.Delivered != nil {
		t.Fatalf("%+v", r)
	}
}

// Many claims of one free task: one owner.
func TestBoardClaimConcurrent(t *testing.T) {
	ctx := context.Background()
	o := newOrders(t)
	errs := together(40, func(i int) error { return o.BoardClaim(ctx, "t", "agent"+strconv.Itoa(i), "") })
	if won := count(errs, func(err error) bool { return err == nil }); won != 1 {
		t.Fatalf("%d owners: %v", won, errs)
	}
}

// Many accepts at once, by this build and by the old script: the limit, the cap
// and the branch hold, and every other caller is told why.
func TestAcceptConcurrent(t *testing.T) {
	ctx := context.Background()
	const n = 60
	for name, c := range map[string]struct {
		opts AcceptOpts
		most int
	}{
		"limit": {AcceptOpts{Limit: 5}, 5}, "cap": {AcceptOpts{CoderCap: 7, Gated: []string{"coder", "coder2"}}, 7}, "none": {AcceptOpts{}, n},
	} {
		for _, old := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s old=%v", name, old), func(t *testing.T) {
				o := newOrders(t)
				for i := range n {
					_, err := o.Request(ctx, "t"+strconv.Itoa(i), "master", "coder", "", "x", time.Hour)
					o.must(err)
				}
				b := *o.Bus
				calls := &countingBroker{Broker: o.k}
				b.k = calls
				errs := together(n, func(i int) error {
					if old && i%2 == 0 { // one trip against three: a head start to the new side evens the race
						time.Sleep(time.Duration(rand.Int64N(int64(5 * time.Millisecond))))
						_, err := oldMove(ctx, o.Bus, "t"+strconv.Itoa(i), "coder", oldAct{op: "accept", limit: c.opts.Limit, cap: c.opts.CoderCap, gated: c.opts.Gated})
						return err
					}
					return b.AcceptRequestOpts(ctx, "t"+strconv.Itoa(i), "coder", c.opts)
				})
				if won := count(errs, func(err error) bool { return err == nil }); won != c.most {
					t.Fatalf("%d accepted, want %d: %v", won, c.most, errs)
				}
				if told := count(errs, func(err error) bool { return err != nil && strings.Contains(err.Error(), " reached ") }); told != n-c.most {
					t.Fatalf("%d told, want %d: %v", told, n-c.most, errs)
				}
				held := 0
				for i := range n {
					if o.entry("t" + strconv.Itoa(i))["state"] == "accepted" {
						held++
					}
				}
				if held != c.most {
					t.Fatalf("%d held", held)
				}
				t.Logf("%d applies, %d retries", calls.applies.Load(), calls.conflicts.Load())
			})
		}
	}
	t.Run("branch", func(t *testing.T) {
		o := newOrders(t)
		for i := range n {
			_, err := o.Request(ctx, "t"+strconv.Itoa(i), "master", "a"+strconv.Itoa(i), "", "x", time.Hour)
			o.must(err)
		}
		errs := together(n, func(i int) error {
			return o.AcceptRequestBranch(ctx, "t"+strconv.Itoa(i), "a"+strconv.Itoa(i), 0, "one")
		})
		if won := count(errs, func(err error) bool { return err == nil }); won != 1 {
			t.Fatalf("%d own it: %v", won, errs)
		}
	})
}

// Many sends at once, by this build and by the old script: one request for one
// name, one retro of one task, one open request of one plan task, and every
// other send its own.
func TestPublishConcurrent(t *testing.T) {
	ctx := context.Background()
	const n = 40
	for name, c := range map[string]struct {
		p    func(i int) publication
		want int
	}{
		"name":  {func(int) publication { return publication{task: "t"} }, 1},
		"retro": {func(i int) publication { return publication{task: "t" + strconv.Itoa(i), retroOf: "built"} }, 1},
		"plan":  {func(i int) publication { return publication{task: "t" + strconv.Itoa(i), prov: "plan:p1"} }, 1},
		"other": {func(i int) publication { return publication{task: "t" + strconv.Itoa(i)} }, n},
	} {
		t.Run(name, func(t *testing.T) {
			o := newOrders(t)
			errs := together(n, func(i int) error {
				p := c.p(i)
				p.from, p.target, p.body, p.ttl = "master", "coder", "x", time.Hour
				if i%2 == 0 {
					time.Sleep(time.Duration(rand.Int64N(int64(time.Millisecond))))
					_, err := oldPublish(ctx, o.Bus, p, "", "")
					return err
				}
				_, err := o.publish(ctx, p)
				return err
			})
			if won := count(errs, func(err error) bool { return err == nil }); won != c.want || o.cmds() != int64(c.want) {
				t.Fatalf("%d sent, %d messages, want %d: %v", won, o.cmds(), c.want, errs)
			}
		})
	}
}

// oldAct is one call of the old transition script.
type oldAct struct {
	op, body, commit, branch, base, more, id, archived string
	limit, cap                                         int
	gated                                              []string
	steps                                              StepsJudged
}

func oldMove(ctx context.Context, b *Bus, task, agent string, a oldAct) (string, error) {
	gated, _ := json.Marshal(append([]string{}, a.gated...))
	judged := ""
	if len(a.steps.Merged) > 0 {
		raw, _ := json.Marshal(a.steps.Merged)
		judged = string(raw)
	}
	return requestTransition.Run(ctx, b.r, []string{BoardKey(b.project), StreamKey(b.project, "cmd"), AgentsKey(b.project)},
		task, agent, a.op, a.body, streamMaxLen, a.commit, a.branch, a.limit, a.base, a.more, "", judged, a.steps.N, a.cap, gated, a.id, a.archived).Text()
}

func oldPublish(ctx context.Context, b *Bus, p publication, prio, by string) (string, error) {
	return publishRequest.Run(ctx, b.r, []string{BoardKey(b.project), StreamKey(b.project, "cmd"), SwapKey(b.project, p.target)},
		p.task, p.from, p.target, p.ref, p.body, p.ttl.Milliseconds(), streamMaxLen, prio, by, p.retroOf, p.openOnly, p.prov, p.reason, p.paths, p.prefixes).Text()
}

func (o OwnerRead) oldArgs() []any {
	absent := "0"
	if o.Absent {
		absent = "1"
	}
	return []any{absent, strconv.Itoa(o.PID), strconv.FormatUint(o.PIDStart, 10), strconv.FormatInt(o.TS, 10)}
}

// oldBoard is the acts of TestBoardStoredLikeTheOldScripts by the old scripts.
type oldBoard struct{ *Bus }

func (b oldBoard) steps(script *redis.Script, args ...any) (string, error) {
	v, err := script.Run(context.Background(), b.r, []string{BoardKey(b.project)}, args...).Result()
	return fmt.Sprint(v), err
}

func (b oldBoard) fenced(script *redis.Script, keys []string, args ...any) (string, error) {
	return script.Run(context.Background(), b.r, append([]string{DispatchKey(b.project), BoardKey(b.project), EventsKey(b.project)}, keys...),
		append([]any{"tok"}, args...)...).Text()
}

func outcome(v any, err error) (string, error) { return fmt.Sprint(v), err }

func bit(v bool, err error) (string, error) {
	if v {
		return "1", err
	}
	return "0", err
}

// What the rules store, send, record and refuse is what the old scripts did,
// member for member, through a request's whole life; the times and ids apart.
func TestBoardStoredLikeTheOldScripts(t *testing.T) {
	ctx := context.Background()
	was, is := newOrders(t), newOrders(t)
	old := oldBoard{was.Bus}
	link := DeliveredLink{PR: 7, Head: ordersHead, Branch: "coder/x", Base: "main"}
	line := func(target, detail string) []any {
		return fencedAudit(AuditEntry{Action: "merge", Actor: "dispatch", Target: target, Outcome: AuditOK, Detail: detail})
	}
	move := func(task, agent string, a oldAct) func() (string, error) {
		return func() (string, error) { return oldMove(ctx, was.Bus, task, agent, a) }
	}
	plain := func(f func() error) func() (string, error) {
		return func() (string, error) { return "", f() }
	}
	paths, prefixes, err := pathsArgs([]string{"bus/**", "docs/a.md"})
	if err != nil {
		t.Fatal(err)
	}
	body := "a \"quoted\" <body> & é/ü\n\ttab \u2028"
	send := func(p publication) [2]func() (string, error) {
		p.from, p.target, p.body, p.ttl = "master", "coder", body, time.Hour
		return [2]func() (string, error){
			func() (string, error) { return oldPublish(ctx, was.Bus, p, "", "") },
			func() (string, error) { return is.publish(ctx, p) },
		}
	}
	accept := func(task string, a oldAct, opts AcceptOpts) [2]func() (string, error) {
		a.op = "accept"
		return [2]func() (string, error){move(task, "coder", a), plain(func() error { return is.AcceptRequestOpts(ctx, task, "coder", opts) })}
	}
	review := func(task string, a oldAct, opts ReviewOpts) [2]func() (string, error) {
		a.op = "review"
		return [2]func() (string, error){move(task, "coder", a), plain(func() error { return is.ReviewRequestOpts(ctx, task, "coder", opts) })}
	}
	done := func(task, agent string, a oldAct) [2]func() (string, error) {
		a.op = "done"
		return [2]func() (string, error){move(task, agent, a), func() (string, error) {
			return is.CompleteRequestSteps(ctx, task, agent, a.body, a.commit, a.branch, a.steps)
		}}
	}
	block := func(task, why string) [2]func() (string, error) {
		return [2]func() (string, error){move(task, "coder", oldAct{op: "block", body: why}), plain(func() error { return is.BlockRequest(ctx, task, "coder", why) })}
	}
	merged := func(task, branch string, n int) [2]func() (string, error) {
		return [2]func() (string, error){func() (string, error) {
			args := []any{task, branch, ordersHead, "main", eventsMaxLen, n}
			for _, out := range []string{MergedClosed, MergedStep, MergedOpen} {
				args = append(args, line(branch, "head "+ordersHead[:8]+" into main, request "+task+" "+out)...)
			}
			return old.fenced(requestMergedScript, []string{AuditKey(was.project)}, append(args, 7)...)
		}, func() (string, error) {
			return is.FencedRequestMerged(ctx, "tok", task, branch, ordersHead, "main", n, 7)
		}}
	}
	reopen := func(task string, person bool) [2]func() (string, error) {
		p := "0"
		if person {
			p = "1"
		}
		return [2]func() (string, error){func() (string, error) {
			return reopenScript.Run(ctx, was.r, []string{BoardKey(was.project), StreamKey(was.project, "cmd")}, task, "master", "not finished", p, "", "").Text()
		}, func() (string, error) { return is.ReopenRequest(ctx, task, "master", "not finished", person) }}
	}
	priority := func(task, level string) [2]func() (string, error) {
		return [2]func() (string, error){func() (string, error) { return old.steps(requestPriority, task, level, "charlie") },
			func() (string, error) { return bit(is.SetRequestPriority(ctx, task, level, "charlie")) }}
	}
	parallel := func(task, by string, off, person bool) [2]func() (string, error) {
		o, _ := bit(off, nil)
		p, _ := bit(person, nil)
		return [2]func() (string, error){func() (string, error) { return old.steps(requestParallel, task, by, "two areas", o, p) },
			func() (string, error) { return bit(is.SetRequestParallel(ctx, task, by, "two areas", off, person)) }}
	}
	abandon := func(task, branch string) [2]func() (string, error) {
		return [2]func() (string, error){func() (string, error) { return old.steps(requestAbandon, task, "master", "not needed", branch, "0") },
			func() (string, error) { return is.AbandonStep(ctx, task, branch, "master", "not needed", false) }}
	}
	delivered := func(subject string) [2]func() (string, error) {
		return [2]func() (string, error){func() (string, error) {
			return old.steps(recordDelivered, "coder", link.PR, link.Head, link.Branch, link.Base, subject, strings.TrimPrefix(subject, "pr-"))
		}, func() (string, error) {
			task, state, err := is.RecordDelivered(ctx, subject, "coder", link)
			return strings.TrimSpace(task + " " + state), err
		}}
	}
	doneMerged := func(task string) [2]func() (string, error) {
		return [2]func() (string, error){func() (string, error) {
			v, err := old.fenced(requestDoneMergedScript, nil, task, ordersHead, "main", 7, eventsMaxLen, ordersHead)
			return strconv.FormatBool(v == "merged"), err
		}, func() (string, error) {
			return outcome(is.FencedRequestDoneMerged(ctx, "tok", task, ordersHead, "main", 7))
		}}
	}
	readOf := func(b *Bus) OwnerRead {
		snaps, _ := b.Agents(ctx)
		return OwnerReadOf(snaps, "coder")
	}
	mergedDelivery := func(task, state string) [2]func() (string, error) {
		return [2]func() (string, error){func() (string, error) {
			args := append([]any{task, state, "coder"}, readOf(was.Bus).oldArgs()...)
			args = append(args, "7", link.Head, link.Base, eventsMaxLen)
			args = append(args, line(task, fmt.Sprintf("head %s into main, request %s closed, its owner coder gone (delivery, PR #7)", link.Head[:8], task))...)
			v, err := old.fenced(requestMergedDeliveryScript, []string{AuditKey(was.project), AgentsKey(was.project)}, args...)
			return strconv.FormatBool(v == "closed"), err
		}, func() (string, error) {
			return outcome(is.FencedRequestMergedDelivery(ctx, "tok", task, state, "coder", readOf(is.Bus), link))
		}}
	}
	orphaned := func(task, state string) [2]func() (string, error) {
		return [2]func() (string, error){func() (string, error) {
			args := append([]any{task, state, "coder"}, readOf(was.Bus).oldArgs()...)
			v, err := old.fenced(requestOrphanedScript, []string{AgentsKey(was.project)}, append(args, "gone", eventsMaxLen, "1", "0", "", "")...)
			return strconv.FormatBool(v == "blocked"), err
		}, func() (string, error) {
			return outcome(is.FencedRequestOrphaned(ctx, "tok", task, state, "coder", readOf(is.Bus), nil, "gone"))
		}}
	}
	untracked := func(op, task, a, b string) [2]func() (string, error) {
		return [2]func() (string, error){func() (string, error) {
			_, err := old.steps(boardMutation, op, task, a, b, time.Now().Unix())
			return "", err
		}, plain(func() error {
			if op == "claim" {
				return is.BoardClaim(ctx, task, a, b)
			}
			return is.BoardState(ctx, task, a)
		})}
	}
	step := ReviewOpts{Branch: "coder/a", Commit: ordersHead, ReviewBase: ordersBase, More: true, Note: "step 1"}
	oldStep := oldAct{branch: step.Branch, commit: step.Commit, base: step.ReviewBase, more: "1", body: step.Note}

	for i, c := range [][2]func() (string, error){
		send(publication{task: "x", ref: "1-1", prov: "own", reason: "why", paths: paths, prefixes: prefixes}),
		send(publication{task: "x"}), // exists
		send(publication{task: "retro-x", retroOf: "x"}),
		send(publication{task: "retro-y", retroOf: "x"}), // exists
		send(publication{task: "z", paths: paths, prefixes: prefixes}),
		review("x", oldAct{}, ReviewOpts{}), // not accepted
		done("x", "coder", oldAct{body: "ok"}),
		priority("x", PriorityHigh), priority("x", PriorityHigh), priority("x", PriorityNormal), priority("x", PriorityLow),
		accept("x", oldAct{branch: "coder/w"}, AcceptOpts{Branch: "coder/w"}),
		accept("z", oldAct{}, AcceptOpts{}),                                                                            // paths overlap
		accept("retro-x", oldAct{limit: 1}, AcceptOpts{Limit: 1}),                                                      // limit
		accept("retro-x", oldAct{cap: 1, gated: []string{"coder"}}, AcceptOpts{CoderCap: 1, Gated: []string{"coder"}}), // cap
		accept("unknown", oldAct{}, AcceptOpts{}),
		{move("x", "coder", oldAct{op: "branch", branch: "coder/w2"}), plain(func() error { return is.SetWorkBranch(ctx, "x", "coder", "coder/w2") })},
		{move("x", "coder", oldAct{op: "note", body: "5-5"}), plain(func() error { return is.NoteRequest(ctx, "x", "coder", "5-5") })},
		{move("x", "other", oldAct{op: "note", body: "5-5"}), plain(func() error { return is.NoteRequest(ctx, "x", "other", "5-5") })},
		review("x", oldStep, step),
		merged("x", "coder/other", 1), merged("x", "coder/a", 1),
		accept("x", oldAct{}, AcceptOpts{}),
		review("x", oldAct{branch: "coder/b"}, ReviewOpts{Branch: "coder/b"}), // a sibling open
		review("x", oldAct{}, ReviewOpts{}),
		parallel("x", "coder", false, false), parallel("x", "master", false, false), parallel("x", "charlie", false, true),
		review("x", oldAct{branch: "coder/b", commit: ordersHead, base: ordersBase, more: "1"}, ReviewOpts{Branch: "coder/b", Commit: ordersHead, ReviewBase: ordersBase, More: true}),
		parallel("x", "master", true, false), parallel("x", "master", true, false),
		abandon("x", "coder/none"), abandon("x", "coder/b"),
		done("x", "coder", oldAct{body: "ok"}), // step open
		block("x", "stuck"), block("x", "stuck"), block("x", "still"),
		done("x", "coder", oldAct{body: "ok"}), // blocked
		accept("x", oldAct{}, AcceptOpts{}),
		delivered("pr-x"), delivered("nothing"),
		orphaned("x", "review"),
		done("x", "coder", oldAct{body: body, commit: ordersHead, branch: "coder/a", steps: StepsJudged{N: 1, Merged: orderSteps.Merged}}), // judged at another review
		done("x", "coder", oldAct{body: body, commit: ordersHead, branch: "coder/a", steps: StepsJudged{N: 2, Merged: orderSteps.Merged}}),
		done("x", "coder", oldAct{body: "again"}),
		block("x", "late"),
		doneMerged("x"), doneMerged("x"),
		priority("x", PriorityHigh),
		// closed on merge, reopened, orphaned, closed on its delivery
		accept("z", oldAct{}, AcceptOpts{}),
		reopen("z", false),
		review("z", oldAct{branch: "coder/z", commit: ordersHead, base: ordersBase}, ReviewOpts{Branch: "coder/z", Commit: ordersHead, ReviewBase: ordersBase}),
		merged("z", "coder/z", 1), merged("z", "coder/z", 1),
		reopen("z", true), reopen("z", true),
		accept("z", oldAct{}, AcceptOpts{}),
		orphaned("z", "accepted"),
		accept("z", oldAct{}, AcceptOpts{}),
		delivered("z"), orphaned("z", "accepted"), mergedDelivery("z", "accepted"), mergedDelivery("z", "accepted"),
		reopen("z", false),
		// the sender closes one nobody accepted, its body lost
		{plain(func() error { was.loseBody("retro-x"); return nil }), plain(func() error { is.loseBody("retro-x"); return nil })},
		done("retro-x", "master", oldAct{body: "no", archived: "missing"}),
		// an untracked entry
		untracked("state", "free", "review", ""), untracked("claim", "free", "coder", "b1"), untracked("claim", "free", "coder2", "b2"),
		untracked("state", "free", "done", ""), untracked("claim", "free", "coder2", "b2"), untracked("claim", "x", "coder2", "b2"),
	} {
		a, errA := c[0]()
		z, errZ := c[1]()
		if a, z := alike(a), alike(z); errA == nil && a != z || refused(errA) != refused(errZ) {
			t.Fatalf("act %d: the old script gave %q, %q; the rule %q, %q", i, a, refused(errA), z, refused(errZ))
		}
		if a, z := was.stored(), is.stored(); a != z {
			t.Fatalf("act %d: stored\n%s\nwant\n%s", i, z, a)
		}
	}
}

// alike is v with each entry id as ID.
func alike(v string) string { return entryID.ReplaceAllString(v, "ID") }

var entryID = regexp.MustCompile(`\d{13}-\d+`)

// refused is why, the old script's own marks as the words Go gives.
func refused(err error) string {
	if err == nil {
		return ""
	}
	msg := alike(err.Error())
	if f := strings.Fields(msg); f[0] == "RETROEXISTS" {
		return retroExists{f[1], f[2]}.Error()
	}
	return msg
}

// stored is all a project's board acts wrote, the times as whether there is one.
func (o orders) stored() string {
	o.t.Helper()
	ctx := context.Background()
	var out strings.Builder
	board, err := o.r.HGetAll(ctx, BoardKey(o.project)).Result()
	o.must(err)
	var timeless func(v any) any
	timeless = func(v any) any {
		switch v := v.(type) {
		case map[string]any:
			for n, m := range v {
				if n == "at" || n == "updated" || strings.HasSuffix(n, "_at") {
					f, ok := m.(float64)
					v[n] = fmt.Sprint(ok, f > 1e9, f > 1e12)
				} else {
					v[n] = timeless(m)
				}
			}
		case []any:
			for i := range v {
				v[i] = timeless(v[i])
			}
		}
		return v
	}
	for _, task := range slices.Sorted(maps.Keys(board)) {
		var e any
		o.must(json.Unmarshal([]byte(board[task]), &e))
		raw, _ := json.Marshal(timeless(e)) // the members sorted
		fmt.Fprintf(&out, "%s %s\n", task, alike(string(raw)))
	}
	for _, k := range []string{StreamKey(o.project, "cmd"), EventsKey(o.project), AuditKey(o.project)} {
		entries, err := o.r.XRange(ctx, k, "-", "+").Result()
		o.must(err)
		for _, e := range entries {
			for n, v := range e.Values {
				switch {
				case slices.Contains([]string{"at", "prev", "hash"}, n):
					delete(e.Values, n)
				case n == "expires_at":
					e.Values[n] = v == "0"
				}
			}
			fmt.Fprintf(&out, "%s %s\n", strings.TrimPrefix(k, o.project), alike(fmt.Sprintf("%q", toStringMap(e.Values))))
		}
	}
	return out.String()
}
