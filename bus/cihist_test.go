package bus

import (
	"context"
	"errors"
	"strings"
	"testing"
)

// claude-bp §6, §6.1: {p}:cihist, one entry per head, written on red and on
// green under the dispatch lease, idempotent, capped.

func TestCIHistWritesRedAndGreenOncePerHead(t *testing.T) {
	b := dialHealth(t)
	ctx := context.Background()
	installHealthProject(t, b, "holder")
	red := CIHistEntry{Head: strings.Repeat("a", 40), PR: 7, Author: "coder", Red: true, Failing: []string{"test", "lint"}}
	green := CIHistEntry{Head: strings.Repeat("b", 40), PR: 8, Author: "coder2"}
	n, err := b.FencedCIHistPut(ctx, "holder", []CIHistEntry{red, green})
	if err != nil || n != 2 {
		t.Fatalf("first put = %d, %v; want 2 written", n, err)
	}
	// The same pass again: nothing written; a head already recorded keeps its
	// first result, even when its checks were re-run green.
	rerun := red
	rerun.Red, rerun.Failing = false, nil
	if n, err := b.FencedCIHistPut(ctx, "holder", []CIHistEntry{rerun, green}); err != nil || n != 0 {
		t.Fatalf("second put = %d, %v; want 0 written", n, err)
	}
	got, err := b.CIHist(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("entries = %+v, want exactly 2", got)
	}
	byHead := map[string]CIHistEntry{}
	for _, e := range got {
		if e.At <= 0 {
			t.Fatalf("entry %+v has no Redis time", e)
		}
		byHead[e.Head] = e
	}
	r, g := byHead[red.Head], byHead[green.Head]
	if r.PR != 7 || r.Author != "coder" || !r.Red || strings.Join(r.Failing, ",") != "test,lint" {
		t.Fatalf("red entry = %+v", r)
	}
	if g.PR != 8 || g.Author != "coder2" || g.Red || len(g.Failing) != 0 {
		t.Fatalf("green entry = %+v", g)
	}
}

func TestCIHistIsFencedByTheDispatchLease(t *testing.T) {
	b := dialHealth(t)
	ctx := context.Background()
	installHealthProject(t, b, "holder")
	e := CIHistEntry{Head: strings.Repeat("c", 40), PR: 9, Author: "coder", Red: true, Failing: []string{"test"}}
	if _, err := b.FencedCIHistPut(ctx, "stale-token", []CIHistEntry{e}); !errors.Is(err, ErrNotHolder) {
		t.Fatalf("stale token = %v, want ErrNotHolder", err)
	}
	if got, _ := b.CIHist(ctx); len(got) != 0 {
		t.Fatalf("a refused put wrote %+v", got)
	}
}

func TestCIHistRefusesMalformedEntries(t *testing.T) {
	b := dialHealth(t)
	ctx := context.Background()
	installHealthProject(t, b, "holder")
	ok := CIHistEntry{Head: strings.Repeat("d", 40), PR: 1, Author: "coder"}
	for name, e := range map[string]CIHistEntry{
		"short head":      {Head: "abc", PR: 1, Author: "coder"},
		"no pr":           {Head: ok.Head, Author: "coder"},
		"bad author":      {Head: ok.Head, PR: 1, Author: "Not A Name"},
		"green failing":   {Head: ok.Head, PR: 1, Author: "coder", Failing: []string{"test"}},
		"red, no failing": {Head: ok.Head, PR: 1, Author: "coder", Red: true},
		"control char":    {Head: ok.Head, PR: 1, Author: "coder", Red: true, Failing: []string{"te\x1bst"}},
	} {
		if _, err := b.FencedCIHistPut(ctx, "holder", []CIHistEntry{ok, e}); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if got, _ := b.CIHist(ctx); len(got) != 0 {
		t.Fatalf("a refused batch wrote %+v", got)
	}
}

func TestCIHistIsCappedOldestFirst(t *testing.T) {
	b := dialHealth(t)
	ctx := context.Background()
	installHealthProject(t, b, "holder")
	old := ciHistMax
	ciHistMax = 10
	t.Cleanup(func() { ciHistMax = old })
	head := func(i int) string { return strings.Repeat(string(rune('a'+i%6)), 39) + string(rune('0'+i%10)) }
	for i := 0; i < 12; i++ {
		if n, err := b.FencedCIHistPut(ctx, "holder", []CIHistEntry{{Head: head(i), PR: i + 1, Author: "coder"}}); err != nil || n != 1 {
			t.Fatalf("put %d = %d, %v", i, n, err)
		}
	}
	got, err := b.CIHist(ctx)
	if err != nil {
		t.Fatal(err)
	}
	// Past the cap the oldest tenth goes: 11 entries -> 9, then the 12th: 10.
	if len(got) > 10 || len(got) < 9 {
		t.Fatalf("%d entries kept, want 9 or 10 under a cap of 10", len(got))
	}
	kept := map[int]bool{}
	for _, e := range got {
		kept[e.PR] = true
	}
	if kept[1] || kept[2] || !kept[12] || !kept[11] {
		t.Fatalf("kept PRs %v: want the oldest gone and the newest kept", kept)
	}
	for i := 1; i < len(got); i++ {
		if got[i].At < got[i-1].At {
			t.Fatalf("CIHist not oldest first: %+v", got)
		}
	}
}
