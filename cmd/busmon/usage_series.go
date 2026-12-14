package main

import (
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
)

// tokQuarters is a project's {p}:tokens:q15 as last read (usage PR1): known
// false when no pass has written it.
type tokQuarters struct {
	known bool
	rows  map[string]bus.TokenRow
	meta  bus.TokenQuartersMeta
}

// usageSeries is the 24h chart's data (busmon-usage MASTER.md, Rendering):
// bus.TokenQuarters 15-minute buckets, the last one now's, from start (Unix
// s). in is input + cache writes and out output, the U page's accounting,
// summed over the project's agents and providers. NaN is a gap: a bucket the
// pass did not cover (before its coverage start, after its reading, or empty
// in a partial pass); 0 is measured inactivity. known: a reading exists.
type usageSeries struct {
	start   int64
	in, out []float64
	known   bool
	partial bool
}

// quarterSeries is q's series for the 96 buckets ending at now's.
func quarterSeries(q tokQuarters, now time.Time) usageSeries {
	return quarterSeriesOf(q, now, func(string, string) bool { return true })
}

// quarterSeriesOf is quarterSeries over the rows of the (agent, provider)
// pairs keep takes: their own gaps and measured zeros.
func quarterSeriesOf(q tokQuarters, now time.Time, keep func(agent, provider string) bool) usageSeries {
	const n, size = bus.TokenQuarters, 900
	cur := now.Unix() - now.Unix()%size
	s := usageSeries{start: cur - (n-1)*size, in: make([]float64, n), out: make([]float64, n), known: q.known, partial: q.meta.Partial}
	measured := make([]bool, n)
	read := q.meta.At / 1000
	read -= read % size // the last bucket the pass saw
	for i := range n {
		start := s.start + int64(i)*size
		measured[i] = q.known && !q.meta.Partial && start >= q.meta.From && start <= read
	}
	for k, v := range q.rows {
		head, rest, _ := strings.Cut(k, "|")
		agent, provider, _ := strings.Cut(rest, "|")
		if !keep(agent, provider) {
			continue
		}
		start, err := strconv.ParseInt(head, 10, 64)
		if err != nil || start < max(s.start, q.meta.From) || start > cur || (start-s.start)%size != 0 { // the writer keeps nothing before its coverage start
			continue
		}
		i := (start - s.start) / size
		s.in[i] += float64(v.In + v.Write)
		s.out[i] += float64(v.Out)
		measured[i] = true // what was counted is shown, a partial pass's included
	}
	for i := range n {
		if !measured[i] {
			s.in[i], s.out[i] = math.NaN(), math.NaN()
		}
	}
	return s
}
