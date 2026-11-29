package plan

import (
	"sort"
	"strconv"
	"strings"

	"github.com/netbja/agent-bus-monitor/bus"
)

// A task's work (plan-lifecycle §A1): Links is the one function that finds
// it, by these rules in order, the first that finds one winning:
//  1. provenance: the requests sent with --plan <task> (board entries whose
//     request records provenance plan:<task>), oldest first;
//  2. attachment: the requests and PRs master or the person tied to the
//     task (plan attach, the fact's Attached);
//  3. the task's board field, then a board entry named exactly as the task:
//     old plans and old requests keep working.
// Derive, busmon, plan show and summary call it.

// LinkRule is the rule that found a link.
type LinkRule string

const (
	LinkProvenance LinkRule = "provenance"
	LinkAttached   LinkRule = "attached"
	LinkBoard      LinkRule = "board"
	LinkID         LinkRule = "id"
)

// Link is one piece of a task's work: a board entry (Task) or, for an
// attachment, a PR (PR).
type Link struct {
	Rule LinkRule
	Task string
	PR   int
}

// Links is t's work, as the rules above find it; nil none.
func Links(t Task, fact Fact, in Inputs) []Link {
	var out []Link
	for key, e := range in.Board {
		if e.Request != nil && e.Request.Provenance == "plan:"+t.ID {
			out = append(out, Link{Rule: LinkProvenance, Task: key})
		}
	}
	if len(out) > 0 {
		sort.Slice(out, func(i, j int) bool {
			a, b := in.Board[out[i].Task].Request.CreatedAt, in.Board[out[j].Task].Request.CreatedAt
			if a != b {
				return a < b
			}
			return out[i].Task < out[j].Task
		})
		return out
	}
	for _, a := range fact.Attached {
		if l, ok := attachmentLink(a.Item); ok {
			out = append(out, l)
		}
	}
	if len(out) > 0 {
		return out
	}
	if _, ok := in.Board[t.Board]; ok {
		return []Link{{Rule: LinkBoard, Task: t.Board}}
	}
	if _, ok := in.Board[t.ID]; ok {
		return []Link{{Rule: LinkID, Task: t.ID}}
	}
	return nil
}

// attachmentLink reads an attachment's item: req:<task> or pr:<n>.
func attachmentLink(item string) (Link, bool) {
	if k, ok := strings.CutPrefix(item, "req:"); ok && bus.ValidName(k) {
		return Link{Rule: LinkAttached, Task: k}, true
	}
	if s, ok := strings.CutPrefix(item, "pr:"); ok {
		if n, err := strconv.Atoi(s); err == nil && n > 0 {
			return Link{Rule: LinkAttached, PR: n}, true
		}
	}
	return Link{}, false
}
