package bus

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
)

// drainAll reads and acknowledges everything waiting in agent's group.
func drainAll(t *testing.T, b *Bus, agent string) {
	t.Helper()
	ctx := context.Background()
	stream := StreamKey(b.project, "cmd")
	readNoAck(t, b, agent)
	pend, err := b.r.XPendingExt(ctx, &redis.XPendingExtArgs{Stream: stream, Group: agent, Start: "-", End: "+", Count: 1000}).Result()
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range pend {
		b.r.XAck(ctx, stream, agent, p.ID)
	}
}

// readNoAck delivers everything unread in agent's group, acknowledging
// nothing: it stays pending.
func readNoAck(t *testing.T, b *Bus, agent string) {
	t.Helper()
	err := b.r.XReadGroup(context.Background(), &redis.XReadGroupArgs{Group: agent, Consumer: agent,
		Streams: []string{StreamKey(b.project, "cmd"), ">"}, Count: 1000, Block: -1}).Err()
	if err != nil && err != redis.Nil {
		t.Fatal(err)
	}
}

// xaddArgs adds fields to stream at the given ms (an old entry).
func xaddArgs(stream string, ms int64, fields map[string]any) *redis.XAddArgs {
	return &redis.XAddArgs{Stream: stream, ID: strconv.FormatInt(ms, 10) + "-0", Values: fields}
}

// parkFixture is coder, bound and proved in session-0001 with its resume
// record, and a report of its own to name as its hand-off.
func parkFixture(t *testing.T) (*Bus, AgentIdent, string) {
	t.Helper()
	b := dialTest(t)
	ctx := context.Background()
	if err := b.Bind(ctx, "coder", AgentIdent{Pane: "w1:p2", PID: 42, PIDStart: 7, Client: "claude-code"}); err != nil {
		t.Fatalf("Bind: %v", err)
	}
	if err := b.ProveSession(ctx, "coder", 42, 7, "session-0001", 100); err != nil {
		t.Fatalf("ProveSession: %v", err)
	}
	if err := b.RecordResume(ctx, "coder", []ProcID{{PID: 42, Start: 7}}, "", "session-0001"); err != nil {
		t.Fatalf("RecordResume: %v", err)
	}
	report, err := b.Report(ctx, "coder", ReportNote, "hand-off: all pushed, nothing open")
	if err != nil {
		t.Fatal(err)
	}
	return b, AgentIdent{PID: 42, PIDStart: 7, Session: "session-0001", Client: "claude-code"}, report
}

// cleaning-up-agents §4.2: the agent parks itself, refused on the first
// check that fails, nothing written.
func TestParkIntentRefusalsWriteNothingRedis(t *testing.T) {
	b, self, report := parkFixture(t)
	ctx := context.Background()
	foreign, err := b.Report(ctx, "foureyes", ReportNote, "not coder's")
	if err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]struct {
		report string
		who    AgentIdent
		want   error
	}{
		"another agent's report": {foreign, self, ErrParkNotOwnReport},
		"no such report":         {"1-0", self, ErrParkNotOwnReport},
		"another process":        {report, AgentIdent{PID: 43, PIDStart: 7, Session: "session-0001"}, ErrParkNotVerified},
		"a recycled pid":         {report, AgentIdent{PID: 42, PIDStart: 8, Session: "session-0001"}, ErrParkNotVerified},
		"another session":        {report, AgentIdent{PID: 42, PIDStart: 7, Session: "session-0002"}, ErrParkNotVerified},
	} {
		if _, err := b.ParkIntent(ctx, "coder", c.report, c.who, ParkBySelf, "v0.36.0"); !errors.Is(err, c.want) {
			t.Errorf("%s: err %v, want %v", name, err, c.want)
		}
	}
	if _, err := b.ParkIntent(ctx, "master", report, self, ParkBySelf, "v0.36.0"); !errors.Is(err, ErrParkMaster) {
		t.Error("master parked: it is the pilot and the escalation target (§4.1)")
	}
	if _, err := b.ParkIntent(ctx, "coder", report, self, "someone", "v0.36.0"); err == nil {
		t.Error("accepted a by that is not self, idle or holder")
	}
	if _, err := b.ParkIntent(ctx, "coder", report, self, ParkBySelf, "v0.36\"0"); err == nil {
		t.Error("accepted a build that would break the record's JSON")
	}
	if m, err := b.Parks(ctx); err != nil || len(m) != 0 {
		t.Fatalf("refused intents wrote %v (%v)", m, err)
	}
}

// §4.2 check 5: no session to resume, or a resume record of another
// session, is refused: a parked agent could not come back.
func TestParkIntentNeedsTheResumeOfItsSessionRedis(t *testing.T) {
	b, self, report := parkFixture(t)
	ctx := context.Background()
	b.r.HDel(ctx, ResumeKey(b.project), "coder")
	if _, err := b.ParkIntent(ctx, "coder", report, self, ParkBySelf, "v0.36.0"); !errors.Is(err, ErrParkNoResume) {
		t.Fatalf("no resume record: err %v, want ErrParkNoResume", err)
	}
	// A hand-written record whose profile is no name: never copied into the
	// park record's JSON.
	b.r.HSet(ctx, ResumeKey(b.project), "coder", `{"session":"session-0001","profile":"x\",\"by\":\"y","at":1}`)
	if _, err := b.ParkIntent(ctx, "coder", report, self, ParkBySelf, "v0.36.0"); !errors.Is(err, ErrParkNoResume) {
		t.Fatalf("a profile that is no name: err %v, want ErrParkNoResume", err)
	}
	if err := b.RecordResume(ctx, "coder", []ProcID{{PID: 42, Start: 7}}, "swapped", "session-0001"); err != nil {
		t.Fatal(err)
	}
	if p, err := b.ParkIntent(ctx, "coder", report, self, ParkBySelf, "v0.36.0"); err != nil || p.Profile != "swapped" {
		t.Fatalf("the resume record's profile: %+v (%v)", p, err)
	}
	if err := b.RecordResume(ctx, "coder", []ProcID{{PID: 42, Start: 7}}, "", "session-0009"); err != nil {
		t.Fatal(err)
	}
	if _, err := b.ParkIntent(ctx, "coder", report, self, ParkBySelf, "v0.36.0"); !errors.Is(err, ErrParkNoResume) {
		t.Fatalf("resume of another session: err %v, want ErrParkNoResume", err)
	}
}

// §4.2 checks 1 and 2, inside the script: an accepted request, or an
// actionable entry waiting, refuses; a stale one, a wake=no one, a request
// in review or blocked do not.
func TestParkIntentRefusesAnAcceptedRequestOrAWaitingEntryRedis(t *testing.T) {
	b, self, report := parkFixture(t)
	ctx := context.Background()
	if _, err := b.Request(ctx, "t-review", "master", "coder", "", "in review", time.Hour); err != nil {
		t.Fatal(err)
	}
	if err := b.AcceptRequest(ctx, "t-review", "coder"); err != nil {
		t.Fatal(err)
	}
	if err := b.ReviewRequest(ctx, "t-review", "coder", "coder/x", ""); err != nil {
		t.Fatal(err)
	}
	if err := b.EnsureGroup(ctx, "coder", DefaultHorizon); err != nil {
		t.Fatal(err)
	}
	drainAll(t, b, "coder")

	if _, err := b.Request(ctx, "t-acc", "master", "coder", "", "accepted", time.Hour); err != nil {
		t.Fatal(err)
	}
	if err := b.AcceptRequest(ctx, "t-acc", "coder"); err != nil {
		t.Fatal(err)
	}
	drainAll(t, b, "coder")
	if _, err := b.ParkIntent(ctx, "coder", report, self, ParkBySelf, "v0.36.0"); !errors.Is(err, ErrParkRefused) || !strings.Contains(err.Error(), "t-acc") {
		t.Fatalf("accepted request: err %v, want ErrParkRefused naming t-acc", err)
	}
	if _, err := b.CompleteRequest(ctx, "t-acc", "coder", "done"); err != nil {
		t.Fatal(err)
	}
	drainAll(t, b, "coder")

	if _, err := b.Cmd(ctx, "master", "coder", "directive", "", "do this"); err != nil {
		t.Fatal(err)
	}
	if _, err := b.ParkIntent(ctx, "coder", report, self, ParkBySelf, "v0.36.0"); !errors.Is(err, ErrParkRefused) || !strings.Contains(err.Error(), "unread") {
		t.Fatalf("an unread directive: err %v, want ErrParkRefused (unread)", err)
	}
	readNoAck(t, b, "coder")
	if _, err := b.ParkIntent(ctx, "coder", report, self, ParkBySelf, "v0.36.0"); !errors.Is(err, ErrParkRefused) || !strings.Contains(err.Error(), "pending") {
		t.Fatalf("a pending directive: err %v, want ErrParkRefused (pending)", err)
	}
	drainAll(t, b, "coder")

	p, err := b.ParkIntent(ctx, "coder", report, self, ParkBySelf, "v0.36.0")
	if err != nil {
		t.Fatalf("ParkIntent: %v", err)
	}
	want := Park{Session: "session-0001", Profile: "", Client: "claude-code", Build: "v0.36.0", Report: report, PID: 42, PIDStart: 7, By: ParkBySelf}
	got := p
	got.At = 0
	if got != want || p.At <= 0 {
		t.Fatalf("record %+v, want %+v with a Redis time", p, want)
	}
	m, err := b.Parks(ctx)
	if err != nil || m["coder"] != p {
		t.Fatalf("Parks %v (%v), want coder = %+v", m, err, p)
	}
}

// §3.1 item 4: a stale entry, pending or unread, and a wake=no one owe
// nothing, so they never hold a park.
func TestParkIntentIgnoresStaleAndNoWakeEntriesRedis(t *testing.T) {
	b, self, report := parkFixture(t)
	ctx := context.Background()
	stream := StreamKey(b.project, "cmd")
	old := time.Now().Add(-25 * time.Hour).UnixMilli()
	if err := b.r.XAdd(ctx, xaddArgs(stream, old, map[string]any{"from": "master", "target": "coder", "type": "directive", "body": "stale, pending"})).Err(); err != nil {
		t.Fatal(err)
	}
	if err := b.r.XGroupCreate(ctx, stream, "coder", "0").Err(); err != nil {
		t.Fatal(err)
	}
	readNoAck(t, b, "coder")
	if err := b.r.XAdd(ctx, xaddArgs(stream, old+1, map[string]any{"from": "master", "target": "coder", "type": "directive", "body": "stale, unread"})).Err(); err != nil {
		t.Fatal(err)
	}
	if _, err := b.CmdNoWake(ctx, "master", "coder", "directive", "", "no wake"); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Cmd(ctx, "master", "foureyes", "directive", "", "not coder's"); err != nil {
		t.Fatal(err)
	}
	if _, err := b.ParkIntent(ctx, "coder", report, self, ParkBySelf, "v0.36.0"); err != nil {
		t.Fatalf("stale and wake=no entries, unread, held the park: %v", err)
	}
	readNoAck(t, b, "coder") // now pending: wake=no and another agent's
	if _, err := b.ParkIntent(ctx, "coder", report, self, ParkBySelf, "v0.36.0"); err != nil {
		t.Fatalf("wake=no and another agent's entries, pending, held the park: %v", err)
	}
}

// §4.3: ParkStop re-checks §4.2 checks 1 and 2 as they are now, fenced.
// Both hold: the intent is marked stopping, then parked once the process
// is gone. Either fails: the intent is dropped, with what came in.
func TestParkStopReChecksThenMarksOrDropsRedis(t *testing.T) {
	b, self, report := parkFixture(t)
	ctx := context.Background()
	if err := b.EnsureGroup(ctx, "coder", DefaultHorizon); err != nil {
		t.Fatal(err)
	}
	p, err := b.ParkIntent(ctx, "coder", report, self, ParkBySelf, "v0.36.0")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.FencedParkStop(ctx, "tok", "coder", p); !errors.Is(err, ErrNotHolder) {
		t.Fatalf("no lease: err %v, want ErrNotHolder", err)
	}
	b.r.Set(ctx, DispatchKey(b.project), "tok", time.Minute)

	// A request accepted between the intent and the stop drops the intent.
	if _, err := b.Request(ctx, "late", "master", "coder", "", "came in", time.Hour); err != nil {
		t.Fatal(err)
	}
	if err := b.AcceptRequest(ctx, "late", "coder"); err != nil {
		t.Fatal(err)
	}
	drainAll(t, b, "coder")
	held, err := b.FencedParkStop(ctx, "tok", "coder", p)
	if err != nil || len(held) == 0 || !strings.Contains(strings.Join(held, ";"), "late") {
		t.Fatalf("accepted in between: held %v (%v), want the request named", held, err)
	}
	if m, _ := b.Parks(ctx); len(m) != 0 {
		t.Fatalf("a dropped intent stays: %v", m)
	}

	// An entry arrived in between drops it too.
	if _, err := b.CompleteRequest(ctx, "late", "coder", "done"); err != nil {
		t.Fatal(err)
	}
	drainAll(t, b, "coder")
	if p, err = b.ParkIntent(ctx, "coder", report, self, ParkBySelf, "v0.36.0"); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Cmd(ctx, "master", "coder", "directive", "", "one more thing"); err != nil {
		t.Fatal(err)
	}
	if held, err := b.FencedParkStop(ctx, "tok", "coder", p); err != nil || len(held) == 0 {
		t.Fatalf("an entry in between: held %v (%v), want the intent dropped", held, err)
	}
	drainAll(t, b, "coder")

	// A respawn (another process registered) drops the old process's intent.
	if p, err = b.ParkIntent(ctx, "coder", report, self, ParkBySelf, "v0.36.0"); err != nil {
		t.Fatal(err)
	}
	stale := p
	stale.At--
	if held, err := b.FencedParkStop(ctx, "tok", "coder", stale); err != nil || len(held) == 0 {
		t.Fatalf("another intent than the one judged: held %v (%v), want refused", held, err)
	}
	if m, _ := b.Parks(ctx); m["coder"] != p {
		t.Fatalf("a refused stop of another intent touched the stored one: %v", m)
	}

	// Done on a mere intent, never stopped: refused, nothing marked
	// (foureyes on cleaning-5a).
	if err := b.FencedParkDone(ctx, "tok", "coder", p); !errors.Is(err, ErrParkNotStopping) {
		t.Fatalf("done on an intent not stopped: err %v, want ErrParkNotStopping", err)
	}
	if m, _ := b.Parks(ctx); m["coder"] != p {
		t.Fatalf("done on an intent not stopped changed it: %+v", m["coder"])
	}

	// Both hold: stopping, then parked.
	held, err = b.FencedParkStop(ctx, "tok", "coder", p)
	if err != nil || len(held) != 0 {
		t.Fatalf("clear stop: held %v (%v)", held, err)
	}
	m, _ := b.Parks(ctx)
	if !m["coder"].Stopping || m["coder"].Parked {
		t.Fatalf("after the stop: %+v, want stopping, not parked yet", m["coder"])
	}
	if err := b.FencedParkDone(ctx, "tok", "coder", p); err != nil {
		t.Fatalf("FencedParkDone: %v", err)
	}
	m, _ = b.Parks(ctx)
	if !m["coder"].Parked {
		t.Fatalf("after the process is gone: %+v, want parked", m["coder"])
	}
	if err := b.FencedParkDone(ctx, "other", "coder", p); !errors.Is(err, ErrNotHolder) {
		t.Fatalf("done without the lease: err %v", err)
	}
}

// §4.3 (reviewer-codex on cleaning-5a): a stop retried after the intent was
// marked stopping still checks the registration: a process registered since
// (a rebind, a reused pid) drops the intent, never a clear stop.
func TestParkStopRetriedAfterARebindDropsTheIntentRedis(t *testing.T) {
	for name, who := range map[string]AgentIdent{
		"another pid":  {Pane: "w1:p3", PID: 99, PIDStart: 7},
		"a reused pid": {Pane: "w1:p3", PID: 42, PIDStart: 9},
	} {
		b, self, report := parkFixture(t)
		ctx := context.Background()
		p, err := b.ParkIntent(ctx, "coder", report, self, ParkBySelf, "v0.36.0")
		if err != nil {
			t.Fatal(err)
		}
		b.r.Set(ctx, DispatchKey(b.project), "tok", time.Minute)
		if held, err := b.FencedParkStop(ctx, "tok", "coder", p); err != nil || len(held) != 0 {
			t.Fatalf("%s: first stop: held %v (%v)", name, held, err)
		}
		if held, err := b.FencedParkStop(ctx, "tok", "coder", p); err != nil || len(held) != 0 {
			t.Fatalf("%s: a retry, same process: held %v (%v), want a clear stop", name, held, err)
		}
		if err := b.Bind(ctx, "coder", who); err != nil {
			t.Fatal(err)
		}
		held, err := b.FencedParkStop(ctx, "tok", "coder", p)
		if err != nil || len(held) != 1 || held[0] != "another process is registered" {
			t.Fatalf("%s: a retry after a rebind: held %v (%v), want another process", name, held, err)
		}
		if m, _ := b.Parks(ctx); len(m) != 0 {
			t.Fatalf("%s: the intent stays: %v", name, m)
		}
	}
}

// §3: a park record names a registration (its pid and start); another
// process registered since is not parked by it.
func TestParkNamesThisRegistration(t *testing.T) {
	p := Park{PID: 42, PIDStart: 7}
	if !p.Names(AgentSnapshot{PID: 42, PIDStart: 7}) {
		t.Error("the same process is not named")
	}
	for name, s := range map[string]AgentSnapshot{
		"another pid":  {PID: 43, PIDStart: 7},
		"a reused pid": {PID: 42, PIDStart: 8},
		"no identity":  {},
	} {
		if p.Names(s) {
			t.Errorf("%s: named", name)
		}
	}
}

// §4.3: a respawn (another process registered since the intent, or the
// same pid reused) drops the intent: that process never parked.
func TestParkStopDropsTheIntentOfAReplacedProcessRedis(t *testing.T) {
	for name, who := range map[string]AgentIdent{
		"another pid":  {Pane: "w1:p3", PID: 99, PIDStart: 7},
		"a reused pid": {Pane: "w1:p3", PID: 42, PIDStart: 9},
	} {
		b, self, report := parkFixture(t)
		ctx := context.Background()
		p, err := b.ParkIntent(ctx, "coder", report, self, ParkBySelf, "v0.36.0")
		if err != nil {
			t.Fatal(err)
		}
		if err := b.Bind(ctx, "coder", who); err != nil {
			t.Fatal(err)
		}
		b.r.Set(ctx, DispatchKey(b.project), "tok", time.Minute)
		held, err := b.FencedParkStop(ctx, "tok", "coder", p)
		if err != nil || len(held) != 1 || held[0] != "another process is registered" {
			t.Fatalf("%s: held %v (%v), want another process", name, held, err)
		}
		if m, _ := b.Parks(ctx); len(m) != 0 {
			t.Fatalf("%s: the replaced process's intent stays: %v", name, m)
		}
	}
}

// §3: ParkedOf names the agents a stopping or parked record names, by
// registration; a bare intent is not parked (its process may still run, or
// died before the stop, which judges it: foureyes on cleaning-5a). An
// unreadable record makes that agent unread, the others still judged.
func TestParkedOfNamesTheRegistrationRedis(t *testing.T) {
	b, self, report := parkFixture(t)
	ctx := context.Background()
	p, err := b.ParkIntent(ctx, "coder", report, self, ParkBySelf, "v0.36.0")
	if err != nil {
		t.Fatal(err)
	}
	snaps := map[string]AgentSnapshot{"coder": {PID: 42, PIDStart: 7}, "docs": {PID: 5, PIDStart: 1}}
	if got, unread, err := b.ParkedOf(ctx, snaps); err != nil || got["coder"] || len(unread) != 0 {
		t.Fatalf("a bare intent: parked %v unread %v (%v), want none", got, unread, err)
	}
	b.r.Set(ctx, DispatchKey(b.project), "tok", time.Minute)
	if held, err := b.FencedParkStop(ctx, "tok", "coder", p); err != nil || len(held) != 0 {
		t.Fatalf("stop: %v %v", held, err)
	}
	got, unread, err := b.ParkedOf(ctx, snaps)
	if err != nil || !got["coder"] || got["docs"] || len(unread) != 0 {
		t.Fatalf("stopping: parked %v unread %v (%v), want coder only", got, unread, err)
	}
	snaps["coder"] = AgentSnapshot{PID: 42, PIDStart: 8}
	if got, _, _ := b.ParkedOf(ctx, snaps); got["coder"] || got == nil {
		t.Fatalf("a recycled pid is parked: %v", got)
	}
	snaps["coder"] = AgentSnapshot{PID: 42, PIDStart: 7}
	b.r.HSet(ctx, ParkKey(b.project), "ghost", "{not json") // a name not registered: no one's
	b.r.HSet(ctx, ParkKey(b.project), "docs", `{"pid":"5"`)
	got, unread, err = b.ParkedOf(ctx, snaps)
	if err != nil || !got["coder"] || !unread["docs"] || unread["ghost"] || unread["coder"] {
		t.Fatalf("one unreadable record: parked %v unread %v (%v), want docs unread, coder parked", got, unread, err)
	}
}

// reviewer-codex on cleaning-5b: a stop retried on a stopping intent
// re-checks checks 1 and 2 too; something come in drops it.
func TestParkStopRetryOfAStoppingIntentReChecksRedis(t *testing.T) {
	b, self, report := parkFixture(t)
	ctx := context.Background()
	p, err := b.ParkIntent(ctx, "coder", report, self, ParkBySelf, "v0.36.0")
	if err != nil {
		t.Fatal(err)
	}
	b.r.Set(ctx, DispatchKey(b.project), "tok", time.Minute)
	if held, err := b.FencedParkStop(ctx, "tok", "coder", p); err != nil || len(held) != 0 {
		t.Fatalf("first stop: %v %v", held, err)
	}
	if held, err := b.FencedParkStop(ctx, "tok", "coder", p); err != nil || len(held) != 0 {
		t.Fatalf("a retry, nothing new: %v %v", held, err)
	}
	if _, err := b.Cmd(ctx, "master", "coder", "directive", "", "came in"); err != nil {
		t.Fatal(err)
	}
	if held, err := b.FencedParkStop(ctx, "tok", "coder", p); err != nil || len(held) == 0 {
		t.Fatalf("a retry, an entry since: %v %v, want dropped", held, err)
	}
	if m, _ := b.Parks(ctx); len(m) != 0 {
		t.Fatalf("the stopping intent stays: %v", m)
	}
}
