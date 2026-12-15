package main

import (
	"fmt"
	"sort"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
)

// requestTable is the bare request list (context-economy §9.1): one line per
// request, the caller's own first, then the oldest. Each line keeps what its
// readers use: the target (security reads its own), the state, the age, and
// the thread every boot step reads the body from (roles/*.md). The board's
// delivery observation, a possible duplicate and the deadline are shown only
// when recorded (skills/agent-bus/references/subscribe-json.md). The whole
// record stays behind --json.
func requestTable(reqs map[string]bus.BoardEntry, self string, now time.Time) string {
	if len(reqs) == 0 {
		return "no open request\n"
	}
	tasks := make([]string, 0, len(reqs))
	for t, e := range reqs {
		if e.Request != nil {
			tasks = append(tasks, t)
		}
	}
	mine := func(t string) bool { return reqs[t].Request.Target == self }
	sort.Slice(tasks, func(i, j int) bool {
		a, b := reqs[tasks[i]].Request, reqs[tasks[j]].Request
		if mine(tasks[i]) != mine(tasks[j]) {
			return mine(tasks[i])
		}
		if a.CreatedAt != b.CreatedAt {
			return a.CreatedAt < b.CreatedAt
		}
		return tasks[i] < tasks[j]
	})
	var sb strings.Builder
	tw := tabwriter.NewWriter(&sb, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "TASK\tTARGET\tSTATE\tAGE\tTHREAD")
	for _, t := range tasks {
		e := reqs[t]
		r := e.Request
		extra := []string{"from=" + r.From}
		if r.Delivery != "" {
			extra = append(extra, "delivery="+r.Delivery)
		}
		if r.DuplicatePossible {
			extra = append(extra, "duplicate-possible")
		}
		if r.ExpiresAt > 0 {
			if left := time.UnixMilli(r.ExpiresAt).Sub(now); left > 0 {
				extra = append(extra, "expires in "+strings.TrimSuffix(humanAge(left), " ago"))
			} else {
				extra = append(extra, "expired "+humanAge(-left))
			}
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\tthread=%s  %s\n", briefEscaper.Replace(t), r.Target, e.State,
			humanAge(now.Sub(time.UnixMilli(r.CreatedAt))), r.Thread, strings.Join(extra, " "))
	}
	tw.Flush()
	return sb.String()
}
