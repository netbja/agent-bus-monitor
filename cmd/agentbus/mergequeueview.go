package main

import (
	"encoding/json"
	"fmt"
	"io"
	"sort"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/mergequeue"
)

// The merge queue's output (the person's idea i30, task merge-queue-output):
// sections with aligned columns (ready to push, approved not pushed,
// superseded awaiting a new head), one conflict state per PR naming the base
// checked, the dropped history on one summary line (--dropped lists it),
// short PR refs (URLs on --urls), and an unknown queue as a warning that is
// non-zero only with --strict. --json carries the same data, additively.

// mqView is what one run shows: the cache (or ReadErr when it could not be
// read), the dropped heads (DropErr when they could not), and the clock.
type mqView struct {
	Rec     bus.MergeQueueRecord
	ReadErr string
	Dropped map[string]bus.MergeDrop
	DropErr string
	Now     time.Time
}

// mqOpts are the flags.
type mqOpts struct {
	json, urls, strict, dropped bool
	since                       time.Duration // --dropped --since; 0 all
}

// mqSupersededWindow is how long a superseded head keeps its own section.
const mqSupersededWindow = 24 * time.Hour

// mqDropSummary counts the dropped heads by kind.
type mqDropSummary struct {
	Total      int `json:"total"`
	Merged     int `json:"merged"`
	Superseded int `json:"superseded"`
}

// mqDropRow is one dropped head.
type mqDropRow struct {
	Head   string `json:"head"`
	Reason string `json:"reason"`
	By     string `json:"by"`
	At     int64  `json:"at"`
}

// mqJSON is --json: the record as it always was, then the additions.
type mqJSON struct {
	bus.MergeQueueRecord
	Warning        string         `json:"warning,omitempty"`
	DropError      string         `json:"drop_error,omitempty"`      // the dropped heads unreadable (reviewer-codex r1)
	DroppedSummary *mqDropSummary `json:"dropped_summary,omitempty"` // absent when they could not be read
	Superseded     []mqDropRow    `json:"superseded,omitempty"`
	DroppedList    []mqDropRow    `json:"dropped_list,omitempty"` // --dropped
}

// warning is why the queue is unknown, "" when it is known.
func (v mqView) warning() string {
	switch {
	case v.ReadErr != "":
		return v.ReadErr
	case v.Rec.Reason != "":
		return "the merge queue is unknown: " + v.Rec.Reason + " (the last good pass shown)"
	case v.Rec.ItemsAt == 0:
		return "the merge queue is not computed yet (the dispatch service computes it every 5 minutes)"
	}
	return ""
}

// drops are the dropped heads, oldest first, those since cut (0: all).
func (v mqView) drops(since time.Duration) []mqDropRow {
	var rows []mqDropRow
	for h, d := range v.Dropped {
		if since > 0 && v.Now.Sub(time.UnixMilli(d.At)) > since {
			continue
		}
		rows = append(rows, mqDropRow{Head: h, Reason: d.Reason, By: d.By, At: d.At})
	}
	sort.Slice(rows, func(i, j int) bool {
		return rows[i].At < rows[j].At || rows[i].At == rows[j].At && rows[i].Head < rows[j].Head
	})
	return rows
}

func (v mqView) summary() mqDropSummary {
	s := mqDropSummary{Total: len(v.Dropped)}
	for _, d := range v.Dropped {
		switch {
		case strings.HasPrefix(strings.ToLower(d.Reason), "merged"):
			s.Merged++
		case mergequeue.SupersededDrop(d):
			s.Superseded++
		}
	}
	return s
}

// superseded are the heads dropped as superseded within the window.
func (v mqView) superseded() []mqDropRow {
	var out []mqDropRow
	for _, r := range v.drops(mqSupersededWindow) {
		if mergequeue.SupersededDrop(bus.MergeDrop{Reason: r.Reason}) {
			out = append(out, r)
		}
	}
	return out
}

// readyRows are the rows of "Ready to push": the queue's items, then its
// blocked (conflicting) rows, then any conflicting PR a record written
// before them holds only in Conflicting. A row approved only at an older
// head (merge-ready 1b) is not one: it waits for a review (olderRows).
func (v mqView) readyRows() []bus.MergeItem {
	rows := append([]bus.MergeItem{}, v.Rec.Items...)
	for _, it := range v.Rec.Blocked {
		if it.Approval == "" {
			rows = append(rows, it)
		}
	}
	seen := map[string]bool{}
	for _, it := range rows {
		seen[mqRef(it.Number, it.Branch)] = true
	}
	for _, c := range v.Rec.Conflicting {
		if !seen[mqRef(c.Number, c.Branch)] {
			rows = append(rows, bus.MergeItem{Number: c.Number, Branch: c.Branch, Head: c.Head, Conflict: mergequeue.ConflictFound})
		}
	}
	return rows
}

// olderRows are the open PRs approved only at an older head (merge-ready
// 1b's blocked rows with an Approval state): superseded, awaiting a review
// of their new head.
func (v mqView) olderRows() []bus.MergeItem {
	var rows []bus.MergeItem
	for _, it := range v.Rec.Blocked {
		if it.Approval != "" {
			rows = append(rows, it)
		}
	}
	return rows
}

// approvalCell is an older approval's state, the head it names, its
// approvers and, when git could not say, why.
func approvalCell(it bus.MergeItem) string {
	s := it.Approval + ": approved at " + short7(it.ApprovedHead)
	if who := approversOf(it); who != "" {
		s += " by " + who
	}
	if it.ApprovalWhy != "" {
		s += " (" + it.ApprovalWhy + ")"
	}
	return s
}

// mqRef is a PR's short ref (#901), else its branch (the git fallback).
func mqRef(n int, branch string) string {
	if n > 0 {
		return fmt.Sprintf("#%d", n)
	}
	return branch
}

// conflictCell is a row's one conflict state: clean, conflict with its files,
// or unknown with why (never clean without git's word).
func (v mqView) conflictCell(it bus.MergeItem) string {
	switch it.Conflict {
	case mergequeue.ConflictClean:
		return "clean"
	case mergequeue.ConflictFound:
		for _, c := range v.Rec.Conflicting {
			if mqRef(c.Number, c.Branch) == mqRef(it.Number, it.Branch) && len(c.Files) > 0 {
				return "conflict: " + strings.Join(c.Files, ", ")
			}
		}
		return "conflict (the forge's flag)"
	}
	if it.ConflictWhy != "" {
		return "unknown: " + it.ConflictWhy
	}
	return "unknown: not judged"
}

// ciCell is a row's CI state, "" for a record written before them.
func ciCell(it bus.MergeItem) string {
	switch it.CI {
	case mergequeue.CIGreen:
		return "CI green"
	case mergequeue.CIRed:
		return "CI red: " + mergequeue.CIRedText(it.CIRed)
	case mergequeue.CINone:
		return "no CI"
	case mergequeue.CIUnread:
		if it.CIWhy != "" {
			return "CI not read: " + it.CIWhy
		}
		return "CI not read"
	}
	if len(it.CIRed) > 0 { // an older record: its red mark only
		return "CI red: " + mergequeue.CIRedText(it.CIRed)
	}
	return ""
}

// approversCell is a ready row's approvers, then "(same-model review)" when
// none is of another family than the author's (review-diversity §2).
func approversCell(it bus.MergeItem) string {
	if it.SameModel {
		return approversOf(it) + " (same-model review)"
	}
	return approversOf(it)
}

// approversOf are a row's approvers: the current ones, else (an older
// record) every approve's reviewer.
func approversOf(it bus.MergeItem) string {
	if len(it.Approvers) > 0 {
		return strings.Join(it.Approvers, ", ")
	}
	var who []string
	for _, a := range it.Approvals {
		who = append(who, a.Reviewer)
	}
	return strings.Join(who, ", ")
}

// handOffFailures are the conflict check's own write failures ("conflicts:
// …"), the only part of ConflictCheck the text says: what was not judged is
// on each row already.
func handOffFailures(check string) []string {
	var out []string
	for _, part := range strings.Split(check, "; ") {
		if rest, ok := strings.CutPrefix(part, "conflicts: "); ok {
			out = append(out, rest)
		}
	}
	return out
}

// waits: a section lists a row (ready, blocked or conflicting, approved not
// pushed, an older approval, a head superseded in the window). The dropped
// history alone is not waiting work (reviewer-codex on r2).
func (v mqView) waits() bool {
	return len(v.readyRows()) > 0 || len(v.Rec.Undelivered) > 0 || len(v.olderRows()) > 0 || len(v.superseded()) > 0
}

// renderMergeQueue writes the view and returns the exit code: 2 for an
// unknown queue only with --strict (else 0, with a warning first), 64 when
// no section lists a row (waits), 0 otherwise.
func renderMergeQueue(v mqView, o mqOpts, out io.Writer) int {
	warn := v.warning()
	code := 0
	switch {
	case (warn != "" || v.DropErr != "") && o.strict: // an unread part is an incomplete answer
		code = 2
	case o.dropped && v.DropErr == "" && len(v.drops(o.since)) == 0: // none listed (reviewer-codex on r3)
		code = 64
	case warn == "" && !v.waits() && !o.dropped:
		code = 64
	}
	if o.json {
		js := mqJSON{MergeQueueRecord: v.Rec, Warning: warn, DropError: v.DropErr, Superseded: v.superseded()}
		if v.DropErr == "" {
			s := v.summary()
			js.DroppedSummary = &s
		} else if warn == "" {
			js.Warning = v.DropErr
		} else {
			js.Warning = warn + "; " + v.DropErr
		}
		if js.Items == nil {
			js.Items = []bus.MergeItem{}
		}
		if o.dropped {
			js.DroppedList = v.drops(o.since)
		}
		_ = json.NewEncoder(out).Encode(js)
		return code
	}
	if warn != "" {
		fmt.Fprintln(out, "warning: "+warn)
	}
	if v.DropErr != "" {
		fmt.Fprintln(out, "warning: "+v.DropErr)
	}
	tw := func() *tabwriter.Writer { return tabwriter.NewWriter(out, 0, 0, 2, ' ', 0) }
	if o.dropped {
		rows := v.drops(o.since)
		title := fmt.Sprintf("Dropped (%d)", len(rows))
		if o.since > 0 {
			title = fmt.Sprintf("Dropped (%d, last %s)", len(rows), o.since)
			title = strings.Replace(title, "h0m0s", "h", 1)
		}
		fmt.Fprintln(out, title)
		w := tw()
		for _, r := range rows {
			fmt.Fprintf(w, "  %s\t%s\t%s\t%s\n", short7(r.Head), r.Reason, r.By, time.UnixMilli(r.At).Local().Format("2006-01-02 15:04"))
		}
		w.Flush()
		return code
	}

	rows := v.readyRows()
	if len(rows) == 0 && v.ReadErr == "" {
		fmt.Fprintln(out, "Ready to push: nothing waits for a merge")
	} else if len(rows) > 0 {
		fmt.Fprintf(out, "Ready to push (%d)\n", len(rows))
		w := tw()
		unknown := false
		for _, it := range rows {
			state := v.conflictCell(it)
			unknown = unknown || strings.HasPrefix(state, "unknown")
			line := fmt.Sprintf("  %s\t%s\t%s\t%s\t%s\t%s", mqRef(it.Number, it.Branch), strings.Join(it.Subjects, ","), short7(it.Head), approversCell(it), ciCell(it), state)
			if o.urls && it.URL != "" {
				line += "\t" + it.URL
			}
			fmt.Fprintln(w, line)
		}
		w.Flush()
		foot := "  conflicts checked against " + v.Rec.Base
		if v.Rec.ItemsAt > 0 {
			foot += fmt.Sprintf(" (%s, read %s)", v.Rec.Source, time.UnixMilli(v.Rec.ItemsAt).Local().Format("2006-01-02 15:04"))
		}
		if unknown {
			foot += "; unknown ones are judged again at the next pass, or now: agentbus merge-queue --live"
		}
		fmt.Fprintln(out, foot)
	}
	for _, f := range handOffFailures(v.Rec.ConflictCheck) {
		fmt.Fprintln(out, "  conflict hand-off: "+f)
	}
	if n := len(v.Rec.Undelivered); n > 0 {
		fmt.Fprintf(out, "Approved not pushed (%d)\n", n)
		w := tw()
		for _, u := range v.Rec.Undelivered {
			fmt.Fprintf(w, "  %s\t%s\t%s\n", u.Subject, short7(u.Head), u.Branch)
		}
		w.Flush()
	}
	older, sup := v.olderRows(), v.superseded()
	switch {
	case len(older) > 0:
		fmt.Fprintf(out, "Superseded, awaiting a new head (%d)\n", len(older)+len(sup))
	case len(sup) > 0:
		fmt.Fprintf(out, "Superseded, awaiting a new head (%d, last 24h)\n", len(sup))
	}
	if len(older) > 0 {
		w := tw()
		for _, it := range older {
			line := fmt.Sprintf("  %s\t%s\t%s\t%s", mqRef(it.Number, it.Branch), strings.Join(it.Subjects, ","), short7(it.Head), approvalCell(it))
			if o.urls && it.URL != "" {
				line += "\t" + it.URL
			}
			fmt.Fprintln(w, line)
		}
		w.Flush()
	}
	if len(sup) > 0 {
		w := tw()
		for _, r := range sup {
			fmt.Fprintf(w, "  %s\t%s\t%s\t%s\n", short7(r.Head), r.Reason, r.By, time.UnixMilli(r.At).Local().Format("2006-01-02 15:04"))
		}
		w.Flush()
	}
	if s := v.summary(); s.Total > 0 && v.DropErr == "" {
		fmt.Fprintf(out, "dropped: %d (%d merged, %d superseded): agentbus merge-queue --dropped [--since 24h]\n", s.Total, s.Merged, s.Superseded)
	}
	if n := v.Rec.Unapproved; n > 0 {
		s := "s"
		if n == 1 {
			s = ""
		}
		fmt.Fprintf(out, "%d open PR%s not on an approved head (a newer push, no review, an approve no longer retained)\n", n, s)
	}
	return code
}
