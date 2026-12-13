package bus

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/redis/go-redis/v9"

	"github.com/netbja/agent-bus-monitor/health"
)

// The owner's own keys through the relay (reviewer-acl-user §3, PR 2b):
// each verb writes only the owner's field (or its key), by the rule of the
// writer an agent runs today, with Redis TIME read for its times. What reads
// a value to change it is applied only while that value is unchanged.

// relayDispatcherOnly are §3's keys no agent writes itself today: the
// relay refuses them, saying why.
var relayDispatcherOnly = map[string]string{
	"context":  "the dispatcher reads the context fill from the client's status line",
	"sessions": "the dispatcher records the sessions from the transcripts",
	"tokens":   "the dispatcher counts the tokens from the transcripts",
	"audit":    "an audit line comes with the verb that writes it",
}

// planHandoff is DeclareHandoff's rule: the report is the owner's own, the
// stored entry is the process (pid, start) in its proved session; the idle
// status, the record and the idle snapshot are written together, at one
// time.
func (b *Bus) planHandoff(ctx context.Context, e OutboxEntry) (relayPlan, error) {
	a := e.Args
	report := a["report"]
	if !streamIDPattern.MatchString(report) {
		return refuse("handoff: %q is not a report id", report), nil
	}
	pid, start, err := relayPID(a)
	if err != nil || pid == 0 || !ValidSessionID(a["session"]) {
		return refuse("%v", ErrHandoffNotVerified), nil
	}
	es, err := b.r.XRange(ctx, StreamKey(b.project, "report"), report, report).Result()
	if err != nil {
		return relayPlan{}, err
	}
	if len(es) == 0 || toStringMap(es[0].Values)["agent"] != e.Owner {
		return refuse("%v", ErrHandoffNotOwnReport), nil
	}
	raw, old, err := b.relaySnapshot(ctx, e.Owner)
	if err != nil {
		return relayPlan{}, err
	}
	if old == nil || old.PID != pid || old.PIDStart != start || old.IdentSession != a["session"] {
		return refuse("%v", ErrHandoffNotVerified), nil
	}
	now, err := b.ServerTime(ctx)
	if err != nil {
		return relayPlan{}, err
	}
	at := now.UnixMilli()
	rec, err := json.Marshal(Handoff{Report: report, Session: a["session"], PID: pid, PIDStart: start, At: at})
	if err != nil {
		return relayPlan{}, err
	}
	msg := handoffIdleMessage(report)
	next := mergeSnapshot(old, AgentSnapshot{State: "idle", Message: msg, TS: at, Pane: old.Pane, Session: a["session"],
		PID: pid, PIDStart: start, BootID: old.BootID, Terminal: old.Terminal, Client: old.Client, Provider: old.Provider,
		Model: old.Model, ClientFP: old.ClientFP, ClaudeConfigDir: old.ClaudeConfigDir, Tier: old.Tier}, false)
	p := relayPlan{Text: "hand-off recorded (report " + report + ")"}
	if err := b.snapshotOps(&p, e.Owner, raw, next); err != nil {
		return relayPlan{}, err
	}
	p.xadd(StreamKey(b.project, "status"), streamMaxLen, map[string]string{"agent": e.Owner, "state": "idle", "message": msg})
	p.Ops = append(p.Ops, relayOp{Op: "hset", K: p.key(HandoffKey(b.project)), F: e.Owner, V: string(rec)})
	return p, nil
}

// relayFor parses a duration argument.
func relayFor(s string) (time.Duration, error) {
	d, err := time.ParseDuration(s)
	if err != nil {
		return 0, fmt.Errorf("for %q: a duration (10m, 1h)", s)
	}
	return d, nil
}

// planCheckback is SetCheckback's rule (count and first set kept for the
// same what), or ClearCheckback with clear=yes.
func (b *Bus) planCheckback(ctx context.Context, e OutboxEntry) (relayPlan, error) {
	k := CheckbackKey(b.project)
	if e.Args["clear"] == "yes" {
		p := relayPlan{Text: "check-back cleared"}
		p.Ops = append(p.Ops, relayOp{Op: "hdel", K: p.key(k), F: e.Owner})
		return p, nil
	}
	what := strings.TrimSpace(e.Args["what"])
	d, err := relayFor(e.Args["for"])
	switch {
	case err != nil:
		return refuse("%v", err), nil
	case d < time.Millisecond:
		return refuse("a check-back is due after at least a millisecond"), nil
	case what == "" || utf8.RuneCountInString(what) > CheckbackTextMax || !health.SafeText(what) || strings.ContainsAny(what, "\n\t"):
		return refuse("a check-back says what is in flight in one line of plain text, at most %d characters, with no credential", CheckbackTextMax), nil
	}
	raw, err := b.r.HGet(ctx, k, e.Owner).Result()
	if err != nil && !errors.Is(err, redis.Nil) {
		return relayPlan{}, err
	}
	now, err := b.ServerTime(ctx)
	if err != nil {
		return relayPlan{}, err
	}
	ms, norm := now.UnixMilli(), strings.ToLower(what)
	c := Checkback{DueMs: ms + d.Milliseconds(), What: what, SetID: ms, Count: 1, FirstSetID: ms, Norm: norm}
	var old Checkback
	if raw != "" && json.Unmarshal([]byte(raw), &old) == nil && old.Norm == norm && old.Count >= 1 && old.FirstSetID > 0 {
		c.Count, c.FirstSetID = old.Count+1, old.FirstSetID
	}
	v, err := json.Marshal(c)
	if err != nil {
		return relayPlan{}, err
	}
	p := relayPlan{Text: fmt.Sprintf("check-back set, due in %v", d)}
	kk := p.key(k)
	p.Pre = append(p.Pre, relayPre{K: kk, F: e.Owner, V: raw, Absent: raw == "", Why: "the check-back changed meanwhile"})
	p.Ops = append(p.Ops, relayOp{Op: "hset", K: kk, F: e.Owner, V: string(v)})
	return p, nil
}

// planBackground is SetBackground's rule (by = the owner), or
// ClearBackground with clear=yes.
func (b *Bus) planBackground(ctx context.Context, e OutboxEntry) (relayPlan, error) {
	k := BackgroundKey(b.project, e.Owner)
	p := relayPlan{}
	if e.Args["clear"] == "yes" {
		p.Text = "background cleared"
		p.Ops = append(p.Ops, relayOp{Op: "del", K: p.key(k)})
		return p, nil
	}
	text := strings.TrimSpace(e.Args["text"])
	d, err := relayFor(e.Args["for"])
	switch {
	case err != nil:
		return refuse("%v", err), nil
	case text == "":
		return refuse("empty background text: say what runs, or clear it"), nil
	case strings.ContainsFunc(text, unicode.IsControl):
		return refuse("the background text is one line, with no control characters"), nil
	case d < time.Millisecond || d > BackgroundMaxFor:
		return refuse("for %v: at least 1ms, at most 24h", d), nil
	}
	if err := ValidateText(text, BackgroundTextMax); err != nil {
		return refuse("%v", err), nil
	}
	now, err := b.ServerTime(ctx)
	if err != nil {
		return relayPlan{}, err
	}
	kk := p.key(k)
	p.Ops = append(p.Ops, relayOp{Op: "del", K: kk},
		relayOp{Op: "hset", K: kk, FV: []string{"text", text, "since", strconv.FormatInt(now.UnixMilli(), 10), "by", e.Owner}},
		relayOp{Op: "pexpire", K: kk, Max: strconv.FormatInt(d.Milliseconds(), 10)})
	p.Text = fmt.Sprintf("background set for %v", d)
	return p, nil
}

// procDigits is a relayed pid or process start read strictly, as
// ParseBgTasksKey reads the key (§3.1 B): ASCII digits only, no sign, no
// leading zero, not 0, within bits; ok false otherwise.
func procDigits(s string, bits int) (uint64, bool) {
	if !isAllDigits(s) || s[0] == '0' {
		return 0, false
	}
	n, err := strconv.ParseUint(s, 10, bits)
	return n, err == nil
}

// planBgTasks is WriteBgTasks's rule (a task seen before keeps its
// first_seen), or DropBgTasks with drop=yes, on the key of the process the
// entry names (pid in the record or its own arg, start as digits: never
// through a float); the key keeps BgTasksRelayTTL (holder-drain-auto §3.1 B:
// a relayed agent's pid is never judged by the dispatcher's pass).
func (b *Bus) planBgTasks(ctx context.Context, e OutboxEntry) (relayPlan, error) {
	start, ok := procDigits(e.Args["start"], 64)
	if !ok {
		return refuse("bgtasks: start %q is not a process start", e.Args["start"]), nil
	}
	p := relayPlan{}
	if e.Args["drop"] == "yes" {
		pid, ok := procDigits(e.Args["pid"], 31)
		if !ok {
			return refuse("bgtasks: pid %q is not a pid", e.Args["pid"]), nil
		}
		p.Text = "background tasks dropped"
		p.Ops = append(p.Ops, relayOp{Op: "del", K: p.key(BgTasksKey(b.project, e.Owner, ProcID{PID: int(pid), Start: start}))})
		return p, nil
	}
	var rec BgTasks
	if err := json.Unmarshal([]byte(e.Args["record"]), &rec); err != nil {
		return refuse("bgtasks: the record is not JSON (%v)", err), nil
	}
	if rec.PID <= 0 {
		return refuse("invalid background record: pid %d", rec.PID), nil
	}
	if err := validBgHeader(rec); err != nil {
		return refuse("%v", err), nil
	}
	k := BgTasksKey(b.project, e.Owner, ProcID{PID: rec.PID, Start: start})
	if err := validBgRecord(rec.Tasks, rec.Crons); err != nil {
		return refuse("%v", err), nil
	}
	raw, err := b.r.Get(ctx, k).Result()
	if err != nil && !errors.Is(err, redis.Nil) {
		return relayPlan{}, err
	}
	now, err := b.ServerTime(ctx)
	if err != nil {
		return relayPlan{}, err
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
		return relayPlan{}, err
	}
	kk := p.key(k)
	p.Pre = append(p.Pre, relayPre{K: kk, Get: true, V: raw, Absent: raw == "", Why: "the background tasks changed meanwhile"})
	p.Ops = append(p.Ops, relayOp{Op: "setpx", K: kk, V: string(out), Max: strconv.FormatInt(BgTasksRelayTTL.Milliseconds(), 10)})
	p.Text = fmt.Sprintf("%d background tasks recorded", len(rec.Tasks))
	return p, nil
}

// planHelpers is WriteHelper's rule: a valid record, its at Redis TIME.
func (b *Bus) planHelpers(ctx context.Context, e OutboxEntry) (relayPlan, error) {
	var rec HelperRecord
	if err := json.Unmarshal([]byte(e.Args["record"]), &rec); err != nil {
		return refuse("helpers: the record is not JSON (%v)", err), nil
	}
	if err := rec.valid(); err != nil {
		return refuse("%v", err), nil
	}
	if rec.Backends == nil {
		rec.Backends = []HelperBackend{}
	}
	now, err := b.ServerTime(ctx)
	if err != nil {
		return relayPlan{}, err
	}
	rec.At = now.UnixMilli()
	out, err := json.Marshal(rec)
	if err != nil {
		return relayPlan{}, err
	}
	p := relayPlan{Text: "helper " + rec.State}
	p.Ops = append(p.Ops, relayOp{Op: "hset", K: p.key(HelpersKey(b.project)), F: e.Owner, V: string(out)})
	return p, nil
}

// planUsage is SetUsage's: a usage snapshot, the owner's field.
func (b *Bus) planUsage(e OutboxEntry) (relayPlan, error) {
	var snap UsageSnapshot
	if err := json.Unmarshal([]byte(e.Args["snapshot"]), &snap); err != nil {
		return refuse("usage: the snapshot is not JSON (%v)", err), nil
	}
	out, err := json.Marshal(snap)
	if err != nil {
		return relayPlan{}, err
	}
	p := relayPlan{Text: "usage recorded"}
	p.Ops = append(p.Ops, relayOp{Op: "hset", K: p.key(UsageKey(b.project)), F: e.Owner, V: string(out)})
	return p, nil
}

// planResume is RecordResume's rule: the stored verified process is in the
// hook's process chain (pid:start,…), checked while the entry is unchanged.
func (b *Bus) planResume(ctx context.Context, e OutboxEntry) (relayPlan, error) {
	a := e.Args
	session, profile := a["session"], a["profile"]
	if !ValidSessionID(session) {
		return refuse("record resume: %q is not a session id", session), nil
	}
	if profile != "" && !ValidName(profile) {
		return refuse("record resume: %q is not a profile name", profile), nil
	}
	links := strings.Split(a["chain"], ",")
	if a["chain"] == "" || len(links) > MaxResumeAncestors {
		return refuse("%v", ErrNotProved), nil
	}
	raw, old, err := b.relaySnapshot(ctx, e.Owner)
	if err != nil {
		return relayPlan{}, err
	}
	proved := false
	for _, l := range links {
		pidS, startS, _ := strings.Cut(l, ":")
		pid, err1 := strconv.Atoi(pidS)
		start, err2 := strconv.ParseUint(startS, 10, 64)
		if err1 != nil || err2 != nil {
			return refuse("record resume: chain link %q is not pid:start", l), nil
		}
		proved = proved || old != nil && old.PID > 0 && old.PIDStart != 0 && pid == old.PID && start == old.PIDStart
	}
	if !proved {
		return refuse("%v", ErrNotProved), nil
	}
	now, err := b.ServerTime(ctx)
	if err != nil {
		return relayPlan{}, err
	}
	rec, err := json.Marshal(ResumeRecord{Session: session, Profile: profile, At: now.UnixMilli()})
	if err != nil {
		return relayPlan{}, err
	}
	p := relayPlan{Text: "resume recorded"}
	k := p.key(AgentsKey(b.project))
	p.Pre = append(p.Pre, relayPre{K: k, F: e.Owner, V: raw, Why: e.Owner + "'s entry in agents changed meanwhile"})
	p.Ops = append(p.Ops, relayOp{Op: "hset", K: p.key(ResumeKey(b.project)), F: e.Owner, V: string(rec)})
	return p, nil
}
