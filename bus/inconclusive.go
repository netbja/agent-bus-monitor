package bus

import (
	"fmt"
	"strings"
)

// The inconclusive verdict's report to master (verdict-inconclusive §4),
// here so the CLI and the relay (reviewer-acl-user §3, 2b) say it the same.

// StandingText says what of reviewer's stands on subject in vs (its
// ledger): its latest conclusive verdict, or none.
func StandingText(vs []Verdict, reviewer, subject string) string {
	var last *Verdict
	for _, v := range Conclusive(vs) {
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

// InconclusiveReport is the report to master: first line
// `<s>: INCONCLUSIVE (challenge <ref>, head <head8>): <cause>`, then who
// still owes whose review and what of the reviewer's stands.
func InconclusiveReport(reviewer, author, subject, ref, head, message, stands string) string {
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
