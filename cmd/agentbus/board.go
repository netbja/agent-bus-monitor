package main

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
)

// boardTable renders the shared ownership board (task → owner/state/branch),
// newest activity first. An agent reads this before starting work — a task
// already owned by a peer is off-limits.
func boardTable(m map[string]bus.BoardEntry, now time.Time) string {
	if len(m) == 0 {
		return "(board empty)\n"
	}
	tasks := make([]string, 0, len(m))
	for t := range m {
		tasks = append(tasks, t)
	}
	sort.Slice(tasks, func(i, j int) bool {
		if m[tasks[i]].Updated != m[tasks[j]].Updated {
			return m[tasks[i]].Updated > m[tasks[j]].Updated
		}
		return tasks[i] < tasks[j]
	})
	var sb strings.Builder
	fmt.Fprintf(&sb, "%-16s %-12s %-9s %-24s %s\n", "TASK", "OWNER", "STATE", "BRANCH", "AGE")
	for _, t := range tasks {
		e := m[t]
		own := ""
		if q := e.Request; q != nil && q.Provenance == "own" { // status-summary §4.3: the sender's own idea
			own = "  own: " + strings.Join(strings.Fields(q.Reason), " ")
		}
		fmt.Fprintf(&sb, "%-16s %-12s %-9s %-24s %s%s\n",
			t, e.Owner, e.State, e.Branch, humanAge(now.Sub(time.Unix(e.Updated, 0))), own)
	}
	return sb.String()
}

// boardShown is the default board (context-economy §9.1): every row not
// done, and the caller's own done rows of the last 24 hours. hidden counts
// the done rows left out, which --all shows.
func boardShown(m map[string]bus.BoardEntry, self string, now time.Time) (shown map[string]bus.BoardEntry, hidden int) {
	shown = make(map[string]bus.BoardEntry, len(m))
	for t, e := range m {
		age := now.Sub(time.Unix(e.Updated, 0)) // a future Updated is outside the window (reviewer-codex)
		if e.State != "done" || e.Owner == self && age >= 0 && age < 24*time.Hour {
			shown[t] = e
			continue
		}
		hidden++
	}
	return shown, hidden
}

// boardText is the board as `agentbus board` prints it: the default rows, and
// how many done ones it left out; all, every row.
func boardText(m map[string]bus.BoardEntry, self string, now time.Time, all bool) string {
	if all {
		return boardTable(m, now)
	}
	shown, hidden := boardShown(m, self, now)
	out := boardTable(shown, now)
	if hidden > 0 {
		out += fmt.Sprintf("%d done row(s) not shown (--all)\n", hidden)
	}
	return out
}
