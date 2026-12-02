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
// the challenge's answer. Exit 0 recorded, 1 a write failed, 2 no cause or
// no --ref (the challenge whose review is still owed).
func runVerdictInconclusive(ctx context.Context, b *bus.Bus, reviewer, author, subject, ref, head, message string, out, errw io.Writer) int {
	message, ref = strings.TrimSpace(message), strings.TrimSpace(ref)
	if message == "" {
		fmt.Fprintln(errw, "verdict inconclusive: say what could not run, and why (\"bus-refused: the sandbox denied the disposable socket\")")
		return 2
	}
	if ref == "" {
		fmt.Fprintln(errw, "verdict inconclusive: --ref <challenge id> is required: it names the review still owed")
		return 2
	}
	stands := standingLine(ctx, b, reviewer, subject)
	authorProv, reviewerProv := verdictProviders(ctx, b, author, reviewer)
	if _, err := b.AppendVerdict(ctx, bus.Verdict{
		Subject: subject, Author: author, Reviewer: reviewer,
		Decision: bus.Inconclusive, Message: message, Ref: ref, Head: head,
		AuthorProvider: authorProv, ReviewerProvider: reviewerProv,
	}); err != nil {
		fmt.Fprintln(errw, "verdict inconclusive:", err)
		return 1
	}
	text := inconclusiveReport(reviewer, author, subject, ref, head, message, stands)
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

// inconclusiveLedger reads the subject's ledger (a seam for the failed read).
var inconclusiveLedger = func(ctx context.Context, b *bus.Bus, subject string) ([]bus.Verdict, error) {
	return b.Verdicts(ctx, subject)
}

// standingLine says what of reviewer's stands on subject: its latest
// conclusive verdict, or none. A failed read says so, never "none".
func standingLine(ctx context.Context, b *bus.Bus, reviewer, subject string) string {
	vs, err := inconclusiveLedger(ctx, b, subject)
	if err != nil {
		return fmt.Sprintf("whether an earlier verdict of %s's on %s stands could not be read (%v): ask agentbus verdicts --subject %s.", reviewer, subject, err, subject)
	}
	var last *bus.Verdict
	for _, v := range bus.Conclusive(vs) {
		if v.Reviewer == reviewer {
			last = &v
		}
	}
	if last == nil {
		return fmt.Sprintf("%s has no earlier verdict on %s.", reviewer, subject)
	}
	at := ""
	if last.Head != "" {
		at = " at " + last.Head[:min(12, len(last.Head))]
	}
	return fmt.Sprintf("%s's %s%s on %s stands.", reviewer, last.Decision, at, subject)
}

// inconclusiveReport is the report to master: first line
// `<s>: INCONCLUSIVE (challenge <ref>, head <head8>): <cause>`, then who
// still owes whose review and what of the reviewer's stands.
func inconclusiveReport(reviewer, author, subject, ref, head, message, stands string) string {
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
	s := fmt.Sprintf("%s: INCONCLUSIVE (%s): %s\n\n%s could not finish the review of %s's change. The verdict counts for nothing: %s The gate on %s stays open (the review is still owed). Once the cause is fixed, ask %s to finish on the same thread, not with a new challenge.",
		subject, strings.Join(at, ", "), cause, reviewer, author, stands, reviewer, reviewer)
	if rest = strings.TrimSpace(rest); rest != "" {
		s += "\n\n" + message
	}
	return s
}
