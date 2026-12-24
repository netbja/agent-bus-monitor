package bus

import (
	"context"
	"errors"
	"fmt"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/netbja/agent-bus-monitor/broker"
)

// Code-intel call counters (code-intel-finish §1, G3): how agents use the
// relay's tools. One hash per UTC day, {p}:ciuse:<day>, written by the
// relay as the agent's ACL user at each call's end; it expires 45 days
// after its first increment, by Redis, so nothing prunes it. The counts are
// evidence, not proof: any agent could inflate them, and nothing decides on
// them. They are not {p}:helpers, a record replaced whole at each write.

// CIUseKey is {p}:ciuse:<day>, day as CIUseDay gives it.
func CIUseKey(project, day string) string { return project + ":ciuse:" + day }

// CIUseDay is t's UTC date, the day key a call at t counts in.
func CIUseDay(t time.Time) string { return t.UTC().Format("2006-01-02") }

const (
	CIUseKeep     = 45 * 24 * time.Hour // the 14-day trial, then 30 to look (SG D10)
	CIUseDays     = 45                  // the most days a reader asks: no more are kept
	CIUseFieldCap = 2000                // fields in one day key; past it, a new call counts under CIUseOther
	CIUseOther    = "other"

	CIUseAnswered = "answered"
	CIUseNoSymbol = "no-symbol" // the symbol named, or at the position, does not exist
	// A refusal is "refused:<reason>", reason one of the relay's fixed words.
	CIUseRefused = "refused:"
)

// ErrCIUseRelayed: a reviewer's bus writes nothing directly
// (relayedFor), so its calls are not counted; a count per call through the
// outbox would add a relay round trip to each.
var ErrCIUseRelayed = errors.New("code-intel usage: not counted on a reviewer's bus (it writes through the relay)")

// CIUseCall is one finished relay call.
type CIUseCall struct {
	Agent   string
	Tool    string
	Outcome string // CIUseAnswered, CIUseNoSymbol or CIUseRefused + reason
	Elapsed time.Duration
}

var ciuseRefusal = regexp.MustCompile(`^refused:[a-z][a-z-]{0,23}$`)

// ciuseBuckets are the latency buckets' upper bounds in ms, the last one
// open; a field is <agent>|<tool>|lat:<bound>, "inf" for the last.
var ciuseBuckets = []struct {
	under int64
	field string
	label string
}{{100, "lat:100", "<100ms"}, {500, "lat:500", "<500ms"}, {2000, "lat:2000", "<2s"}, {math.MaxInt64, "lat:inf", "≥2s"}}

func (c CIUseCall) valid() error {
	switch {
	case !ValidName(c.Agent):
		return fmt.Errorf("code-intel usage: invalid agent %q", c.Agent)
	case !ValidName(c.Tool):
		return fmt.Errorf("code-intel usage: invalid tool %q", c.Tool)
	case c.Outcome != CIUseAnswered && c.Outcome != CIUseNoSymbol && !ciuseRefusal.MatchString(c.Outcome):
		return fmt.Errorf("code-intel usage: invalid outcome %q", c.Outcome)
	case c.Elapsed < 0:
		return fmt.Errorf("code-intel usage: elapsed %v", c.Elapsed)
	}
	return nil
}

// CountCodeIntel counts c in the day of at: its outcome, its latency's sum
// (ms) and its bucket. A reviewer's bus returns ErrCIUseRelayed.
func (b *Bus) CountCodeIntel(ctx context.Context, at time.Time, c CIUseCall) error {
	if err := c.valid(); err != nil {
		return err
	}
	if _, relayed := b.RelayedRole(); relayed {
		return ErrCIUseRelayed
	}
	ms := c.Elapsed.Milliseconds()
	pre := c.Agent + "|" + c.Tool + "|"
	bucket := ciuseBuckets[len(ciuseBuckets)-1].field
	for _, k := range ciuseBuckets {
		if ms < k.under {
			bucket = k.field
			break
		}
	}
	return b.countCapped(ctx, broker.Key("ciuse:"+CIUseDay(at)), []string{pre + c.Outcome, pre + "ms", pre + bucket}, []int64{1, ms, 1})
}

// countCapped adds each n to its field of the day k, whose expiry its first
// count sets. A count that would take k past CIUseFieldCap fields is one more
// under CIUseOther instead: the whole day is then read, and guarded, since the
// cap counts every field.
func (b *Bus) countCapped(ctx context.Context, k broker.Key, fields []string, n []int64) error {
	return broker.Retry(ctx, func() error {
		got, err := b.k.Get(ctx, broker.Fields(k, fields...))
		if err != nil {
			return err
		}
		var c broker.Change
		for i, f := range fields {
			c.Guards = append(c.Guards, broker.FieldPresent(k, f))
			c.Writes = append(c.Writes, broker.Add(k, f, n[i]))
		}
		if len(got.Found[0].Fields) < len(fields) {
			if got, err = b.k.Get(ctx, broker.All(k)); err != nil {
				return err
			}
			size := len(got.Found[0].Fields)
			for _, f := range fields {
				if _, ok := got.Found[0].Fields[f]; !ok {
					size++
				}
			}
			c.Guards = []broker.Guard{broker.Unchanged(k, got.Found[0].Rev)}
			if size > max(CIUseFieldCap, len(got.Found[0].Fields)) {
				c.Writes = []broker.Write{broker.Add(k, CIUseOther, 1)}
			}
		}
		c.Writes = append(c.Writes, broker.ExpireIfNone(k, CIUseKeep))
		_, err = b.k.Apply(ctx, c)
		return err
	})
}

// CIUseRow is one agent and tool over the days read.
type CIUseRow struct {
	Agent    string           `json:"agent"`
	Tool     string           `json:"tool"`
	Calls    int64            `json:"calls"`
	Outcomes map[string]int64 `json:"outcomes"`
	MS       int64            `json:"ms"` // summed latency
	Buckets  map[string]int64 `json:"buckets"`
	P50      string           `json:"p50"` // the bucket the median call falls in
	P95      string           `json:"p95"`
}

// CIUseUsage is the counts over Days days ending at To (a UTC date).
type CIUseUsage struct {
	To    string     `json:"to"`
	Days  int        `json:"days"`
	Rows  []CIUseRow `json:"rows"`
	Other int64      `json:"other"` // calls counted past a day's field cap
}

// CodeIntelUsage reads the days days ending with now's: each day key is
// named from its date, so no SCAN. A field it does not know is left out.
func (b *Bus) CodeIntelUsage(ctx context.Context, now time.Time, days int) (CIUseUsage, error) {
	now = now.UTC() // UTC days: a local one across a DST change is read twice or dropped
	u := CIUseUsage{To: CIUseDay(now), Days: days, Rows: []CIUseRow{}}
	if days < 1 || days > CIUseDays {
		return u, fmt.Errorf("code-intel usage: %d days, want 1 to %d", days, CIUseDays)
	}
	rows := map[string]*CIUseRow{}
	for d := 0; d < days; d++ {
		all, err := b.fields(ctx, broker.Key("ciuse:"+CIUseDay(now.AddDate(0, 0, -d))))
		if err != nil {
			return u, err
		}
		for f, raw := range all {
			n, err := strconv.ParseInt(raw, 10, 64)
			if err != nil {
				continue
			}
			if f == CIUseOther {
				u.Other += n
				continue
			}
			parts := strings.SplitN(f, "|", 3)
			if len(parts) != 3 || !ValidName(parts[0]) || !ValidName(parts[1]) {
				continue
			}
			k := parts[0] + "|" + parts[1]
			r := rows[k]
			if r == nil {
				r = &CIUseRow{Agent: parts[0], Tool: parts[1], Outcomes: map[string]int64{}, Buckets: map[string]int64{}}
				rows[k] = r
			}
			switch v := parts[2]; {
			case v == "ms":
				r.MS += n
			case strings.HasPrefix(v, "lat:"):
				r.Buckets[v] += n
			case v == CIUseAnswered || v == CIUseNoSymbol || ciuseRefusal.MatchString(v):
				r.Outcomes[v] += n
				r.Calls += n
			}
		}
	}
	for _, r := range rows {
		r.P50, r.P95 = ciusePercentile(r.Buckets, 0.50), ciusePercentile(r.Buckets, 0.95)
		u.Rows = append(u.Rows, *r)
	}
	sort.Slice(u.Rows, func(i, j int) bool {
		if u.Rows[i].Agent != u.Rows[j].Agent {
			return u.Rows[i].Agent < u.Rows[j].Agent
		}
		return u.Rows[i].Tool < u.Rows[j].Tool
	})
	return u, nil
}

// ciusePercentile is the bucket the p-th call falls in, "" with none.
func ciusePercentile(buckets map[string]int64, p float64) string {
	var total int64
	for _, k := range ciuseBuckets {
		total += buckets[k.field]
	}
	if total == 0 {
		return ""
	}
	rank := int64(math.Ceil(p * float64(total)))
	var seen int64
	for _, k := range ciuseBuckets {
		seen += buckets[k.field]
		if seen >= rank {
			return k.label
		}
	}
	return ciuseBuckets[len(ciuseBuckets)-1].label
}
