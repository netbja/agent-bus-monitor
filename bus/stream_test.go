package bus

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/internal/testredis"
	"github.com/redis/go-redis/v9"
)

func TestStreamKeyNaming(t *testing.T) {
	if got := StreamKey("busmon", "status"); got != "busmon:status" {
		t.Fatalf("StreamKey = %q, want busmon:status", got)
	}
	if got := PilotKey("busmon"); got != "busmon:pilot" {
		t.Fatalf("PilotKey = %q, want busmon:pilot", got)
	}
	if got := GateKey("busmon", "dev"); got != "busmon:gate:dev" {
		t.Fatalf("GateKey = %q, want busmon:gate:dev", got)
	}
	if got := ArmedKey("busmon", "dev"); got != "busmon:armed:dev" {
		t.Fatalf("ArmedKey = %q, want busmon:armed:dev", got)
	}
}

func TestValidName(t *testing.T) {
	valid := []string{"dev", "busmon", "dev-1", "helper", "x", "a_b-2"}
	invalid := []string{"", "Dev", "1dev", "a:b", "dev ", "trading/dev",
		"this-name-is-way-too-long-to-be-accepted-okay"}
	for _, s := range valid {
		if !ValidName(s) {
			t.Errorf("ValidName(%q) = false, want true", s)
		}
	}
	for _, s := range invalid {
		if ValidName(s) {
			t.Errorf("ValidName(%q) = true, want false", s)
		}
	}
}

func TestParseEntry(t *testing.T) {
	cases := []struct {
		name, stream string
		fields       map[string]string
		want         Event
	}{
		{"status", "busmon:status",
			map[string]string{"agent": "dev", "state": "working", "message": "hi"},
			Event{ID: "1-0", Project: "busmon", Kind: "status", Agent: "dev", State: "working", Message: "hi"}},
		{"report", "busmon:report",
			map[string]string{"agent": "dev", "kind": "note", "message": "bug fixed"},
			Event{ID: "1-0", Project: "busmon", Kind: "report", Agent: "dev", RKind: "note", Message: "bug fixed"}},
		{"notify", "trading:notify",
			map[string]string{"from": "helper", "message": "soak running"},
			Event{ID: "1-0", Project: "trading", Kind: "notify", From: "helper", Message: "soak running"}},
		{"cmd", "busmon:cmd",
			map[string]string{"from": "review", "target": "dev", "type": "challenge", "ref": "C1", "command": "justify X"},
			Event{ID: "1-0", Project: "busmon", Kind: "cmd", From: "review", Target: "dev", Type: "challenge", Ref: "C1", Message: "justify X"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := ParseEntry(c.stream, "1-0", c.fields); got != c.want {
				t.Fatalf("ParseEntry = %+v, want %+v", got, c.want)
			}
		})
	}
}

// dialTest requires an explicitly configured isolated broker and returns a Bus
// on a unique throwaway project. An unavailable configured broker fails the test.
// Gate keys are per-agent — tests clean their own.
func dialTest(t *testing.T) *Bus {
	t.Helper()
	testredis.Configure(t)
	r, err := Connect("")
	if err != nil {
		t.Fatalf("explicit test Redis unavailable: %v", err)
	}
	project := "t" + strconv.FormatInt(time.Now().UnixNano(), 36)
	b, err := Open(r, project)
	if err != nil {
		t.Fatalf("Open(%q): %v", project, err)
	}
	t.Cleanup(func() {
		wipe(t, b)
		r.Close()
	})
	return b
}

// wipe removes the project of b whole: what a test leaves slows each KEYS and SCAN of
// those after it.
func wipe(t testing.TB, b *Bus) {
	t.Helper()
	ctx := context.Background()
	keys, err := b.r.Keys(ctx, b.project+":*").Result()
	if err != nil {
		t.Errorf("wipe %s: list its keys: %v", b.project, err)
		return
	}
	if len(keys) == 0 {
		return
	}
	if err := b.r.Del(ctx, keys...).Err(); err != nil {
		t.Errorf("wipe %s: delete its %d keys: %v", b.project, len(keys), err)
	}
}

// saidBy is a test that keeps what it was told instead of failing.
type saidBy struct {
	testing.TB
	said []string
}

func (s *saidBy) Errorf(format string, a ...any) { s.said = append(s.said, fmt.Sprintf(format, a...)) }

// A project left behind is told, with what refused it; the keys of a project whose
// name begins the same stay.
func TestWipeSaysWhatItLeaves(t *testing.T) {
	b, ctx := dialTest(t), context.Background()
	near := b.project + "x:status"
	t.Cleanup(func() { b.r.Del(context.Background(), near) })
	user := "wipe-" + b.project
	t.Cleanup(func() { b.r.Do(context.Background(), "ACL", "DELUSER", user) })
	opt := *b.r.Options()
	opt.Username, opt.Password = user, "x"
	for _, c := range []struct{ denied, said string }{
		{"-keys", "wipe " + b.project + ": list its keys: NOPERM"},
		{"-del", "wipe " + b.project + ": delete its 1 keys: NOPERM"},
		{"-get", ""},
	} {
		b.r.Set(ctx, b.project+":status", "x", 0)
		b.r.Set(ctx, near, "x", 0)
		if err := b.r.Do(ctx, "ACL", "SETUSER", user, "reset", "on", "nopass", "+@all", c.denied, "~*").Err(); err != nil {
			t.Fatal(err)
		}
		r := redis.NewClient(&opt)
		as, err := Open(r, b.project)
		if err != nil {
			t.Fatal(err)
		}
		told := &saidBy{TB: t}
		wipe(told, as)
		r.Close()
		if got := strings.Join(told.said, "\n"); (c.said == "") != (got == "") || !strings.HasPrefix(got, c.said) {
			t.Errorf("%s: told %q, want %q", c.denied, got, c.said)
		}
		left, want := b.r.Exists(ctx, b.project+":status").Val(), int64(1)
		if c.said == "" {
			want = 0
		}
		if left != want || b.r.Exists(ctx, near).Val() != 1 {
			t.Errorf("%s: %d of its keys left, want %d; its neighbour's: %d", c.denied, left, want, b.r.Exists(ctx, near).Val())
		}
	}
}

func TestOpenRejectsBadProject(t *testing.T) {
	// nil client is intentional: Open validates the project before it ever
	// touches the client, so a bad project must error without dialing Redis.
	if _, err := Open(nil, "Bad:Project"); err == nil {
		t.Fatal("Open accepted an invalid project, want error")
	}
}

func TestPublishValidation(t *testing.T) {
	b := dialTest(t)
	ctx := context.Background()
	if _, err := b.Status(ctx, "dev", "flying", "x", AgentIdent{}); err == nil {
		t.Error("Status accepted invalid state, want error")
	}
	if _, err := b.Status(ctx, "Bad Agent", "working", "x", AgentIdent{}); err == nil {
		t.Error("Status accepted invalid agent, want error")
	}
	if _, err := b.Cmd(ctx, "helper", "dev", "shout", "", "x"); err == nil {
		t.Error("Cmd accepted invalid type, want error")
	}
	if _, err := b.Status(ctx, "dev", "working", "ok", AgentIdent{}); err != nil {
		t.Errorf("valid Status failed: %v", err)
	}
}

func TestTailRoundTrip(t *testing.T) {
	b := dialTest(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	if _, err := b.Status(ctx, "dev", "working", "hello", AgentIdent{}); err != nil {
		t.Fatalf("Status: %v", err)
	}

	got := make(chan Event, 1)
	go func() {
		_ = b.Tail(ctx, "0", []string{"status"}, func(e Event) {
			select {
			case got <- e:
			default:
			}
		})
	}()

	select {
	case e := <-got:
		if e.Kind != "status" || e.Agent != "dev" || e.State != "working" || e.Message != "hello" {
			t.Fatalf("Tail event = %+v, want status/dev/working/hello", e)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("Tail produced no event within 3s")
	}
}

func TestPilotLease(t *testing.T) {
	b := dialTest(t)
	ctx := context.Background()

	if d, err := b.PilotDriver(ctx); err != nil || d != "" {
		t.Fatalf("PilotDriver before claim = (%q, %v), want (\"\", nil)", d, err)
	}
	if err := b.Pilot(ctx, "helper", 90*time.Second); err != nil {
		t.Fatalf("Pilot: %v", err)
	}
	if d, err := b.PilotDriver(ctx); err != nil || d != "helper" {
		t.Fatalf("PilotDriver after claim = (%q, %v), want (\"helper\", nil)", d, err)
	}
	if ttl := b.r.TTL(ctx, PilotKey(b.Project())).Val(); ttl <= 0 {
		t.Fatalf("pilot key TTL = %v, want > 0 (lease must expire)", ttl)
	}
	if err := b.ReleasePilot(ctx); err != nil {
		t.Fatalf("ReleasePilot: %v", err)
	}
	if d, err := b.PilotDriver(ctx); err != nil || d != "" {
		t.Fatalf("PilotDriver after release = (%q, %v), want (\"\", nil)", d, err)
	}
	if err := b.Pilot(ctx, "", 90*time.Second); err == nil {
		t.Error("Pilot accepted an empty driver, want error (collides with autonomous sentinel)")
	}
}

func TestChallengeGate(t *testing.T) {
	b := dialTest(t)
	ctx := context.Background()
	t.Cleanup(func() { b.r.Del(ctx, GateKey(b.Project(), "dev")) })

	if m, err := b.OpenChallenges(ctx, "dev"); err != nil || len(m) != 0 {
		t.Fatalf("OpenChallenges before = (%v, %v), want (empty, nil)", m, err)
	}
	// Two concurrent challenges — a hash gate must accumulate them, not overwrite.
	if err := b.OpenChallenge(ctx, "dev", "C1", "review|justify X"); err != nil {
		t.Fatalf("OpenChallenge C1: %v", err)
	}
	if err := b.OpenChallenge(ctx, "dev", "C2", "helper|recheck Y"); err != nil {
		t.Fatalf("OpenChallenge C2: %v", err)
	}
	m, err := b.OpenChallenges(ctx, "dev")
	if err != nil || len(m) != 2 || m["C1"] != "review|justify X" || m["C2"] != "helper|recheck Y" {
		t.Fatalf("OpenChallenges after 2 opens = (%v, %v), want {C1,C2}", m, err)
	}
	// Resolving C1 leaves C2 gating the agent.
	if err := b.ResolveChallenge(ctx, "dev", "C1"); err != nil {
		t.Fatalf("ResolveChallenge C1: %v", err)
	}
	if m, err := b.OpenChallenges(ctx, "dev"); err != nil || len(m) != 1 || m["C2"] != "helper|recheck Y" {
		t.Fatalf("OpenChallenges after resolving C1 = (%v, %v), want {C2}", m, err)
	}
	if err := b.ResolveChallenge(ctx, "dev", "C2"); err != nil {
		t.Fatalf("ResolveChallenge C2: %v", err)
	}
	if m, err := b.OpenChallenges(ctx, "dev"); err != nil || len(m) != 0 {
		t.Fatalf("OpenChallenges after resolve = (%v, %v), want (empty, nil)", m, err)
	}

	// A verdict for a ref that isn't open must fail loudly, not no-op.
	if err := b.ResolveChallenge(ctx, "dev", "C1"); err == nil {
		t.Error("ResolveChallenge of an unknown ref succeeded, want error")
	}
	if err := b.OpenChallenge(ctx, "dev", "", "no ref"); err == nil {
		t.Error("OpenChallenge accepted an empty ref, want error")
	}
	if err := b.OpenChallenge(ctx, "dev", "C9", ""); err == nil {
		t.Error("OpenChallenge accepted an empty meta, want error")
	}
}

func TestArmedLease(t *testing.T) {
	b := dialTest(t)
	ctx := context.Background()
	t.Cleanup(func() { b.r.Del(ctx, ArmedKey(b.Project(), "dev")) })

	if got := ArmedKey("busmon", "dev"); got != "busmon:armed:dev" {
		t.Fatalf("ArmedKey = %q, want busmon:armed:dev", got)
	}
	if m, err := b.ArmedAgents(ctx); err != nil || len(m) != 0 {
		t.Fatalf("ArmedAgents before arm = (%v, %v), want (empty, nil)", m, err)
	}
	if err := b.Arm(ctx, "dev", "host-1", 30*time.Second); err != nil {
		t.Fatalf("Arm: %v", err)
	}
	m, err := b.ArmedAgents(ctx)
	if err != nil || len(m) != 1 || m["dev"] != "host-1" {
		t.Fatalf("ArmedAgents after arm = (%v, %v), want {dev:host-1}", m, err)
	}
	if ttl := b.r.TTL(ctx, ArmedKey(b.Project(), "dev")).Val(); ttl <= 0 {
		t.Fatalf("armed key TTL = %v, want > 0 (lease must self-expire)", ttl)
	}
	if err := b.Disarm(ctx, "dev"); err != nil {
		t.Fatalf("Disarm: %v", err)
	}
	if m, err := b.ArmedAgents(ctx); err != nil || len(m) != 0 {
		t.Fatalf("ArmedAgents after disarm = (%v, %v), want (empty, nil)", m, err)
	}
	if err := b.Arm(ctx, "Bad Agent", "host-1", 30*time.Second); err == nil {
		t.Error("Arm accepted an invalid agent, want error")
	}
}

func TestCmdLag(t *testing.T) {
	b := dialTest(t)
	ctx := context.Background()
	stream := StreamKey(b.Project(), "cmd")

	// No cmd stream yet → no groups → empty lag, no error.
	if m, err := b.CmdLag(ctx); err != nil || len(m) != 0 {
		t.Fatalf("CmdLag before any group = (%v, %v), want (empty, nil)", m, err)
	}

	// dev's group reads from the start ("0"), so published-but-unread entries
	// register as lag.
	if err := b.r.XGroupCreateMkStream(ctx, stream, "dev", "0").Err(); err != nil {
		t.Fatalf("XGroupCreate: %v", err)
	}
	for i := 0; i < 3; i++ {
		if _, err := b.Cmd(ctx, "helper", "dev", CmdDirective, "", "do "+strconv.Itoa(i)); err != nil {
			t.Fatalf("Cmd: %v", err)
		}
	}
	m, err := b.CmdLag(ctx)
	if err != nil || m["dev"] != 3 {
		t.Fatalf("CmdLag after 3 unread = (%v, %v), want dev:3", m, err)
	}
}

func TestAgentsSnapshot(t *testing.T) {
	b := dialTest(t)
	ctx := context.Background()
	if _, err := b.Status(ctx, "dev", "working", "plan 10", AgentIdent{Pane: "w1:p1"}); err != nil {
		t.Fatalf("Status: %v", err)
	}
	if _, err := b.Status(ctx, "ana", "idle", "", AgentIdent{}); err != nil {
		t.Fatalf("Status ana: %v", err)
	}
	m, err := b.Agents(ctx)
	if err != nil {
		t.Fatalf("Agents: %v", err)
	}
	s, ok := m["dev"]
	if !ok {
		t.Fatalf("Agents missing dev: %+v", m)
	}
	if s.State != "working" || s.Message != "plan 10" || s.TS == 0 || s.Pane != "w1:p1" {
		t.Fatalf("snapshot = %+v, want working/plan 10/ts>0/pane w1:p1", s)
	}
	if m["ana"].Pane != "" {
		t.Fatalf("ana pane = %q, want empty (no HERDR_PANE_ID)", m["ana"].Pane)
	}
}

func TestWatchCmdDelivers(t *testing.T) {
	b := dialTest(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	stream := StreamKey(b.Project(), "cmd")
	// Pre-create dev's group at "0" so the test deterministically replays the
	// entries published next (WatchCmd's own MKSTREAM at "$" is then a no-op).
	if err := b.r.XGroupCreateMkStream(ctx, stream, "dev", "0").Err(); err != nil {
		t.Fatalf("XGroupCreate: %v", err)
	}
	if _, err := b.Cmd(ctx, "helper", "other", CmdDirective, "", "not for dev"); err != nil {
		t.Fatalf("Cmd other: %v", err)
	}
	if _, err := b.Cmd(ctx, "review", "dev", CmdChallenge, "C1", "justify X"); err != nil {
		t.Fatalf("Cmd dev: %v", err)
	}

	got := make(chan Event, 1)
	go func() {
		_ = b.WatchCmd(ctx, "dev", "test-consumer", "", func(e Event) bool {
			got <- e
			return true // one-shot: stop on first entry addressed to dev
		})
	}()

	select {
	case e := <-got:
		if e.Target != "dev" || e.Type != CmdChallenge || e.Ref != "C1" || e.Message != "justify X" {
			t.Fatalf("WatchCmd delivered %+v, want the dev/challenge/C1 entry", e)
		}
	case <-time.After(4 * time.Second):
		t.Fatal("WatchCmd delivered nothing for dev within 4s")
	}
}

func TestWatchCmdFloorSkipsBacklog(t *testing.T) {
	b := dialTest(t)
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	stream := StreamKey(b.Project(), "cmd")
	if err := b.r.XGroupCreateMkStream(ctx, stream, "dev", "0").Err(); err != nil {
		t.Fatalf("XGroupCreate: %v", err)
	}
	oldID, err := b.Cmd(ctx, "helper", "dev", CmdDirective, "", "OLD")
	if err != nil {
		t.Fatalf("Cmd OLD: %v", err)
	}
	if _, err := b.Cmd(ctx, "helper", "dev", CmdDirective, "", "NEW"); err != nil {
		t.Fatalf("Cmd NEW: %v", err)
	}
	var got Event
	werr := b.WatchCmd(ctx, "dev", "test-consumer", oldID, func(e Event) bool {
		got = e
		return true
	})
	if werr != nil {
		t.Fatalf("WatchCmd: %v", werr)
	}
	if got.Message != "NEW" {
		t.Fatalf("delivered %q, want NEW (OLD must be skipped by floor)", got.Message)
	}
}

func TestUsageRoundTrip(t *testing.T) {
	b := dialTest(t)
	ctx := context.Background()
	snap := UsageSnapshot{Model: "Opus 4.8", Ctx: "194.5k", Weekly: "41.0%", Session: "99.0%", Reset: "36m", TS: 1700000000000}
	if err := b.SetUsage(ctx, "dev", snap); err != nil {
		t.Fatalf("SetUsage: %v", err)
	}
	m, err := b.Usage(ctx)
	if err != nil {
		t.Fatalf("Usage: %v", err)
	}
	got, ok := m["dev"]
	if !ok {
		t.Fatalf("Usage missing dev: %+v", m)
	}
	if got != snap {
		t.Fatalf("snapshot = %+v, want %+v", got, snap)
	}
	if err := b.SetUsage(ctx, "Bad Agent", snap); err == nil {
		t.Error("SetUsage accepted an invalid agent, want error")
	}
}

func TestVerdictsKeyNaming(t *testing.T) {
	if got := VerdictsKey("busmon"); got != "busmon:verdicts" {
		t.Fatalf("VerdictsKey = %q, want busmon:verdicts", got)
	}
}

func TestVerdictLedger(t *testing.T) {
	b := dialTest(t)
	ctx := context.Background()
	if _, err := b.AppendVerdict(ctx, Verdict{
		Subject: "pr:7", Author: "claude1", Reviewer: "claude2",
		Decision: "approve", Message: "LGTM", Ref: "r1",
	}); err != nil {
		t.Fatalf("AppendVerdict approve: %v", err)
	}
	if _, err := b.AppendVerdict(ctx, Verdict{
		Subject: "pr:8", Author: "claude1", Reviewer: "claude3", Decision: "reject", Findings: []string{"logic"},
	}); err != nil {
		t.Fatalf("AppendVerdict reject: %v", err)
	}
	all, err := b.Verdicts(ctx, "")
	if err != nil || len(all) != 2 {
		t.Fatalf("Verdicts(all) = %d entries (%v), want 2", len(all), err)
	}
	if all[0].Subject != "pr:7" || all[0].Reviewer != "claude2" ||
		all[0].Decision != "approve" || all[0].Message != "LGTM" || all[0].Ref != "r1" {
		t.Fatalf("first verdict fields wrong: %+v", all[0])
	}
	if all[0].TS == 0 {
		t.Fatalf("verdict TS not derived from id: %+v", all[0])
	}
	only, err := b.Verdicts(ctx, "pr:8")
	if err != nil || len(only) != 1 || only[0].Decision != "reject" {
		t.Fatalf("Verdicts(pr:8) = %+v (%v), want 1 reject", only, err)
	}
}

func TestVerdictMessageSanitize(t *testing.T) {
	b := dialTest(t)
	ctx := context.Background()
	// Message with embedded newline, tab, and multi-space — must be sanitized.
	raw := "line1\nline2\t\tx   y"
	if _, err := b.AppendVerdict(ctx, Verdict{
		Subject: "pr:99", Author: "claude1", Reviewer: "claude2",
		Decision: "approve", Message: raw,
	}); err != nil {
		t.Fatalf("AppendVerdict: %v", err)
	}
	vs, err := b.Verdicts(ctx, "pr:99")
	if err != nil || len(vs) != 1 {
		t.Fatalf("Verdicts: %d entries (%v), want 1", len(vs), err)
	}
	stored := vs[0].Message
	if strings.Contains(stored, "\n") {
		t.Errorf("stored message contains newline: %q", stored)
	}
	if strings.Contains(stored, "\t") {
		t.Errorf("stored message contains tab: %q", stored)
	}
	// Verify whitespace-collapsed: "x   y" → "x y".
	if strings.Contains(stored, "  ") {
		t.Errorf("stored message has multi-space run: %q", stored)
	}
	// LGTM passes through unchanged (pre-existing assertion style).
	if _, err := b.AppendVerdict(ctx, Verdict{
		Subject: "pr:99", Author: "claude1", Reviewer: "claude3",
		Decision: "approve", Message: "LGTM",
	}); err != nil {
		t.Fatalf("AppendVerdict LGTM: %v", err)
	}
	vs2, err := b.Verdicts(ctx, "pr:99")
	if err != nil || len(vs2) != 2 {
		t.Fatalf("Verdicts after second: %d entries (%v)", len(vs2), err)
	}
	if vs2[1].Message != "LGTM" {
		t.Errorf("LGTM altered by sanitize: got %q", vs2[1].Message)
	}
}

func TestAppendVerdictValidation(t *testing.T) {
	b := dialTest(t)
	ctx := context.Background()
	bad := []Verdict{
		{Subject: "pr:1", Author: "Bad Author", Reviewer: "claude2", Decision: "approve"},
		{Subject: "pr:1", Author: "claude1", Reviewer: "claude2", Decision: "maybe"},
		{Subject: "", Author: "claude1", Reviewer: "claude2", Decision: "approve"},
	}
	for i, v := range bad {
		if _, err := b.AppendVerdict(ctx, v); err == nil {
			t.Errorf("case %d: AppendVerdict accepted invalid %+v, want error", i, v)
		}
	}
}

func TestThread(t *testing.T) {
	b := dialTest(t)
	ctx := context.Background()
	root, err := b.Cmd(ctx, "helper", "claude2", CmdDirective, "", "review the migration")
	if err != nil {
		t.Fatalf("Cmd directive: %v", err)
	}
	if _, err := b.Cmd(ctx, "claude2", "helper", CmdReply, root, "on it"); err != nil {
		t.Fatalf("Cmd reply: %v", err)
	}
	if _, err := b.Cmd(ctx, "helper", "dev", CmdDirective, "", "unrelated"); err != nil {
		t.Fatalf("Cmd unrelated: %v", err)
	}
	evs, err := b.Thread(ctx, root)
	if err != nil {
		t.Fatalf("Thread: %v", err)
	}
	if len(evs) != 2 {
		t.Fatalf("Thread(%q) = %d entries, want 2 (directive+reply)", root, len(evs))
	}
	if evs[0].ID != root || evs[0].Type != CmdDirective || evs[0].Message != "review the migration" {
		t.Fatalf("entry 0 not the root directive: %+v", evs[0])
	}
	if evs[1].Type != CmdReply || evs[1].Ref != root || evs[1].Message != "on it" {
		t.Fatalf("entry 1 not the reply: %+v", evs[1])
	}
}

func TestThreadChallengeRef(t *testing.T) {
	b := dialTest(t)
	ctx := context.Background()
	const C = "c1abc"
	if _, err := b.Cmd(ctx, "rev", "claude2", CmdChallenge, C, "justify X"); err != nil {
		t.Fatalf("challenge: %v", err)
	}
	if _, err := b.Cmd(ctx, "claude2", "rev", CmdReply, C, "because Y"); err != nil {
		t.Fatalf("reply: %v", err)
	}
	if _, err := b.Cmd(ctx, "rev2", "claude2", CmdVerdict, C, "approve"); err != nil {
		t.Fatalf("verdict: %v", err)
	}
	evs, err := b.Thread(ctx, C)
	if err != nil || len(evs) != 3 {
		t.Fatalf("Thread(%q) = %d (%v), want 3 (challenge+reply+verdict)", C, len(evs), err)
	}
}

func TestThreadBareMS(t *testing.T) {
	b := dialTest(t)
	ctx := context.Background()
	root, err := b.Cmd(ctx, "helper", "claude2", CmdDirective, "", "x")
	if err != nil {
		t.Fatalf("Cmd: %v", err)
	}
	ms := root
	if i := strings.IndexByte(root, '-'); i >= 0 {
		ms = root[:i]
	}
	evs, err := b.Thread(ctx, ms) // bare <ms>, no -seq
	if err != nil || len(evs) != 1 || evs[0].ID != root {
		t.Fatalf("Thread(bare ms %q) = %+v (%v), want the root entry", ms, evs, err)
	}
}

func TestThreadUnknown(t *testing.T) {
	b := dialTest(t)
	evs, err := b.Thread(context.Background(), "nope-0")
	if err != nil {
		t.Fatalf("Thread(unknown) error: %v", err)
	}
	if len(evs) != 0 {
		t.Fatalf("Thread(unknown) = %d entries, want 0", len(evs))
	}
}

func TestReportsAndReportByID(t *testing.T) {
	b := dialTest(t)
	ctx := context.Background()
	if _, err := b.Report(ctx, "claude2", ReportNote, "first"); err != nil {
		t.Fatalf("Report: %v", err)
	}
	multiID, err := b.Report(ctx, "claude3", ReportNote, "big\nreport\nbody")
	if err != nil {
		t.Fatalf("Report: %v", err)
	}
	// Reports: recent, chronological, Full populated for the multiline one
	evs, err := b.Reports(ctx, 10)
	if err != nil || len(evs) != 2 {
		t.Fatalf("Reports = %d entries (%v), want 2", len(evs), err)
	}
	if evs[0].Agent != "claude2" || evs[1].Agent != "claude3" {
		t.Fatalf("Reports not chronological: %+v", evs)
	}
	if evs[1].Full == "" {
		t.Fatalf("multiline report should carry Full: %+v", evs[1])
	}
	// ReportByID: fetch the one entry; unknown id errors
	got, err := b.ReportByID(ctx, multiID)
	if err != nil || got.Agent != "claude3" || !strings.Contains(got.Full, "\n") {
		t.Fatalf("ReportByID(%q) = %+v (%v)", multiID, got, err)
	}
	if _, err := b.ReportByID(ctx, "1-0"); err == nil {
		t.Fatal("ReportByID(unknown) should error")
	}
}

func TestReportStoresFullWhenDiffers(t *testing.T) {
	b := dialTest(t)
	ctx := context.Background()
	// short single-line report → preview == full → no full field stored
	if _, err := b.Report(ctx, "claude2", ReportNote, "all good"); err != nil {
		t.Fatalf("Report short: %v", err)
	}
	// multi-line report → preview flattens, full preserved → full field stored
	if _, err := b.Report(ctx, "claude3", ReportNote, "line1\nline2\n\nmore"); err != nil {
		t.Fatalf("Report multiline: %v", err)
	}
	evs, _, err := b.Recent(ctx, []string{"report"}, 10)
	if err != nil {
		t.Fatalf("Recent: %v", err)
	}
	var short, multi Event
	for _, e := range evs {
		switch e.Agent {
		case "claude2":
			short = e
		case "claude3":
			multi = e
		}
	}
	// Guard against a silent false-pass: a missed lookup would leave these
	// zero-value, and a zero Event has Full=="" which passes the assertion below
	// without ever checking the real entry.
	if short.Agent == "" {
		t.Fatal("claude2 report entry not found in Recent window")
	}
	if multi.Agent == "" {
		t.Fatal("claude3 report entry not found in Recent window")
	}
	if short.Full != "" {
		t.Fatalf("short report should carry no full text, got %q", short.Full)
	}
	if multi.Full == "" || !strings.Contains(multi.Full, "\n") {
		t.Fatalf("multiline report should retain full text with newlines, got %q", multi.Full)
	}
	if strings.Contains(multi.Message, "\n") {
		t.Fatalf("preview should be one line, got %q", multi.Message)
	}
}

func TestParseEntryReadsWakeNo(t *testing.T) {
	e := ParseEntry("p:cmd", "1-0", map[string]string{"from": "a", "target": "b", "type": "directive", "command": "x", "wake": "no"})
	if !e.NoWake {
		t.Fatal("wake=no not parsed")
	}
	e = ParseEntry("p:cmd", "1-0", map[string]string{"from": "a", "target": "b", "type": "directive", "command": "x"})
	if e.NoWake {
		t.Fatal("NoWake set without field")
	}
	e = ParseEntry("p:cmd", "1-0", map[string]string{"wake": "yes"})
	if e.NoWake {
		t.Fatal("only wake=no sets NoWake")
	}
}

func TestCmdNoWakeWritesField(t *testing.T) {
	b := dialTest(t)
	ctx := context.Background()
	id, err := b.CmdNoWake(ctx, "me", "dev", CmdDirective, "r1", "hello")
	if err != nil {
		t.Fatal(err)
	}
	msgs, err := b.r.XRange(ctx, StreamKey(b.project, "cmd"), id, id).Result()
	if err != nil || len(msgs) != 1 {
		t.Fatalf("xrange: %v %v", msgs, err)
	}
	want := map[string]string{"from": "me", "target": "dev", "type": CmdDirective, "ref": "r1", "command": "hello", "text_complete": "yes", "wake": "no"}
	for k, v := range want {
		if got, _ := msgs[0].Values[k].(string); got != v {
			t.Fatalf("field %s = %q, want %q", k, got, v)
		}
	}
	if _, err := b.CmdNoWake(ctx, "me", "Bad Name", CmdDirective, "", "x"); err == nil {
		t.Fatal("CmdNoWake skipped target validation")
	}
	id2, _ := b.Cmd(ctx, "me", "dev", CmdDirective, "", "plain")
	m2, _ := b.r.XRange(ctx, StreamKey(b.project, "cmd"), id2, id2).Result()
	if _, ok := m2[0].Values["wake"]; ok {
		t.Fatal("Cmd must not write wake")
	}
}

func TestCmdAcceptsEscalationAndBlockedTypes(t *testing.T) {
	b := dialTest(t)
	for _, typ := range []string{CmdEscalation, CmdBlocked} {
		if _, err := b.Cmd(context.Background(), "me", "master", typ, "", "x"); err != nil {
			t.Fatalf("%s rejected: %v", typ, err)
		}
	}
	if CmdEscalation != "escalation" || CmdBlocked != "blocked" {
		t.Fatal("wrong constant values")
	}
}
