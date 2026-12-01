package health

import (
	"fmt"
	"sort"
	"strings"
	"time"
)

// The bus-refused check (codex-sandbox-network part 2, spec
// docs/superpowers/specs/2026-11-30-codex-sandbox-network-design.md §4): an
// agent whose bus calls its client's sandbox refuses cannot report, answer or
// give a verdict; the agentbus CLI prints a fixed marker, which the
// dispatcher reads on its screen ({p}:observed, bus_refused). The check
// never reads a screen itself.

// BusRefusedEvidence is one agent: the first reading of the refusal in its
// current episode (0: none) and whether the observation is fresh.
type BusRefusedEvidence struct {
	Agent string
	Since int64 // Unix ms
	Fresh bool
}

// EvaluateBusRefused: a warn naming each agent whose fresh observation shows
// a refusal, with how long; ok otherwise; unknown with no fresh observation.
func EvaluateBusRefused(ev []BusRefusedEvidence, nowMs int64) Outcome {
	ev = append([]BusRefusedEvidence(nil), ev...) // sorted for the detail, never the caller's slice
	sort.Slice(ev, func(i, j int) bool { return ev[i].Agent < ev[j].Agent })
	seen := 0
	var refused []string
	for _, e := range ev {
		if !e.Fresh {
			continue
		}
		seen++
		if e.Since > 0 {
			refused = append(refused, fmt.Sprintf("%s %d min", e.Agent, int64(time.Duration(nowMs-e.Since)*time.Millisecond/time.Minute)))
		}
	}
	switch {
	case seen == 0:
		return Outcome{Status: Unknown, Detail: "no screen observed (the dispatch service reads them)"}
	case len(refused) == 0:
		return Outcome{Status: OK, Detail: fmt.Sprintf("%d screen(s) read, no bus call refused", seen)}
	}
	return Outcome{Status: Warn, Detail: truncateDetail("bus calls refused by its sandbox: " + strings.Join(refused, ", "))}
}
