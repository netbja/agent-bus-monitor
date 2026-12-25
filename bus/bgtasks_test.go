package bus

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
)

// background-work-visible §4, holder-drain-auto §3.1 B: one record per
// process, {p}:bgtasks:<agent>:<pid>-<start>, written in one script,
// first_seen kept by id hash, the hook's mono and session kept, no TTL for a
// local agent (the dispatcher's pass deletes an ended process's key).
func TestBgTasks(t *testing.T) {
	b := dialTest(t)
	ctx := context.Background()
	me := ProcID{PID: 42, Start: 1797000000000123} // a macOS start: 16 digits
	key := BgTasksKey(b.Project(), "coder", me)
	t.Cleanup(func() { b.r.Del(context.Background(), key) })
	if key != b.Project()+":bgtasks:coder:42-1797000000000123" {
		t.Fatalf("key %q", key)
	}
	if _, ok, err := b.BgTasks(ctx, "coder", me); err != nil || ok {
		t.Fatalf("an absent record read %v %v", ok, err)
	}
	two := []BgTask{{IDHash: BgIDHash("a"), Type: "shell", Program: "make", Status: "running"}, {IDHash: BgIDHash("s"), Type: "subagent", AgentType: "Explore", Status: "running"}}
	crons := []BgCron{{IDHash: BgIDHash("c"), Schedule: "*/30 * * * *", Recurring: true}}
	sess := "0199d2b4-1c2e-7a00-9a1b-0123456789ab"
	if err := b.WriteBgTasks(ctx, "coder", me, BgTasks{Event: "Stop", Mono: 123456789012, Session: sess, Tasks: two, Crons: crons}); err != nil {
		t.Fatal(err)
	}
	r, ok, err := b.BgTasks(ctx, "coder", me)
	if err != nil || !ok || r.Source != "hooks" || r.Event != "Stop" || r.PID != 42 || r.At == 0 || len(r.Tasks) != 2 || len(r.Crons) != 1 {
		t.Fatalf("record %+v %v %v", r, ok, err)
	}
	if r.Mono != 123456789012 || r.Session != sess {
		t.Fatalf("mono %d session %q", r.Mono, r.Session)
	}
	first := r.Tasks[0].FirstSeen
	if first == 0 || r.Tasks[0].Program != "make" || r.Tasks[1].Program != "" || r.Tasks[1].AgentType != "Explore" || r.Crons[0].Schedule != "*/30 * * * *" || !r.Crons[0].Recurring {
		t.Fatalf("fields %+v", r)
	}
	if ttl := b.r.PTTL(ctx, key).Val(); ttl != -1 {
		t.Fatalf("a local agent's record has a TTL: %v", ttl)
	}
	// A later SubagentStop keeps first_seen by id hash; a new task gets its own.
	time.Sleep(5 * time.Millisecond)
	later := []BgTask{{IDHash: BgIDHash("a"), Type: "shell", Status: "running"}, {IDHash: BgIDHash("n"), Type: "monitor", Status: "running"}}
	if err := b.WriteBgTasks(ctx, "coder", me, BgTasks{Event: "SubagentStop", Tasks: later}); err != nil {
		t.Fatal(err)
	}
	r, _, _ = b.BgTasks(ctx, "coder", me)
	if r.Event != "SubagentStop" || r.Tasks[0].FirstSeen != first || r.Tasks[1].FirstSeen <= first || r.Mono != 0 || r.Session != "" {
		t.Fatalf("first_seen not kept, or an old mono/session kept: %+v", r)
	}
	// Another process of the same role (a relaunch, a duplicate) writes its
	// own key: neither reads nor replaces this one.
	other := ProcID{PID: 43, Start: 7}
	t.Cleanup(func() { b.r.Del(context.Background(), BgTasksKey(b.Project(), "coder", other)) })
	if err := b.WriteBgTasks(ctx, "coder", other, BgTasks{Event: "Stop", Tasks: later[:1]}); err != nil {
		t.Fatal(err)
	}
	if r, _, _ = b.BgTasks(ctx, "coder", other); r.PID != 43 || r.Tasks[0].FirstSeen == first {
		t.Fatalf("another process kept the old first_seen: %+v", r)
	}
	if r, _, _ = b.BgTasks(ctx, "coder", me); r.PID != 42 || len(r.Tasks) != 2 {
		t.Fatalf("another process replaced this one's record: %+v", r)
	}
	if _, ok, _ := b.BgTasks(ctx, "coder", ProcID{PID: 42, Start: 1797000000000124}); ok {
		t.Fatal("the record of another start was read")
	}
	// An empty list is a reading too: no task in flight (the hooks say none).
	if err := b.WriteBgTasks(ctx, "coder", me, BgTasks{Event: "Stop"}); err != nil {
		t.Fatal(err)
	}
	if r, ok, _ = b.BgTasks(ctx, "coder", me); !ok || len(r.Tasks) != 0 {
		t.Fatalf("empty list: %+v %v", r, ok)
	}
	// SessionStart drops this process's key, not the other's.
	if err := b.DropBgTasks(ctx, "coder", me); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ = b.BgTasks(ctx, "coder", me); ok {
		t.Fatal("dropped record still read")
	}
	if _, ok, _ = b.BgTasks(ctx, "coder", other); !ok {
		t.Fatal("a drop removed another process's record")
	}
}

// The hour rule (holder-drain-auto §3.1 B), in the reader now that a local
// record has no TTL: a record listing running work and written more than an
// hour ago is not read (a lost Stop never holds an agent forever); one that
// lists none, or only crons, is read at any age.
func TestBgTasksHourRule(t *testing.T) {
	b := dialTest(t)
	ctx := context.Background()
	me := ProcID{PID: 42, Start: 9}
	key := BgTasksKey(b.Project(), "coder", me)
	t.Cleanup(func() { b.r.Del(context.Background(), key) })
	now, err := b.ServerTime(ctx)
	if err != nil {
		t.Fatal(err)
	}
	put := func(at time.Time, tasks string) {
		t.Helper()
		raw := fmt.Sprintf(`{"source":"hooks","event":"Stop","at":%d,"pid":42,"tasks":%s,"crons":[{"id_hash":"%s","schedule":"* * * * *","recurring":true}]}`, at.UnixMilli(), tasks, BgIDHash("c"))
		if err := b.r.Set(ctx, key, raw, 0).Err(); err != nil {
			t.Fatal(err)
		}
	}
	running := fmt.Sprintf(`[{"id_hash":"%s","type":"shell","status":"running","first_seen":1}]`, BgIDHash("a"))
	for _, c := range []struct {
		name  string
		at    time.Time
		tasks string
		read  bool
	}{
		{"running, 59 min", now.Add(-59 * time.Minute), running, true},
		{"running, 61 min", now.Add(-61 * time.Minute), running, false},
		{"none, 3 h", now.Add(-3 * time.Hour), `[]`, true},
	} {
		put(c.at, c.tasks)
		if _, ok, err := b.BgTasks(ctx, "coder", me); err != nil || ok != c.read {
			t.Errorf("%s: read %v %v", c.name, ok, err)
		}
	}
}

// The writer refuses what the hook must have cleaned: an unsanitised label,
// a session that is not one, a negative mono, a process not named.
func TestBgTasksRefusesRawText(t *testing.T) {
	b := dialTest(t)
	ctx := context.Background()
	me := ProcID{PID: 1, Start: 1}
	t.Cleanup(func() { b.r.Del(context.Background(), BgTasksKey(b.Project(), "coder", me)) })
	for _, bad := range []BgTask{
		{IDHash: "not a hash", Type: "shell", Status: "running"},
		{IDHash: BgIDHash("a"), Type: "make all", Status: "running"},
		{IDHash: BgIDHash("a"), Type: "shell", Status: strings.Repeat("x", 40)},
		{IDHash: BgIDHash("a"), Type: "subagent", AgentType: "rm -rf", Status: "running"},
		{IDHash: BgIDHash("a"), Type: "shell", Program: "make test", Status: "running"},
		{IDHash: BgIDHash("a"), Type: "shell", Program: "/usr/bin/make", Status: "running"},
	} {
		if err := b.WriteBgTasks(ctx, "coder", me, BgTasks{Event: "Stop", Tasks: []BgTask{bad}}); err == nil {
			t.Errorf("%+v written", bad)
		}
	}
	if err := b.WriteBgTasks(ctx, "coder", me, BgTasks{Event: "Stop", Crons: []BgCron{{IDHash: BgIDHash("c"), Schedule: "every day"}}}); err == nil {
		t.Error("a schedule not of cron shape written")
	}
	for _, bad := range []BgTasks{{Event: "Stop", Session: "../x"}, {Event: "Stop", Session: "*"}, {Event: "Stop", Mono: -1}, {Event: "Start"}} {
		if err := b.WriteBgTasks(ctx, "coder", me, bad); err == nil {
			t.Errorf("%+v written", bad)
		}
	}
	for _, p := range []ProcID{{PID: 0, Start: 1}, {PID: 1, Start: 0}} {
		if err := b.WriteBgTasks(ctx, "coder", p, BgTasks{Event: "Stop"}); err == nil {
			t.Errorf("process %+v written", p)
		}
		if err := b.DropBgTasks(ctx, "coder", p); err == nil {
			t.Errorf("process %+v dropped", p)
		}
		if _, ok, err := b.BgTasks(ctx, "coder", p); ok || err == nil {
			t.Errorf("process %+v read: %v %v", p, ok, err)
		}
	}
	if n, _ := b.r.Exists(ctx, BgTasksKey(b.Project(), "coder", me)).Result(); n != 0 {
		t.Error("a refused record was written")
	}
}

// busmon reads every agent's record in one round trip (background-work-visible
// step 3), each by its current process (holder-drain-auto §3.1 B): an absent
// one is left out, a corrupt one too, another process's never read, an
// invalid name never read.
func TestBgTasksOf(t *testing.T) {
	b := dialTest(t)
	ctx := context.Background()
	coder, doc, old := ProcID{PID: 42, Start: 1}, ProcID{PID: 50, Start: 2}, ProcID{PID: 41, Start: 1}
	t.Cleanup(func() {
		b.r.Del(context.Background(), BgTasksKey(b.Project(), "coder", coder), BgTasksKey(b.Project(), "doc", doc), BgTasksKey(b.Project(), "coder", old))
	})
	if err := b.WriteBgTasks(ctx, "coder", coder, BgTasks{Event: "Stop", Tasks: []BgTask{{IDHash: BgIDHash("a"), Type: "shell", Status: "running"}}}); err != nil {
		t.Fatal(err)
	}
	if err := b.WriteBgTasks(ctx, "coder", old, BgTasks{Event: "Stop"}); err != nil {
		t.Fatal(err)
	}
	b.r.Set(ctx, BgTasksKey(b.Project(), "doc", doc), "{not json", 0)
	// The hour rule here too: a record listing work, written 2 h ago.
	stale := ProcID{PID: 60, Start: 3}
	t.Cleanup(func() { b.r.Del(context.Background(), BgTasksKey(b.Project(), "sentinel", stale)) })
	b.r.Set(ctx, BgTasksKey(b.Project(), "sentinel", stale), fmt.Sprintf(`{"event":"Stop","pid":60,"at":%d,"tasks":[{"id_hash":"%s","type":"shell","status":"running"}],"crons":[]}`,
		time.Now().Add(-2*time.Hour).UnixMilli(), BgIDHash("a")), 0)
	got, err := b.BgTasksOf(ctx, map[string]ProcID{"coder": coder, "doc": doc, "sentinel": stale, "master": {PID: 7, Start: 7}, "Bad Name": {PID: 8, Start: 8}, "reviewer": {}})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got["coder"].PID != 42 || len(got["coder"].Tasks) != 1 {
		t.Fatalf("records %+v", got)
	}
	if got, err := b.BgTasksOf(ctx, nil); err != nil || len(got) != 0 {
		t.Fatalf("no agents: %+v %v", got, err)
	}
}

// The key parses back strictly (holder-drain-auto §3.1 B): a ValidName
// agent, digits only, start kept whole; anything else does not parse, the
// old per-agent key included.
func TestParseBgTasksKey(t *testing.T) {
	p := "demo"
	for _, c := range []struct {
		key   string
		agent string
		proc  ProcID
		ok    bool
	}{
		{"demo:bgtasks:coder:42-1797000000000123", "coder", ProcID{42, 1797000000000123}, true},
		{"demo:bgtasks:ui-agy:7-1", "ui-agy", ProcID{7, 1}, true},
		{"demo:bgtasks:coder", "", ProcID{}, false},
		{"demo:bgtasks:coder:42", "", ProcID{}, false},
		{"demo:bgtasks:coder:42-", "", ProcID{}, false},
		{"demo:bgtasks:coder:-1-2", "", ProcID{}, false},
		{"demo:bgtasks:coder:042-2", "", ProcID{}, false},
		{"demo:bgtasks:coder:0-2", "", ProcID{}, false},
		{"demo:bgtasks:coder:4-0", "", ProcID{}, false},
		{"demo:bgtasks:coder:4-1e5", "", ProcID{}, false},
		{"demo:bgtasks:coder:4-99999999999999999999", "", ProcID{}, false},
		{"demo:bgtasks:Coder:4-2", "", ProcID{}, false},
		{"demo:bgtasks:coder:4-2:x", "", ProcID{}, false},
		{"demo:bgtasks:coder:4-2 ", "", ProcID{}, false},
		{"other:bgtasks:coder:4-2", "", ProcID{}, false},
	} {
		agent, proc, ok := ParseBgTasksKey(p, c.key)
		if ok != c.ok || agent != c.agent || proc != c.proc {
			t.Errorf("%q: %q %+v %v", c.key, agent, proc, ok)
		}
		if _, kind := ClassOf(p, c.key); (kind == "bgtasks:*") != (c.ok || c.key == "demo:bgtasks:coder") {
			t.Errorf("%q is of kind %q", c.key, kind)
		}
	}
}

// The dispatcher's pass (holder-drain-auto §3.1 B): every key under
// {p}:bgtasks:, then a fenced delete of an ended process's key or of one
// that does not parse; a key with a TTL (a relayed agent's) is kept by the
// script itself when the pass judges it by a local pid; a token that does
// not hold the lease deletes nothing.
func TestFencedDropBgTasks(t *testing.T) {
	b := dialTest(t)
	ctx := context.Background()
	p := b.Project()
	live, relayed, legacy := BgTasksKey(p, "coder", ProcID{1, 1}), BgTasksKey(p, "reviewer", ProcID{2, 2}), p+":bgtasks:doc"
	t.Cleanup(func() { b.r.Del(context.Background(), live, relayed, legacy, DispatchKey(p)) })
	b.r.Set(ctx, live, "{}", 0)
	b.r.Set(ctx, relayed, "{}", time.Hour)
	b.r.Set(ctx, legacy, "{}", time.Hour)
	b.r.Set(ctx, p+"x:bgtasks:coder:1-1", "{}", time.Minute) // another project's
	t.Cleanup(func() { b.r.Del(context.Background(), p+"x:bgtasks:coder:1-1") })
	keys, err := b.BgTasksKeys(ctx)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{legacy, live, relayed}
	slices.Sort(keys)
	slices.Sort(want)
	if !slices.Equal(keys, want) {
		t.Fatalf("keys %q, want %q", keys, want)
	}
	if ok, _ := b.AcquireDispatch(ctx, "tok", time.Minute); !ok {
		t.Fatal("no lease")
	}
	if _, err := b.FencedDropBgTasks(ctx, "other", live, true); !errors.Is(err, ErrNotHolder) {
		t.Fatalf("not the holder: %v", err)
	}
	if n, _ := b.r.Exists(ctx, live).Result(); n != 1 {
		t.Fatal("deleted without the lease")
	}
	if dropped, err := b.FencedDropBgTasks(ctx, "tok", relayed, true); err != nil || dropped {
		t.Fatalf("a relayed agent's key judged by a local pid: %v %v", dropped, err)
	}
	if dropped, err := b.FencedDropBgTasks(ctx, "tok", live, true); err != nil || !dropped {
		t.Fatalf("an ended process's key: %v %v", dropped, err)
	}
	if dropped, err := b.FencedDropBgTasks(ctx, "tok", legacy, false); err != nil || !dropped {
		t.Fatalf("an unparsable key (TTL or not): %v %v", dropped, err)
	}
	if n, _ := b.r.Exists(ctx, live, legacy).Result(); n != 0 {
		t.Fatal("not deleted")
	}
	if n, _ := b.r.Exists(ctx, relayed).Result(); n != 1 {
		t.Fatal("the relayed key deleted")
	}
	if _, err := b.FencedDropBgTasks(ctx, "tok", p+"x:bgtasks:coder:1-1", false); err == nil {
		t.Fatal("another project's key deleted")
	}
}

// A task's program is argv[0]'s basename, nothing else (agents-bg-flags, the
// person's choice): leading NAME=value assignments are skipped unread, the path
// stripped, the arguments dropped; a word that is not a plain name gives ""
// (the page then shows "?").
func TestBgProgram(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{"sleep 120", "sleep"},
		{"/usr/bin/make test -j8", "make"},
		{"./scripts/run.sh --fast", "run.sh"},
		{"  go   test ./...", "go"},
		{"TOKEN=s3cr3t FOO=1 make", "make"},
		{"TOKEN=s3cr3t", ""},
		{"", ""},
		{"\"my prog\" x", ""},
		{"(cd x && make)", ""},
		{"echo$(id)", ""},
		{strings.Repeat("a", 40), ""},
		{"/", ""},
		{"g++ -O2 a.c", "g++"},
	} {
		if got := BgProgram(c.in); got != c.want {
			t.Errorf("BgProgram(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}
