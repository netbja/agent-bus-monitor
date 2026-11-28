package plan

import (
	"fmt"
	"slices"
	"strings"

	"github.com/netbja/agent-bus-monitor/bus"
)

// A draft over an active plan (onboarding §8.1 step 4, §8.5, §8.6, spec
// docs/superpowers/specs/2026-11-27-project-onboarding-design.md).

// InHand is the one test of "work under way" (§8.1 step 4): plan draft's
// diff, plan load's subset rule and busmon's banner all call it. A task is
// in hand when it is in progress, in review, blocked or answered; when it
// waits as an agent's task (an open ask about it, or the person's merge of
// approved work); or when it waits as the person's with an ask open. A
// person's step waiting with no ask has not started. An Unknown row is not
// in hand, and DraftDiff refuses it before asking.
func InHand(r Row) bool {
	switch r.State {
	case InProgress, InReview, Blocked, Answered:
		return true
	case Waiting:
		return r.Task.Owner != Person || r.Ask != ""
	}
	return false
}

// Diff is the file diff by task id: in both, only in the draft, only in
// the active file. It reads the two files alone, which the qid binds.
type Diff struct {
	Both, Added, Removed []string
}

// FileDiff compares the active file with the draft, ids in file order.
func FileDiff(active, draft File) Diff {
	in := ids(draft)
	var d Diff
	for _, t := range active.Tasks {
		if in[t.ID] {
			d.Both = append(d.Both, t.ID)
		} else {
			d.Removed = append(d.Removed, t.ID)
		}
	}
	was := ids(active)
	for _, t := range draft.Tasks {
		if !was[t.ID] {
			d.Added = append(d.Added, t.ID)
		}
	}
	return d
}

func ids(f File) map[string]bool {
	m := make(map[string]bool, len(f.Tasks))
	for _, t := range f.Tasks {
		m[t.ID] = true
	}
	return m
}

// StateDiff is the active plan's tasks as derived now, a partition (each
// counted once), and the draft's new ids.
type StateDiff struct {
	Done    []string // done, kept in the draft or not (§8.6: never "dropped")
	Carried []string // in hand, in the draft
	Stops   []string // in hand, absent from the draft: the qid binds them
	Kept    []string // neither, in the draft
	Dropped []string // neither, absent from the draft
	Added   []string // only in the draft
}

// DraftDiff partitions the active plan's rows against the draft. A row
// whose read failed refuses: it is never counted as not in hand.
func DraftDiff(active File, rows []Row, draft File) (StateDiff, error) {
	in := ids(draft)
	var d StateDiff
	for _, r := range rows {
		id := r.Task.ID
		switch {
		case r.State == Unknown:
			return StateDiff{}, fmt.Errorf("cannot tell whether %s is in hand: a read failed", id)
		case r.State == Done:
			d.Done = append(d.Done, id)
		case InHand(r) && in[id]:
			d.Carried = append(d.Carried, id)
		case InHand(r):
			d.Stops = append(d.Stops, id)
		case in[id]:
			d.Kept = append(d.Kept, id)
		default:
			d.Dropped = append(d.Dropped, id)
		}
	}
	d.Added = FileDiff(active, draft).Added
	slices.Sort(d.Stops)
	return d, nil
}

// DraftInputs are the broker inputs derive reads for tasks (§8.5,
// DeriveKeys for each): its board field, its facts field and its mission's
// field, then once the verdict ledger's last entry (any new verdict may
// move a task into review), the merge queue and the asks (derive reads
// them for every task). nil for no task.
func DraftInputs(project string, tasks []Task) []bus.DraftInput {
	if len(tasks) == 0 {
		return nil
	}
	var out []bus.DraftInput
	seen := map[string]bool{}
	for _, t := range tasks {
		for _, x := range DeriveKeys(project, t) {
			if k := x.Key + "\x00" + x.Field; !seen[k] { // two tasks may share a board task
				seen[k] = true
				out = append(out, x)
			}
		}
	}
	return append(out,
		bus.DraftInput{Kind: bus.InputLastEntry, Key: bus.VerdictsKey(project)},
		bus.DraftInput{Kind: bus.InputHashDigest, Key: bus.MergeQueueKey(project)},
		bus.DraftInput{Kind: bus.InputHashDigest, Key: bus.AsksKey(project)})
}

// DeriveKeys are the fields derive reads for t alone: its board field, its
// facts field, and for a mission task its mission record's field.
func DeriveKeys(project string, t Task) []bus.DraftInput {
	var out []bus.DraftInput
	if t.Board != "" {
		out = append(out, bus.DraftInput{Kind: bus.InputField, Key: bus.BoardKey(project), Field: t.Board})
	}
	out = append(out, bus.DraftInput{Kind: bus.InputField, Key: bus.PlanFactsKey(project), Field: t.ID})
	if change, id, ok := strings.Cut(t.Mission, "/"); ok {
		out = append(out, bus.DraftInput{Kind: bus.InputField, Key: bus.MissionsKey(project, change), Field: id})
	}
	return out
}
