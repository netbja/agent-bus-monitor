package main

import (
	"context"
	"math"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
)

// q15Of is the {p}:tokens:q15 a pass wrote at now: the window from now's
// bucket less 95, complete unless partial.
func q15Of(now time.Time, partial bool, rows map[string]bus.TokenRow) tokQuarters {
	cur := now.Unix() - now.Unix()%900
	return tokQuarters{known: true, rows: rows, meta: bus.TokenQuartersMeta{Partial: partial, At: now.UnixMilli(), From: cur - 95*900}}
}

// The 24h chart's series (busmon-usage MASTER.md, Rendering): 96 buckets
// ending at now's, input = input + cache writes and output summed over the
// project's agents and providers; a bucket the pass measured with nothing in
// it is 0, a bucket it did not cover a gap (NaN).
func TestQuarterSeries(t *testing.T) {
	now := time.Date(2026, 10, 26, 15, 14, 59, 999e6, time.UTC) // the last instant of the 15:00 bucket
	cur := time.Date(2026, 10, 26, 15, 0, 0, 0, time.UTC).Unix()
	rows := map[string]bus.TokenRow{
		bus.TokenQuarterKey(cur, "coder", "anthropic"):           {In: 100, Write: 20, Read: 9000, Out: 7},
		bus.TokenQuarterKey(cur, "foureyes", "anthropic"):        {In: 1, Out: 2},
		bus.TokenQuarterKey(cur-900, "reviewer-codex", "openai"): {In: 50, Out: 5},
		bus.TokenQuarterKey(cur-95*900, "coder", "anthropic"):    {In: 3},
		bus.TokenQuarterKey(cur-96*900, "coder", "anthropic"):    {In: 999}, // before the window
	}
	s := quarterSeries(q15Of(now, false, rows), now)
	if len(s.in) != 96 || len(s.out) != 96 || s.start != cur-95*900 {
		t.Fatalf("series: %d/%d buckets from %d, want 96 from %d", len(s.in), len(s.out), s.start, cur-95*900)
	}
	if s.in[95] != 121 || s.out[95] != 9 {
		t.Errorf("now's bucket: in %v out %v, want 121 (in + write, both agents) and 9", s.in[95], s.out[95])
	}
	if s.in[94] != 50 || s.out[94] != 5 || s.in[0] != 3 {
		t.Errorf("earlier buckets: %v %v %v", s.in[94], s.out[94], s.in[0])
	}
	if s.in[50] != 0 || s.out[50] != 0 {
		t.Errorf("a measured empty bucket reads 0, got %v %v", s.in[50], s.out[50])
	}

	// One millisecond later the window slides: 15:15 is a new bucket the
	// pass (written at 15:14:59) has not measured yet, a gap; 15:00 moves to 94.
	later := now.Add(time.Millisecond)
	s = quarterSeries(q15Of(now, false, rows), later)
	if !math.IsNaN(s.in[95]) || s.in[94] != 121 {
		t.Errorf("after the boundary: [95] %v (want a gap), [94] %v (want 121)", s.in[95], s.in[94])
	}

	// Before the pass's coverage start, a gap; a partial pass leaves its
	// empty buckets gaps, never zeros, and keeps what it counted.
	q := q15Of(now, false, rows)
	q.meta.From = cur - 10*900
	s = quarterSeries(q, now)
	if !math.IsNaN(s.in[0]) || !math.IsNaN(s.in[84]) || s.in[85] != 0 {
		t.Errorf("coverage start: [0] %v [84] %v [85] %v", s.in[0], s.in[84], s.in[85])
	}
	s = quarterSeries(q15Of(now, true, rows), now)
	if !math.IsNaN(s.in[50]) || !math.IsNaN(s.out[50]) || s.in[95] != 121 {
		t.Errorf("partial: [50] %v/%v (want gaps), [95] %v", s.in[50], s.out[50], s.in[95])
	}

	// The bucket holding the pass's reading is measured (foureyes): quiet,
	// it reads 0, not a gap. Read at 14:50, now 15:05: 14:45 is 0, 15:00
	// (after the reading) a gap.
	quiet := map[string]bus.TokenRow{bus.TokenQuarterKey(cur-2*900, "coder", "anthropic"): {In: 1}}
	read := time.Date(2026, 10, 26, 14, 50, 0, 0, time.UTC)
	q = q15Of(read, false, quiet)
	q.meta.From = cur - 96*900
	s = quarterSeries(q, time.Date(2026, 10, 26, 15, 5, 0, 0, time.UTC))
	if s.in[94] != 0 || !math.IsNaN(s.in[95]) {
		t.Errorf("reading's bucket: [94] %v (want 0), [95] %v (want a gap)", s.in[94], s.in[95])
	}

	// No reading at all: every bucket a gap, and the series says so.
	s = quarterSeries(tokQuarters{}, now)
	if s.known || !math.IsNaN(s.in[10]) {
		t.Errorf("no reading: known %v, [10] %v", s.known, s.in[10])
	}
}

// q15Fake also reads {p}:tokens:q15, recording which projects it was asked.
type q15Fake struct {
	tokFake
	asked []string
	rows  map[string]bus.TokenRow
}

func (f *q15Fake) TokenQuartersOf(_ context.Context, p string) (map[string]bus.TokenRow, bus.TokenQuartersMeta, bool, error) {
	f.asked = append(f.asked, p)
	return f.rows, bus.TokenQuartersMeta{From: 1, At: 2}, true, nil
}

// The poll reads the open project's quarters only: the chart, the 7 days
// and the agents share the project filter.
func TestReadTokensReadsTheOpenProjectsQuarters(t *testing.T) {
	f := &q15Fake{tokFake: tokFake{fakeReader: &fakeReader{calls: map[string]int{}}}, rows: map[string]bus.TokenRow{"1|coder|anthropic": {In: 5}}}
	st := readTokens(context.Background(), f, "blog", shellNow, tokState{})
	if len(f.asked) != 1 || f.asked[0] != "blog" {
		t.Fatalf("quarters read for %v, want only the open project blog", f.asked)
	}
	for _, p := range st.projects {
		if got := p.q15.known; got != (p.name == "blog") {
			t.Errorf("%s: quarters known %v", p.name, got)
		}
	}
	for _, p := range st.projects {
		if p.name == "blog" && (p.q15.rows["1|coder|anthropic"].In != 5 || p.q15.meta.From != 1) {
			t.Errorf("blog's quarters not kept: %+v", p.q15)
		}
	}
}
