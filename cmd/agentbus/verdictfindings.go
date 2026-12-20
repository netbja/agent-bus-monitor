package main

import (
	"errors"
	"slices"

	"github.com/netbja/agent-bus-monitor/bus"
)

// extractFinding takes --finding <kinds> from a verdict's argv
// (code-intel-suggest §4.1). present is true when the flag is there at all,
// with or without a value, so an empty one or one left last is refused, not
// ignored.
func extractFinding(args []string) (rest []string, raw string, present bool) {
	present = slices.Contains(args, "--finding")
	rest, raw = extractFlag(args, "--finding")
	if present && raw == "" {
		if i := slices.Index(rest, "--finding"); i >= 0 { // left last, with no value
			rest = slices.Delete(slices.Clone(rest), i, i+1)
		}
	}
	return rest, raw, present
}

// findingsFor is decision's findings: a reject needs at least one valid
// kind, an approve or an inconclusive takes none. The rule is bus/'s
// (Verdict.validate); the CLI only says it before anything is written.
func findingsFor(decision, raw string, present bool) ([]string, error) {
	if decision != "reject" {
		if present {
			return nil, errors.New("--finding is for a reject only")
		}
		return nil, nil
	}
	if !present {
		return nil, errors.New(bus.FindingsUsage())
	}
	return bus.ParseFindings(raw)
}
