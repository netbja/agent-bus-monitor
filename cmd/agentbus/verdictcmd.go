package main

import (
	"context"
	"fmt"
	"io"
	"strings"

	"github.com/netbja/agent-bus-monitor/bus"
)

// runVerdict is agentbus verdict: it records what a reviewer says of an
// author's work, tells the author, and closes the gates it answers. The
// reviewer's name is read here (senderIdentity), never handed in: this file
// and those it calls decide whose approval the ledger holds, and are class
// risky (review.NeverSmall). bindRulesCaller has taken --as and proved a rules
// role's session before. Exit 0 recorded, 1 refused or a write failed; an
// inconclusive has its own codes.
func runVerdict(ctx context.Context, b *bus.Bus, getenv func(string) string, rest []string, out, errw io.Writer) int {
	refuse := func(why string) int {
		fmt.Fprintln(errw, "error: "+why)
		return 1
	}
	self, _ := senderIdentity(getenv)
	rest, findingRaw, findingSet := extractFinding(rest)
	rest, ref := extractFlag(rest, "--ref")
	rest, headFlag := extractFlag(rest, "--head")
	rest, pr := extractFlag(rest, "--pr")
	rest, subjectFlag := extractFlag(rest, "--subject")
	subject, err := resolveSubject(pr, subjectFlag)
	if err != nil {
		return refuse(err.Error())
	}
	if len(rest) < 2 {
		return refuse("usage: verdict [--as <you>] (--pr N | --subject S) [--ref R] [--head SHA] [--finding <kind>[,<kind>...]] <author> <approve|reject|inconclusive> [message]")
	}
	author, decision := rest[0], rest[1]
	if decision != "approve" && decision != "reject" && decision != bus.Inconclusive {
		return refuse("verdict decision must be approve, reject or inconclusive")
	}
	findings, err := findingsFor(decision, findingRaw, findingSet)
	if err != nil {
		return refuse(err.Error())
	}
	head, err := verdictHeadFor(subject, decision, headFlag, func(s string) (string, error) { return resolveVerdictHead(".", s) })
	if err != nil {
		return refuse(err.Error())
	}
	if err := verdictAuthorCheck(ctx, b, self, author, ref); err != nil {
		return refuse(err.Error())
	}
	rationale := strings.Join(rest[2:], " ")
	if decision == bus.Inconclusive { // verdict-inconclusive §4: no cmd on the ref, no gate closed
		return runVerdictInconclusive(ctx, b, self, author, subject, ref, head, rationale, out, errw)
	}
	cmdMsg := decision
	if rationale != "" {
		cmdMsg += ": " + rationale
	}
	if err := bus.ValidateText(cmdMsg, bus.CmdMaxRunes); err != nil {
		return refuse(err.Error())
	}
	// 1. Durable ledger entry — always, including self-approvals (the
	//    independence rule is enforced at read time, not here).
	authorProv, selfProv := verdictProviders(ctx, b, author, self)
	if _, err := b.AppendVerdict(ctx, bus.Verdict{
		Subject: subject, Author: author, Reviewer: self,
		Decision: decision, Message: rationale, Ref: ref, Head: head, Findings: findings,
		AuthorProvider: authorProv, ReviewerProvider: selfProv,
	}); err != nil {
		return refuse(err.Error())
	}
	// 2. Live notification on :cmd so busmon and the author see it (as before).
	if _, err := b.Cmd(ctx, self, author, bus.CmdVerdict, ref, cmdMsg); err != nil {
		return refuse(err.Error())
	}
	// 3. Gate resolution, best-effort: the gates opened on this reviewer for
	//    the subject or the ref, else the author's gate named by --ref. A
	//    missing/stale ref is a notice, not a fatal error — that is what lets
	//    a cmd-requested review (no challenge) still be recorded.
	for _, msg := range verdictGates(ctx, b, author, self, subject, ref) {
		fmt.Fprintln(errw, msg)
	}
	fmt.Fprintf(out, "verdict recorded: %s %s on %s\n", decision, subject, author)
	return 0
}

// resolveSubject maps the --pr / --subject flags to a single subject key.
// Exactly one must be set: --pr N becomes "pr:N"; --subject S is used verbatim.
func resolveSubject(pr, subject string) (string, error) {
	pr = strings.TrimSpace(pr)
	subject = strings.TrimSpace(subject)
	switch {
	case pr != "" && subject != "":
		return "", fmt.Errorf("pass only one of --pr or --subject")
	case pr != "":
		return "pr:" + pr, nil
	case subject != "":
		return subject, nil
	default:
		return "", fmt.Errorf("a subject is required: pass --pr N or --subject S")
	}
}
