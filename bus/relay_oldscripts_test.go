package bus

import (
	"bytes"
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
	"unicode/utf8"

	"github.com/redis/go-redis/v9"

	"github.com/netbja/agent-bus-monitor/health"
)

// The relay of the reviewers' outboxes as it was before the broker interface, its
// scripts and the Go that planned them, word for word but for its names, beside
// which relay_broker_test.go runs the rules of today.

// auditLua defines audit_append(key, keep, f), and audit_try, the same
// for a fenced script (an error never interrupts its act): it reads the last entry's
// hash, chains the entry of fields f (auditFields' order after At: action,
// actor, human, typed, target, ref, outcome, detail) onto it and appends it,
// trimming by age (MINID at Redis TIME minus keep ms). A script that
// includes it appends in the same step as its own act (audit step 2: the
// dispatcher's acts, fenced with them); two writers never chain onto the
// same entry.
const auditLua = `
local function audit_append(key, keep, f)
  local t = redis.call('TIME')
  local now = tonumber(t[1]) * 1000 + math.floor(tonumber(t[2]) / 1000)
  local prev = ''
  local last = redis.call('XREVRANGE', key, '+', '-', 'COUNT', 1)
  if #last > 0 then
    local lf = last[1][2]
    for i = 1, #lf, 2 do
      if lf[i] == 'hash' then prev = lf[i + 1] end
    end
  end
  local canon = prev .. '\n' .. tostring(now)
  for i = 1, 8 do canon = canon .. '\n' .. f[i] end
  local hash = redis.sha1hex(canon)
  local minid = tostring(now - tonumber(keep)) .. '-0'
  return redis.call('XADD', key, 'MINID', minid, '*', 'at', tostring(now),
    'action', f[1], 'actor', f[2], 'human', f[3], 'typed', f[4], 'target', f[5],
    'ref', f[6], 'outcome', f[7], 'detail', f[8], 'prev', prev, 'hash', hash)
end
-- audit_try is audit_append for a fenced script, after its act's writes: a
-- Lua error does not roll back what was written before it, so an audit
-- error must never interrupt the act (reviewer-codex): the line is lost,
-- the act stands and records its progress.
local function audit_try(key, keep, f)
  pcall(audit_append, key, keep, f)
end
`

// OutboxAfter is role's outbox entries after cursor, oldest first, at most
// n, and the last id read (cursor when none).
func (b oldBus) OutboxAfter(ctx context.Context, role, cursor string, n int64) ([]OutboxEntry, string, error) {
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

// oldRelayPlan is what the script does for one entry: refuse with Refuse, or
// check every Pre (a hash field still holding the value read, else refuse
// with its Why), then run the Ops, answer applied with Text (or, with
// TextOp, the id of that op's XADD) and append Audit (its ref, with
// AuditRefOp, that op's id). Keys index the script's KEYS from 4.
type oldRelayPlan struct {
	keys       []string
	Refuse     string        `json:"refuse,omitempty"`
	Pre        []oldRelayPre `json:"pre,omitempty"`
	Ops        []oldRelayOp  `json:"ops,omitempty"`
	Text       string        `json:"text,omitempty"`
	TextOp     int           `json:"text_op,omitempty"`
	Audit      []string      `json:"audit,omitempty"`
	AuditRefOp int           `json:"audit_ref_op,omitempty"`
}

type oldRelayPre struct {
	K      int    `json:"k"`
	F      string `json:"f"`
	V      string `json:"v"`
	Absent bool   `json:"absent,omitempty"` // the field must not exist (V unused)
	Get    bool   `json:"get,omitempty"`    // a string key's value (GET), not a hash field
	Why    string `json:"why"`
}

// oldRelayOp: xadd (FV, capped at Max; each Sub sets FV[I] to Parts joined by
// the id of op Op), hdel (F), hdelif (F when it still holds V), hset (F to
// V, or the pairs FV), del, setpx (V, expiring in Max ms), pexpire (Max ms).
type oldRelayOp struct {
	Op   string        `json:"op"`
	K    int           `json:"k"`
	Max  string        `json:"max,omitempty"`
	F    string        `json:"f,omitempty"`
	V    string        `json:"v,omitempty"`
	FV   []string      `json:"fv,omitempty"`
	Subs []oldRelaySub `json:"subs,omitempty"`
}

type oldRelaySub struct {
	I     int      `json:"i"`
	Op    int      `json:"op"`
	Parts []string `json:"parts"`
}

func (p *oldRelayPlan) key(k string) int {
	for i, have := range p.keys {
		if have == k {
			return i + 4
		}
	}
	p.keys = append(p.keys, k)
	return len(p.keys) + 3
}

// xadd adds an XADD of values (sorted by field) and returns its op number.
func (p *oldRelayPlan) xadd(key string, max int64, values map[string]string, subs ...oldRelaySub) int {
	fields := make([]string, 0, len(values))
	for f := range values {
		fields = append(fields, f)
	}
	sort.Strings(fields)
	var fv []string
	for _, f := range fields {
		fv = append(fv, f, values[f])
	}
	p.Ops = append(p.Ops, oldRelayOp{Op: "xadd", K: p.key(key), Max: strconv.FormatInt(max, 10), FV: fv, Subs: subs})
	return len(p.Ops)
}

// subField is a sub of field f of values (sorted as xadd writes them).
func subField(values map[string]string, f string, op int, parts []string) oldRelaySub {
	fields := make([]string, 0, len(values))
	for k := range values {
		fields = append(fields, k)
	}
	sort.Strings(fields)
	for i, k := range fields {
		if k == f {
			return oldRelaySub{I: 2*i + 2, Op: op, Parts: parts}
		}
	}
	panic("relay: no field " + f)
}

// oldRelayPlan reads what the entry's verb needs and plans it. An error is a
// read that failed: the entry is left for the next pass, never refused.
func (b oldBus) relayPlan(ctx context.Context, e OutboxEntry, host HostProc) (oldRelayPlan, error) {
	if !ValidName(e.Owner) {
		return oldRelayPlan{}, fmt.Errorf("relay: invalid owner %q", e.Owner)
	}
	if e.Bad != "" {
		return oldRefuse("%s %s: %s", e.Verb, e.ID, e.Bad), nil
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
		return oldRefuse("verb %q is not relayed: no agent writes it (%s)", e.Verb, relayDispatcherOnly[e.Verb]), nil
	}
	if relayNever[e.Verb] {
		return oldRefuse("verb %q is not relayed: a reviewer never does it", e.Verb), nil
	}
	return oldRefuse("verb %q is not relayed", e.Verb), nil
}

func (b oldBus) planVerdict(ctx context.Context, e OutboxEntry) (oldRelayPlan, error) {
	a := e.Args
	v := Verdict{Subject: a["subject"], Author: a["author"], Reviewer: e.Owner, Decision: a["decision"], Message: a["message"], Ref: a["ref"], Head: a["head"]}
	if v.Decision != "approve" && v.Decision != "reject" && v.Decision != Inconclusive {
		return oldRefuse("verdict decision must be approve, reject or inconclusive"), nil
	}
	// The findings (code-intel-suggest §4.1): a JSON array of kinds, checked by
	// validate like the direct path's; an entry written by hand is trusted no more.
	if raw, present := a["findings"]; present {
		kinds, ok := decodeFindings(raw)
		if !ok {
			return oldRefuse("verdict findings must be a JSON array of kinds: %s", FindingsUsage()), nil
		}
		v.Findings = kinds
	}
	if err := v.validate(); err != nil {
		return oldRefuse("%v", err), nil
	}
	head, err := VerdictHead(v.Subject, v.Decision, v.Head) // the CLI's rule (security r1 F1)
	if err != nil {
		return oldRefuse("%v", err), nil
	}
	v.Head = head
	if v.Ref == "" {
		return oldRefuse("no open challenge: a verdict needs the ref of a challenge on %s", e.Owner), nil
	}
	gate := GateKey(b.project, e.Owner)
	meta, err := b.r.HGet(ctx, gate, v.Ref).Result()
	if errors.Is(err, redis.Nil) {
		return oldRefuse("no open challenge %s on %s", v.Ref, e.Owner), nil
	}
	if err != nil {
		return oldRelayPlan{}, err
	}
	g := ParseGateMeta(meta)
	if g.Subject != v.Subject {
		return oldRefuse("challenge %s on %s is for subject %q, not %q", v.Ref, e.Owner, g.Subject, v.Subject), nil
	}
	if !ChallengeAuthorOK(g.Challenger, v.Author) {
		return oldRefuse("challenge %s was opened by %s (the challenger), not %s", v.Ref, g.Challenger, v.Author), nil
	}
	cmdMsg := v.Decision
	if v.Message != "" {
		cmdMsg += ": " + v.Message
	}
	if err := ValidateText(cmdMsg, CmdMaxRunes); err != nil {
		return oldRefuse("%v", err), nil
	}
	if err := CheckBody(ctx, CapVerdict, "verdict", cmdMsg, false); err != nil { // the reviewer's CLI warned before its outbox write
		return oldRefuse("%v", err), nil
	}
	if agents, err := b.Agents(ctx); err == nil {
		v.AuthorProvider = ProviderFor(agents[v.Author].Client, agents[v.Author].Provider)
		v.ReviewerProvider = ProviderFor(agents[e.Owner].Client, agents[e.Owner].Provider)
	} else {
		return oldRelayPlan{}, err
	}
	if v.Decision == Inconclusive {
		return b.planInconclusive(ctx, e, v, gate, meta)
	}
	closing, err := b.reviewGatesToClose(ctx, e.Owner, v.Author, v.Subject, v.Ref)
	if err != nil {
		return oldRelayPlan{}, err
	}
	p := oldRelayPlan{}
	p.Pre = []oldRelayPre{{K: p.key(gate), F: v.Ref, V: meta, Why: "challenge " + v.Ref + " on " + e.Owner + " closed or changed meanwhile"}}
	verdictOp := p.xadd(VerdictsKey(b.project), int64(verdictMaxLen()), verdictValues(v))
	p.xadd(StreamKey(b.project, "cmd"), streamMaxLen, map[string]string{
		"from": e.Owner, "target": v.Author, "type": CmdVerdict, "ref": v.Ref, "command": cmdMsg, "text_complete": "yes"})
	refs := make([]string, 0, len(closing))
	for r := range closing {
		refs = append(refs, r)
	}
	sort.Strings(refs)
	for _, r := range refs {
		p.Ops = append(p.Ops, oldRelayOp{Op: "hdelif", K: p.key(gate), F: r, V: closing[r]})
	}
	p.Text = fmt.Sprintf("verdict recorded: %s %s on %s", v.Decision, v.Subject, v.Author)
	detail := "on " + v.Author + "'s work"
	if v.Head != "" {
		detail += ", head " + v.Head[:8]
	}
	audit, err := auditArgs(AuditEntry{Action: v.Decision, Actor: e.Owner, Target: v.Subject, Ref: "-", Outcome: AuditOK, Detail: detail}, 1)
	if err != nil {
		return oldRefuse("%v", err), nil
	}
	p.Audit, p.AuditRefOp = auditStrings(audit[1:]), verdictOp
	return p, nil
}

// planInconclusive is verdict … inconclusive's writes (2b), the CLI's: the
// ledger entry and its audit line, the report to master with its notice
// (ref = the report id), the owner's hand-off voided; no gate closed and no
// cmd on the challenge's ref (the review is still owed). The challenge must
// still be open when it applies.
func (b oldBus) planInconclusive(ctx context.Context, e OutboxEntry, v Verdict, gate, meta string) (oldRelayPlan, error) {
	vs, err := b.Verdicts(ctx, v.Subject)
	if err != nil {
		return oldRelayPlan{}, err
	}
	text := InconclusiveReport(e.Owner, v.Author, v.Subject, v.Ref, v.Head, v.Message, StandingText(vs, e.Owner, v.Subject))
	if err := ValidateText(text, reportFullMax()); err != nil {
		return oldRefuse("%v", err), nil
	}
	p := oldRelayPlan{}
	p.Pre = []oldRelayPre{{K: p.key(gate), F: v.Ref, V: meta, Why: "challenge " + v.Ref + " on " + e.Owner + " closed or changed meanwhile"}}
	verdictOp := p.xadd(VerdictsKey(b.project), int64(verdictMaxLen()), verdictValues(v))
	values := map[string]string{"agent": e.Owner, "kind": ReportNote, "message": SanitizeReportMessage(text), "to": "master", "text_complete": "yes"}
	if text != values["message"] {
		values["full"] = text
	}
	reportOp := p.xadd(StreamKey(b.project, "report"), streamMaxLen, values)
	p.Ops = append(p.Ops, oldRelayOp{Op: "hdel", K: p.key(HandoffKey(b.project)), F: e.Owner})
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
		return oldRefuse("%v", err), nil
	}
	p.Audit, p.AuditRefOp = auditStrings(audit[1:]), verdictOp
	return p, nil
}

// planReply is reply (2b): relayed when the entry it answers, ref, was
// addressed to the owner: a {p}:cmd entry whose target it is, a report to
// it, or the thread ref roots holding one addressed to it. The reply's target is the owner's choice, as the CLI's; its from is
// the owner. The answer's text is the reply's id.
func (b oldBus) planReply(ctx context.Context, e OutboxEntry) (oldRelayPlan, error) {
	ref, target, msg := e.Args["ref"], e.Args["target"], e.Args["message"]
	if !ValidName(target) || target == "anonymous" {
		return oldRefuse("reply to %q: not an agent or the person", target), nil
	}
	if strings.TrimSpace(msg) == "" {
		return oldRefuse("an empty reply"), nil
	}
	if err := ValidateText(msg, CmdMaxRunes); err != nil {
		return oldRefuse("%v", err), nil
	}
	if err := CheckBody(ctx, CapDirective, "reply", msg, false); err != nil {
		return oldRefuse("%v", err), nil
	}
	if !validStreamID(ref) {
		return oldRefuse("reply needs the ref of the entry it answers"), nil
	}
	// The entry ref names (a cmd entry, or a report), or the thread it
	// roots: one entry of it addressed to the owner.
	mine := false
	reps, err := b.r.XRange(ctx, StreamKey(b.project, "report"), ref, ref).Result()
	if err != nil {
		return oldRelayPlan{}, err
	}
	for _, x := range reps {
		mine = mine || slices.Contains(strings.Split(toStringMap(x.Values)["to"], ","), e.Owner)
	}
	cmds, err := b.r.XRange(ctx, StreamKey(b.project, "cmd"), "-", "+").Result()
	if err != nil {
		return oldRelayPlan{}, err
	}
	for _, x := range cmds {
		f := toStringMap(x.Values)
		mine = mine || f["target"] == e.Owner && (x.ID == ref || f["ref"] == ref)
	}
	if !mine {
		return oldRefuse("%s was not addressed to %s (or is no longer retained): a reviewer replies only to what it was sent", ref, e.Owner), nil
	}
	p := oldRelayPlan{}
	p.TextOp = p.xadd(StreamKey(b.project, "cmd"), streamMaxLen, map[string]string{
		"from": e.Owner, "target": target, "type": CmdReply, "ref": ref, "command": msg, "text_complete": "yes"})
	return p, nil
}

func (b oldBus) planGateClose(ctx context.Context, e OutboxEntry) (oldRelayPlan, error) {
	agent, ref, note := e.Args["agent"], e.Args["ref"], strings.TrimSpace(e.Args["note"])
	if !ValidName(agent) || ref == "" {
		return oldRefuse("gate-close needs a valid agent and a ref"), nil
	}
	if note == "" {
		return oldRefuse("gate-close needs a note (it is the audit trace)"), nil
	}
	gate := GateKey(b.project, agent)
	meta, err := b.r.HGet(ctx, gate, ref).Result()
	if errors.Is(err, redis.Nil) {
		return oldRefuse("no open gate %s on %s", ref, agent), nil
	}
	if err != nil {
		return oldRelayPlan{}, err
	}
	g := ParseGateMeta(meta)
	if g.Challenger != e.Owner { // the CLI's rule: an agent closes only the gates it opened
		return oldRefuse("gate %s on %s was opened by %s; only its challenger or a person closes it", ref, agent, g.Challenger), nil
	}
	text := fmt.Sprintf("gate %s closed without a verdict by %s: %s", ref, e.Owner, note)
	if err := ValidateText(text, CmdMaxRunes); err != nil {
		return oldRefuse("%v", err), nil
	}
	p := oldRelayPlan{}
	p.Pre = []oldRelayPre{{K: p.key(gate), F: ref, V: meta, Why: "gate " + ref + " on " + agent + " closed or changed meanwhile"}}
	p.Ops = append(p.Ops, oldRelayOp{Op: "hdel", K: p.key(gate), F: ref})
	p.xadd(StreamKey(b.project, "cmd"), streamMaxLen, map[string]string{
		"from": e.Owner, "target": agent, "type": CmdReply, "ref": ref, "command": text, "text_complete": "yes", "wake": "no"})
	p.Text = fmt.Sprintf("closed %s %s (opened by %s)", agent, ref, g.Challenger)
	return p, nil
}

func (b oldBus) planReport(e OutboxEntry) oldRelayPlan {
	a := e.Args
	msg, kind, needs := a["message"], a["kind"], a["needs"]
	if kind == "" {
		kind = ReportNote
	}
	if kind != ReportNote && kind != ReportAuto {
		return oldRefuse("report kind %q: note or auto", kind)
	}
	if strings.TrimSpace(msg) == "" {
		return oldRefuse("an empty report")
	}
	if !ValidNeeds(needs) {
		return oldRefuse("needs %q: answer or read", needs)
	}
	if err := ValidateText(msg, reportFullMax()); err != nil {
		return oldRefuse("%v", err)
	}
	if err := CheckBody(context.Background(), CapReport, "report", msg, false); err != nil {
		return oldRefuse("%v", err)
	}
	var to []string
	if a["to"] != "" {
		to = strings.Split(a["to"], ",")
	}
	for _, t := range to {
		if !ValidName(t) || t == "anonymous" {
			return oldRefuse("report to %q: not an agent", t)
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
	p := oldRelayPlan{}
	reportOp := p.xadd(StreamKey(b.project, "report"), streamMaxLen, values)
	p.Ops = append(p.Ops, oldRelayOp{Op: "hdel", K: p.key(HandoffKey(b.project)), F: e.Owner}) // a report voids the owner's hand-off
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

func auditStrings(a []any) []string {
	out := make([]string, len(a))
	for i, v := range a {
		out[i] = fmt.Sprint(v)
	}
	return out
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

// applyRelay runs plan for e under the lease token.
func (b oldBus) applyRelay(ctx context.Context, token string, e OutboxEntry, plan oldRelayPlan) (RelayResult, error) {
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
func (b oldBus) Relay(ctx context.Context, token string, e OutboxEntry, host HostProc) (RelayResult, error) {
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
func (b oldBus) FencedPruneOutbox(ctx context.Context, token, role string, keep time.Duration) (int, error) {
	if !ValidName(role) {
		return 0, fmt.Errorf("relay: invalid role %q", role)
	}
	n, err := pruneOutbox.Run(ctx, b.r, []string{DispatchKey(b.project), OutboxKey(b.project, role), OutboxResultKey(b.project, role)},
		token, keep.Milliseconds()).Int()
	return n, notHolder(err)
}

// OutboxBacklog is role's outbox entries the relay has not answered, and
// the oldest one's time (zero for none): the relay's health (2b).
func (b oldBus) OutboxBacklog(ctx context.Context, role string) (int, time.Time, error) {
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

// relaySnapshot reads the owner's entry: its raw value ("" absent) and
// parsed snapshot (nil absent or unparseable, as updateSnapshot).
func (b oldBus) relaySnapshot(ctx context.Context, agent string) (string, *AgentSnapshot, error) {
	raw, err := b.r.HGet(ctx, AgentsKey(b.project), agent).Result()
	if errors.Is(err, redis.Nil) {
		return "", nil, nil
	}
	if err != nil {
		return "", nil, err
	}
	var s AgentSnapshot
	if json.Unmarshal([]byte(raw), &s) != nil {
		return raw, nil, nil
	}
	return raw, &s, nil
}

// snapshotOps adds to p the owner's entry written as next, only while it
// still holds raw (absent when raw is "").
func (b oldBus) snapshotOps(p *oldRelayPlan, agent, raw string, next AgentSnapshot) error {
	out, err := json.Marshal(next)
	if err != nil {
		return err
	}
	k := p.key(AgentsKey(b.project))
	p.Pre = append(p.Pre, oldRelayPre{K: k, F: agent, V: raw, Absent: raw == "", Why: agent + "'s entry in agents changed meanwhile"})
	p.Ops = append(p.Ops, oldRelayOp{Op: "hset", K: k, F: agent, V: string(out)})
	return nil
}

func (b oldBus) planStatus(ctx context.Context, e OutboxEntry, host HostProc) (oldRelayPlan, error) {
	a := e.Args
	state, msg := a["state"], a["message"]
	if !ValidStates[state] {
		return oldRefuse("invalid state %q (working|idle|blocked|waiting|done)", state), nil
	}
	if err := ValidateText(msg, CmdMaxRunes); err != nil {
		return oldRefuse("%v", err), nil
	}
	pid, start, err := relayPID(a)
	if err != nil {
		return oldRefuse("%v", err), nil
	}
	who := AgentIdent{Pane: a["pane"], Session: a["session"], PID: pid, PIDStart: start, BootID: a["boot_id"], Terminal: a["terminal"],
		Client: a["client"], Provider: a["provider"], Model: a["model"], ClientFP: a["client_fp"], Tier: a["tier"],
		Endpoint: a["endpoint"], EndpointFP: a["endpoint_fp"], ClaudeConfigDir: a["claude_config_dir"]}
	for _, v := range []string{who.Pane, who.Session, who.BootID, who.Terminal, who.Client, who.Provider, who.Model, who.ClientFP, who.Tier, who.Endpoint, who.EndpointFP, who.ClaudeConfigDir} {
		if err := ValidateText(v, 512); err != nil {
			return oldRefuse("identity: %v", err), nil
		}
	}
	text := "status " + state + " recorded"
	if pid > 0 {
		agents, err := b.Agents(ctx)
		if err != nil {
			return oldRelayPlan{}, err
		}
		for name, s := range agents {
			if name != e.Owner && s.PID == pid && s.PIDStart == start {
				return oldRefuse("pid %d (start %d) is %s's process, not %s's", pid, start, name, e.Owner), nil
			}
		}
		pane, why := ownedOn(ctx, host, e.Owner, pid, start, who.BootID)
		if pane == "" {
			text += "; its process (pid " + strconv.Itoa(pid) + ") is not verified as " + e.Owner + "'s own (" + why + "): the identity is not recorded"
			who.PID, who.PIDStart, who.BootID = 0, 0, ""
		}
		who.Pane = pane
	} else {
		who.Pane = "" // a pane is only ever the proven terminal's
	}
	now, err := b.ServerTime(ctx)
	if err != nil {
		return oldRelayPlan{}, err
	}
	raw, old, err := b.relaySnapshot(ctx, e.Owner)
	if err != nil {
		return oldRelayPlan{}, err
	}
	next := mergeSnapshot(old, AgentSnapshot{State: state, Message: msg, TS: now.UnixMilli(), Pane: who.Pane, Session: who.Session,
		PID: who.PID, PIDStart: who.PIDStart, BootID: who.BootID, Terminal: who.Terminal, Client: who.Client, Provider: who.Provider,
		Model: who.Model, ClientFP: who.ClientFP, ClaudeConfigDir: who.ClaudeConfigDir, Tier: who.Tier, Endpoint: who.Endpoint, EndpointFP: who.EndpointFP}, false)
	p := oldRelayPlan{Text: text}
	if err := b.snapshotOps(&p, e.Owner, raw, next); err != nil {
		return oldRelayPlan{}, err
	}
	p.xadd(StreamKey(b.project, "status"), streamMaxLen, map[string]string{"agent": e.Owner, "state": state, "message": msg})
	if state != "idle" { // what an agent declares right after its hand-off: the record stands
		p.Ops = append(p.Ops, oldRelayOp{Op: "hdel", K: p.key(HandoffKey(b.project)), F: e.Owner})
	}
	return p, nil
}

func (b oldBus) planTurn(ctx context.Context, e OutboxEntry) (oldRelayPlan, error) {
	state := e.Args["state"]
	if state != "idle" && state != "working" {
		return oldRefuse("turn: idle or working"), nil
	}
	pid, start, err := relayPID(e.Args)
	if err != nil || pid == 0 {
		return oldRefuse("turn: %v", cmpErr(err, ErrNotProved)), nil
	}
	now, err := b.ServerTime(ctx)
	if err != nil {
		return oldRelayPlan{}, err
	}
	return b.planSnapshotChange(ctx, e.Owner, "turned "+state, turnChange(state, pid, start, now.UnixMilli()))
}

func (b oldBus) planProveSession(ctx context.Context, e OutboxEntry) (oldRelayPlan, error) {
	a := e.Args
	pid, start, err := relayPID(a)
	if err != nil || pid == 0 {
		return oldRefuse("prove session: %v", cmpErr(err, errors.New("no process"))), nil
	}
	if !ValidSessionID(a["session"]) {
		return oldRefuse("prove session: %q is not a session id", a["session"]), nil
	}
	at, err := strconv.ParseInt(a["at"], 10, 64)
	if err != nil || at <= 0 {
		return oldRefuse("prove session: no stamp"), nil
	}
	return b.planSnapshotChange(ctx, e.Owner, "session proved", proveChange(e.Owner, pid, start, a["session"], at))
}

// planSnapshotChange plans change on the owner's entry as read; the
// change's refusal refuses the entry.
func (b oldBus) planSnapshotChange(ctx context.Context, agent, text string, change func(*AgentSnapshot) (AgentSnapshot, error)) (oldRelayPlan, error) {
	raw, old, err := b.relaySnapshot(ctx, agent)
	if err != nil {
		return oldRelayPlan{}, err
	}
	next, err := change(old)
	if err != nil {
		return oldRefuse("%v", err), nil
	}
	p := oldRelayPlan{Text: text}
	if err := b.snapshotOps(&p, agent, raw, next); err != nil {
		return oldRelayPlan{}, err
	}
	return p, nil
}

// planHandoff is DeclareHandoff's rule: the report is the owner's own, the
// stored entry is the process (pid, start) in its proved session; the idle
// status, the record and the idle snapshot are written together, at one
// time.
func (b oldBus) planHandoff(ctx context.Context, e OutboxEntry) (oldRelayPlan, error) {
	a := e.Args
	report := a["report"]
	if !streamIDPattern.MatchString(report) {
		return oldRefuse("handoff: %q is not a report id", report), nil
	}
	pid, start, err := relayPID(a)
	if err != nil || pid == 0 || !ValidSessionID(a["session"]) {
		return oldRefuse("%v", ErrHandoffNotVerified), nil
	}
	es, err := b.r.XRange(ctx, StreamKey(b.project, "report"), report, report).Result()
	if err != nil {
		return oldRelayPlan{}, err
	}
	if len(es) == 0 || toStringMap(es[0].Values)["agent"] != e.Owner {
		return oldRefuse("%v", ErrHandoffNotOwnReport), nil
	}
	raw, old, err := b.relaySnapshot(ctx, e.Owner)
	if err != nil {
		return oldRelayPlan{}, err
	}
	if old == nil || old.PID != pid || old.PIDStart != start || old.IdentSession != a["session"] {
		return oldRefuse("%v", ErrHandoffNotVerified), nil
	}
	now, err := b.ServerTime(ctx)
	if err != nil {
		return oldRelayPlan{}, err
	}
	at := now.UnixMilli()
	rec, err := json.Marshal(Handoff{Report: report, Session: a["session"], PID: pid, PIDStart: start, At: at})
	if err != nil {
		return oldRelayPlan{}, err
	}
	msg := handoffIdleMessage(report)
	next := mergeSnapshot(old, AgentSnapshot{State: "idle", Message: msg, TS: at, Pane: old.Pane, Session: a["session"],
		PID: pid, PIDStart: start, BootID: old.BootID, Terminal: old.Terminal, Client: old.Client, Provider: old.Provider,
		Model: old.Model, ClientFP: old.ClientFP, ClaudeConfigDir: old.ClaudeConfigDir, Tier: old.Tier}, false)
	p := oldRelayPlan{Text: "hand-off recorded (report " + report + ")"}
	if err := b.snapshotOps(&p, e.Owner, raw, next); err != nil {
		return oldRelayPlan{}, err
	}
	p.xadd(StreamKey(b.project, "status"), streamMaxLen, map[string]string{"agent": e.Owner, "state": "idle", "message": msg})
	p.Ops = append(p.Ops, oldRelayOp{Op: "hset", K: p.key(HandoffKey(b.project)), F: e.Owner, V: string(rec)})
	return p, nil
}

// planCheckback is SetCheckback's rule (count and first set kept for the
// same what), or ClearCheckback with clear=yes.
func (b oldBus) planCheckback(ctx context.Context, e OutboxEntry) (oldRelayPlan, error) {
	k := CheckbackKey(b.project)
	if e.Args["clear"] == "yes" {
		p := oldRelayPlan{Text: "check-back cleared"}
		p.Ops = append(p.Ops, oldRelayOp{Op: "hdel", K: p.key(k), F: e.Owner})
		return p, nil
	}
	what := strings.TrimSpace(e.Args["what"])
	d, err := relayFor(e.Args["for"])
	switch {
	case err != nil:
		return oldRefuse("%v", err), nil
	case d < time.Millisecond:
		return oldRefuse("a check-back is due after at least a millisecond"), nil
	case what == "" || utf8.RuneCountInString(what) > CheckbackTextMax || !health.SafeText(what) || strings.ContainsAny(what, "\n\t"):
		return oldRefuse("a check-back says what is in flight in one line of plain text, at most %d characters, with no credential", CheckbackTextMax), nil
	}
	raw, err := b.r.HGet(ctx, k, e.Owner).Result()
	if err != nil && !errors.Is(err, redis.Nil) {
		return oldRelayPlan{}, err
	}
	now, err := b.ServerTime(ctx)
	if err != nil {
		return oldRelayPlan{}, err
	}
	ms, norm := now.UnixMilli(), strings.ToLower(what)
	c := Checkback{DueMs: ms + d.Milliseconds(), What: what, SetID: ms, Count: 1, FirstSetID: ms, Norm: norm}
	var old Checkback
	if raw != "" && json.Unmarshal([]byte(raw), &old) == nil && old.Norm == norm && old.Count >= 1 && old.FirstSetID > 0 {
		c.Count, c.FirstSetID = old.Count+1, old.FirstSetID
	}
	v, err := json.Marshal(c)
	if err != nil {
		return oldRelayPlan{}, err
	}
	p := oldRelayPlan{Text: fmt.Sprintf("check-back set, due in %v", d)}
	kk := p.key(k)
	p.Pre = append(p.Pre, oldRelayPre{K: kk, F: e.Owner, V: raw, Absent: raw == "", Why: "the check-back changed meanwhile"})
	p.Ops = append(p.Ops, oldRelayOp{Op: "hset", K: kk, F: e.Owner, V: string(v)})
	return p, nil
}

// planBackground is SetBackground's rule (by = the owner), or
// ClearBackground with clear=yes.
func (b oldBus) planBackground(ctx context.Context, e OutboxEntry) (oldRelayPlan, error) {
	k := BackgroundKey(b.project, e.Owner)
	p := oldRelayPlan{}
	if e.Args["clear"] == "yes" {
		p.Text = "background cleared"
		p.Ops = append(p.Ops, oldRelayOp{Op: "del", K: p.key(k)})
		return p, nil
	}
	text := strings.TrimSpace(e.Args["text"])
	d, err := relayFor(e.Args["for"])
	switch {
	case err != nil:
		return oldRefuse("%v", err), nil
	case text == "":
		return oldRefuse("empty background text: say what runs, or clear it"), nil
	case strings.ContainsFunc(text, unicode.IsControl):
		return oldRefuse("the background text is one line, with no control characters"), nil
	case d < time.Millisecond || d > BackgroundMaxFor:
		return oldRefuse("for %v: at least 1ms, at most 24h", d), nil
	}
	if err := ValidateText(text, BackgroundTextMax); err != nil {
		return oldRefuse("%v", err), nil
	}
	now, err := b.ServerTime(ctx)
	if err != nil {
		return oldRelayPlan{}, err
	}
	kk := p.key(k)
	p.Ops = append(p.Ops, oldRelayOp{Op: "del", K: kk},
		oldRelayOp{Op: "hset", K: kk, FV: []string{"text", text, "since", strconv.FormatInt(now.UnixMilli(), 10), "by", e.Owner}},
		oldRelayOp{Op: "pexpire", K: kk, Max: strconv.FormatInt(d.Milliseconds(), 10)})
	p.Text = fmt.Sprintf("background set for %v", d)
	return p, nil
}

// planBgTasks is WriteBgTasks's rule (a task seen before keeps its
// first_seen), or DropBgTasks with drop=yes, on the key of the process the
// entry names (pid in the record or its own arg, start as digits: never
// through a float); the key keeps BgTasksRelayTTL (holder-drain-auto §3.1 B:
// a relayed agent's pid is never judged by the dispatcher's pass).
func (b oldBus) planBgTasks(ctx context.Context, e OutboxEntry) (oldRelayPlan, error) {
	start, ok := procDigits(e.Args["start"], 64)
	if !ok {
		return oldRefuse("bgtasks: start %q is not a process start", e.Args["start"]), nil
	}
	p := oldRelayPlan{}
	if e.Args["drop"] == "yes" {
		pid, ok := procDigits(e.Args["pid"], 31)
		if !ok {
			return oldRefuse("bgtasks: pid %q is not a pid", e.Args["pid"]), nil
		}
		p.Text = "background tasks dropped"
		p.Ops = append(p.Ops, oldRelayOp{Op: "del", K: p.key(BgTasksKey(b.project, e.Owner, ProcID{PID: int(pid), Start: start}))})
		return p, nil
	}
	var rec BgTasks
	if err := json.Unmarshal([]byte(e.Args["record"]), &rec); err != nil {
		return oldRefuse("bgtasks: the record is not JSON (%v)", err), nil
	}
	if rec.PID <= 0 {
		return oldRefuse("invalid background record: pid %d", rec.PID), nil
	}
	if err := validBgHeader(rec); err != nil {
		return oldRefuse("%v", err), nil
	}
	k := BgTasksKey(b.project, e.Owner, ProcID{PID: rec.PID, Start: start})
	if err := validBgRecord(rec.Tasks, rec.Crons); err != nil {
		return oldRefuse("%v", err), nil
	}
	raw, err := b.r.Get(ctx, k).Result()
	if err != nil && !errors.Is(err, redis.Nil) {
		return oldRelayPlan{}, err
	}
	now, err := b.ServerTime(ctx)
	if err != nil {
		return oldRelayPlan{}, err
	}
	seen := map[string]int64{}
	var old BgTasks
	if raw != "" && json.Unmarshal([]byte(raw), &old) == nil && old.PID == rec.PID {
		for _, t := range old.Tasks {
			seen[t.IDHash] = t.FirstSeen
		}
	}
	rec.Source, rec.At = "hooks", now.UnixMilli()
	if rec.Tasks == nil {
		rec.Tasks = []BgTask{}
	}
	if rec.Crons == nil {
		rec.Crons = []BgCron{}
	}
	for i, t := range rec.Tasks {
		rec.Tasks[i].FirstSeen = rec.At
		if f, ok := seen[t.IDHash]; ok && f > 0 {
			rec.Tasks[i].FirstSeen = f
		}
	}
	out, err := json.Marshal(rec)
	if err != nil {
		return oldRelayPlan{}, err
	}
	kk := p.key(k)
	p.Pre = append(p.Pre, oldRelayPre{K: kk, Get: true, V: raw, Absent: raw == "", Why: "the background tasks changed meanwhile"})
	p.Ops = append(p.Ops, oldRelayOp{Op: "setpx", K: kk, V: string(out), Max: strconv.FormatInt(BgTasksRelayTTL.Milliseconds(), 10)})
	p.Text = fmt.Sprintf("%d background tasks recorded", len(rec.Tasks))
	return p, nil
}

// planHelpers is WriteHelper's rule: a valid record, its at Redis TIME.
func (b oldBus) planHelpers(ctx context.Context, e OutboxEntry) (oldRelayPlan, error) {
	var rec HelperRecord
	if err := json.Unmarshal([]byte(e.Args["record"]), &rec); err != nil {
		return oldRefuse("helpers: the record is not JSON (%v)", err), nil
	}
	if err := rec.valid(); err != nil {
		return oldRefuse("%v", err), nil
	}
	if rec.Backends == nil {
		rec.Backends = []HelperBackend{}
	}
	now, err := b.ServerTime(ctx)
	if err != nil {
		return oldRelayPlan{}, err
	}
	rec.At = now.UnixMilli()
	out, err := json.Marshal(rec)
	if err != nil {
		return oldRelayPlan{}, err
	}
	p := oldRelayPlan{Text: "helper " + rec.State}
	p.Ops = append(p.Ops, oldRelayOp{Op: "hset", K: p.key(HelpersKey(b.project)), F: e.Owner, V: string(out)})
	return p, nil
}

// planUsage is SetUsage's: a usage snapshot, the owner's field.
func (b oldBus) planUsage(e OutboxEntry) (oldRelayPlan, error) {
	var snap UsageSnapshot
	if err := json.Unmarshal([]byte(e.Args["snapshot"]), &snap); err != nil {
		return oldRefuse("usage: the snapshot is not JSON (%v)", err), nil
	}
	out, err := json.Marshal(snap)
	if err != nil {
		return oldRelayPlan{}, err
	}
	p := oldRelayPlan{Text: "usage recorded"}
	p.Ops = append(p.Ops, oldRelayOp{Op: "hset", K: p.key(UsageKey(b.project)), F: e.Owner, V: string(out)})
	return p, nil
}

// planResume is RecordResume's rule: the stored verified process is in the
// hook's process chain (pid:start,…), checked while the entry is unchanged.
func (b oldBus) planResume(ctx context.Context, e OutboxEntry) (oldRelayPlan, error) {
	a := e.Args
	session, profile := a["session"], a["profile"]
	if !ValidSessionID(session) {
		return oldRefuse("record resume: %q is not a session id", session), nil
	}
	if profile != "" && !ValidName(profile) {
		return oldRefuse("record resume: %q is not a profile name", profile), nil
	}
	links := strings.Split(a["chain"], ",")
	if a["chain"] == "" || len(links) > MaxResumeAncestors {
		return oldRefuse("%v", ErrNotProved), nil
	}
	raw, old, err := b.relaySnapshot(ctx, e.Owner)
	if err != nil {
		return oldRelayPlan{}, err
	}
	proved := false
	for _, l := range links {
		pidS, startS, _ := strings.Cut(l, ":")
		pid, err1 := strconv.Atoi(pidS)
		start, err2 := strconv.ParseUint(startS, 10, 64)
		if err1 != nil || err2 != nil {
			return oldRefuse("record resume: chain link %q is not pid:start", l), nil
		}
		proved = proved || old != nil && old.PID > 0 && old.PIDStart != 0 && pid == old.PID && start == old.PIDStart
	}
	if !proved {
		return oldRefuse("%v", ErrNotProved), nil
	}
	now, err := b.ServerTime(ctx)
	if err != nil {
		return oldRelayPlan{}, err
	}
	rec, err := json.Marshal(ResumeRecord{Session: session, Profile: profile, At: now.UnixMilli()})
	if err != nil {
		return oldRelayPlan{}, err
	}
	p := oldRelayPlan{Text: "resume recorded"}
	k := p.key(AgentsKey(b.project))
	p.Pre = append(p.Pre, oldRelayPre{K: k, F: e.Owner, V: raw, Why: e.Owner + "'s entry in agents changed meanwhile"})
	p.Ops = append(p.Ops, oldRelayOp{Op: "hset", K: p.key(ResumeKey(b.project)), F: e.Owner, V: string(rec)})
	return p, nil
}

func (b oldBus) planDelivery(ctx context.Context, e OutboxEntry) (oldRelayPlan, error) {
	a := e.Args
	inboxID, cmdID, task, mode, delivery := a["inbox_id"], a["cmd_id"], a["task"], a["mode"], a["delivery"]
	if mode != "attempt" && mode != "finish" && mode != "skip" {
		return oldRefuse("delivery mode %q: attempt, finish or skip", mode), nil
	}
	if !relayDeliveries[delivery] {
		return oldRefuse("delivery %q: uncertain, output_written, missing or expired", delivery), nil
	}
	if !validStreamID(inboxID) || !validStreamID(cmdID) || (task != "" && !ValidName(task)) {
		return oldRefuse("delivery needs the inbox entry, its cmd id and the task"), nil
	}
	es, err := b.r.XRange(ctx, InboxKey(b.project, e.Owner), inboxID, inboxID).Result()
	if err != nil {
		return oldRelayPlan{}, err
	}
	if len(es) == 0 || toStringMap(es[0].Values)["cmd_id"] != cmdID {
		return oldRefuse("%s is not an entry of %s's inbox copying %s", inboxID, e.Owner, cmdID), nil
	}
	if task == "" || mode == "skip" {
		return oldRelayPlan{Text: "no request to mark"}, nil
	}
	k := BoardKey(b.project)
	raw, err := b.r.HGet(ctx, k, task).Result()
	if errors.Is(err, redis.Nil) {
		return oldRelayPlan{Text: "no request to mark"}, nil
	}
	if err != nil {
		return oldRelayPlan{}, err
	}
	var entry map[string]any
	dec := json.NewDecoder(bytes.NewReader([]byte(raw)))
	dec.UseNumber() // a large number is kept as written
	if err := dec.Decode(&entry); err != nil {
		return oldRefuse("the board's %s is not JSON", task), nil
	}
	r, _ := entry["request"].(map[string]any)
	if r == nil || r["id"] != cmdID || r["target"] != e.Owner {
		return oldRefuse("the request of %s is not %s addressed to %s", task, cmdID, e.Owner), nil
	}
	now, err := b.ServerTime(ctx)
	if err != nil {
		return oldRelayPlan{}, err
	}
	r["delivery"] = delivery
	if mode == "attempt" {
		n, _ := r["attempts"].(json.Number)
		c, _ := n.Int64()
		r["attempts"] = c + 1
		if a["recovered"] == "1" {
			r["duplicate_possible"] = true
		}
	} else if delivery == "output_written" {
		r["output_written_at"] = now.UnixMilli()
	}
	out, err := json.Marshal(entry)
	if err != nil {
		return oldRelayPlan{}, err
	}
	p := oldRelayPlan{Text: fmt.Sprintf("%s: %s %s", task, mode, delivery)}
	kk := p.key(k)
	p.Pre = append(p.Pre, oldRelayPre{K: kk, F: task, V: raw, Why: "the board's " + task + " changed meanwhile"})
	p.Ops = append(p.Ops, oldRelayOp{Op: "hset", K: kk, F: task, V: string(out)})
	return p, nil
}

// lastInboxCopy is the cmd_id of role's newest inbox entry, "" for an empty
// inbox.
func (b oldBus) lastInboxCopy(ctx context.Context, role string) (string, error) {
	es, err := b.r.XRevRangeN(ctx, InboxKey(b.project, role), "+", "-", 1).Result()
	if err != nil || len(es) == 0 {
		return "", err
	}
	id, _ := es[0].Values["cmd_id"].(string)
	if !validStreamID(id) {
		return "", fmt.Errorf("relay: %s's last inbox entry %s has no cmd_id", role, es[0].ID)
	}
	return id, nil
}

// inboxStart is where an empty inbox begins: after the role's subscribe
// group's last read on {p}:cmd when it has one (what it has not read yet is
// copied), else after the stream's newest entry.
func (b oldBus) inboxStart(ctx context.Context, role string) (string, error) {
	stream := StreamKey(b.project, "cmd")
	groups, err := b.r.XInfoGroups(ctx, stream).Result()
	if err != nil && !strings.Contains(err.Error(), "no such key") {
		return "", err
	}
	for _, g := range groups {
		if g.Name == role {
			return g.LastDeliveredID, nil
		}
	}
	es, err := b.r.XRevRangeN(ctx, stream, "+", "-", 1).Result()
	if err != nil {
		return "", err
	}
	if len(es) == 0 {
		return "0-0", nil
	}
	return es[0].ID, nil
}

// FillInbox copies role's {p}:cmd entries after scanned (the last cmd id
// the caller examined; "" from the inbox's last copy) into its inbox, under
// the lease token. It returns the last cmd id examined and the number
// copied; ErrNotHolder without the lease, nothing written.
func (b oldBus) FillInbox(ctx context.Context, token, role, scanned string) (string, int, error) {
	if !ValidName(role) {
		return scanned, 0, fmt.Errorf("relay: invalid role %q", role)
	}
	last, err := b.lastInboxCopy(ctx, role)
	if err != nil {
		return scanned, 0, err
	}
	from := last
	if scanned != "" && (from == "" || idLess(from, scanned)) {
		from = scanned
	}
	if from == "" {
		if from, err = b.inboxStart(ctx, role); err != nil {
			return scanned, 0, err
		}
	}
	es, err := b.r.XRangeN(ctx, StreamKey(b.project, "cmd"), "("+from, "+", inboxBatch).Result()
	if err != nil {
		return scanned, 0, err
	}
	if len(es) == 0 {
		return from, 0, nil
	}
	var mine []redis.XMessage
	for _, e := range es {
		if t, _ := e.Values["target"].(string); t == role {
			mine = append(mine, e)
		}
	}
	n, err := b.copyToInbox(ctx, token, role, last, mine)
	if err != nil {
		return scanned, 0, err
	}
	return es[len(es)-1].ID, n, nil
}

// fillInbox: KEYS[1] the lease, KEYS[2] the inbox; ARGV[1] the token,
// ARGV[2] the cmd_id of the inbox's last entry as read ("" empty), ARGV[3]
// the cap, ARGV[4] the copies (JSON lists of field, value). The inbox's
// last cmd_id must still be ARGV[2], else "moved".
var fillInbox = redis.NewScript(fenceCheck + `
local last = redis.call('XREVRANGE', KEYS[2], '+', '-', 'COUNT', 1)
local had = ''
if #last > 0 then
  local f = last[1][2]
  for i = 1, #f, 2 do if f[i] == 'cmd_id' then had = f[i + 1] end end
end
if had ~= ARGV[2] then return 'moved' end
local n = 0
for _, fv in ipairs(cjson.decode(ARGV[4])) do
  redis.call('XADD', KEYS[2], 'MAXLEN', '~', ARGV[3], '*', unpack(fv))
  n = n + 1
end
return n`)

// copyToInbox appends es (cmd entries) to role's inbox when its last
// cmd_id is still last.
func (b oldBus) copyToInbox(ctx context.Context, token, role, last string, es []redis.XMessage) (int, error) {
	copies := make([][]string, 0, len(es))
	for _, e := range es {
		fields := make([]string, 0, len(e.Values))
		for f := range e.Values {
			if f != "cmd_id" {
				fields = append(fields, f)
			}
		}
		sort.Strings(fields)
		fv := []string{"cmd_id", e.ID}
		for _, f := range fields {
			fv = append(fv, f, fmt.Sprint(e.Values[f]))
		}
		copies = append(copies, fv)
	}
	if len(copies) == 0 {
		// Nothing to copy: still fenced, so a dispatcher without the lease
		// learns it here too.
		held, err := b.HoldsDispatch(ctx, token)
		if err != nil {
			return 0, err
		}
		if !held {
			return 0, ErrNotHolder
		}
		return 0, nil
	}
	raw, err := json.Marshal(copies)
	if err != nil {
		return 0, err
	}
	res, err := fillInbox.Run(ctx, b.r, []string{DispatchKey(b.project), InboxKey(b.project, role)}, token, last, InboxMaxLen, string(raw)).Result()
	if err := notHolder(err); err != nil {
		return 0, err
	}
	if res == "moved" {
		return 0, errInboxMoved
	}
	n, ok := res.(int64)
	if !ok {
		return 0, fmt.Errorf("relay: inbox fill answered %v", res)
	}
	return int(n), nil
}

func oldRefuse(format string, a ...any) oldRelayPlan {
	return oldRelayPlan{Refuse: fmt.Sprintf(format, a...)}
}
