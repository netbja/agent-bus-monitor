package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/dispatch"
)

// reportHeadline is what the table shows of a report (report-one-row §4):
// the headline of its full text when it keeps one, else of its preview; the
// preview when it has none.
func reportHeadline(e bus.Event) string {
	text := e.Message
	if e.Full != "" {
		text = e.Full
	}
	if h := bus.ReportHeadline(text); h != "" {
		return bus.SanitizeReportMessage(h)
	}
	return e.Message
}

// reportsTable renders recent reports one line each (oldest→newest). A report that
// retained a full text (Full non-empty) gets a compact "(+N)" marker (N = full
// rune length) signalling `agentbus reports <id>` shows more.
func reportsTable(evs []bus.Event) string {
	var sb strings.Builder
	for _, e := range evs {
		fmt.Fprintf(&sb, "%s  %-12s %-5s %q", e.ID, e.Agent, e.RKind, reportHeadline(e))
		if e.Full != "" {
			fmt.Fprintf(&sb, "  (+%d)", len([]rune(e.Full)))
		}
		if e.TextComplete == "" {
			sb.WriteString("  [completeness unknown]")
		} else if e.TextComplete == "no" {
			sb.WriteString("  [truncated at publication]")
		}
		sb.WriteByte('\n')
	}
	return sb.String()
}

// reportDetail returns the full retained text of a report (Full when present, else
// the preview Message) — the payload of `agentbus reports <id>`.
func reportDetail(e bus.Event) string {
	body := e.Message
	if e.Full != "" {
		body = e.Full
	}
	if e.TextComplete == "" {
		return "[completeness unknown: legacy entry]\n" + body
	}
	if e.TextComplete == "no" {
		return "[truncated at publication]\n" + body
	}
	return body
}

// reportNotice is the directive report --to sends: the report's id (its full
// text is "agentbus reports <id>") and its headline (bus.ReportHeadline,
// report-one-row §4), else its first line; sanitised and cut at 300 runes.
func reportNotice(id, msg string) string { return bus.ReportNoticeText(id, msg) }

// sendNotice sends report --to's notice (a seam for the failure test).
var sendNotice = func(ctx context.Context, b *bus.Bus, from, to, id, text, needs string) (string, error) {
	return b.ReportNotice(ctx, from, to, id, text, needs)
}

// reportArgs are a report's flags, parsed; rest is what is left, the author
// first. The caller binding reads the author from here, as sendReport does
// (codex-auto-approve §4 A).
type reportArgs struct {
	auto, done bool
	task       string
	commit     string // --done: the commit the check passed at
	noCode     string // --done: why the task changed no code
	needs      string
	to         []string
	actions    []bus.ReportAction
	rest       []string
}

func parseReportArgs(rest []string) (reportArgs, error) {
	rest, auto := extractBool(rest, "--auto")
	rest, done := extractBool(rest, "--done")
	rest, task := extractFlag(rest, "--task")
	if slices.Contains(rest, "--task") {
		return reportArgs{}, errors.New("report: --task takes one value, the request's task, once")
	}
	if done && task == "" {
		return reportArgs{}, errors.New("report: --done needs --task <task>")
	}
	rest, commit := extractFlag(rest, "--commit")
	rest, noCode := extractFlag(rest, "--no-code")
	if (commit != "" || noCode != "") && !done {
		return reportArgs{}, errors.New("report: --commit and --no-code go with --done")
	}
	if commit != "" && !commitRE.MatchString(commit) {
		return reportArgs{}, fmt.Errorf("report: --commit wants 7 to 40 lowercase hex digits, got %q", commit)
	}
	if task != "" && !bus.ValidName(task) {
		return reportArgs{}, fmt.Errorf("report: --task %q: invalid task name", task)
	}
	rest, needs := extractFlag(rest, "--needs")
	if !bus.ValidNeeds(needs) {
		return reportArgs{}, fmt.Errorf("report: --needs %q: answer or read", needs)
	}
	if slices.Contains(rest, "--needs") { // no value after it, or given twice: never a report needing nothing (reviewer-codex)
		return reportArgs{}, errors.New("report: --needs takes one value, answer or read, once")
	}
	var to []string
	for {
		var t string
		if rest, t = extractFlag(rest, "--to"); t == "" {
			break
		}
		to = append(to, t)
	}
	var actions []bus.ReportAction
	for {
		var a string
		if rest, a = extractFlag(rest, "--action"); a == "" {
			break
		}
		act, err := bus.ParseReportAction(a)
		if err != nil {
			return reportArgs{}, fmt.Errorf("report: --action: %w", err)
		}
		actions = append(actions, act)
	}
	if len(actions) > bus.ReportActionsMax {
		return reportArgs{}, fmt.Errorf("report: --action: at most %d", bus.ReportActionsMax)
	}
	if slices.Contains(rest, "--action") { // no value after it: never a report silently without its action
		return reportArgs{}, errors.New("report: --action takes <kind>:<arg>: open:<id> or reply:<text>")
	}
	return reportArgs{auto: auto, done: done, task: task, commit: commit, noCode: noCode, needs: needs, to: to, actions: actions, rest: rest}, nil
}

// sendReport is `agentbus report <agent> [--auto] [--needs answer|read] [--to <name>]...
// [--task <t> [--done]] [--action <kind>:<arg>]... <message>`: the report (with up to
// three suggested actions, status-summary §5.4), its addressees named on it
// (busmon-reply-target), then one notice per addressee, since a report wakes
// nobody. It returns the entry id. --task (board-drift §4) names the tracked
// request: checked before anything is published (a refusal publishes
// nothing), then noted on it (reported_at, report_id). --done also completes
// it, as request done, with the report's first line and "(report <id>)";
// checked first too, so a refused done publishes nothing, but a done refused
// after the report (a change in between) leaves the report standing and
// returns its id with the error.
func sendReport(ctx context.Context, b *bus.Bus, rest []string, stderr io.Writer) (string, error) {
	ra, err := parseReportArgs(rest)
	if err != nil {
		return "", err
	}
	auto, done, task, needs, to, actions := ra.auto, ra.done, ra.task, ra.needs, ra.to, ra.actions
	rest = ra.rest
	if err := replyActionsByMaster(ctx, b, actions, rest, os.Getenv); err != nil {
		return "", err
	}
	if len(rest) < 2 {
		return "", errors.New("usage: report <agent> [--auto] [--needs answer|read] [--to <agent>]... [--task <task> [--done [--commit <sha> | --no-code <why>]]] [--action open:<id>|reply:<text>]... <message>")
	}
	for _, t := range to {
		if !bus.ValidName(t) {
			return "", fmt.Errorf("report: --to %q: invalid agent name", t)
		}
		if err := refuseAnonymousTarget(t); err != nil { // nothing is addressed to anonymous (P2-11)
			return "", fmt.Errorf("report: --to: %w", err)
		}
	}
	kind := bus.ReportNote
	if auto {
		kind = bus.ReportAuto
	}
	msg := strings.Join(rest[1:], " ")
	if note := reportShapeNote(msg); note != "" {
		fmt.Fprintln(stderr, note)
	}
	var steps bus.StepsJudged
	if task != "" {
		if err := b.CheckReportTask(ctx, task, rest[0], done); err != nil {
			return "", fmt.Errorf("report: --task %s: %w", task, err)
		}
	}
	var suffix string
	if done { // its check and open steps judged before anything is published (sibling-enforce §3.1, claude-bp §1.1)
		var pending, from string
		var err error
		if suffix, err = checkDone(ctx, b, rest[0], ra.commit, ra.noCode); err != nil {
			return "", fmt.Errorf("report: --done %s: %w", task, err)
		}
		if steps, pending, from, err = judgeDone(ctx, b, rest[0], task); err != nil {
			return "", fmt.Errorf("report: --done %s: %w", task, err)
		}
		if pending != "" {
			return "", fmt.Errorf("report: --done %s: step %s of %s is not merged yet: done once it merges, or ask %s to abandon it", task, pending, task, from)
		}
	}
	id, err := b.ReportActions(ctx, rest[0], kind, msg, to, needs, task, actions)
	if err != nil {
		return "", err
	}
	if task != "" {
		if err := b.NoteRequest(ctx, task, rest[0], id); err != nil {
			return id, fmt.Errorf("report %s published, but noting it on %s failed: %w", id, task, err)
		}
	}
	for _, t := range to {
		if _, err := sendNotice(ctx, b, rest[0], t, id, reportNotice(id, msg), needs); err != nil {
			why := fmt.Sprintf("report %s published, but telling %s failed: %v", id, t, err)
			if done {
				why += "; request done " + task + " not run"
			}
			return id, errors.New(why) // the report stands: its id is printed (reviewer-codex)
		}
	}
	if done {
		first := strings.TrimSpace(strings.SplitN(msg, "\n", 2)[0])
		if _, err := b.CompleteRequestSteps(ctx, task, rest[0], first+" (report "+id+")"+suffix, ra.commit, "", steps); err != nil {
			return id, fmt.Errorf("report %s published, but request done %s was refused: %w", id, task, err)
		}
		auditStepsMerged(ctx, b, rest[0], task, steps)
	}
	return id, nil
}

// replyActionsByMaster refuses a reply action on a report that is not
// master's own (status-summary §5.4, reviewer-codex): busmon offers a reply
// only on master's reports, so one is written only under master's name, by
// master's launch (AGENT_BUS_AGENT=master), and from a process that runs
// under master's verified client (masterLaunch): an AGENT_BUS_AGENT set by
// hand in another agent's terminal does not pass. An open action is
// anyone's. An agent writing the entry straight to the broker (the shared
// agent ACL user) is the residual §5.4 names: busmon then sends at most a
// human=yes draft, never typed, to master itself.
func replyActionsByMaster(ctx context.Context, b *bus.Bus, actions []bus.ReportAction, rest []string, getenv func(string) string) error {
	if !slices.ContainsFunc(actions, func(a bus.ReportAction) bool { return a.Kind == bus.ActionReply }) {
		return nil
	}
	if len(rest) == 0 || rest[0] != "master" || agentIdentity(getenv) != "master" {
		return errors.New("report: --action reply: only master offers a reply, on its own report and from its own launch (AGENT_BUS_AGENT=master); use open:<id>")
	}
	if err := masterLaunch(ctx, b); err != nil {
		return fmt.Errorf("report: --action reply: %w; use open:<id>", err)
	}
	return nil
}

// masterLaunch proves this process runs under master's verified client:
// the pid, start and boot id {p}:agents holds for master (written only
// through putSnapshot, from the holder's proof) are this host's and alive,
// and that pid is an ancestor of this process. The process tree is the trusted source; no
// variable the caller sets stands in for it. A seam for the tests.
var masterLaunch = func(ctx context.Context, b *bus.Bus) error {
	snaps, err := b.Agents(ctx)
	if err != nil {
		return fmt.Errorf("master's identity unreadable: %w", err)
	}
	s, ok := snaps["master"]
	if !ok || s.PID <= 0 || s.PIDStart == 0 {
		return errors.New("master has no verified process")
	}
	// A pid and its start name one process on one host only (dispatch/ident.go):
	// a remote master's pid can match an unrelated local one (reviewer-codex).
	if here, err := dispatch.BootID(); err != nil || s.BootID != here { // BootID errors rather than return "": an empty one never matches
		return errors.New("master's verified process is not on this host")
	}
	if start, err := dispatch.ProcStart(s.PID); err != nil || start != s.PIDStart {
		return errors.New("master's verified process is not running")
	}
	if _, ok := dispatch.AncestorAmong([]int{s.PID}, os.Getpid()); !ok {
		return errors.New("this process does not run under master's verified client")
	}
	return nil
}
