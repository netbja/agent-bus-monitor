package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
)

// The reviewer's CLI (reviewer-acl-user §3, PR 3a): a process connected as
// rev:<p>:<role> cannot write the bus directly; verdict, gate close, report
// and reply go through its outbox, and it waits for the relay's answer:
// applied prints what the verb printed before and exits 0, refused prints
// the relay's reason and exits 1, no answer in relayWait says "queued, not
// applied yet" and exits 75 (the entry stays; the relay applies or refuses
// it later). A failed read of the answer is not known to be applied: exit 1.

// relayWait bounds the wait for the relay's answer (§3: 10 s).
var relayWait = 10 * time.Second

// relayAwait reads the answer; a test replaces it.
var relayAwait = (*bus.Bus).AwaitRelay

// exitQueued is a relayed verb whose answer did not come in time.
const exitQueued = 75

// relayedCommand: the commands a reviewer's CLI sends through its outbox
// (PR 3a). gate close's dry run reads only, and runs as before.
func relayedCommand(cmd string, rest []string) bool {
	switch cmd {
	case "verdict", "report", "reply":
		return true
	case "gate":
		return len(rest) > 0 && rest[0] == "close" && !hasBool(rest[1:], "--dry-run")
	}
	return false
}

func hasBool(args []string, name string) bool {
	_, ok := extractBool(append([]string(nil), args...), name)
	return ok
}

// errRelayUsage is a command line the relay would never take: exit 2,
// nothing written.
type errRelayUsage struct{ msg string }

func (e errRelayUsage) Error() string { return e.msg }

func relayUsage(format string, a ...any) error { return errRelayUsage{fmt.Sprintf(format, a...)} }

// runRelayed runs cmd as reviewer role through its outbox.
func runRelayed(ctx context.Context, b *bus.Bus, role, cmd string, rest []string, out, errw io.Writer) int {
	if role == bus.ReviewerAnonymous {
		fmt.Fprintf(errw, "agentbus: %s: this process connects as %s, which writes nothing (no reviewer user for its role in this project yet: ./setup.sh acl on adds it)\n", cmd, bus.ReviewerUser(b.Project(), role))
		return 1
	}
	verb, args, show, err := relayedEntry(role, cmd, rest)
	var u errRelayUsage
	if errors.As(err, &u) {
		fmt.Fprintln(errw, "agentbus: "+u.msg)
		return 2
	}
	if err != nil {
		fmt.Fprintln(errw, "agentbus: "+err.Error())
		return 1
	}
	if cmd == "report" {
		if note := reportShapeNote(args["message"]); note != "" {
			fmt.Fprintln(errw, note)
		}
	}
	if err := relayedCapCheck(ctx, verb, args, errw); err != nil {
		fmt.Fprintf(errw, "agentbus: %s: %v\n", cmd, err)
		return 1
	}
	id, err := b.SendOutbox(ctx, role, verb, args)
	if err != nil {
		fmt.Fprintf(errw, "agentbus: %s: writing the outbox of %s: %v\n", cmd, role, err)
		return 1
	}
	r, ok, err := relayAwait(b, ctx, role, id, relayWait)
	switch {
	case err != nil:
		fmt.Fprintf(errw, "agentbus: %s: entry %s is in the outbox of %s, but its answer cannot be read (%v): not known to be applied\n", cmd, id, role, err)
		return 1
	case !ok:
		fmt.Fprintf(errw, "agentbus: %s: queued, not applied yet: entry %s waits in the outbox of %s (the relay, in the dispatch service, applies or refuses it later; agentbus health shows the relay)\n", cmd, id, role)
		return exitQueued
	case r.State != bus.RelayApplied:
		fmt.Fprintf(errw, "agentbus: %s: refused by the relay: %s\n", cmd, r.Text)
		return 1
	}
	if show && r.Text != "" {
		fmt.Fprintln(out, r.Text)
	}
	return 0
}

// relayedEntry parses cmd's command line as the CLI does and returns the
// outbox entry the relay reads (bus/relay.go plan*), and whether the
// answer's text is printed (what the verb printed before).
func relayedEntry(role, cmd string, rest []string) (string, map[string]string, bool, error) {
	switch cmd {
	case "verdict":
		rest, findingRaw, findingSet := extractFinding(rest)
		rest, ref := extractFlag(rest, "--ref")
		rest, headFlag := extractFlag(rest, "--head")
		rest, pr := extractFlag(rest, "--pr")
		rest, subjectFlag := extractFlag(rest, "--subject")
		subject, err := resolveSubject(pr, subjectFlag)
		if err != nil {
			return "", nil, false, relayUsage("%v", err)
		}
		if len(rest) < 2 {
			return "", nil, false, relayUsage("usage: verdict (--pr N | --subject S) --ref R [--head SHA] [--finding <kind>[,<kind>...]] <author> <approve|reject|inconclusive> [message]")
		}
		author, decision := rest[0], rest[1]
		if decision != "approve" && decision != "reject" && decision != bus.Inconclusive {
			return "", nil, false, relayUsage("verdict decision must be approve, reject or inconclusive")
		}
		findings, ferr := findingsFor(decision, findingRaw, findingSet)
		if ferr != nil {
			return "", nil, false, relayUsage("%v", ferr)
		}
		head, err := verdictHeadFor(subject, decision, headFlag, func(s string) (string, error) { return resolveVerdictHead(".", s) })
		if err != nil {
			return "", nil, false, err
		}
		args := map[string]string{"subject": subject, "author": author, "decision": decision,
			"message": strings.Join(rest[2:], " "), "ref": ref, "head": head}
		if findings != nil {
			raw, _ := json.Marshal(findings) // a JSON array, as the ledger stores it (bus/relay.go planVerdict)
			args["findings"] = string(raw)
		}
		return "verdict", args, true, nil
	case "report":
		ra, err := parseReportArgs(rest)
		if err != nil {
			return "", nil, false, relayUsage("%v", err)
		}
		if ra.task != "" || ra.done || len(ra.actions) > 0 {
			return "", nil, false, relayUsage("report: --task, --done and --action are not relayed for a reviewer: report without them")
		}
		if len(ra.rest) < 2 {
			return "", nil, false, relayUsage("usage: report %s [--auto] [--needs answer|read] [--to <agent>]... <message>", role)
		}
		if ra.rest[0] != role {
			return "", nil, false, relayUsage("report: this process reports as %s, not %s", role, ra.rest[0])
		}
		for _, t := range ra.to {
			if !bus.ValidName(t) {
				return "", nil, false, relayUsage("report: --to %q: invalid agent name", t)
			}
			if err := refuseAnonymousTarget(t); err != nil {
				return "", nil, false, relayUsage("report: --to: %v", err)
			}
		}
		kind := bus.ReportNote
		if ra.auto {
			kind = bus.ReportAuto
		}
		args := map[string]string{"message": strings.Join(ra.rest[1:], " "), "kind": kind, "needs": ra.needs}
		if len(ra.to) > 0 {
			args["to"] = strings.Join(ra.to, ",")
		}
		return "report", args, true, nil
	case "reply":
		rest, ref := extractFlag(rest, "--ref")
		if ref == "" || len(rest) < 2 {
			return "", nil, false, relayUsage("usage: reply --ref R <target> <message>")
		}
		if err := refuseAnonymousTarget(rest[0]); err != nil {
			return "", nil, false, relayUsage("reply: %v", err)
		}
		return "reply", map[string]string{"ref": ref, "target": rest[0], "message": strings.Join(rest[1:], " ")}, false, nil
	case "gate":
		args := rest[1:] // after "close"
		args, note := extractFlag(args, "--note")
		args, as := extractFlag(args, "--as")
		args, subject := extractFlag(args, "--subject")
		args, by := extractFlag(args, "--by")
		args, mine := extractBool(args, "--mine")
		if as != "" || subject != "" || by != "" || mine {
			return "", nil, false, relayUsage("gate close: a reviewer closes one gate it opened: gate close <agent> <ref> --note <text> (--as, --subject, --by and --mine are not relayed)")
		}
		if len(args) != 2 {
			return "", nil, false, relayUsage("usage: gate close <agent> <ref> --note <text>")
		}
		if strings.TrimSpace(note) == "" {
			return "", nil, false, relayUsage("gate close: --note is required (it is the audit trace)")
		}
		return "gate-close", map[string]string{"agent": args[0], "ref": args[1], "note": note}, true, nil
	}
	return "", nil, false, fmt.Errorf("%s is not relayed", cmd)
}

// relayedFailure: err is the relay's refusal of a write, its outbox entry
// not answered in time, the relay not reached (outbox not written, answer
// not read), or its applied record not read back (PR 3b: the bus writers relay a reviewer's own
// writes): the relay's outcome, never a usage error.
func relayedFailure(err error) bool {
	var refused bus.RelayRefusedError
	return errors.Is(err, bus.ErrRelayQueued) || errors.Is(err, bus.ErrRelayFailed) || errors.Is(err, bus.ErrRelayedUnread) || errors.As(err, &refused)
}

// relayedExit is a failed write's exit: exitQueued when its outbox entry is
// not answered yet, as 3a's verbs; 1 otherwise.
func relayedExit(err error) int {
	if errors.Is(err, bus.ErrRelayQueued) {
		return exitQueued
	}
	return 1
}
