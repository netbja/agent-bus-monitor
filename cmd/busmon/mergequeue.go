package main

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/netbja/agent-bus-monitor/attention"
	"github.com/netbja/agent-bus-monitor/bus"
)

// The merge queue in busmon (spec docs/superpowers/specs/2026-11-05-merge-queue-design.md §4):
// For you rows for the changes waiting for the person's merge, read from the
// dispatch service's cache on the requests' cadence; busmon never runs git or gh.

// mergeQueueReader is the optional read of the cache (the bus implements it).
type mergeQueueReader interface {
	MergeQueue(ctx context.Context) (bus.MergeQueueRecord, error)
}

// mergeUnknownKey is the one row that says the queue cannot be read: never a
// decision, never opened.
const mergeUnknownKey = attention.MergeUnknownKey

// readMergeQueue reads the cache into st; a failed read keeps the last record
// and says why.
func readMergeQueue(ctx context.Context, b busReader, st *shared) {
	mr, ok := b.(mergeQueueReader)
	if !ok {
		return
	}
	rec, err := mr.MergeQueue(ctx)
	if sr, ok := b.(mergeSaidReader); ok && err == nil {
		// The person's "already merged" (merge_said.go); a failed read hides
		// nothing: the rows stay, as before the statement.
		if said, serr := sr.MergeSaid(ctx); serr == nil {
			rec = bus.DropSaidMerged(rec, said)
		}
	}
	var asked map[string]bus.MergeAsk
	askedRead := false
	if ar, ok := b.(mergeAskedReader); ok && err == nil {
		asked, askedRead = readMergeYeses(ctx, ar, st, rec)
	}
	holds := mergeApprovalMax()
	st.mu.Lock()
	defer st.mu.Unlock()
	st.mergeQRead, st.mergeYes.max = true, holds
	if askedRead {
		st.mergeYes.asked = asked
	}
	if err != nil {
		st.mergeQErr = "the merge queue could not be read"
		return
	}
	st.mergeQ, st.mergeQErr = rec, ""
}

// ciHistReader is the optional read of {p}:cihist (the bus implements it).
type ciHistReader interface {
	CIHist(ctx context.Context) ([]bus.CIHistEntry, error)
}

// readCIHist reads each head's finished checks into st, beside the merge
// queue (board-plan-chat-r3 §3.1: the progress's CI step); a failed read
// keeps the last.
func readCIHist(ctx context.Context, b busReader, st *shared) {
	cr, ok := b.(ciHistReader)
	if !ok {
		return
	}
	es, err := cr.CIHist(ctx)
	if err != nil {
		return
	}
	byHead := make(map[string]bus.CIHistEntry, len(es))
	for _, e := range es {
		byHead[e.Head] = e
	}
	st.mu.Lock()
	st.ciHist = byHead
	st.mu.Unlock()
}

// mergeItems are the merge queue's For you rows (attention's: one per item,
// or one row that says why the queue is unknown); nothing without a reader.
func mergeItems(s snapshot) []attentionItem {
	in := attention.Inputs{Dispatch: s.dispatch, MergeRead: s.mergeQRead, Merge: s.mergeQ, MergeErr: s.mergeQErr}
	var out []attentionItem
	for _, it := range attention.Items(in, time.Now()) {
		out = append(out, fromAttention(s, it))
	}
	return out
}

// oneApproval: the item's head has one current approver (attention's).
func oneApproval(it bus.MergeItem) bool { return attention.OneApproval(it) }

// mergePage is an item's page: its fields, y the URL (or, on the local forge,
// the merge command), Y what the reviewers wrote.
func mergePage(rec bus.MergeQueueRecord, head string, width int) (title string, lines []Line, plain, thread string) {
	var it *bus.MergeItem
	rows := append(append([]bus.MergeItem{}, rec.Items...), rec.Blocked...) // a blocked row has its page (merge-ready §4)
	for i := range rows {
		if rows[i].Head == head {
			it = &rows[i]
		}
	}
	if it == nil {
		return "Merge", []Line{{S(RoleMuted, "no longer in the merge queue: merged, closed, pushed past or rejected")}}, "", ""
	}
	title = "Merge " + GlyphNone + " " + Preview(it.Branch)
	var f fields
	if it.Number > 0 {
		f.add("PR", S(RoleText, fmt.Sprintf("%d %s %s", it.Number, GlyphNone, Preview(it.Title))))
		if l := mergeLink(*it); l != "" {
			f.add("Link", S(RoleAccent, Preview(l)))
		}
	}
	f.add("Branch", S(RoleText, Preview(it.Branch)), S(RoleMuted, " at "+it.Head))
	var who []string
	var checks []string
	for _, a := range it.Approvals {
		who = append(who, a.Reviewer+" "+time.UnixMilli(a.At).Local().Format("01-02 15:04"))
		checks = append(checks, a.Reviewer+": "+a.Message)
	}
	f.add("Approved by", S(RoleOK, Preview(strings.Join(who, ", "))))
	if oneApproval(*it) {
		f.add("Approvals", S(RoleAccent, "1 approval"), S(RoleMuted, " (the current approver: "+Preview(it.Approvers[0])+")"))
	}
	f.add("Subject", S(RoleText, Preview(strings.Join(it.Subjects, ", "))))
	if l := guardrailLabel(*it); l != "" { // claude-bp §2.3: its merge takes the word guardrail
		paths := ""
		if len(it.Guardrail) > 0 {
			paths = ": " + strings.Join(it.Guardrail, ", ")
		}
		f.add("Guardrail", S(RoleAttention, l), S(RoleMuted, Preview(paths)))
	}
	src := rec.Source
	if rec.ItemsAt > 0 {
		src += ", read " + time.UnixMilli(rec.ItemsAt).Local().Format("15:04")
	}
	if rec.Reason != "" {
		src += " (the last pass failed: " + rec.Reason + ")"
	}
	f.add("Source", S(RoleMuted, Preview(src)))
	if n := rec.Unapproved; n > 0 {
		others := fmt.Sprintf("%d open PRs not on an approved head", n)
		if n == 1 {
			others = "1 open PR not on an approved head"
		}
		f.add("Others", S(RoleMuted, others+" (a newer push, no review, an approve no longer retained)"))
	}
	var b body
	b.join(mergeVerdict(*it, width)).text("\n\n")
	b.fields(&f, width)
	b.text("\n").seg(RoleMuted, "What the reviewers checked").text("\n")
	for _, c := range checks { // wrapped at the pane's width, never cut (merge-ready §5)
		b.join(wrapSpans([]mdSpan{{text: DetailText(c), role: RoleText}}, width, "", "  ")).text("\n")
	}
	plain = mergeLink(*it)
	if plain == "" && rec.Forge == "local" {
		base := rec.Base
		if base == "" {
			base = "main"
		}
		plain = "git switch " + base + " && git merge --no-ff " + it.Head
	}
	if plain == "" {
		plain = it.Branch
	}
	return title, b.Lines(), plain, strings.Join(checks, "\n")
}

// mergeRef is a merge row's name: PR <n>, or its branch (the git fallback).
func mergeRef(number int, branch string) string {
	if number > 0 {
		return fmt.Sprintf("PR %d", number)
	}
	return Preview(branch)
}

// mergeHeading is a merge row's heading in the popup (merge-ready §5): PR
// <n>, the verdict badge (● ready, or ▲ and the first reason) and its age.
func mergeHeading(it attentionItem, age string) Line {
	badge := S(RoleOK, GlyphWorking+" ready")
	if !it.Ready {
		why := "not ready"
		if len(it.Reasons) > 0 {
			why = it.Reasons[0]
		}
		badge = S(RoleAttention, GlyphBlocked+" "+Preview(why))
	}
	return Line{S(RoleText, mergeRef(it.Number, it.Branch)+"  "), badge, S(RoleMuted, "  "+age)}
}

// mergeTitleLines are a merge row's two text lines in the popup: its title
// (and the row's notes: one approval, as of a failed pass) wrapped to width,
// at most two lines, the second cut with … when more follows.
func mergeTitleLines(it attentionItem, width int) (Line, Line) {
	title := it.Text
	if it.Number > 0 {
		title = strings.TrimPrefix(strings.TrimPrefix(title, fmt.Sprintf("merge PR %d", it.Number)), ": ")
	} else { // the git fallback: the heading names the branch already
		title = strings.TrimPrefix(title, "merge "+it.Branch)
	}
	ls := wrapSpans([]mdSpan{{text: DetailText(strings.TrimSpace(title)), role: RoleText}}, width, "    ", "    ")
	switch {
	case len(ls) == 0:
		return nil, nil
	case len(ls) == 1:
		return ls[0], nil
	case len(ls) > 2:
		ls[1] = Line{S(RoleText, Truncate(ls[1].text()+" "+strings.TrimSpace(ls[2].text()), width))}
	}
	return ls[0], ls[1]
}

// mergeVerdict is the detail's first line (merge-ready §5): ● Ready to merge
// (its dim note, "no CI"), or ▲ Not ready: and every reason, wrapped.
func mergeVerdict(it bus.MergeItem, width int) []Line {
	if it.Ready {
		l := Line{S(RoleOK, GlyphWorking+" Ready to merge")}
		if it.Note != "" {
			l = append(l, S(RoleMuted, " ("+Preview(it.Note)+")"))
		}
		return []Line{l}
	}
	why := "not judged"
	if len(it.Reasons) > 0 {
		why = strings.Join(it.Reasons, "; ")
	}
	return wrapSpans([]mdSpan{{text: DetailText(GlyphBlocked + " Not ready: " + why), role: RoleAttention}}, width, "", "  ")
}
