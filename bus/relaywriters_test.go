package bus

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"
)

// reviewer-acl-user §3, PR 3b: a process connected as rev:<p>:<role> writes
// its own keys (status, the turn flip, the session proof, hand-off,
// check-back, background, background tasks, helpers, usage, resume)
// through its outbox; every writer takes that path itself, so no caller
// (the CLI, a hook, the peer runner) is left with a NOPERM direct write.

// reviewerBus is b's project as the broker's real reviewer user
// rev:<p>:<role>, with ReviewerACLRules: what it may write is only its
// outbox, so a direct write by a writer would fail NOPERM.
func reviewerBus(t *testing.T, b *Bus, role string) *Bus {
	t.Helper()
	ctx := context.Background()
	name := ReviewerUser(b.project, role)
	args := []any{"ACL", "SETUSER", name, "reset", "on", "nopass"}
	for _, r := range strings.Fields(strings.Join(ReviewerACLRules(b.project, role), " ")) {
		args = append(args, r)
	}
	if err := b.r.Do(ctx, args...).Err(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { b.r.Do(context.Background(), "ACL", "DELUSER", name) })
	rb, err := Open(aclClientAsUser(t, name), b.project)
	if err != nil {
		t.Fatal(err)
	}
	if r, ok := rb.RelayedRole(); !ok || r != role {
		t.Fatalf("RelayedRole = %q, %v", r, ok)
	}
	return rb
}

// relayRunning relays role's outbox until the test ends, as the dispatch
// service's chore does (relayHost stands for its host).
func relayRunning(t *testing.T, b *Bus, role string) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for ctx.Err() == nil {
			es, _, err := b.OutboxAfter(ctx, role, "0-0", 1000)
			if err == nil {
				for _, e := range es {
					if _, done, _ := b.RelayResultOf(ctx, role, e.ID); !done {
						_, _ = b.Relay(ctx, "tok", e, relayHost)
					}
				}
			}
			select {
			case <-ctx.Done():
			case <-time.After(20 * time.Millisecond):
			}
		}
	}()
	t.Cleanup(func() { cancel(); wg.Wait() })
}

func outboxLen(t *testing.T, b *Bus, role string) int64 {
	t.Helper()
	n, err := b.r.XLen(context.Background(), OutboxKey(b.project, role)).Result()
	if err != nil {
		t.Fatal(err)
	}
	return n
}

func TestRelayedWriters(t *testing.T) {
	b, _ := relayWorld(t)
	ctx := context.Background()
	rb := reviewerBus(t, b, relayOwner)
	relayRunning(t, b, relayOwner)
	own := AgentIdent{PID: 4242, PIDStart: 99, BootID: "boot-1", Client: "codex", Pane: "t-payload"}

	// status: verified on the dispatcher's host, the pane its terminal's.
	if _, err := rb.Status(ctx, relayOwner, "working", "reviewing s1", own); err != nil {
		t.Fatalf("Status: %v", err)
	}
	if s := snapshotOf(t, b, relayOwner); s == nil || s.State != "working" || s.Message != "reviewing s1" || s.PID != 4242 || s.Pane != "t-own" {
		t.Fatalf("status snapshot %+v", s)
	}
	// The turn flip, from the stored verified process.
	if err := rb.TurnState(ctx, relayOwner, "idle", own); err != nil {
		t.Fatalf("TurnState: %v", err)
	}
	if s := snapshotOf(t, b, relayOwner); s.State != "idle" || s.Auto != AutoTurn {
		t.Fatalf("flip %+v", s)
	}
	// The session proof, then the hand-off it allows.
	sess := "0199d2b4-1c2e-7a00-9a1b-0123456789ab"
	if err := rb.ProveSession(ctx, relayOwner, 4242, 99, sess, 100); err != nil {
		t.Fatalf("ProveSession: %v", err)
	}
	if s := snapshotOf(t, b, relayOwner); s.IdentSession != sess {
		t.Fatalf("proof %+v", s)
	}
	report, err := b.ReportActions(ctx, relayOwner, ReportNote, "handing off", nil, "", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	own.Session = sess
	h, err := rb.DeclareHandoff(ctx, relayOwner, report, own)
	if err != nil {
		t.Fatalf("DeclareHandoff: %v", err)
	}
	hs, _ := b.Handoffs(ctx)
	if stored := hs[relayOwner]; h.Report != report || h.At == 0 || h != stored {
		t.Fatalf("hand-off %+v, stored %+v", h, stored)
	}
	// check-back: the record as stored, its count kept.
	c, err := rb.SetCheckback(ctx, relayOwner, 30*time.Minute, "  review s1  ")
	if err != nil || c.What != "review s1" || c.Count != 1 || c.Agent != relayOwner || c.DueMs-c.SetID != (30*time.Minute).Milliseconds() {
		t.Fatalf("SetCheckback = %+v, %v", c, err)
	}
	if c, err = rb.SetCheckback(ctx, relayOwner, time.Hour, "Review s1"); err != nil || c.Count != 2 {
		t.Fatalf("again = %+v, %v", c, err)
	}
	if ok, err := rb.ClearCheckback(ctx, relayOwner); !ok || err != nil {
		t.Fatalf("ClearCheckback = %v, %v", ok, err)
	}
	if ok, err := rb.ClearCheckback(ctx, relayOwner); ok || err != nil {
		t.Fatalf("ClearCheckback of none = %v, %v", ok, err)
	}
	if cs, _ := b.Checkbacks(ctx); len(cs) != 0 {
		t.Fatalf("check-backs %+v", cs)
	}
	// background, as the owner whatever by says.
	if err := rb.SetBackground(ctx, relayOwner, "go test ./...", "master", 10*time.Minute); err != nil {
		t.Fatalf("SetBackground: %v", err)
	}
	if bg, _ := b.Backgrounds(ctx, []string{relayOwner}); bg[relayOwner].Text != "go test ./..." || bg[relayOwner].By != relayOwner {
		t.Fatalf("background %+v", bg)
	}
	if err := rb.ClearBackground(ctx, relayOwner); err != nil {
		t.Fatalf("ClearBackground: %v", err)
	}
	if bg, _ := b.Backgrounds(ctx, []string{relayOwner}); len(bg) != 0 {
		t.Fatalf("background left %+v", bg)
	}
	// background tasks.
	task := BgTask{IDHash: strings.Repeat("a", 16), Type: "shell", Status: "running"}
	if err := rb.WriteBgTasks(ctx, relayOwner, "Stop", 4242, []BgTask{task}, nil); err != nil {
		t.Fatalf("WriteBgTasks: %v", err)
	}
	if got, ok, _ := b.BgTasks(ctx, relayOwner); !ok || got.PID != 4242 || len(got.Tasks) != 1 || got.Tasks[0].IDHash != task.IDHash {
		t.Fatalf("bg tasks %+v %v", got, ok)
	}
	if err := rb.DropBgTasks(ctx, relayOwner); err != nil {
		t.Fatalf("DropBgTasks: %v", err)
	}
	if _, ok, _ := b.BgTasks(ctx, relayOwner); ok {
		t.Fatal("bg tasks not dropped")
	}
	// helpers, usage, resume.
	if err := rb.WriteHelper(ctx, relayOwner, HelperRecord{State: HelperRefused, Error: "no pin"}); err != nil {
		t.Fatalf("WriteHelper: %v", err)
	}
	if hs, _ := b.Helpers(ctx); hs[relayOwner].State != HelperRefused || hs[relayOwner].At == 0 {
		t.Fatalf("helpers %+v", hs)
	}
	if err := rb.SetUsage(ctx, relayOwner, UsageSnapshot{Model: "gpt-5", TS: 1}); err != nil {
		t.Fatalf("SetUsage: %v", err)
	}
	if v, _ := b.r.HGet(ctx, UsageKey(b.project), relayOwner).Result(); !strings.Contains(v, "gpt-5") {
		t.Fatalf("usage %q", v)
	}
	if err := rb.RecordResume(ctx, relayOwner, []ProcID{{77, 1}, {4242, 99}}, "max", sess); err != nil {
		t.Fatalf("RecordResume: %v", err)
	}
	if r, err := b.ResumeOf(ctx, relayOwner); err != nil || r == nil || r.Session != sess || r.Profile != "max" {
		t.Fatalf("resume %+v %v", r, err)
	}
}

// Refused by the relay: an error carrying its reason, nothing written.
func TestRelayedWriterRefused(t *testing.T) {
	b, _ := relayWorld(t)
	ctx := context.Background()
	rb := reviewerBus(t, b, relayOwner)
	relayRunning(t, b, relayOwner)
	putSnap(t, b, "master", AgentSnapshot{State: "working", PID: 5000, PIDStart: 7, BootID: "boot-1"})
	_, err := rb.Status(ctx, relayOwner, "working", "x", AgentIdent{PID: 5000, PIDStart: 7, BootID: "boot-1"})
	var refused RelayRefusedError
	if !errors.As(err, &refused) || !strings.Contains(err.Error(), "master's process") {
		t.Fatalf("Status = %v", err)
	}
	if snapshotOf(t, b, relayOwner) != nil {
		t.Error("a refused status wrote the snapshot")
	}
	if err := rb.TurnState(ctx, relayOwner, "working", AgentIdent{PID: 4242, PIDStart: 99}); !errors.As(err, &refused) {
		t.Fatalf("TurnState with no snapshot = %v", err)
	}
}

// Another agent's name, or the anonymous reviewer: refused before any write.
func TestRelayedWriterOnlyItsOwn(t *testing.T) {
	b, _ := relayWorld(t)
	ctx := context.Background()
	rb := reviewerBus(t, b, relayOwner)
	who := AgentIdent{PID: 4242, PIDStart: 99, Session: "0199d2b4-1c2e-7a00-9a1b-0123456789ab"}
	calls := map[string]error{}
	_, calls["status"] = rb.Status(ctx, "master", "idle", "x", who)
	calls["turn"] = rb.TurnState(ctx, "master", "idle", who)
	calls["prove"] = rb.ProveSession(ctx, "master", 4242, 99, who.Session, 1)
	_, calls["handoff"] = rb.DeclareHandoff(ctx, "master", "1-1", who)
	_, calls["checkback"] = rb.SetCheckback(ctx, "master", time.Hour, "x")
	_, calls["checkback clear"] = rb.ClearCheckback(ctx, "master")
	calls["background"] = rb.SetBackground(ctx, "master", "x", "master", time.Hour)
	calls["background clear"] = rb.ClearBackground(ctx, "master")
	calls["bgtasks"] = rb.WriteBgTasks(ctx, "master", "Stop", 1, nil, nil)
	calls["bgtasks drop"] = rb.DropBgTasks(ctx, "master")
	calls["helpers"] = rb.WriteHelper(ctx, "master", HelperRecord{State: HelperRefused, Error: "x"})
	calls["usage"] = rb.SetUsage(ctx, "master", UsageSnapshot{})
	calls["resume"] = rb.RecordResume(ctx, "master", []ProcID{{1, 1}}, "", who.Session)
	for what, err := range calls {
		if err == nil || !strings.Contains(err.Error(), "writes as "+relayOwner) {
			t.Errorf("%s as master: %v", what, err)
		}
	}
	if n := outboxLen(t, b, relayOwner); n != 0 {
		t.Errorf("%d outbox entries written", n)
	}
	anon := reviewerBus(t, b, ReviewerAnonymous)
	if _, err := anon.Status(ctx, relayOwner, "idle", "x", AgentIdent{}); err == nil || !strings.Contains(err.Error(), "writes nothing") {
		t.Errorf("anonymous: %v", err)
	}
	if n := outboxLen(t, b, ReviewerAnonymous); n != 0 {
		t.Errorf("anonymous: %d outbox entries", n)
	}
}

// No answer in time: ErrRelayQueued, never success; the entry stays and the
// relay applies it later. An unreadable answer is not known to be applied.
func TestRelayedWriterQueued(t *testing.T) {
	b, _ := relayWorld(t)
	ctx := context.Background()
	rb := reviewerBus(t, b, relayOwner)
	defer func(w time.Duration) { RelayWait = w }(RelayWait)
	RelayWait = 150 * time.Millisecond
	err := rb.SetUsage(ctx, relayOwner, UsageSnapshot{Model: "m"})
	if !errors.Is(err, ErrRelayQueued) || !strings.Contains(err.Error(), "queued, not applied yet") {
		t.Fatalf("SetUsage = %v", err)
	}
	if n := outboxLen(t, b, relayOwner); n != 1 {
		t.Fatalf("outbox %d", n)
	}
	relayRunning(t, b, relayOwner)
	deadline := time.Now().Add(5 * time.Second)
	for {
		if v, _ := b.r.HGet(ctx, UsageKey(b.project), relayOwner).Result(); v != "" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the queued entry was never applied")
		}
		time.Sleep(20 * time.Millisecond)
	}
	cctx, cancel := context.WithCancel(ctx)
	cancel()
	if err := rb.SetUsage(cctx, relayOwner, UsageSnapshot{}); err == nil || errors.Is(err, ErrRelayQueued) {
		t.Fatalf("a cancelled wait = %v", err)
	}
}
