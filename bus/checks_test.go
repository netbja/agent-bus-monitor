package bus

import (
	"context"
	"testing"
	"time"
)

// claude-bp §1.1: {p}:checks holds each agent's last check-gate run. The
// write compares the stored tries (a gate that lost a race writes nothing);
// at is the broker's TIME; episode_at is the broker's TIME when the writer
// starts an episode (0), and kept otherwise.
func TestCheckRecord(t *testing.T) {
	b := dialTest(t)
	ctx := context.Background()
	if _, ok, err := b.Check(ctx, "coder"); ok || err != nil {
		t.Fatalf("no record yet: ok %v err %v", ok, err)
	}
	before := time.Now().Add(-time.Minute).UnixMilli()
	head := "0123456789abcdef0123456789abcdef01234567"
	rec := CheckRecord{Head: head, Tree: "t1", Clean: true, Result: CheckFail, Tries: 1, BaseTip: "1111111111111111111111111111111111111111", Step: "go vet ./..."}
	if ok, err := b.PutCheck(ctx, "coder", NoCheckRecord, rec); !ok || err != nil {
		t.Fatalf("first write: ok %v err %v", ok, err)
	}
	got, ok, err := b.Check(ctx, "coder")
	if !ok || err != nil || got.Head != head || got.Tree != "t1" || !got.Clean || got.Result != CheckFail || got.Tries != 1 || got.Step != "go vet ./..." || got.BaseTip != rec.BaseTip {
		t.Fatalf("read back %+v ok %v err %v", got, ok, err)
	}
	if got.At < before || got.EpisodeAt < before || got.At > time.Now().Add(time.Minute).UnixMilli() {
		t.Fatalf("at %d, episode_at %d: not the broker's time", got.At, got.EpisodeAt)
	}
	episode := got.EpisodeAt
	if ok, err := b.PutCheck(ctx, "coder", NoCheckRecord, rec); ok || err != nil {
		t.Fatalf("a write expecting no record over one: ok %v err %v", ok, err)
	}
	if ok, err := b.PutCheck(ctx, "coder", 5, rec); ok || err != nil {
		t.Fatalf("a write expecting 5 tries over 1: ok %v err %v", ok, err)
	}
	next := got
	next.Tries, next.Result = 2, CheckFail
	if ok, err := b.PutCheck(ctx, "coder", 1, next); !ok || err != nil {
		t.Fatalf("a write expecting the stored tries: ok %v err %v", ok, err)
	}
	if got, _, _ = b.Check(ctx, "coder"); got.Tries != 2 || got.EpisodeAt != episode {
		t.Fatalf("second write: tries %d (want 2), episode_at %d (want kept %d)", got.Tries, got.EpisodeAt, episode)
	}
	if other, ok, _ := b.Check(ctx, "coder2"); ok {
		t.Fatalf("another agent's record: %+v", other)
	}
}

// claude-bp §1.1: a turn start begins a new episode: tries 0, episode_at
// now, the last result kept (request done still reads the last run).
func TestCheckEpisodeStart(t *testing.T) {
	b := dialTest(t)
	ctx := context.Background()
	if err := b.StartCheckEpisode(ctx, "coder"); err != nil {
		t.Fatalf("no record: %v", err)
	}
	if _, ok, _ := b.Check(ctx, "coder"); ok {
		t.Fatalf("a turn start with no record wrote one")
	}
	rec := CheckRecord{Head: "0123456789abcdef0123456789abcdef01234567", Tree: "t", Result: CheckPass, Tries: 2, EpisodeAt: 1000}
	if ok, err := b.PutCheck(ctx, "coder", NoCheckRecord, rec); !ok || err != nil {
		t.Fatal(ok, err)
	}
	if err := b.StartCheckEpisode(ctx, "coder"); err != nil {
		t.Fatal(err)
	}
	got, _, _ := b.Check(ctx, "coder")
	if got.Tries != 0 || got.EpisodeAt <= 1000 || got.Result != CheckPass || got.Head != rec.Head {
		t.Fatalf("after a turn start: %+v", got)
	}
}

// Checks is every agent's record (agentbus doctor hooks); a corrupt one is
// an error, never left out.
func TestChecksAll(t *testing.T) {
	b := dialTest(t)
	ctx := context.Background()
	if m, err := b.Checks(ctx); err != nil || len(m) != 0 {
		t.Fatalf("none yet: %v %v", m, err)
	}
	for _, a := range []string{"coder", "coder2"} {
		if ok, err := b.PutCheck(ctx, a, NoCheckRecord, CheckRecord{Head: a, Result: CheckPass}); !ok || err != nil {
			t.Fatal(ok, err)
		}
	}
	m, err := b.Checks(ctx)
	if err != nil || len(m) != 2 || m["coder"].Head != "coder" || m["coder2"].Head != "coder2" || m["coder2"].Result != CheckPass {
		t.Fatalf("%+v %v", m, err)
	}
	if err := b.r.HSet(ctx, ChecksKey(b.project), "docs", "{").Err(); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Checks(ctx); err == nil {
		t.Fatal("a corrupt record left out")
	}
}
