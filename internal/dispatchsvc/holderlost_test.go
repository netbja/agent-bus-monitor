package dispatchsvc

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/health"
	"github.com/netbja/agent-bus-monitor/internal/bustest"
)

// cleaning-up-agents §6.2 (step 4c-2): a holder build lost tells master once
// per episode, after §8's pass, each agent with its presence, its requests
// and what §8 did.

const (
	lostK1 = "v0.33.0.abcdef0123"
	lostK2 = "v0.34.0.abcdef0123"
)

func TestHolderLosses(t *testing.T) {
	started := time.UnixMilli(1795950000123)
	e := health.HolderEvidence{Known: true, AgentsKnown: true,
		Builds: []health.HolderBuild{{Key: lostK1, Raw: "v0.33.0"}, {Key: lostK2, Raw: "v0.34.0", Current: true, Answers: true, Since: time.Hour, Started: started}},
		Agents: []health.HolderAgent{
			{Name: "docs", Key: lostK1, IdentTS: 1795000000500, Presence: health.PresenceLost},
			{Name: "architect", Key: lostK1, IdentTS: 1795000000100, Presence: health.PresenceStopped},
			{Name: "parked", Key: lostK1, Presence: health.PresenceParked},
			{Name: "coder", Key: lostK2, ProvedAgo: 2 * time.Hour, Presence: health.PresenceLost}, // proved before the restart
			{Name: "fresh", Key: lostK2, ProvedAgo: time.Minute, Presence: health.PresenceLost},   // proved after it: not this loss's
		}}
	got := holderLosses(e)
	if len(got) != 2 {
		t.Fatalf("%+v", got)
	}
	g, r := got[0], got[1]
	if g.key != lostK1 || g.raw != "v0.33.0" || g.episode != lostK1+"@gone:1795000000500" || g.restarted || len(g.agents) != 2 || g.agents[0].Name != "architect" || g.agents[1].Name != "docs" {
		t.Fatalf("gone %+v", g)
	}
	if r.key != lostK2 || r.episode != lostK2+"@1795950000" || !r.restarted || len(r.agents) != 1 || r.agents[0].Name != "coder" {
		t.Fatalf("restarted %+v", r)
	}
	// Agents unread: nothing.
	e.AgentsKnown = false
	if got := holderLosses(e); len(got) != 0 {
		t.Fatalf("unread agents: %+v", got)
	}
}

func TestHolderLostText(t *testing.T) {
	loss := holderLoss{key: lostK1, raw: "v0.33.0", episode: lostK1 + "@gone",
		agents: []health.HolderAgent{{Name: "architect", Presence: health.PresenceStopped}, {Name: "docs", Presence: health.PresenceLost}, {Name: "sentinel", Presence: health.PresenceLost}, {Name: "x"}}}
	pres := map[string]health.PresenceAgent{"docs": {Name: "docs", Presence: health.PresenceLost, Reason: "owns t1 (accepted)"},
		"sentinel": {Name: "sentinel", Presence: health.PresenceLost, Reason: "required: self-repair relaunches it"}}
	req := func(target, state string, r bus.RequestInfo) bus.BoardEntry {
		r.Target = target
		return bus.BoardEntry{State: state, Request: &r}
	}
	snaps := map[string]bus.AgentSnapshot{"docs": {IdentTS: 1000}}
	board := map[string]bus.BoardEntry{
		"t1":   req("docs", "accepted", bus.RequestInfo{}),
		"t2":   req("docs", "done", bus.RequestInfo{RespondedAt: 2000, ClosedOnMerge: &bus.MergeClose{Head: "ec39b1f9aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", Base: "dev", Via: "delivery", PR: 794, OwnerGone: true}}),
		"t3":   req("docs", "blocked", bus.RequestInfo{BlockedReason: "owner lost: owns t3 (accepted)"}),
		"t4":   req("docs", "requested", bus.RequestInfo{}),
		"old":  req("docs", "done", bus.RequestInfo{RespondedAt: 500, ClosedOnMerge: &bus.MergeClose{Head: "ec39b1f9aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", Base: "dev", OwnerGone: true}}), // before its last proof
		"mine": req("docs", "done", bus.RequestInfo{RespondedAt: 3000}),
		"own":  req("docs", "done", bus.RequestInfo{RespondedAt: 3000, ClosedOnMerge: &bus.MergeClose{Head: "abcdef12bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb", Base: "dev", Via: "branch"}}), // its own review's branch: not §8's                                                                                                    // done by itself
		"loc":  req("docs", "done", bus.RequestInfo{RespondedAt: 3000, ClosedOnMerge: &bus.MergeClose{Head: "abcdef12bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb", Base: "dev", Via: "delivery", OwnerGone: true}}),
	}
	resume := func(a string) string {
		if a == "docs" {
			return "c2bf3f3b-1111-2222-3333-444455556666"
		}
		return ""
	}
	want := "Holder build v0.33.0 gone (unplanned). Agents:\n" +
		"- architect (stopped): nothing owed.\n" +
		"- docs (lost): loc (done): closed on merge, head abcdef12 in dev; t1 (accepted): open; t2 (done): closed on merge, #794 head ec39b1f9 in dev; t3 (blocked): blocked, owner lost; t4 (requested): open. Bring docs back: agentbus --project demo pop docs --resume c2bf3f3b-1111-2222-3333-444455556666\n" +
		"- sentinel (lost): nothing owed; required: self-repair relaunches it.\n" +
		"- x (presence unknown): nothing owed."
	if got := holderLostText("demo", loss, board, snaps, pres, resume); got != want {
		t.Fatalf("got\n%s\nwant\n%s", got, want)
	}
	loss.restarted = true
	loss.agents = loss.agents[1:2]
	if got := holderLostText("demo", loss, map[string]bus.BoardEntry{}, snaps, pres, func(string) string { return "" }); got != "Holder build v0.33.0 restarted (unplanned). Agents:\n- docs (lost): nothing owed. Bring docs back: agentbus --project demo pop docs" {
		t.Fatalf("restarted: %q", got)
	}
}

// Told only when an agent is lost or a request is touched: a loss whose
// agents all stopped owing nothing wakes nobody.
func TestHolderLossTellable(t *testing.T) {
	stopped := holderLoss{agents: []health.HolderAgent{{Name: "architect", Presence: health.PresenceStopped}}}
	lost := holderLoss{agents: []health.HolderAgent{{Name: "docs", Presence: health.PresenceLost}}}
	unknown := holderLoss{agents: []health.HolderAgent{{Name: "docs"}}}
	snaps := map[string]bus.AgentSnapshot{"architect": {IdentTS: 1000}}
	if holderLossTellable(stopped, map[string]bus.BoardEntry{}, snaps) {
		t.Fatal("all stopped, nothing owed: told")
	}
	if !holderLossTellable(lost, map[string]bus.BoardEntry{}, snaps) || !holderLossTellable(unknown, map[string]bus.BoardEntry{}, snaps) {
		t.Fatal("a lost or unjudged agent: not told")
	}
	closed := map[string]bus.BoardEntry{"t2": {State: "done", Request: &bus.RequestInfo{Target: "architect", RespondedAt: 2000, ClosedOnMerge: &bus.MergeClose{Head: "ec39b1f9aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", Base: "dev", OwnerGone: true}}}}
	if !holderLossTellable(stopped, closed, snaps) {
		t.Fatal("a request §8 closed since its proof: not told")
	}
	closed["t2"].Request.RespondedAt = 500
	if holderLossTellable(stopped, closed, snaps) {
		t.Fatal("an older close: told")
	}
	open := map[string]bus.BoardEntry{"t1": {State: "requested", Request: &bus.RequestInfo{Target: "architect"}}}
	if !holderLossTellable(stopped, open, snaps) {
		t.Fatal("an open request: not told")
	}
}

// Inside the merge queue's pass: a gone build tells master once (two
// passes), the person once when master was lost with it; a build whose
// agents all stopped owing nothing tells nobody.
func TestMergeQueuePassTellsAHolderLoss(t *testing.T) {
	ctx := context.Background()
	c, b := mqChore(t, "git@github.com:netbja/agent-bus-monitor.git")
	rdb, err := bustest.Connect("")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { rdb.Close() })
	snap := func(name, key, tier string) {
		t.Helper()
		raw := `{"state":"working","ts":1700000000000,"pane":"` + key + `/t-` + name + `","pid":42,"pid_start":5,"ident_ts":1700000000000,"tier":"` + tier + `"}`
		if err := rdb.HSet(ctx, bus.AgentsKey(b.Project()), name, raw).Err(); err != nil {
			t.Fatal(err)
		}
	}
	snap("docs", lostK1, "pop")
	snap("master", lostK1, "boot")
	snap("architect", lostK2, "pop") // stopped, owes nothing: its build's loss wakes nobody
	snap("security", "v0.32.0.abcdef0123", "pop")
	// Their losable work read: none (unread, each would be lost on it).
	if err := b.FencedPutLosable(ctx, "mq", map[string]bus.Losable{"docs": {}, "master": {}, "architect": {}, "security": {}}); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Request(ctx, "t9", "master", "security", "", "x", time.Hour); err != nil { // requested: open, told; no master in it
		t.Fatal(err)
	}
	if _, err := b.Request(ctx, "t1", "master", "docs", "", "x", time.Hour); err != nil {
		t.Fatal(err)
	}
	if err := b.AcceptRequest(ctx, "t1", "docs"); err != nil {
		t.Fatal(err)
	}
	c.holderNow = func() (health.HolderEvidence, error) {
		return health.HolderEvidence{Known: true, Builds: []health.HolderBuild{{Key: lostK1, Raw: "v0.33.0"}, {Key: lostK2, Raw: "v0.34.0"},
			{Key: "v0.35.0.abcdef0123", Raw: "v0.35.0", Current: true, Answers: true, Since: time.Minute, Started: time.Now()}}}, nil
	}
	c.alive = func(bus.AgentSnapshot) bool { return false }
	roles, _ := filepath.Abs("../../roles.toml")
	c.getenv = func(k string) string {
		if k == "ROLES_TOML" {
			return roles
		}
		return ""
	}
	c.liveTerms = func(context.Context) map[string]bool { return nil } // the terminals unread: nothing told on a guess
	if err := c.pass(ctx, "mq"); err != nil {
		t.Fatal(err)
	}
	if marks, _ := b.QuotaMarks(ctx); marks[bus.HolderLostMark(lostK1)] != "" {
		t.Fatalf("told with the terminals unread: %v", marks)
	}
	c.liveTerms = func(context.Context) map[string]bool { return map[string]bool{} }
	for range 2 {
		if err := c.pass(ctx, "mq"); err != nil {
			t.Fatal(err)
		}
	}
	ms, err := rdb.XRange(ctx, bus.StreamKey(b.Project(), "cmd"), "-", "+").Result()
	if err != nil {
		t.Fatal(err)
	}
	var told []string
	for _, m := range ms {
		if s, _ := m.Values["command"].(string); m.Values["from"] == "dispatch" && m.Values["target"] == "master" && strings.HasPrefix(s, "Holder build") {
			told = append(told, s)
		}
	}
	if len(told) != 2 || told[0] != "Holder build v0.32.0.abcdef0123 gone (unplanned). Agents:\n- security (lost): t9 (requested): open. Bring security back: agentbus --project "+b.Project()+" pop security" {
		t.Fatalf("told %q", told)
	}
	if !strings.HasPrefix(told[1], "Holder build v0.33.0 gone (unplanned). Agents:\n- docs (lost): t1 (blocked): blocked, owner lost. Bring docs back: agentbus --project "+b.Project()+" pop docs\n- master (lost): nothing owed; required: ") {
		t.Fatalf("told %q", told)
	}
	marks, _ := b.QuotaMarks(ctx)
	ep := lostK1 + "@gone:1700000000000"
	if marks[bus.HolderLostMark(lostK1)] != ep || marks[bus.HolderLostPersonMark(lostK1)] != ep ||
		marks[bus.HolderLostAgentMark(lostK1, "docs", 1700000000000)] != ep || marks[bus.HolderLostAgentMark(lostK1, "master", 1700000000000)] != ep {
		t.Fatalf("marks %v", marks)
	}
	if _, on := marks[bus.HolderLostPersonMark("v0.32.0.abcdef0123")]; on {
		t.Fatalf("the person told of a loss without master: %v", marks)
	}
	if _, on := marks[bus.HolderLostMark(lostK2)]; on {
		t.Fatalf("a stopped-only loss told: %v", marks)
	}
	ns, _ := rdb.XRange(ctx, bus.StreamKey(b.Project(), "notify"), "-", "+").Result()
	person := 0
	for _, m := range ns {
		if s, _ := m.Values["message"].(string); m.Values["for"] == bus.ForPerson && s == "holder build v0.33.0 lost with master in it; master is told when it returns." {
			person++
		}
	}
	if person != 1 {
		t.Fatalf("the person told %d times: %v", person, ns)
	}
}

// Gone, answering again, gone again: the second loss is another episode,
// told too (reviewer-codex, foureyes on 4c-2); the marks of the first,
// whose agents came back as other incarnations, are dropped.
func TestMergeQueuePassTellsASecondLossOfTheSameBuild(t *testing.T) {
	ctx := context.Background()
	c, b := mqChore(t, "git@github.com:netbja/agent-bus-monitor.git")
	rdb, err := bustest.Connect("")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { rdb.Close() })
	snap := func(ident string) {
		t.Helper()
		raw := `{"state":"working","ts":` + ident + `,"pane":"` + lostK1 + `/t-docs","pid":42,"pid_start":5,"ident_ts":` + ident + `,"tier":"pop"}`
		if err := rdb.HSet(ctx, bus.AgentsKey(b.Project()), "docs", raw).Err(); err != nil {
			t.Fatal(err)
		}
	}
	if err := b.FencedPutLosable(ctx, "mq", map[string]bus.Losable{"docs": {}}); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Request(ctx, "t1", "master", "docs", "", "x", time.Hour); err != nil {
		t.Fatal(err)
	}
	roles, _ := filepath.Abs("../../roles.toml")
	c.getenv = func(k string) string {
		if k == "ROLES_TOML" {
			return roles
		}
		return ""
	}
	gone := func() (health.HolderEvidence, error) {
		return health.HolderEvidence{Known: true, Builds: []health.HolderBuild{{Key: lostK1, Raw: "v0.33.0"},
			{Key: lostK2, Raw: "v0.34.0", Current: true, Answers: true, Since: time.Minute, Started: time.Now()}}}, nil
	}
	answering := func() (health.HolderEvidence, error) {
		return health.HolderEvidence{Known: true, Builds: []health.HolderBuild{{Key: lostK1, Raw: "v0.33.0", Current: true, Answers: true, Since: time.Minute, Started: time.Now()}}}, nil
	}
	alive := false
	c.alive = func(bus.AgentSnapshot) bool { return alive }
	c.liveTerms = func(context.Context) map[string]bool { return map[string]bool{"docs": alive} }
	told := func() int {
		t.Helper()
		ms, err := rdb.XRange(ctx, bus.StreamKey(b.Project(), "cmd"), "-", "+").Result()
		if err != nil {
			t.Fatal(err)
		}
		n := 0
		for _, m := range ms {
			if s, _ := m.Values["command"].(string); m.Values["from"] == "dispatch" && strings.HasPrefix(s, "Holder build v0.33.0 gone") {
				n++
			}
		}
		return n
	}
	snap("1700000000000")
	c.holderNow = gone
	if err := c.pass(ctx, "mq"); err != nil {
		t.Fatal(err)
	}
	if n := told(); n != 1 {
		t.Fatalf("first loss told %d times", n)
	}
	// It comes back: proved again in a new terminal of the same build.
	snap("1700000500000")
	alive, c.holderNow = true, answering
	if err := c.pass(ctx, "mq"); err != nil {
		t.Fatal(err)
	}
	marks, _ := b.QuotaMarks(ctx)
	if _, on := marks[bus.HolderLostAgentMark(lostK1, "docs", 1700000000000)]; on {
		t.Fatalf("the first incarnation's mark kept: %v", marks)
	}
	if n := told(); n != 1 {
		t.Fatalf("told while it answers: %d", n)
	}
	// Gone again.
	alive, c.holderNow = false, gone
	if err := c.pass(ctx, "mq"); err != nil {
		t.Fatal(err)
	}
	if n := told(); n != 2 {
		t.Fatalf("the second loss told %d times in all, want 2", n)
	}
	marks, _ = b.QuotaMarks(ctx)
	if marks[bus.HolderLostMark(lostK1)] != lostK1+"@gone:1700000500000" || marks[bus.HolderLostAgentMark(lostK1, "docs", 1700000500000)] == "" {
		t.Fatalf("marks %v", marks)
	}
	// Forgotten, its build still in the evidence (its binary copy): the
	// build's mark kept, the agent's dropped.
	if err := rdb.HDel(ctx, bus.AgentsKey(b.Project()), "docs").Err(); err != nil {
		t.Fatal(err)
	}
	if err := rdb.HSet(ctx, bus.QuotaKey(b.Project()), bus.HolderLostPersonMark(lostK1), "x").Err(); err != nil {
		t.Fatal(err)
	}
	c.holderNow = func() (health.HolderEvidence, error) {
		return health.HolderEvidence{Known: true, Builds: []health.HolderBuild{{Key: lostK1, Raw: "v0.33.0", Binary: true},
			{Key: lostK2, Raw: "v0.34.0", Current: true, Answers: true, Since: time.Minute, Started: time.Now()}}}, nil
	}
	if err := c.pass(ctx, "mq"); err != nil {
		t.Fatal(err)
	}
	marks, _ = b.QuotaMarks(ctx)
	if _, on := marks[bus.HolderLostAgentMark(lostK1, "docs", 1700000500000)]; on || marks[bus.HolderLostMark(lostK1)] == "" || marks[bus.HolderLostPersonMark(lostK1)] == "" {
		t.Fatalf("with the build still there: %v", marks)
	}
	// Its build gone from everything: the build's and the person's dropped.
	c.holderNow = func() (health.HolderEvidence, error) {
		return health.HolderEvidence{Known: true, Builds: []health.HolderBuild{{Key: lostK2, Raw: "v0.34.0", Current: true, Answers: true, Since: time.Minute, Started: time.Now()}}}, nil
	}
	if err := c.pass(ctx, "mq"); err != nil {
		t.Fatal(err)
	}
	marks, _ = b.QuotaMarks(ctx)
	for f := range marks {
		if strings.HasPrefix(f, "holderlost") {
			t.Fatalf("a mark of a build no longer anywhere: %v", marks)
		}
	}
}
