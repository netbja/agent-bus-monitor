package bus

import (
	"context"
	"testing"
	"time"
)

// {p}:tokens:q15 (usage overview PR1) is fenced and replaced whole; the
// script keeps only the 96 buckets ending with the current one, by Redis
// TIME, and stamps the meta with that window's start.
func TestTokenQuartersFencedAndWindowed(t *testing.T) {
	b := dialTest(t)
	ctx := context.Background()
	p := b.Project()
	t.Cleanup(func() { b.r.Del(ctx, DispatchKey(p), TokenQuartersKey(p)) })
	if ok, _ := b.AcquireDispatch(ctx, "tok", time.Minute); !ok {
		t.Fatal("lease")
	}
	tm, err := b.r.Time(ctx).Result()
	if err != nil {
		t.Fatal(err)
	}
	cur := tm.Unix() - tm.Unix()%900
	from := cur - 95*900
	rows := map[string]TokenRow{
		TokenQuarterKey(cur, "coder", "anthropic"):       {In: 1, Out: 2, N: 1},
		TokenQuarterKey(from, "master", "anthropic"):     {In: 3, N: 1},
		TokenQuarterKey(from-900, "master", "anthropic"): {In: 9, N: 1}, // the 97th bucket back: dropped
	}
	if err := b.FencedPutTokenQuarters(ctx, "other", rows, false); err != ErrNotHolder {
		t.Fatalf("without the lease: %v", err)
	}
	if n, _ := b.r.Exists(ctx, TokenQuartersKey(p)).Result(); n != 0 {
		t.Fatal("written without the lease")
	}
	if err := b.FencedPutTokenQuarters(ctx, "tok", rows, true); err != nil {
		t.Fatal(err)
	}
	got, meta, ok, err := b.TokenQuartersOf(ctx, p)
	if err != nil || !ok || len(got) != 2 {
		t.Fatalf("read back %v %v %v", got, ok, err)
	}
	if got[TokenQuarterKey(cur, "coder", "anthropic")].Out != 2 || got[TokenQuarterKey(from, "master", "anthropic")].In != 3 {
		t.Errorf("rows %v", got)
	}
	if !meta.Partial || meta.At == 0 || meta.From != from {
		t.Errorf("meta %+v, want partial, at set, from %d", meta, from)
	}
	b.FencedPutTokenQuarters(ctx, "tok", map[string]TokenRow{TokenQuarterKey(cur, "docs", "anthropic"): {Out: 1}}, false)
	got, meta, _, _ = b.TokenQuartersOf(ctx, p)
	if len(got) != 1 || got[TokenQuarterKey(cur, "docs", "anthropic")].Out != 1 || meta.Partial {
		t.Errorf("not replaced whole: %v %+v", got, meta)
	}
	if _, _, _, err := b.TokenQuartersOf(ctx, "a:b"); err == nil {
		t.Error("an invalid project was read")
	}
}

// The key revives no project and is not a project's key.
func TestTokenQuartersDiscoverNoProject(t *testing.T) {
	b := dialTest(t)
	ctx := context.Background()
	p := b.Project()
	t.Cleanup(func() { b.r.Del(ctx, DispatchKey(p), TokenQuartersKey(p)) })
	b.AcquireDispatch(ctx, "tok", time.Minute)
	tm, _ := b.r.Time(ctx).Result()
	b.FencedPutTokenQuarters(ctx, "tok", map[string]TokenRow{TokenQuarterKey(tm.Unix()-tm.Unix()%900, "a", "p"): {In: 1}}, false)
	if has, err := b.HasKeysBesidesDispatch(ctx); err != nil || has {
		t.Errorf("tokens:q15 counts as a project's key: %v %v", has, err)
	}
	b.r.Del(ctx, DispatchKey(p))
	ps, _ := Projects(ctx, OnRedis(b.r))
	for _, pr := range ps {
		if pr.Project == p {
			t.Errorf("tokens:q15 made %s a project", p)
		}
	}
}

// A meta that is absent or does not parse reads as partial: every bucket a
// gap, never a measured zero (security r1).
func TestTokenQuartersMetaUnreadableIsPartial(t *testing.T) {
	b := dialTest(t)
	ctx := context.Background()
	p := b.Project()
	t.Cleanup(func() { b.r.Del(ctx, TokenQuartersKey(p)) })
	// the last: a valid field before a type error, which encoding/json would
	// already have set had it decoded into the result (foureyes r2)
	for _, meta := range []string{"", "{not json", `{"partial":"no"}`, `{"partial":false,"at":"x"}`} {
		b.r.Del(ctx, TokenQuartersKey(p))
		b.r.HSet(ctx, TokenQuartersKey(p), TokenQuarterKey(900, "a", "p"), `{"in":1}`)
		if meta != "" {
			b.r.HSet(ctx, TokenQuartersKey(p), TokensMetaField, meta)
		}
		if _, m, ok, err := b.TokenQuartersOf(ctx, p); err != nil || !ok || !m.Partial {
			t.Errorf("meta %q: %+v ok=%v err=%v, want partial", meta, m, ok, err)
		}
	}
}
