package main

import (
	"context"
	"fmt"
	"io"
	"strings"

	"github.com/netbja/agent-bus-monitor/bus"
)

// runVerdictInconclusive is verdict … inconclusive (verdict-inconclusive §4):
// a review that could not finish, for a cause outside the change. It records
// the entry in the ledger, where it counts for nothing, and tells master in a
// report of its own. It closes no gate (the review is still owed) and sends
// no cmd on the challenge's ref: busmon reads any reply or verdict there as
// the challenge's answer. Exit 0 recorded, 1 a write failed, 2 no cause.
func runVerdictInconclusive(ctx context.Context, b *bus.Bus, reviewer, author, subject, ref, head, message string, out, errw io.Writer) int {
	message = strings.TrimSpace(message)
	if message == "" {
		fmt.Fprintln(errw, "verdict inconclusive: say what could not run, and why (\"bus-refused: the sandbox denied the disposable socket\")")
		return 2
	}
	authorProv, reviewerProv := verdictProviders(ctx, b, author, reviewer)
	if _, err := b.AppendVerdict(ctx, bus.Verdict{
		Subject: subject, Author: author, Reviewer: reviewer,
		Decision: bus.Inconclusive, Message: message, Ref: ref, Head: head,
		AuthorProvider: authorProv, ReviewerProvider: reviewerProv,
	}); err != nil {
		fmt.Fprintln(errw, "verdict inconclusive:", err)
		return 1
	}
	text := inconclusiveReport(reviewer, author, subject, ref, head, message)
	id, err := b.ReportActions(ctx, reviewer, bus.ReportNote, text, []string{"master"}, "", "", nil)
	if err != nil {
		fmt.Fprintf(errw, "inconclusive recorded on %s, but the report to master failed: %v\n", subject, err)
		return 1
	}
	if _, err := sendNotice(ctx, b, reviewer, "master", id, reportNotice(id, text), ""); err != nil {
		fmt.Fprintf(errw, "inconclusive recorded on %s and report %s published, but telling master failed: %v\n", subject, id, err)
		return 1
	}
	fmt.Fprintf(out, "inconclusive recorded on %s; the gate on %s stays open (the review is still owed)\n", subject, reviewer)
	return 0
}

// inconclusiveReport is the report to master: first line
// `<s>: INCONCLUSIVE (challenge <ref>, head <head8>): <cause>`, then who
// still owes whose review.
func inconclusiveReport(reviewer, author, subject, ref, head, message string) string {
	var at []string
	if ref != "" {
		at = append(at, "challenge "+ref)
	}
	if head != "" {
		at = append(at, "head "+head[:min(8, len(head))])
	} else {
		at = append(at, "no head")
	}
	cause, rest, _ := strings.Cut(message, "\n")
	s := fmt.Sprintf("%s: INCONCLUSIVE (%s): %s\n\n%s could not finish the review of %s's change. The verdict counts for nothing: an earlier verdict of %s's on %s stands, and the gate on %s stays open (the review is still owed). Once the cause is fixed, ask %s to finish on the same thread, not with a new challenge.",
		subject, strings.Join(at, ", "), cause, reviewer, author, reviewer, subject, reviewer, reviewer)
	if rest = strings.TrimSpace(rest); rest != "" {
		s += "\n\n" + message
	}
	return s
}
