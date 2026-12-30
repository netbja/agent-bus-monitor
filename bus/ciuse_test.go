package bus

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
)

// code-intel-finish G3: each relay call is counted at its end into the day's
// hash {p}:ciuse:<day>: <agent>|<tool>|<outcome> +1, <agent>|<tool>|ms the
// summed latency, <agent>|<tool>|lat:<bucket> +1.
func TestCountCodeIntel(t *testing.T) {
	b := dialTest(t)
	ctx := context.Background()
	at := time.Date(2026, 12, 21, 23, 59, 0, 0, time.UTC)
	key := CIUseKey(b.Project(), "2026-12-21")
	t.Cleanup(func() { b.r.Del(context.Background(), key) })
	for _, c := range []CIUseCall{
		{Agent: "coder", Tool: "definition", Outcome: CIUseAnswered, Elapsed: 40 * time.Millisecond},
		{Agent: "coder", Tool: "definition", Outcome: CIUseAnswered, Elapsed: 300 * time.Millisecond},
		{Agent: "coder", Tool: "definition", Outcome: CIUseNoSymbol, Elapsed: 1500 * time.Millisecond},
		{Agent: "coder", Tool: "references", Outcome: "refused:memory", Elapsed: 3 * time.Second},
	} {
		if err := b.CountCodeIntel(ctx, at, c); err != nil {
			t.Fatal(err)
		}
	}
	got, err := b.r.HGetAll(ctx, key).Result()
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"coder|definition|answered": "2", "coder|definition|no-symbol": "1", "coder|definition|ms": "1840",
		"coder|definition|lat:100": "1", "coder|definition|lat:500": "1", "coder|definition|lat:2000": "1",
		"coder|references|refused:memory": "1", "coder|references|ms": "3000", "coder|references|lat:inf": "1",
	}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("fields\n got %v\nwant %v", got, want)
	}
	// The day is the call's UTC date: a minute later is the next key.
	if err := b.CountCodeIntel(ctx, at.Add(2*time.Minute), CIUseCall{Agent: "coder", Tool: "symbols", Outcome: CIUseAnswered}); err != nil {
		t.Fatal(err)
	}
	next := CIUseKey(b.Project(), "2026-12-22")
	t.Cleanup(func() { b.r.Del(context.Background(), next) })
	if n, _ := b.r.HLen(ctx, next).Result(); n != 3 {
		t.Errorf("the next day's key has %d fields, want 3", n)
	}
}

// Retention by Redis: the first increment of a day sets 45 days, and a
// later one never moves it (EXPIRE NX), so nothing needs to prune.
func TestCountCodeIntelExpiry(t *testing.T) {
	b := dialTest(t)
	ctx := context.Background()
	at := time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)
	key := CIUseKey(b.Project(), CIUseDay(at))
	t.Cleanup(func() { b.r.Del(context.Background(), key) })
	call := CIUseCall{Agent: "coder", Tool: "symbols", Outcome: CIUseAnswered}
	if err := b.CountCodeIntel(ctx, at, call); err != nil {
		t.Fatal(err)
	}
	if ttl, _ := b.r.TTL(ctx, key).Result(); ttl <= 44*24*time.Hour || ttl > CIUseKeep {
		t.Fatalf("ttl %v, want about %v", ttl, CIUseKeep)
	}
	b.r.Expire(ctx, key, time.Hour)
	if err := b.CountCodeIntel(ctx, at, call); err != nil {
		t.Fatal(err)
	}
	if ttl, _ := b.r.TTL(ctx, key).Result(); ttl > time.Hour {
		t.Errorf("a later increment moved the expiry: %v", ttl)
	}
}

// A day key holds at most CIUseFieldCap fields: past it, a call whose
// fields are not all there yet is counted as one under "other", in the same
// script as the check. Existing fields still count.
func TestCountCodeIntelCap(t *testing.T) {
	b := dialTest(t)
	ctx := context.Background()
	at := time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC)
	key := CIUseKey(b.Project(), CIUseDay(at))
	t.Cleanup(func() { b.r.Del(context.Background(), key) })
	known := CIUseCall{Agent: "coder", Tool: "symbols", Outcome: CIUseAnswered, Elapsed: time.Millisecond}
	if err := b.CountCodeIntel(ctx, at, known); err != nil {
		t.Fatal(err)
	}
	fill := map[string]any{}
	for i := 0; i < CIUseFieldCap-4; i++ {
		fill[fmt.Sprintf("filler|%d|answered", i)] = 1
	}
	b.r.HSet(ctx, key, fill)
	// 2 000 - 1 fields: one more new call would need 3.
	if err := b.CountCodeIntel(ctx, at, CIUseCall{Agent: "foureyes", Tool: "references", Outcome: CIUseAnswered}); err != nil {
		t.Fatal(err)
	}
	if v, _ := b.r.HGet(ctx, key, CIUseOther).Result(); v != "1" {
		t.Errorf("other = %q, want 1", v)
	}
	if ok, _ := b.r.HExists(ctx, key, "foureyes|references|answered").Result(); ok {
		t.Error("a new field past the cap")
	}
	if err := b.CountCodeIntel(ctx, at, known); err != nil {
		t.Fatal(err)
	}
	if v, _ := b.r.HGet(ctx, key, "coder|symbols|answered").Result(); v != "2" {
		t.Errorf("a known call past the cap: %q, want 2", v)
	}
	if n, _ := b.r.HLen(ctx, key).Result(); n > CIUseFieldCap+1 {
		t.Errorf("%d fields", n)
	}
}

// Each name in a field is checked: no separator, no free text from the
// agent's client, so the fields stay a closed set.
func TestCountCodeIntelRefusesNames(t *testing.T) {
	b := dialTest(t)
	ctx := context.Background()
	at := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	t.Cleanup(func() { b.r.Del(context.Background(), CIUseKey(b.Project(), CIUseDay(at))) })
	for name, c := range map[string]CIUseCall{
		"agent":         {Agent: "Coder|x", Tool: "symbols", Outcome: CIUseAnswered},
		"tool":          {Agent: "coder", Tool: "sym|bols", Outcome: CIUseAnswered},
		"tool upper":    {Agent: "coder", Tool: "Symbols", Outcome: CIUseAnswered},
		"outcome":       {Agent: "coder", Tool: "symbols", Outcome: "maybe"},
		"refused free":  {Agent: "coder", Tool: "symbols", Outcome: "refused:no such file /x"},
		"refused empty": {Agent: "coder", Tool: "symbols", Outcome: "refused:"},
		"elapsed":       {Agent: "coder", Tool: "symbols", Outcome: CIUseAnswered, Elapsed: -time.Second},
	} {
		if err := b.CountCodeIntel(ctx, at, c); err == nil {
			t.Errorf("%s: counted %+v", name, c)
		}
	}
	if n, _ := b.r.Exists(ctx, CIUseKey(b.Project(), CIUseDay(at))).Result(); n != 0 {
		t.Error("a refused call was written")
	}
}

// The reader asks the days it wants by date, no SCAN, and sums them per
// agent and tool, with p50 and p95 read from the buckets.
func TestCodeIntelUsage(t *testing.T) {
	b := dialTest(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	for d := 0; d < 3; d++ {
		k := CIUseKey(b.Project(), CIUseDay(now.AddDate(0, 0, -d)))
		t.Cleanup(func() { b.r.Del(context.Background(), k) })
	}
	count := func(at time.Time, agent, tool, outcome string, ms int) {
		t.Helper()
		if err := b.CountCodeIntel(ctx, at, CIUseCall{Agent: agent, Tool: tool, Outcome: outcome, Elapsed: time.Duration(ms) * time.Millisecond}); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < 8; i++ {
		count(now, "coder", "definition", CIUseAnswered, 50)
	}
	count(now.AddDate(0, 0, -1), "coder", "definition", CIUseNoSymbol, 300)
	count(now.AddDate(0, 0, -1), "coder", "definition", "refused:backend", 3000)
	count(now.AddDate(0, 0, -2), "coder", "definition", CIUseAnswered, 50) // outside 2 days
	u, err := b.CodeIntelUsage(ctx, now, 2)
	if err != nil {
		t.Fatal(err)
	}
	rows := u.Rows
	if len(rows) != 1 || u.Other != 0 {
		t.Fatalf("rows %+v", rows)
	}
	r := rows[0]
	if r.Agent != "coder" || r.Tool != "definition" || r.Calls != 10 || r.Outcomes[CIUseAnswered] != 8 ||
		r.Outcomes[CIUseNoSymbol] != 1 || r.Outcomes["refused:backend"] != 1 || r.MS != 400+300+3000 {
		t.Errorf("row %+v", r)
	}
	if r.P50 != "<100ms" || r.P95 != "≥2s" {
		t.Errorf("p50 %q p95 %q", r.P50, r.P95)
	}
	b.r.HIncrBy(ctx, CIUseKey(b.Project(), CIUseDay(now)), CIUseOther, 4)
	if u, err := b.CodeIntelUsage(ctx, now, 2); err != nil || u.Other != 4 || len(u.Rows) != 1 {
		t.Errorf("other: %+v %v", u, err)
	}
	// The rank's own bucket: 5 of 10 under 100 ms puts the median there.
	if got := ciusePercentile(map[string]int64{"lat:100": 5, "lat:500": 5}, 0.50); got != "<100ms" {
		t.Errorf("p50 at the boundary: %q", got)
	}
	if got := ciusePercentile(map[string]int64{"lat:100": 19, "lat:inf": 1}, 0.95); got != "<100ms" {
		t.Errorf("p95 at the boundary: %q", got)
	}
	if got := ciusePercentile(map[string]int64{}, 0.50); got != "" {
		t.Errorf("no calls: %q", got)
	}
	if _, err := b.CodeIntelUsage(ctx, now, 0); err == nil {
		t.Error("0 days read")
	}
	if _, err := b.CodeIntelUsage(ctx, now, CIUseDays+1); err == nil {
		t.Error("more days than are kept")
	}
}

// The key is a runtime kind, written by agents (the relay runs as the
// agent's ACL user): the agent user runs the increment; the observer's
// cannot.
func TestCIUseKeyKindAndACL(t *testing.T) {
	if c, kind := ClassOf("demo", CIUseKey("demo", "2026-12-21")); c != KeyRuntime || kind != "ciuse:*" {
		t.Fatalf("%v %q", c, kind)
	}
	// Only a real date, and only on a day kind; a name tail still classifies.
	for _, k := range []string{"demo:ciuse:2026-13-01", "demo:ciuse:2026-12-21:x", "demo:ciuse:20261221", "demo:wake:2026-12-21"} {
		if c, kind := ClassOf("demo", k); c != KeyUnknown {
			t.Errorf("%s: %v %q", k, c, kind)
		}
	}
	if c, kind := ClassOf("demo", "demo:wake:coder"); c != KeyRuntime || kind != "wake:*" {
		t.Errorf("a name tail: %v %q", c, kind)
	}
	b := dialTest(t)
	ctx := context.Background()
	p := b.Project()
	at := time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC)
	t.Cleanup(func() { b.r.Del(context.Background(), CIUseKey(p, CIUseDay(at))) })
	as := func(role string) *Bus {
		name := "aclciuse-" + role + "-" + p
		args := []any{"ACL", "SETUSER", name, "reset", "on", "nopass"}
		for _, r := range ACLRules(role) {
			args = append(args, r)
		}
		if err := b.r.Do(ctx, args...).Err(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { b.r.Do(context.Background(), "ACL", "DELUSER", name) })
		opt, err := redis.ParseURL(os.Getenv("AGENTBUS_TEST_REDIS_URL"))
		if err != nil {
			t.Fatal(err)
		}
		opt.Username, opt.Password = name, "x"
		c := redis.NewClient(opt)
		t.Cleanup(func() { c.Close() })
		x, err := Open(OnRedis(c), p)
		if err != nil {
			t.Fatal(err)
		}
		return x
	}
	call := CIUseCall{Agent: "coder", Tool: "symbols", Outcome: CIUseAnswered}
	if err := as(ACLAgent).CountCodeIntel(ctx, at, call); err != nil {
		t.Fatalf("an agent cannot count: %v", err)
	}
	if v, _ := b.r.HGet(ctx, CIUseKey(p, CIUseDay(at)), "coder|symbols|answered").Result(); v != "1" {
		t.Errorf("counted %q", v)
	}
	if err := as(ACLObserver).CountCodeIntel(ctx, at, call); err == nil || !strings.Contains(err.Error(), "NOPERM") {
		t.Errorf("the observer counted: %v", err)
	}
}

// A reviewer's bus writes nothing directly (relayedFor): it does not count,
// and says why, rather than send an outbox entry per call.
func TestCountCodeIntelRelayed(t *testing.T) {
	b := dialTest(t)
	opt := *b.r.Options()
	opt.Username = ReviewerUser(b.Project(), "foureyes")
	c := redis.NewClient(&opt)
	t.Cleanup(func() { c.Close() })
	x, err := Open(OnRedis(c), b.Project())
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := x.RelayedRole(); !ok {
		t.Fatal("not a reviewer's bus")
	}
	err = x.CountCodeIntel(context.Background(), time.Now(), CIUseCall{Agent: "foureyes", Tool: "symbols", Outcome: CIUseAnswered})
	if !errors.Is(err, ErrCIUseRelayed) {
		t.Fatalf("%v", err)
	}
}

// The days are UTC days, whatever now's location: stepping back from a
// local time across a DST change reads each UTC day once (foureyes r1 F2:
// 2026-03-30 01:30 in Paris read the 29th twice and dropped the 26th).
func TestCodeIntelUsageUTCDays(t *testing.T) {
	b := dialTest(t)
	ctx := context.Background()
	paris, err := time.LoadLocation("Europe/Paris")
	if err != nil {
		t.Skip("no tzdata:", err)
	}
	now := time.Date(2026, 3, 30, 1, 30, 0, 0, paris) // 2026-03-29 23:30 UTC
	// Each day its own power of two: a day read twice, or one dropped,
	// changes the sum.
	for i, day := range []string{"2026-03-26", "2026-03-27", "2026-03-28", "2026-03-29", "2026-03-30"} {
		k := CIUseKey(b.Project(), day)
		t.Cleanup(func() { b.r.Del(context.Background(), k) })
		b.r.HSet(ctx, k, "coder|symbols|answered", 1<<i)
	}
	u, err := b.CodeIntelUsage(ctx, now, 4)
	if err != nil {
		t.Fatal(err)
	}
	if u.To != "2026-03-29" || len(u.Rows) != 1 || u.Rows[0].Calls != 1+2+4+8 {
		t.Errorf("to %s rows %+v, want the 26th to the 29th once each (15)", u.To, u.Rows)
	}
}
