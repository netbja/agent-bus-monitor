package bus

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/redis/go-redis/v9"

	"github.com/netbja/agent-bus-monitor/health"
)

// The relay (reviewer-acl-user §3, PR 2a): a reviewer role's ACL user writes
// only its outbox, {p}:outbox:<role>; the dispatcher reads it and makes the
// real writes, each under its lease, as the outbox's owner. A payload's
// from, agent or by is never read: the owner is the key's. Each entry is
// answered once in {p}:outbox:<role>:result (entry id → applied or refused,
// and a text), in the same script as its writes, so an entry relayed again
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
	msgs, err := b.r.XRangeN(ctx, OutboxKey(b.project, role), "("+cursor, "+", n).Result()
	if err != nil {
		return nil, cursor, err
	}
	var out []OutboxEntry
	for _, m := range msgs {
		e := OutboxEntry{ID: m.ID, Owner: role}
		e.Verb, _ = m.Values["verb"].(string)
		raw, _ := m.Values["args"].(string)
		if raw != "" {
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
	raw, err := b.r.HGet(ctx, OutboxResultKey(b.project, role), id).Result()
	if errors.Is(err, redis.Nil) {
		return RelayResult{}, false, nil
	}
	if err != nil {
		return RelayResult{}, false, err
	}
	var r RelayResult
	if err := json.Unmarshal([]byte(raw), &r); err != nil {
		return RelayResult{}, false, fmt.Errorf("relay: result %s: %w", id, err)
	}
	return r, true, nil
}

// relayPlan is what the script does for one entry: refuse with Refuse, or
// check every Pre (a hash field still holding the value read, else refuse
// with its Why), then run the Ops, answer applied with Text (or, with
// TextOp, the id of that op's XADD) and append Audit (its ref, with
// AuditRefOp, that op's id). Keys index the script's KEYS from 4.
type relayPlan struct {
	keys       []string
	Refuse     string     `json:"refuse,omitempty"`
	Pre        []relayPre `json:"pre,omitempty"`
	Ops        []relayOp  `json:"ops,omitempty"`
	Text       string     `json:"text,omitempty"`
	TextOp     int        `json:"text_op,omitempty"`
	Audit      []string   `json:"audit,omitempty"`
	AuditRefOp int        `json:"audit_ref_op,omitempty"`
}

type relayPre struct {
	K      int    `json:"k"`
	F      string `json:"f"`
	V      string `json:"v"`
	Absent bool   `json:"absent,omitempty"` // the field must not exist (V unused)
	Get    bool   `json:"get,omitempty"`    // a string key's value (GET), not a hash field
	Why    string `json:"why"`
}

// relayOp: xadd (FV, capped at Max; each Sub sets FV[I] to Parts joined by
// the id of op Op), hdel (F), hdelif (F when it still holds V), hset (F to
// V, or the pairs FV), del, setpx (V, expiring in Max ms), pexpire (Max ms).
type relayOp struct {
	Op   string     `json:"op"`
	K    int        `json:"k"`
	Max  string     `json:"max,omitempty"`
	F    string     `json:"f,omitempty"`
	V    string     `json:"v,omitempty"`
	FV   []string   `json:"fv,omitempty"`
	Subs []relaySub `json:"subs,omitempty"`
}

type relaySub struct {
	I     int      `json:"i"`
	Op    int      `json:"op"`
	Parts []string `json:"parts"`
}

func (p *relayPlan) key(k string) int {
	for i, have := range p.keys {
		if have == k {
			return i + 4
		}
	}
	p.keys = append(p.keys, k)
	return len(p.keys) + 3
}

// xadd adds an XADD of values (sorted by field) and returns its op number.
func (p *relayPlan) xadd(key string, max int64, values map[string]string, subs ...relaySub) int {
	fields := make([]string, 0, len(values))
	for f := range values {
		fields = append(fields, f)
	}
	sort.Strings(fields)
	var fv []string
	for _, f := range fields {
		fv = append(fv, f, values[f])
	}
	p.Ops = append(p.Ops, relayOp{Op: "xadd", K: p.key(key), Max: strconv.FormatInt(max, 10), FV: fv, Subs: subs})
	return len(p.Ops)
}

// subField is a sub of field f of values (sorted as xadd writes them).
func subField(values map[string]string, f string, op int, parts []string) relaySub {
	fields := make([]string, 0, len(values))
	for k := range values {
		fields = append(fields, k)
	}
	sort.Strings(fields)
	for i, k := range fields {
		if k == f {
			return relaySub{I: 2*i + 2, Op: op, Parts: parts}
		}
	}
	panic("relay: no field " + f)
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
		return b.planBackground(ctx, e)
	case "bgtasks":
		return b.planBgTasks(ctx, e)
	case "helpers":
		return b.planHelpers(ctx, e)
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
	gate := GateKey(b.project, e.Owner)
	meta, err := b.r.HGet(ctx, gate, v.Ref).Result()
	if errors.Is(err, redis.Nil) {
		return refuse("no open challenge %s on %s", v.Ref, e.Owner), nil
	}
	if err != nil {
		return relayPlan{}, err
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
		return b.planInconclusive(ctx, e, v, gate, meta)
	}
	closing, err := b.reviewGatesToClose(ctx, e.Owner, v.Author, v.Subject, v.Ref)
	if err != nil {
		return relayPlan{}, err
	}
	p := relayPlan{}
	p.Pre = []relayPre{{K: p.key(gate), F: v.Ref, V: meta, Why: "challenge " + v.Ref + " on " + e.Owner + " closed or changed meanwhile"}}
	verdictOp := p.xadd(VerdictsKey(b.project), int64(verdictMaxLen()), verdictValues(v))
	p.xadd(StreamKey(b.project, "cmd"), streamMaxLen, map[string]string{
		"from": e.Owner, "target": v.Author, "type": CmdVerdict, "ref": v.Ref, "command": cmdMsg, "text_complete": "yes"})
	refs := make([]string, 0, len(closing))
	for r := range closing {
		refs = append(refs, r)
	}
	sort.Strings(refs)
	for _, r := range refs {
		p.Ops = append(p.Ops, relayOp{Op: "hdelif", K: p.key(gate), F: r, V: closing[r]})
	}
	p.Text = fmt.Sprintf("verdict recorded: %s %s on %s", v.Decision, v.Subject, v.Author)
	detail := "on " + v.Author + "'s work"
	if v.Head != "" {
		detail += ", head " + v.Head[:8]
	}
	audit, err := auditArgs(AuditEntry{Action: v.Decision, Actor: e.Owner, Target: v.Subject, Ref: "-", Outcome: AuditOK, Detail: detail}, 1)
	if err != nil {
		return refuse("%v", err), nil
	}
	p.Audit, p.AuditRefOp = auditStrings(audit[1:]), verdictOp
	return p, nil
}

// planInconclusive is verdict … inconclusive's writes (2b), the CLI's: the
// ledger entry and its audit line, the report to master with its notice
// (ref = the report id), the owner's hand-off voided; no gate closed and no
// cmd on the challenge's ref (the review is still owed). The challenge must
// still be open when it applies.
func (b *Bus) planInconclusive(ctx context.Context, e OutboxEntry, v Verdict, gate, meta string) (relayPlan, error) {
	vs, err := b.Verdicts(ctx, v.Subject)
	if err != nil {
		return relayPlan{}, err
	}
	text := InconclusiveReport(e.Owner, v.Author, v.Subject, v.Ref, v.Head, v.Message, StandingText(vs, e.Owner, v.Subject))
	if err := ValidateText(text, reportFullMax()); err != nil {
		return refuse("%v", err), nil
	}
	p := relayPlan{}
	p.Pre = []relayPre{{K: p.key(gate), F: v.Ref, V: meta, Why: "challenge " + v.Ref + " on " + e.Owner + " closed or changed meanwhile"}}
	verdictOp := p.xadd(VerdictsKey(b.project), int64(verdictMaxLen()), verdictValues(v))
	values := map[string]string{"agent": e.Owner, "kind": ReportNote, "message": SanitizeReportMessage(text), "to": "master", "text_complete": "yes"}
	if text != values["message"] {
		values["full"] = text
	}
	reportOp := p.xadd(StreamKey(b.project, "report"), streamMaxLen, values)
	p.Ops = append(p.Ops, relayOp{Op: "hdel", K: p.key(HandoffKey(b.project)), F: e.Owner})
	n := map[string]string{"from": e.Owner, "target": "master", "type": CmdDirective, "ref": "", "command": "", "text_complete": "yes"}
	p.xadd(StreamKey(b.project, "cmd"), streamMaxLen, n,
		subField(n, "ref", reportOp, []string{"", ""}), subField(n, "command", reportOp, strings.Split(ReportNoticeText("\x00", text), "\x00")))
	p.Text = fmt.Sprintf("inconclusive recorded on %s; the gate on %s stays open (the review is still owed)", v.Subject, e.Owner)
	detail := "on " + v.Author + "'s work"
	if v.Head != "" {
		detail += ", head " + v.Head[:8]
	}
	audit, err := auditArgs(AuditEntry{Action: Inconclusive, Actor: e.Owner, Target: v.Subject, Ref: "-", Outcome: AuditOK, Detail: detail}, 1)
	if err != nil {
		return refuse("%v", err), nil
	}
	p.Audit, p.AuditRefOp = auditStrings(audit[1:]), verdictOp
	return p, nil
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
	mine := false
	reps, err := b.r.XRange(ctx, StreamKey(b.project, "report"), ref, ref).Result()
	if err != nil {
		return relayPlan{}, err
	}
	for _, x := range reps {
		mine = mine || slices.Contains(strings.Split(toStringMap(x.Values)["to"], ","), e.Owner)
	}
	cmds, err := b.r.XRange(ctx, StreamKey(b.project, "cmd"), "-", "+").Result()
	if err != nil {
		return relayPlan{}, err
	}
	for _, x := range cmds {
		f := toStringMap(x.Values)
		mine = mine || f["target"] == e.Owner && (x.ID == ref || f["ref"] == ref)
	}
	if !mine {
		return refuse("%s was not addressed to %s (or is no longer retained): a reviewer replies only to what it was sent", ref, e.Owner), nil
	}
	p := relayPlan{}
	p.TextOp = p.xadd(StreamKey(b.project, "cmd"), streamMaxLen, map[string]string{
		"from": e.Owner, "target": target, "type": CmdReply, "ref": ref, "command": msg, "text_complete": "yes"})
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
	gate := GateKey(b.project, agent)
	meta, err := b.r.HGet(ctx, gate, ref).Result()
	if errors.Is(err, redis.Nil) {
		return refuse("no open gate %s on %s", ref, agent), nil
	}
	if err != nil {
		return relayPlan{}, err
	}
	g := ParseGateMeta(meta)
	if g.Challenger != e.Owner { // the CLI's rule: an agent closes only the gates it opened
		return refuse("gate %s on %s was opened by %s; only its challenger or a person closes it", ref, agent, g.Challenger), nil
	}
	text := fmt.Sprintf("gate %s closed without a verdict by %s: %s", ref, e.Owner, note)
	if err := ValidateText(text, CmdMaxRunes); err != nil {
		return refuse("%v", err), nil
	}
	p := relayPlan{}
	p.Pre = []relayPre{{K: p.key(gate), F: ref, V: meta, Why: "gate " + ref + " on " + agent + " closed or changed meanwhile"}}
	p.Ops = append(p.Ops, relayOp{Op: "hdel", K: p.key(gate), F: ref})
	p.xadd(StreamKey(b.project, "cmd"), streamMaxLen, map[string]string{
		"from": e.Owner, "target": agent, "type": CmdReply, "ref": ref, "command": text, "text_complete": "yes", "wake": "no"})
	p.Text = fmt.Sprintf("closed %s %s (opened by %s)", agent, ref, g.Challenger)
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
	var to []string
	if a["to"] != "" {
		to = strings.Split(a["to"], ",")
	}
	for _, t := range to {
		if !ValidName(t) || t == "anonymous" {
			return refuse("report to %q: not an agent", t)
		}
	}
	values := map[string]string{"agent": e.Owner, "kind": kind, "message": SanitizeReportMessage(msg), "text_complete": "yes"}
	if msg != values["message"] {
		values["full"] = msg
	}
	if len(to) > 0 {
		values["to"] = strings.Join(to, ",")
	}
	if needs != "" {
		values["needs"] = needs
	}
	p := relayPlan{}
	reportOp := p.xadd(StreamKey(b.project, "report"), streamMaxLen, values)
	p.Ops = append(p.Ops, relayOp{Op: "hdel", K: p.key(HandoffKey(b.project)), F: e.Owner}) // a report voids the owner's hand-off
	parts := strings.Split(ReportNoticeText("\x00", msg), "\x00")
	for _, t := range to {
		n := map[string]string{"from": e.Owner, "target": t, "type": CmdDirective, "ref": "", "command": "", "text_complete": "yes"}
		if needs != "" {
			n["needs"] = needs
		}
		p.xadd(StreamKey(b.project, "cmd"), streamMaxLen, n,
			subField(n, "ref", reportOp, []string{"", ""}), subField(n, "command", reportOp, parts))
	}
	p.TextOp = reportOp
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

func auditStrings(a []any) []string {
	out := make([]string, len(a))
	for i, v := range a {
		out[i] = fmt.Sprint(v)
	}
	return out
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

// relayApply: KEYS[1] the lease, KEYS[2] the result hash, KEYS[3] the
// audit stream, KEYS[4..] the plan's; ARGV[1] the token, ARGV[2] the entry
// id, ARGV[3] the plan, ARGV[4] the audit retention (ms), ARGV[5..7] the
// refusal's audit actor, target and ref. It returns {state, text}; an
// entry already answered returns its answer, unchanged.
var relayApply = redis.NewScript(fenceCheck + auditLua + `
local had = redis.call('HGET', KEYS[2], ARGV[2])
if had then local r = cjson.decode(had) return {r['state'], r['text']} end
local plan = cjson.decode(ARGV[3])
local t = redis.call('TIME')
local now = tostring(tonumber(t[1]) * 1000 + math.floor(tonumber(t[2]) / 1000))
local function answer(state, text)
  redis.call('HSET', KEYS[2], ARGV[2], cjson.encode({state = state, text = text, at = now}))
  return {state, text}
end
local function refused(why)
  audit_try(KEYS[3], ARGV[4], {'relay', ARGV[5], '', '', ARGV[6], ARGV[7], 'refused', string.sub(why, 1, 280)})
  return answer('refused', why)
end
if plan['refuse'] then return refused(plan['refuse']) end
for _, p in ipairs(plan['pre'] or {}) do
  local have
  if p['get'] then have = redis.call('GET', KEYS[p['k']]) else have = redis.call('HGET', KEYS[p['k']], p['f']) end
  if p['absent'] then
    if have then return refused(p['why']) end
  elseif have ~= p['v'] then return refused(p['why']) end
end
local ids = {}
for i, o in ipairs(plan['ops'] or {}) do
  if o['op'] == 'xadd' then
    local fv = o['fv']
    for _, s in ipairs(o['subs'] or {}) do fv[s['i']] = table.concat(s['parts'], ids[s['op']]) end
    ids[i] = redis.call('XADD', KEYS[o['k']], 'MAXLEN', '~', o['max'], '*', unpack(fv))
  elseif o['op'] == 'hdel' then
    redis.call('HDEL', KEYS[o['k']], o['f'])
  elseif o['op'] == 'hdelif' then
    if redis.call('HGET', KEYS[o['k']], o['f']) == o['v'] then redis.call('HDEL', KEYS[o['k']], o['f']) end
  elseif o['op'] == 'hset' then
    if o['fv'] then redis.call('HSET', KEYS[o['k']], unpack(o['fv'])) else redis.call('HSET', KEYS[o['k']], o['f'], o['v']) end
  elseif o['op'] == 'del' then
    redis.call('DEL', KEYS[o['k']])
  elseif o['op'] == 'setpx' then
    redis.call('SET', KEYS[o['k']], o['v'], 'PX', o['max'])
  elseif o['op'] == 'pexpire' then
    redis.call('PEXPIRE', KEYS[o['k']], o['max'])
  end
end
local text = plan['text'] or ''
if plan['text_op'] then text = ids[plan['text_op']] end
if plan['audit'] then
  local a = plan['audit']
  if plan['audit_ref_op'] then a[6] = ids[plan['audit_ref_op']] end
  audit_try(KEYS[3], ARGV[4], a)
end
return answer('applied', text)`)

// relayOps are the ops the script knows; any other is refused in Go before
// it runs (a plan never half-applies on an unknown op).
var relayOps = map[string]bool{"xadd": true, "hdel": true, "hdelif": true, "hset": true, "del": true, "setpx": true, "pexpire": true}

// applyRelay runs plan for e under the lease token.
func (b *Bus) applyRelay(ctx context.Context, token string, e OutboxEntry, plan relayPlan) (RelayResult, error) {
	for _, o := range plan.Ops {
		if !relayOps[o.Op] {
			return RelayResult{}, fmt.Errorf("relay: op %q", o.Op)
		}
	}
	plan.Refuse = relayText(plan.Refuse, AuditDetailMax)
	for i := range plan.Pre {
		plan.Pre[i].Why = relayText(plan.Pre[i].Why, AuditDetailMax)
	}
	raw, err := json.Marshal(plan)
	if err != nil {
		return RelayResult{}, err
	}
	keys := append([]string{DispatchKey(b.project), OutboxResultKey(b.project, e.Owner), AuditKey(b.project)}, plan.keys...)
	res, err := relayApply.Run(ctx, b.r, keys, token, e.ID, string(raw), AuditRetention(os.Getenv).Milliseconds(),
		e.Owner, relayText(e.Verb, auditFieldMax), e.ID).StringSlice()
	if err := notHolder(err); err != nil {
		return RelayResult{}, err
	}
	if len(res) != 2 {
		return RelayResult{}, fmt.Errorf("relay: answer %q", res)
	}
	return RelayResult{State: res[0], Text: res[1]}, nil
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

// pruneOutbox: KEYS[1] the lease, KEYS[2] the outbox, KEYS[3] its results;
// ARGV[1] token, ARGV[2] keep (ms). Entries older than keep that were
// answered are deleted with their answer; an unanswered one stays.
var pruneOutbox = redis.NewScript(fenceCheck + `
local t = redis.call('TIME')
local cutoff = tonumber(t[1]) * 1000 + math.floor(tonumber(t[2]) / 1000) - tonumber(ARGV[2])
local n = 0
for _, e in ipairs(redis.call('XRANGE', KEYS[2], '-', tostring(cutoff), 'COUNT', 1000)) do
  if redis.call('HEXISTS', KEYS[3], e[1]) == 1 then
    redis.call('XDEL', KEYS[2], e[1])
    redis.call('HDEL', KEYS[3], e[1])
    n = n + 1
  end
end
return n`)

// FencedPruneOutbox drops role's answered entries older than keep, and
// their answers; it returns how many.
func (b *Bus) FencedPruneOutbox(ctx context.Context, token, role string, keep time.Duration) (int, error) {
	if !ValidName(role) {
		return 0, fmt.Errorf("relay: invalid role %q", role)
	}
	n, err := pruneOutbox.Run(ctx, b.r, []string{DispatchKey(b.project), OutboxKey(b.project, role), OutboxResultKey(b.project, role)},
		token, keep.Milliseconds()).Int()
	return n, notHolder(err)
}

// WaitOutboxes blocks until one of the outboxes (role → the last id read,
// "" from the start) has an entry after its id, or {p}:cmd one after cmd
// ("" new ones only: the inbox fill's signal), or for at most block: a
// read, a signal only.
func (b *Bus) WaitOutboxes(ctx context.Context, from map[string]string, cmd string, block time.Duration) error {
	roles := make([]string, 0, len(from))
	for r := range from {
		if !ValidName(r) {
			return fmt.Errorf("relay: invalid role %q", r)
		}
		roles = append(roles, r)
	}
	if len(roles) == 0 {
		select {
		case <-ctx.Done():
		case <-time.After(block):
		}
		return nil
	}
	sort.Strings(roles)
	streams := make([]string, 0, 2*len(roles)+2)
	for _, r := range roles {
		streams = append(streams, OutboxKey(b.project, r))
	}
	streams = append(streams, StreamKey(b.project, "cmd"))
	for _, r := range roles {
		id := from[r]
		if id == "" {
			id = "0-0"
		}
		streams = append(streams, id)
	}
	if cmd == "" {
		cmd = "$"
	}
	streams = append(streams, cmd)
	err := b.r.XRead(ctx, &redis.XReadArgs{Streams: streams, Count: 1, Block: block}).Err()
	if errors.Is(err, redis.Nil) {
		return nil
	}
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
	es, err := b.r.XRange(ctx, OutboxKey(b.project, role), "-", "+").Result()
	if err != nil {
		return 0, time.Time{}, err
	}
	answered, err := b.r.HKeys(ctx, OutboxResultKey(b.project, role)).Result()
	if err != nil {
		return 0, time.Time{}, err
	}
	done := make(map[string]bool, len(answered))
	for _, id := range answered {
		done[id] = true
	}
	n, oldest := 0, time.Time{}
	for _, e := range es {
		if !done[e.ID] {
			if n == 0 {
				oldest = IDTime(e.ID)
			}
			n++
		}
	}
	return n, oldest, nil
}
