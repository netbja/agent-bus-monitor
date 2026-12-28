package bus

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"math/rand/v2"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/broker"
)

// projecting is the family as both builds have it.
type projecting interface {
	ProjectID(ctx context.Context) (string, error)
	ClaimProjectID(ctx context.Context, token, proposed string) (string, error)
	HeldProjectID(ctx context.Context, token string) (string, error)
	HeldStreamAfter(ctx context.Context, token, id, kind, after string, count int64) ([]RawEntry, error)
	HeldStreams(ctx context.Context, token, id string, kinds []string) (map[string]HeldStream, error)
	StreamAfter(ctx context.Context, kind, after string, count int64) ([]RawEntry, error)
	quietOnly(ctx context.Context) error
	deleteIfQuiet(ctx context.Context) (int64, []string, error)
}

// newProject is this build's, its check called as the older one's here.
type newProject struct{ *Bus }

func (b newProject) quietOnly(ctx context.Context) error { _, err := b.quiet(ctx); return err }

var _, _ projecting = newProject{}, oldBus{}

// unnamed is s without the project's name.
func unnamed(b *Bus, s string) string { return strings.ReplaceAll(s, b.project+":", "{p}:") }

// A service's time is each state's own, a moment after the other build's.
var serviceTime = regexp.MustCompile(`1[0-9]{12}`)

func projectStored(b *Bus) string {
	return serviceTime.ReplaceAllString(unnamed(b, everyRecord(b)), "THEN")
}

func projectRule(f func(b projecting) (error, []any)) askRule {
	tell := func(b *Bus, p projecting) string {
		err, v := f(p)
		if err != nil && strings.Contains(err.Error(), "WRONGTYPE") {
			err = errors.New("another type") // each build puts its own words around it
		}
		return unnamed(b, told(err, v...))
	}
	return askRule{func(b *Bus) string { return tell(b, oldBus{b}) }, func(b *Bus) string { return tell(b, newProject{b}) }}
}

var archivedKinds = []string{"cmd", "report", "status", "health:log"}

// projectRules are the family's: the claim, which reads and then writes, and the rest.
func projectRules(tok string) (claim, rest map[string]askRule) {
	ctx := context.Background()
	id := func(f func(b projecting) (string, error)) askRule {
		return projectRule(func(b projecting) (error, []any) { id, err := f(b); return err, []any{id} })
	}
	after := func(id, kind, after string, n int64) askRule {
		return projectRule(func(b projecting) (error, []any) {
			es, err := b.HeldStreamAfter(ctx, tok, id, kind, after, n)
			return err, []any{len(es), es}
		})
	}
	streams := func(id string) askRule {
		return projectRule(func(b projecting) (error, []any) {
			got, err := b.HeldStreams(ctx, tok, id, archivedKinds)
			return err, []any{got}
		})
	}
	claim = map[string]askRule{"claim": id(func(b projecting) (string, error) { return b.ClaimProjectID(ctx, tok, idB) })}
	rest = map[string]askRule{
		"claim of another form": id(func(b projecting) (string, error) { return b.ClaimProjectID(ctx, tok, "x") }),
		"id":                    id(func(b projecting) (string, error) { return b.ProjectID(ctx) }),
		"held id":               id(func(b projecting) (string, error) { return b.HeldProjectID(ctx, tok) }),
		"after":                 after(idA, "cmd", "2-0", 1), "after, all": after(idA, "cmd", "", 100), "after the last": after(idA, "cmd", "4-0", 9),
		"after, no stream": after(idA, "status", "", 9), "after, another id": after(idB, "cmd", "", 9), "after, no id": after("", "cmd", "", 9),
		"streams": streams(idA), "streams, another id": streams(idB), "streams, no id": streams(""),
		"any reader": projectRule(func(b projecting) (error, []any) {
			es, err := b.StreamAfter(ctx, "cmd", "2-1", 2)
			return err, []any{len(es), es}
		}),
		"quiet": projectRule(func(b projecting) (error, []any) { return b.quietOnly(ctx), nil }),
		"delete": projectRule(func(b projecting) (error, []any) {
			n, left, err := b.deleteIfQuiet(ctx)
			return err, []any{n, len(left)}
		}),
	}
	return claim, rest
}

type projectState struct {
	agentState
	then func(b *Bus) // more of it, nil for none
}

func (s projectState) set(b *Bus) {
	s.agentState.set(b)
	if s.then != nil {
		s.then(b)
	}
}

// projectStates are a project with its dispatcher, and that with one thing changed.
func projectStates() map[string]projectState {
	type fields = map[string]string
	ctx := context.Background()
	work := func() projectState {
		return projectState{agentState{
			values: fields{"dispatch": "tok", "project-id": idA, "project-copy": copyA, "usage": "u"},
			maps:   map[string]fields{"board": {"t1": "{}"}, "gate:coder": {"r": "m"}},
			journals: map[string][]entry{
				"cmd":    {{"1-0", map[string]any{"command": "a"}}, {"2-0", map[string]any{"command": "é"}}, {"3-0", map[string]any{"command": "c", "ref": ""}}, {"4-0", map[string]any{"command": "d"}}},
				"report": {{"5-0", map[string]any{"msg": "r"}}}, "health:log": {{"6-0", map[string]any{"a": "b"}}},
			},
			read: 1,
		}, nil}
	}
	out := map[string]projectState{"nothing": {agentState{read: -1}, nil}, "at work": work()}
	each := func(name string, change func(s *projectState)) { s := work(); change(&s); out[name] = s }
	value := func(name, k, v string) { each(name, func(s *projectState) { s.values[k] = v }) }
	value("another's lease", "dispatch", "other")
	value("another id", "project-id", idB)
	value("the conductor too", "conductor", "c")
	each("no lease", func(s *projectState) { delete(s.values, "dispatch") })
	each("the conductor alone", func(s *projectState) { delete(s.values, "dispatch"); s.values["conductor"] = "c" })
	each("no id", func(s *projectState) { delete(s.values, "project-id") })
	each("no copy", func(s *projectState) { delete(s.values, "project-copy"); delete(s.values, "dispatch") })
	each("trimmed", func(s *projectState) { s.trimmed = []string{"1-0", "3-0"} })
	each("emptied", func(s *projectState) { s.trimmed = []string{"1-0", "2-0", "3-0", "4-0"} })
	each("made empty", func(s *projectState) { delete(s.journals, "cmd"); s.read = 0 })
	each("restored", func(s *projectState) {
		s.then = func(b *Bus) {
			b.r.HSet(ctx, RestoredKey(b.project), "at", "7", StreamKey(b.project, "cmd"), "2-0", StreamKey(b.project, "report"), "9-0")
		}
	})
	// A service's record, of a time ago; %d is its time.
	service := func(name, rec string, ago time.Duration) {
		each("service: "+name, func(s *projectState) {
			delete(s.values, "dispatch")
			s.then = func(b *Bus) {
				raw := rec
				if strings.Contains(rec, "%d") {
					raw = fmt.Sprintf(rec, b.r.Time(ctx).Val().Add(-ago).UnixMilli())
				}
				b.r.HSet(ctx, ServicesKey(b.project), "missions", raw, ServicesInstalledField, fmt.Sprintf(`{"at":%d,"state":"ready"}`, time.Now().UnixMilli()))
			}
		})
	}
	service("ready", `{"state":"ready","host":"vdr","at":%d}`, 0)
	service("nearly stale", `{"state":"ready","host":"vdr","at":%d}`, ServiceFreshFor-3*time.Second)
	service("stale", `{"state":"ready","host":"vdr","at":%d}`, ServiceFreshFor+time.Millisecond)
	service("of tomorrow", `{"state":"ready","host":"vdr","at":%d}`, -24*time.Hour)
	for _, state := range []string{"stopped", "failed", "gave-up", "starting", ""} {
		service("state "+state, `{"state":"`+state+`","host":"vdr","at":%d}`, 0)
	}
	service("no state, no host", `{"at":%d}`, 0)
	service("a state and a host that are numbers", `{"state":1,"host":2,"at":%d}`, 0)
	service("a time in text", `{"state":"ready","at":"%d"}`, 0)
	service("a time with a part", `{"state":"ready","at":%d.5}`, 0)
	for _, rec := range []string{`{"state":"ready"}`, `{"state":"ready","at":null}`, `{"state":"ready","at":true}`, `{"state":"ready","at":"x"}`, `{`, `[1]`, `7`, `"x"`, `null`, ``} {
		service(rec, rec, 0)
	}
	for _, bad := range []string{"", "x", strings.ToUpper(idA), idA + "\n"} {
		each(fmt.Sprintf("an id %q", bad), func(s *projectState) { s.values["project-id"] = bad })
	}
	return out
}

// Each rule, on every state, tells its caller and stores what the old script did; so
// does the claim when another client makes any other state between its read and its
// write.
func TestProjectLikeTheOldScripts(t *testing.T) {
	var all sideBySide
	sets, claimed := map[string]func(*Bus){}, map[string]func(*Bus){}
	for name, s := range projectStates() {
		if sets[name] = s.set; !strings.HasPrefix(name, "service") { // a claim reads none
			claimed[name] = s.set
		}
	}
	claim, rest := projectRules("tok")
	// Of an id of another form, the entries' reader is told that; the streams' is now too.
	for name := range rest {
		if strings.HasPrefix(name, "streams") {
			was := rest[name].was
			rest[name] = askRule{func(b *Bus) string {
				if _, err := (oldBus{b}).HeldProjectID(context.Background(), "tok"); errors.Is(err, ErrMalformedProjectID) {
					return "refused: " + ErrMalformedProjectID.Error()
				}
				return was(b)
			}, rest[name].is}
		}
	}
	all.run(t, "claim", claim, claimed, projectStored)
	for name, set := range sets {
		all.run(t, "rest", rest, map[string]func(*Bus){name: set}, projectStored)
	}
	all.atLeast(t, 880, 15, 250)
}

// Many at once, half of them the older build: one id is claimed, the same for all.
func TestClaimProjectIDManyAtOnce(t *testing.T) {
	b, ctx := dialMerge(t), context.Background()
	for range 20 {
		projectStates()["no id"].set(b)
		got := make([]string, 24)
		for i, err := range together(len(got), func(i int) (err error) {
			got[i], err = []projecting{newProject{b}, oldBus{b}}[i%2].ClaimProjectID(ctx, "tok", fmt.Sprintf("%032x", i+1))
			return err
		}) {
			if err != nil {
				t.Fatal(i, err)
			}
		}
		if ids := slices.Compact(got); len(ids) != 1 || b.r.Get(ctx, ProjectIDKey(b.project)).Val() != ids[0] {
			t.Fatalf("claimed %q", ids)
		}
	}
}

// Many deletes at once, half of them the older build's, beside a dispatcher that
// starts and claims its id: the lease and the id of one that started are never taken.
func TestDeleteManyAtOnceLeavesTheOneWhoStarted(t *testing.T) {
	b, ctx := dialMerge(t), context.Background()
	var deleted [2]atomic.Int64 // by build
	for range 60 {
		projectStates()["no lease"].set(b)
		id := ""
		for i, err := range together(9, func(i int) (err error) {
			if i == 8 {
				time.Sleep(rand.N(2 * time.Millisecond))
				if ok, err := b.AcquireDispatch(ctx, "tok", time.Minute); err != nil || !ok {
					return fmt.Errorf("no lease: %v", err)
				}
				id, err = b.ClaimProjectID(ctx, "tok", idB)
				return err
			}
			_, _, err = []projecting{newProject{b}, oldBus{b}}[i%2].deleteIfQuiet(ctx)
			if live := (*DeleteRefusal)(nil); errors.As(err, &live) {
				return nil
			}
			deleted[i%2].Add(1)
			return err
		}) {
			if err != nil {
				t.Fatal(i, err)
			}
		}
		if lease := b.r.Get(ctx, DispatchKey(b.project)).Val(); lease != "tok" || b.r.Get(ctx, ProjectIDKey(b.project)).Val() != id {
			t.Fatalf("the lease is %q, the id claimed %q", lease, id)
		}
	}
	if deleted[0].Load() == 0 || deleted[1].Load() == 0 {
		t.Error("a build deleted nothing")
	}
}

// A delete is refused on what is true when it writes, and takes a record of services
// changed meanwhile that runs nothing.
func TestDeleteOnWhatIsTrueThen(t *testing.T) {
	b, ctx := dialMerge(t), context.Background()
	service := func(state string) func() {
		return func() {
			b.r.HSet(ctx, ServicesKey(b.project), "missions", fmt.Sprintf(`{"state":%q,"host":"vdr","at":%d}`, state, time.Now().UnixMilli()))
		}
	}
	for name, c := range map[string]struct {
		then func()
		what string // what refuses it, "" for deleted
		more int    // how many keys it makes
	}{
		"a dispatcher": {func() { b.r.Set(ctx, DispatchKey(b.project), "t", 0) }, "dispatch", 0}, "a conductor": {func() { b.r.Set(ctx, ConductorKey(b.project), "t", 0) }, "conductor", 0},
		"a service": {service("ready"), "missions", 0}, "a service that stopped": {service("stopped"), "", 1}, "nothing": {func() {}, "", 0},
	} {
		projectStates()["no lease"].set(b)
		keys := b.r.Keys(ctx, b.project+":*").Val()
		n, left, err := before(b, c.then).deleteIfQuiet(ctx)
		var live *DeleteRefusal
		if errors.As(err, &live) != (c.what != "") || c.what != "" && live.What != c.what || c.what == "" && (err != nil || len(left) != 0) {
			t.Errorf("%s: left %q, %v", name, left, err)
		}
		if want := len(keys) + c.more; c.what == "" && int(n) != want {
			t.Errorf("%s: %d deleted, want %d", name, n, want)
		}
		if n := b.r.Exists(ctx, keys...).Val(); c.what != "" && n != int64(len(keys)) || c.what == "" && n != 0 {
			t.Errorf("%s: %d of %d keys there", name, n, len(keys))
		}
	}
}

// A lease that ended after the scan is no key deleted; a service's record is fresh for
// less than ServiceFreshFor.
func TestDeleteAtTheEdges(t *testing.T) {
	b, ctx := dialMerge(t), context.Background()
	projectStates()["at work"].set(b)
	keys := b.r.Keys(ctx, b.project+":*").Val()
	beforeQuietScript = func() { b.r.Del(ctx, DispatchKey(b.project)) }
	defer func() { beforeQuietScript = nil }()
	if n, _, err := b.deleteIfQuiet(ctx); err != nil || int(n) != len(keys)-1 {
		t.Errorf("%d of %d deleted, %v", n, len(keys), err)
	}
	since := time.UnixMilli(1766500000123)
	for ago, want := range map[int64]bool{-1: false, 0: false, 1: true} {
		if _, runs := runningSince(fmt.Sprintf(`{"state":"ready","at":%d}`, since.UnixMilli()+ago), since); runs != want {
			t.Errorf("written %d ms after: runs %v", ago, runs)
		}
	}
}

// lateRead is a broker where do comes right after its first Read.
type lateRead struct {
	broker.Broker
	do func()
}

func (b lateRead) Read(ctx context.Context, r broker.ReadRequest) ([]broker.Entry, error) {
	defer b.do()
	return b.Broker.Read(ctx, r)
}

// The lease and the id are checked after the entries are read: they are given to none
// who has lost either by then.
func TestHeldStreamAfterChecksLast(t *testing.T) {
	b, ctx := dialMerge(t), context.Background()
	for name, c := range map[string]struct {
		do   func()
		want error
	}{
		"the lease lost": {func() { b.r.Set(ctx, DispatchKey(b.project), "other", 0) }, ErrNotHolder}, "another project": {func() { b.r.Set(ctx, ProjectIDKey(b.project), idB, 0) }, ErrOtherProject},
		"the lease ended": {func() { b.r.Del(ctx, DispatchKey(b.project)) }, ErrNotHolder}, "nothing": {func() {}, nil},
	} {
		projectStates()["at work"].set(b)
		late := *b
		late.k = lateRead{b.k, c.do}
		es, err := late.HeldStreamAfter(ctx, "tok", idA, "cmd", "", 9)
		if !errors.Is(err, c.want) || (c.want != nil) != (es == nil) {
			t.Errorf("%s: %d entries, %v", name, len(es), err)
		}
	}
}

// Each user of the broker that calls a rule under broker.acl gets what the default
// user gets.
func TestACLProject(t *testing.T) {
	b := dialMerge(t)
	claim, rest := projectRules("tok")
	maps.Copy(rest, claim)
	users := map[string]*Bus{}
	for _, role := range []string{ACLDispatcher, ACLBusmon, ACLMaster, ACLAgent, ACLObserver} {
		users[role] = aclPromoteAs(t, b, role)
	}
	for name, r := range rest {
		roles := []string{ACLDispatcher}
		switch name {
		case "id", "any reader":
			roles = []string{ACLDispatcher, ACLBusmon, ACLMaster, ACLAgent, ACLObserver}
		case "quiet", "delete":
			roles = []string{ACLBusmon}
		}
		for state, s := range projectStates() {
			s.set(b)
			want := r.is(b) + "\n" + projectStored(b)
			for _, role := range roles {
				s.set(b)
				if got := r.is(users[role]) + "\n" + projectStored(b); got != want {
					t.Errorf("%s on %s, as %s:\n%s\nwant\n%s", name, state, role, got, want)
				}
			}
		}
	}
}

// A project of thousands of records goes in one change.
func TestDeleteALargeProject(t *testing.T) {
	b, ctx := dialMerge(t), context.Background()
	pipe := b.r.Pipeline()
	for i := range 5000 {
		pipe.Set(ctx, b.project+":ciuse:"+strconv.Itoa(i), "x", 0)
	}
	if _, err := pipe.Exec(ctx); err != nil {
		t.Fatal(err)
	}
	if n, left, err := b.deleteIfQuiet(ctx); n != 5000 || len(left) != 0 || err != nil {
		t.Errorf("%d deleted, %d left, %v", n, len(left), err)
	}
}

// failsApply is a broker whose Apply gives err.
type failsApply struct {
	broker.Broker
	err error
}

func (b failsApply) Apply(context.Context, broker.Change) (broker.Applied, error) {
	return broker.Applied{}, b.err
}

// A delete whose answer was lost says that its outcome is unknown; one refused before
// anything was written does not, whatever the reason.
func TestADeleteSaysWhetherItsOutcomeIsKnown(t *testing.T) {
	b, ctx := dialMerge(t), context.Background()
	projectStates()["no lease"].set(b)
	for _, c := range []struct {
		err     error
		unknown bool
	}{
		{io.EOF, true}, {context.DeadlineExceeded, true}, {&broker.Error{Kind: broker.ErrFailed, Text: "x"}, true}, {broker.ErrUnknown, true},
		{&broker.Error{Kind: broker.ErrDenied, Text: "x"}, false}, {&broker.Conflict{Guard: 2}, false},
	} {
		on := *b
		on.k = failsApply{b.k, c.err}
		if n, _, err := on.deleteIfQuiet(ctx); err == nil || n != 0 || errors.Is(err, ErrOutcomeUnknown) != c.unknown {
			t.Errorf("%v: %d, %v", c.err, n, err)
		}
	}
	// A key that no agentbus writes, and the interface cannot name.
	b.r.Set(ctx, b.project+":a b", "x", 0)
	keys := b.r.Keys(ctx, b.project+":*").Val()
	if _, _, err := b.deleteIfQuiet(ctx); err == nil || !strings.Contains(err.Error(), `"a b"`) || errors.Is(err, ErrOutcomeUnknown) || b.r.Exists(ctx, keys...).Val() != int64(len(keys)) {
		t.Errorf("a key of another form: %v", err)
	}
}

// A record of another type that a rule reads is told, and nothing is written.
func TestProjectRefusesAnotherType(t *testing.T) {
	b, ctx, refused := dialMerge(t), context.Background(), 0
	claim, rest := projectRules("tok")
	maps.Copy(rest, claim)
	for name, r := range rest {
		for _, key := range []string{"dispatch", "conductor", "services", "project-id", "project-copy", "restored", "cmd"} {
			state := "at work"
			if name == "quiet" || name == "delete" {
				state = "no lease"
			}
			projectStates()[state].set(b)
			b.r.Del(ctx, b.project+":"+key)
			b.r.RPush(ctx, b.project+":"+key, "x")
			was := everyRecord(b)
			if got := r.is(b); got == "refused: another type" {
				if refused++; everyRecord(b) != was {
					t.Errorf("%s, %s a list: wrote", name, key)
				}
			}
		}
	}
	if refused < 30 {
		t.Fatal("too few", refused)
	}
}
