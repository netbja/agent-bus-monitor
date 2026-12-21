package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"sort"
	"strconv"
	"strings"
	"sync"
	"text/tabwriter"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/redis/go-redis/v9"
)

const ciUsageUsage = "usage: agentbus code-intel usage --project <p> [--json] [--days <n>]"

// countTimeout bounds one call's count whole, the broker's dial and PING
// included: the count never holds the call's answer longer
// (code-intel-finish G3; foureyes r1 F1).
const countTimeout = 2 * time.Second

// ciCounter is the relay's counter: one broker client for the relay's
// life, dialled at the first count and again after a failed dial, each
// count, dial included, under one timeout.
type ciCounter struct {
	timeout time.Duration
	mu      sync.Mutex
	client  *redis.Client
}

func newCICounter(timeout time.Duration) *ciCounter { return &ciCounter{timeout: timeout} }

// Count counts c in project's day key. Calls arrive one at a time (Serve);
// the lock only keeps the client consistent.
func (k *ciCounter) Count(ctx context.Context, project string, c bus.CIUseCall) error {
	ctx, cancel := context.WithTimeout(ctx, k.timeout)
	defer cancel()
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.client == nil {
		cl, err := bus.ConnectContext(ctx, "")
		if err != nil {
			return err
		}
		k.client = cl
	}
	b, err := bus.Open(k.client, project)
	if err != nil {
		return err
	}
	return b.CountCodeIntel(ctx, time.Now(), c)
}

// Close ends the client, if any.
func (k *ciCounter) Close() {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.client != nil {
		k.client.Close()
		k.client = nil
	}
}

// ciUsageDays is what usage reads without --days.
const ciUsageDays = 7

// runCodeIntelUsage prints how agents used the relay's tools
// (code-intel-finish G3): {p}:ciuse:<day> over the last --days UTC days,
// one line per agent and tool, or the JSON with --json. The counts are
// evidence, not proof: an agent could inflate its own.
func runCodeIntelUsage(ctx context.Context, args []string, read func(ctx context.Context, project string, days int) (bus.CIUseUsage, error), stdout, stderr io.Writer) int {
	bad := func(why string) int {
		fmt.Fprintf(stderr, "agentbus code-intel usage: %s\n%s\n", why, ciUsageUsage)
		return 2
	}
	var project string
	days, asJSON := ciUsageDays, false
	for i := 0; i < len(args); i++ {
		switch a := args[i]; a {
		case "--json":
			asJSON = true
		case "--project", "--days":
			if i+1 >= len(args) {
				return bad("a flag without its value: " + a)
			}
			i++
			if a == "--project" {
				project = args[i]
				continue
			}
			n, err := strconv.Atoi(args[i])
			if err != nil || n < 1 || n > bus.CIUseDays {
				return bad(fmt.Sprintf("--days %q: 1 to %d", args[i], bus.CIUseDays))
			}
			days = n
		default:
			return bad("unknown argument " + a)
		}
	}
	if !bus.ValidName(project) {
		return bad(fmt.Sprintf("--project %q is not a project name", project))
	}
	u, err := read(ctx, project, days)
	if err != nil {
		fmt.Fprintln(stderr, "agentbus code-intel usage:", err)
		return 1
	}
	if asJSON {
		b, err := json.Marshal(u)
		if err != nil {
			fmt.Fprintln(stderr, "agentbus code-intel usage:", err)
			return 1
		}
		fmt.Fprintln(stdout, string(b))
		return 0
	}
	fmt.Fprintf(stdout, "code-intel calls in %s, %d day(s) to %s (UTC); reviewers' calls are not counted\n", project, u.Days, u.To)
	if len(u.Rows) == 0 && u.Other == 0 {
		fmt.Fprintln(stdout, "none")
		return 0
	}
	tw := tabwriter.NewWriter(stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "AGENT\tTOOL\tCALLS\tAVG\tP50\tP95\tOUTCOMES")
	for _, r := range u.Rows {
		avg := "-"
		if r.Calls > 0 {
			avg = fmt.Sprintf("%dms", r.MS/r.Calls)
		}
		fmt.Fprintf(tw, "%s\t%s\t%d\t%s\t%s\t%s\t%s\n", r.Agent, r.Tool, r.Calls, avg, orDash(r.P50), orDash(r.P95), outcomesText(r.Outcomes))
	}
	tw.Flush()
	if u.Other > 0 {
		fmt.Fprintf(stdout, "other: %d call(s) past a day's %d-field cap, not broken down\n", u.Other, bus.CIUseFieldCap)
	}
	return 0
}

func orDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

// outcomesText is answered, then no-symbol, then each refusal by name.
func outcomesText(m map[string]int64) string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	rank := func(k string) int {
		switch k {
		case bus.CIUseAnswered:
			return 0
		case bus.CIUseNoSymbol:
			return 1
		}
		return 2
	}
	sort.Slice(keys, func(i, j int) bool {
		if rank(keys[i]) != rank(keys[j]) {
			return rank(keys[i]) < rank(keys[j])
		}
		return keys[i] < keys[j]
	})
	parts := make([]string, len(keys))
	for i, k := range keys {
		parts[i] = fmt.Sprintf("%s %d", k, m[k])
	}
	return strings.Join(parts, ", ")
}
