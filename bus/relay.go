package bus

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/netbja/agent-bus-monitor/broker"
	"github.com/netbja/agent-bus-monitor/health"
)

// The relay (reviewer-acl-user §3, PR 2a): a reviewer role's ACL user writes
// only its outbox, {p}:outbox:<role>; the dispatcher reads it and makes the
// real writes, each under its lease, as the outbox's owner. A payload's
// from, agent or by is never read: the owner is the key's. Each entry is
// answered once in {p}:outbox:<role>:result (entry id → applied or refused,
// and a text), in the same change as its writes, so an entry relayed again
// after a crash is applied once. A refusal is audited (action relay).
//
// Relayed: verdict (approve, reject, inconclusive), gate-close and report
// (2a); reply, status, turn, prove-session and the owner's own keys
// (relaystatus.go, relayown.go), the delivery marks (relaydelivery.go) and
// the inbox fill (inbox.go) (2b). Any other verb is refused.

// OutboxKey is a reviewer role's outbox, its ACL user's only write key.
func OutboxKey(project, role string) string { return project + ":outbox:" + role }

// OutboxResultKey is the relay's answers to role's outbox entries, kind
// outbox:*:result in keyKinds (one format: the kind scan reads a trailing
// + ":x" as a kind of its own).
func OutboxResultKey(project, role string) string {
	return fmt.Sprintf("%s:outbox:%s:result", project, role)
}

// InboxKey is the stream the relay fills with a reviewer's addressed
// entries (step 2b), consumed only by its owner.
func InboxKey(project, role string) string { return project + ":inbox:" + role }

const verdictsKey broker.Key = "verdicts"

func outboxKey(role string) broker.Key { return broker.Key("outbox:" + role) }
func outboxResultKey(role string) broker.Key {
	return broker.Key(fmt.Sprintf("outbox:%s:result", role))
}
func inboxKey(role string) broker.Key { return broker.Key("inbox:" + role) }

// The relay's answers.
const (
	RelayApplied = "applied"
	RelayRefused = "refused"
)

// RelayResult is one entry's answer: its state, a text (what the CLI
// prints: the reason of a refusal, the report's id...), Redis TIME in ms.
type RelayResult struct {
	State string `json:"state"`
	Text  string `json:"text"`
	At    string `json:"at"`
}

// OutboxEntry is one outbox entry as the relay reads it: the owner is the
// key's role; Args are the payload's arguments, Bad why they could not be
// read.
type OutboxEntry struct {
	ID, Owner, Verb string
	Args            map[string]string
	Bad             string
}

// OutboxAfter is role's outbox entries after cursor, oldest first, at most
// n, and the last id read (cursor when none).
func (b *Bus) OutboxAfter(ctx context.Context, role, cursor string, n int64) ([]OutboxEntry, string, error) {
	if !ValidName(role) {
		return nil, cursor, fmt.Errorf("relay: invalid role %q", role)
	}
	msgs, err := b.k.Read(ctx, broker.ReadRequest{After: []broker.From{{Journal: outboxKey(role), ID: cursor}}, Limit: int(n)})
	if err != nil {
		return nil, cursor, err
	}
	var out []OutboxEntry
	for _, m := range msgs {
		e := OutboxEntry{ID: m.ID, Owner: role, Verb: m.Fields["verb"]}
		if raw := m.Fields["args"]; raw != "" {
			if err := json.Unmarshal([]byte(raw), &e.Args); err != nil {
				e.Bad = "its args are not a JSON object of strings"
			}
		}
		out = append(out, e)
		cursor = m.ID
	}
	return out, cursor, nil
}

// RelayResultOf is the relay's answer to role's entry id, ok false when it
// has none yet.
func (b *Bus) RelayResultOf(ctx context.Context, role, id string) (RelayResult, bool, error) {
	got, err := b.k.Get(ctx, broker.Fields(outboxResultKey(role), id))
	if err != nil {
		return RelayResult{}, false, err
	}
	raw, ok := got.Found[0].Fields[id]
	if !ok {
		return RelayResult{}, false, nil
	}
	var r RelayResult
	if err := json.Unmarshal([]byte(raw), &r); err != nil {
		return RelayResult{}, false, fmt.Errorf("relay: result %s: %w", id, err)
	}
	return r, true, nil
}

// relayPlan is what the relay does for one entry: refuse it with Refuse, or do
// its writes and answer applied with Text, or with the id of one of them.
type relayPlan struct {
	Refuse string
	still  []broker.Guard    // what the plan read: one that no longer holds refuses the entry
	whys   []string          // with its reason here
	closes map[string]string // the owner's gates it closes, each only while it holds this
	writes []broker.Write
	Text   string
	id     broker.Text // the Ref whose id is the answer's text, when there is one
}

// while makes the plan hold only while g does; it refuses the entry with why.
func (p *relayPlan) while(g broker.Guard, why string) {
	p.still, p.whys = append(p.still, g), append(p.whys, why)
}

func (p *relayPlan) write(w ...broker.Write) { p.writes = append(p.writes, w...) }

// add is write of one entry; it returns the entry's id, for a later write.
func (p *relayPlan) add(w broker.Write) broker.Text {
	p.write(w)
	return broker.Ref(len(p.writes) - 1)
}

// audit writes e's line about the entry of this id; an e that is refused refuses
// the outbox's entry.
func (p *relayPlan) audit(e AuditEntry, about broker.Text) error {
	e.Ref = "-"
	line, err := auditLine(e, AuditRetention(os.Getenv))
	if err != nil {
		return err
	}
	pairWith(line.Entry, "ref", about)
	p.write(line)
	return nil
}

// pairWith gives the entry's field name another value.
func pairWith(entry []broker.Pair, name string, v broker.Text) {
	entry[slices.IndexFunc(entry, func(p broker.Pair) bool { return p.Name == name })].Value = v
}

// pairs is values as an entry's fields, in the order of their names.
func pairs(values map[string]string) []broker.Pair {
	var out []broker.Pair
	for _, f := range slices.Sorted(maps.Keys(values)) {
		out = append(out, broker.F(f, values[f]))
	}
	return out
}

// appendActivity is an entry of the journal k, kept as the activity is.
func appendActivity(k broker.Key, values map[string]string) broker.Write {
	return broker.Append(k, broker.AppendOptions{Keep: broker.KeepActivity}, pairs(values)...)
}

func refuse(format string, a ...any) relayPlan { return relayPlan{Refuse: fmt.Sprintf(format, a...)} }

// relayNever are the verbs of the table's last row, said as such.
var relayNever = map[string]bool{"request": true, "ask": true, "plan": true, "deliver": true, "merge-queue": true, "board": true, "merge": true, "push": true}

// relayPlan reads what the entry's verb needs and plans it. An error is a
// read that failed: the entry is left for the next pass, never refused.
func (b *Bus) relayPlan(ctx context.Context, e OutboxEntry, host HostProc) (relayPlan, error) {
	if !ValidName(e.Owner) {
		return relayPlan{}, fmt.Errorf("relay: invalid owner %q", e.Owner)
	}
	if e.Bad != "" {
		return refuse("%s %s: %s", e.Verb, e.ID, e.Bad), nil
	}
	switch e.Verb {
	case "verdict":
		return b.planVerdict(ctx, e)
	case "gate-close":
		return b.planGateClose(ctx, e)
	case "report":
		return b.planReport(e), nil
	case "reply":
		return b.planReply(ctx, e)
	case "status":
		return b.planStatus(ctx, e, host)
	case "turn":
		return b.planTurn(ctx, e)
	case "prove-session":
		return b.planProveSession(ctx, e)
	case "handoff":
		return b.planHandoff(ctx, e)
	case "checkback":
		return b.planCheckback(ctx, e)
	case "background":
		return b.planBackground(e), nil
	case "bgtasks":
		return b.planBgTasks(ctx, e)
	case "helpers":
		return b.planHelpers(e)
	case "usage":
		return b.planUsage(e)
	case "resume":
		return b.planResume(ctx, e)
	case "delivery":
		return b.planDelivery(ctx, e)
	}
	if relayDispatcherOnly[e.Verb] != "" {
		return refuse("verb %q is not relayed: no agent writes it (%s)", e.Verb, relayDispatcherOnly[e.Verb]), nil
	}
	if relayNever[e.Verb] {
		return refuse("verb %q is not relayed: a reviewer never does it", e.Verb), nil
	}
	return refuse("verb %q is not relayed", e.Verb), nil
}

func (b *Bus) planVerdict(ctx context.Context, e OutboxEntry) (relayPlan, error) {
	a := e.Args
	v := Verdict{Subject: a["subject"], Author: a["author"], Reviewer: e.Owner, Decision: a["decision"], Message: a["message"], Ref: a["ref"], Head: a["head"]}
	if v.Decision != "approve" && v.Decision != "reject" && v.Decision != Inconclusive {
		return refuse("verdict decision must be approve, reject or inconclusive"), nil
	}
	// The findings (code-intel-suggest §4.1): a JSON array of kinds, checked by
	// validate like the direct path's; an entry written by hand is trusted no more.
	if raw, present := a["findings"]; present {
		kinds, ok := decodeFindings(raw)
		if !ok {
			return refuse("verdict findings must be a JSON array of kinds: %s", FindingsUsage()), nil
		}
		v.Findings = kinds
	}
	if err := v.validate(); err != nil {
		return refuse("%v", err), nil
	}
	head, err := VerdictHead(v.Subject, v.Decision, v.Head) // the CLI's rule (security r1 F1)
	if err != nil {
		return refuse("%v", err), nil
	}
	v.Head = head
	if v.Ref == "" {
		return refuse("no open challenge: a verdict needs the ref of a challenge on %s", e.Owner), nil
	}
	meta, open, err := b.gate(ctx, e.Owner, v.Ref)
	if err != nil {
		return relayPlan{}, err
	}
	if !open {
		return refuse("no open challenge %s on %s", v.Ref, e.Owner), nil
	}
	g := ParseGateMeta(meta)
	if g.Subject != v.Subject {
		return refuse("challenge %s on %s is for subject %q, not %q", v.Ref, e.Owner, g.Subject, v.Subject), nil
	}
	if !ChallengeAuthorOK(g.Challenger, v.Author) {
		return refuse("challenge %s was opened by %s (the challenger), not %s", v.Ref, g.Challenger, v.Author), nil
	}
	cmdMsg := v.Decision
	if v.Message != "" {
		cmdMsg += ": " + v.Message
	}
	if err := ValidateText(cmdMsg, CmdMaxRunes); err != nil {
		return refuse("%v", err), nil
	}
	if err := CheckBody(ctx, CapVerdict, "verdict", cmdMsg, false); err != nil { // the reviewer's CLI warned before its outbox write
		return refuse("%v", err), nil
	}
	if agents, err := b.Agents(ctx); err == nil {
		v.AuthorProvider = ProviderFor(agents[v.Author].Client, agents[v.Author].Provider)
		v.ReviewerProvider = ProviderFor(agents[e.Owner].Client, agents[e.Owner].Provider)
	} else {
		return relayPlan{}, err
	}
	if v.Decision == Inconclusive {
		return b.planInconclusive(ctx, e, v, meta)
	}
	closing, err := b.reviewGatesToClose(ctx, e.Owner, v.Author, v.Subject, v.Ref)
	if err != nil {
		return relayPlan{}, err
	}
	p := relayPlan{closes: closing, Text: fmt.Sprintf("verdict recorded: %s %s on %s", v.Decision, v.Subject, v.Author)}
	if err := p.verdict(v, meta); err != nil {
		return refuse("%v", err), nil
	}
	p.write(appendCmd(cmdAbout(v.Ref, e.Owner, v.Author, CmdVerdict, cmdMsg)...))
	return p, nil
}

// verdict writes v in the ledger with its audit line, while the challenge it
// answers holds meta.
func (p *relayPlan) verdict(v Verdict, meta string) error {
	p.while(broker.FieldIs(gateKey(v.Reviewer), v.Ref, meta), "challenge "+v.Ref+" on "+v.Reviewer+" closed or changed meanwhile")
	id := p.add(broker.Append(verdictsKey, broker.AppendOptions{Keep: broker.KeepLast, Last: int64(verdictMaxLen())}, pairs(verdictValues(v))...))
	detail := "on " + v.Author + "'s work"
	if v.Head != "" {
		detail += ", head " + v.Head[:8]
	}
	return p.audit(AuditEntry{Action: v.Decision, Actor: v.Reviewer, Target: v.Subject, Outcome: AuditOK, Detail: detail}, id)
}

// gate is what agent's gate holds for ref, open false when it holds nothing.
func (b *Bus) gate(ctx context.Context, agent, ref string) (meta string, open bool, err error) {
	got, err := b.k.Get(ctx, broker.Fields(gateKey(agent), ref))
	if err != nil {
		return "", false, err
	}
	meta, open = got.Found[0].Fields[ref]
	return meta, open, nil
}

// planInconclusive is verdict … inconclusive's writes (2b), the CLI's: the
// ledger entry and its audit line, the report to master with its notice
// (ref = the report id), the owner's hand-off voided; no gate closed and no
// cmd on the challenge's ref (the review is still owed). The challenge must
// still be open when it applies.
func (b *Bus) planInconclusive(ctx context.Context, e OutboxEntry, v Verdict, meta string) (relayPlan, error) {
	vs, err := b.Verdicts(ctx, v.Subject)
	if err != nil {
		return relayPlan{}, err
	}
	text := InconclusiveReport(e.Owner, v.Author, v.Subject, v.Ref, v.Head, v.Message, StandingText(vs, e.Owner, v.Subject))
	if err := ValidateText(text, reportFullMax()); err != nil {
		return refuse("%v", err), nil
	}
	p := relayPlan{Text: fmt.Sprintf("inconclusive recorded on %s; the gate on %s stays open (the review is still owed)", v.Subject, e.Owner)}
	if err := p.verdict(v, meta); err != nil {
		return refuse("%v", err), nil
	}
	p.report(e.Owner, map[string]string{"kind": ReportNote, "to": "master"}, text)
	return p, nil
}

// report writes owner's report of msg, with what more its entry says, a notice
// to each it is for, and voids owner's hand-off. It returns the report's id.
func (p *relayPlan) report(owner string, more map[string]string, msg string) broker.Text {
	values := maps.Clone(more)
	values["agent"], values["message"], values["text_complete"] = owner, SanitizeReportMessage(msg), "yes"
	if msg != values["message"] {
		values["full"] = msg
	}
	id := p.add(appendActivity(reportKey, values))
	p.write(broker.Remove(handoffKey, owner))
	var about broker.Text
	for i, part := range strings.Split(ReportNoticeText("\x00", msg), "\x00") {
		if i > 0 {
			about = broker.Join(about, id)
		}
		about = broker.Join(about, broker.T(part))
	}
	for _, to := range commaList(more["to"]) {
		notice := cmdAbout("", owner, to, CmdDirective, "")
		pairWith(notice, "ref", id)
		pairWith(notice, "command", about)
		if more["needs"] != "" {
			notice = append(notice, broker.F("needs", more["needs"]))
		}
		p.write(appendCmd(notice...))
	}
	return id
}

// planReply is reply (2b): relayed when the entry it answers, ref, was
// addressed to the owner: a {p}:cmd entry whose target it is, a report to
// it, or the thread ref roots holding one addressed to it. The reply's target is the owner's choice, as the CLI's; its from is
// the owner. The answer's text is the reply's id.
func (b *Bus) planReply(ctx context.Context, e OutboxEntry) (relayPlan, error) {
	ref, target, msg := e.Args["ref"], e.Args["target"], e.Args["message"]
	if !ValidName(target) || target == "anonymous" {
		return refuse("reply to %q: not an agent or the person", target), nil
	}
	if strings.TrimSpace(msg) == "" {
		return refuse("an empty reply"), nil
	}
	if err := ValidateText(msg, CmdMaxRunes); err != nil {
		return refuse("%v", err), nil
	}
	if err := CheckBody(ctx, CapDirective, "reply", msg, false); err != nil {
		return refuse("%v", err), nil
	}
	if !validStreamID(ref) {
		return refuse("reply needs the ref of the entry it answers"), nil
	}
	// The entry ref names (a cmd entry, or a report), or the thread it
	// roots: one entry of it addressed to the owner.
	got, err := b.k.Get(ctx, broker.Entries(reportKey, ref), broker.Span(cmdKey))
	if err != nil {
		return relayPlan{}, err
	}
	mine := slices.Contains(strings.Split(got.Found[0].Entries[ref].Fields["to"], ","), e.Owner) ||
		slices.ContainsFunc(got.Found[1].Span, func(c broker.Entry) bool {
			return c.Fields["target"] == e.Owner && (c.ID == ref || c.Fields["ref"] == ref)
		})
	if !mine {
		return refuse("%s was not addressed to %s (or is no longer retained): a reviewer replies only to what it was sent", ref, e.Owner), nil
	}
	p := relayPlan{}
	p.id = p.add(appendCmd(cmdAbout(ref, e.Owner, target, CmdReply, msg)...))
	return p, nil
}

func (b *Bus) planGateClose(ctx context.Context, e OutboxEntry) (relayPlan, error) {
	agent, ref, note := e.Args["agent"], e.Args["ref"], strings.TrimSpace(e.Args["note"])
	if !ValidName(agent) || ref == "" {
		return refuse("gate-close needs a valid agent and a ref"), nil
	}
	if note == "" {
		return refuse("gate-close needs a note (it is the audit trace)"), nil
	}
	meta, open, err := b.gate(ctx, agent, ref)
	if err != nil {
		return relayPlan{}, err
	}
	if !open {
		return refuse("no open gate %s on %s", ref, agent), nil
	}
	g := ParseGateMeta(meta)
	if g.Challenger != e.Owner { // the CLI's rule: an agent closes only the gates it opened
		return refuse("gate %s on %s was opened by %s; only its challenger or a person closes it", ref, agent, g.Challenger), nil
	}
	text := fmt.Sprintf("gate %s closed without a verdict by %s: %s", ref, e.Owner, note)
	if err := ValidateText(text, CmdMaxRunes); err != nil {
		return refuse("%v", err), nil
	}
	p := relayPlan{Text: fmt.Sprintf("closed %s %s (opened by %s)", agent, ref, g.Challenger)}
	p.while(broker.FieldIs(gateKey(agent), ref, meta), "gate "+ref+" on "+agent+" closed or changed meanwhile")
	p.write(broker.Remove(gateKey(agent), ref), appendCmd(append(cmdAbout(ref, e.Owner, agent, CmdReply, text), broker.F("wake", "no"))...))
	return p, nil
}

func (b *Bus) planReport(e OutboxEntry) relayPlan {
	a := e.Args
	msg, kind, needs := a["message"], a["kind"], a["needs"]
	if kind == "" {
		kind = ReportNote
	}
	if kind != ReportNote && kind != ReportAuto {
		return refuse("report kind %q: note or auto", kind)
	}
	if strings.TrimSpace(msg) == "" {
		return refuse("an empty report")
	}
	if !ValidNeeds(needs) {
		return refuse("needs %q: answer or read", needs)
	}
	if err := ValidateText(msg, reportFullMax()); err != nil {
		return refuse("%v", err)
	}
	if err := CheckBody(context.Background(), CapReport, "report", msg, false); err != nil {
		return refuse("%v", err)
	}
	more := map[string]string{"kind": kind}
	if a["to"] != "" {
		more["to"] = a["to"]
		for _, t := range strings.Split(a["to"], ",") {
			if !ValidName(t) || t == "anonymous" {
				return refuse("report to %q: not an agent", t)
			}
		}
	}
	if needs != "" {
		more["needs"] = needs
	}
	p := relayPlan{}
	p.id = p.report(e.Owner, more, msg)
	return p
}

// ReportNoticeText is the directive report --to sends each addressee: the
// report's id and its headline.
func ReportNoticeText(id, msg string) string {
	first := ReportHeadline(msg)
	if first == "" {
		first, _, _ = strings.Cut(msg, "\n")
	}
	first = SanitizeReportMessage(first)
	if r := []rune(first); len(r) > 300 {
		first = string(r[:300]) + "…"
	}
	return "Report " + id + " for you (full text: agentbus reports " + id + "): " + first
}

// relayText is s fit for the audit's detail and target: no control
// character, at most n runes, redacted.
func relayText(s string, n int) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, s)
	if r := []rune(s); len(r) > n {
		s = string(r[:n-1]) + "…"
	}
	return health.Redact(s)
}

// applyRelay does plan for e under the lease token, and answers e, in one change.
// An e already answered returns its answer, unchanged.
func (b *Bus) applyRelay(ctx context.Context, token string, e OutboxEntry, p relayPlan) (RelayResult, error) {
	results := outboxResultKey(e.Owner)
	var out RelayResult
	err := broker.Retry(ctx, func() error {
		c, said := broker.Change{Guards: []broker.Guard{broker.FieldAbsent(results, e.ID)}}, broker.String(p.Text)
		out = RelayResult{State: RelayApplied, Text: p.Text}
		if p.Refuse != "" {
			why := relayText(p.Refuse, AuditDetailMax)
			out, said = RelayResult{State: RelayRefused, Text: why}, broker.String(why)
			c.Writes = append(c.Writes, auditRow([8]string{"relay", e.Owner, "", "", relayText(e.Verb, auditFieldMax), e.ID, AuditRefused, firstBytes(why, 280)}, AuditRetention(os.Getenv)))
		} else {
			c.Guards, c.Writes = append(c.Guards, p.still...), append(c.Writes, p.writes...)
			guards, writes, err := b.closing(ctx, e.Owner, p.closes)
			if err != nil {
				return err
			}
			c.Guards, c.Writes = append(c.Guards, guards...), append(c.Writes, writes...)
			if p.id != nil {
				said = broker.Quoted(p.id)
			}
		}
		c.Writes = append(c.Writes, broker.Put(results, broker.T(e.ID),
			broker.Object{"state": broker.String(out.State), "text": said, "at": broker.Quoted(broker.Now())}.JSON()))
		done, err := b.fencedDone(ctx, token, c)
		var lost *broker.Conflict
		switch {
		case err == nil && p.Refuse == "" && p.id != nil:
			out.Text = done.Results[p.id[0].Ref]
		case failed(err, 1):
			was, answered, rerr := b.RelayResultOf(ctx, e.Owner, e.ID)
			if rerr != nil {
				return rerr
			}
			if answered {
				out, err = was, nil
			}
		case errors.As(err, &lost) && lost.Guard-2 < len(p.whys):
			p = relayPlan{Refuse: p.whys[lost.Guard-2]}
		}
		return err
	})
	if err != nil {
		return RelayResult{}, err
	}
	return out, nil
}

// closing is what closes owner's gates that hold what gates says; one closed or
// opened again since is left as it is.
func (b *Bus) closing(ctx context.Context, owner string, gates map[string]string) (guards []broker.Guard, writes []broker.Write, err error) {
	if len(gates) == 0 {
		return nil, nil, nil
	}
	k, refs := gateKey(owner), slices.Sorted(maps.Keys(gates))
	got, err := b.k.Get(ctx, broker.Fields(k, refs...))
	if err != nil {
		return nil, nil, err
	}
	for _, ref := range refs {
		guards = append(guards, broker.FieldWas(k, ref, got.Found[0].Fields))
		if now, open := got.Found[0].Fields[ref]; open && now == gates[ref] {
			writes = append(writes, broker.Remove(k, ref))
		}
	}
	return guards, writes, nil
}

// firstBytes is s cut to at most n bytes, never inside a character.
func firstBytes(s string, n int) string {
	if len(s) > n {
		s = strings.ToValidUTF8(s[:n], "")
	}
	return s
}

// Relay plans and applies one outbox entry under the lease token: its
// answer (applied or refused), or an error when a read or the write failed
// (ErrNotHolder without the lease), the entry then left for a later pass.
// host is the dispatcher's host, where a status's process is verified (nil:
// none is).
func (b *Bus) Relay(ctx context.Context, token string, e OutboxEntry, host HostProc) (RelayResult, error) {
	if r, ok, err := b.RelayResultOf(ctx, e.Owner, e.ID); err != nil || ok {
		if ok {
			return r, nil
		}
		return RelayResult{}, err
	}
	plan, err := b.relayPlan(ctx, e, host)
	if err != nil {
		return RelayResult{}, err
	}
	return b.applyRelay(ctx, token, e, plan)
}

// pruneBatch bounds the entries one prune reads.
const pruneBatch = 1000

// FencedPruneOutbox drops role's answered entries older than keep, and
// their answers; it returns how many.
func (b *Bus) FencedPruneOutbox(ctx context.Context, token, role string, keep time.Duration) (int, error) {
	if !ValidName(role) {
		return 0, fmt.Errorf("relay: invalid role %q", role)
	}
	outbox, results, n := outboxKey(role), outboxResultKey(role), 0
	err := broker.Retry(ctx, func() error {
		got, err := b.k.Get(ctx, broker.Value(dispatchKey), broker.All(results))
		if err != nil {
			return err
		}
		if !leaseIs(got.Found[0], token) {
			return ErrNotHolder
		}
		old, err := b.k.Read(ctx, broker.ReadRequest{Limit: pruneBatch,
			Range: &broker.Range{Journal: outbox, Last: strconv.FormatInt(got.Time.Add(-keep).UnixMilli(), 10)}})
		if err != nil {
			return err
		}
		var c broker.Change
		n = 0
		for _, e := range old {
			if _, answered := got.Found[1].Fields[e.ID]; answered {
				c.Guards = append(c.Guards, broker.FieldPresent(results, e.ID))
				c.Writes = append(c.Writes, broker.RemoveEntry(outbox, e.ID), broker.Remove(results, e.ID))
				n++
			}
		}
		if n == 0 {
			return nil
		}
		return b.fenced(ctx, token, c)
	})
	if err != nil {
		return 0, err
	}
	return n, nil
}

// WaitOutboxes blocks until one of the outboxes (role → the last id read,
// "" from the start) has an entry after its id, or {p}:cmd one after cmd
// ("" new ones only: the inbox fill's signal), or for at most block: a
// read, a signal only.
func (b *Bus) WaitOutboxes(ctx context.Context, from map[string]string, cmd string, block time.Duration) error {
	for r := range from {
		if !ValidName(r) {
			return fmt.Errorf("relay: invalid role %q", r)
		}
	}
	if len(from) == 0 {
		select {
		case <-ctx.Done():
		case <-time.After(block):
		}
		return nil
	}
	if cmd == "" {
		got, err := b.k.Get(ctx, broker.Tail(cmdKey))
		if err != nil {
			return err
		}
		cmd = got.Found[0].LastID
	}
	after := []broker.From{{Journal: cmdKey, ID: cmd}}
	for r, id := range from {
		after = append(after, broker.From{Journal: outboxKey(r), ID: id})
	}
	_, err := b.k.Read(ctx, broker.ReadRequest{After: after, Limit: 1, Wait: block})
	return err
}

// MissionSubjectSHA is the full sha a mission subject names
// (mission:<change>/<id>@<sha>), "" for any other subject.
func MissionSubjectSHA(subject string) string {
	if !strings.HasPrefix(subject, "mission:") {
		return ""
	}
	_, sha, ok := strings.Cut(subject, "@")
	if !ok || !ValidHead(sha) {
		return ""
	}
	return sha
}

// VerdictHead is the head a verdict records (plan-lifecycle §A2), the
// CLI's rule and the relay's: an approval names the head it read, so an
// approve with none is refused, a reject may omit it; a mission subject
// names its full sha, the head when none is given, and a head that differs
// is refused. head is already checked (the CLI resolves it in the
// reviewer's checkout; the relay takes ValidHead).
func VerdictHead(subject, decision, head string) (string, error) {
	sha := MissionSubjectSHA(subject)
	if head == "" {
		if sha != "" {
			return sha, nil
		}
		if decision == "approve" {
			return "", errors.New("an approval names the head it read: --head $(git rev-parse HEAD)")
		}
		return "", nil
	}
	if sha != "" && head != sha {
		return "", fmt.Errorf("the subject names %s: --head must match it", sha)
	}
	return head, nil
}

// OutboxBacklog is role's outbox entries the relay has not answered, and
// the oldest one's time (zero for none): the relay's health (2b).
func (b *Bus) OutboxBacklog(ctx context.Context, role string) (int, time.Time, error) {
	if !ValidName(role) {
		return 0, time.Time{}, fmt.Errorf("relay: invalid role %q", role)
	}
	got, err := b.records(ctx, []broker.Read{broker.Span(outboxKey(role)), broker.All(outboxResultKey(role))})
	if err != nil {
		return 0, time.Time{}, err
	}
	n, oldest := 0, time.Time{}
	for _, e := range got.Found[0].Span {
		if _, answered := got.Found[1].Fields[e.ID]; !answered {
			if n == 0 {
				oldest = IDTime(e.ID)
			}
			n++
		}
	}
	return n, oldest, nil
}
