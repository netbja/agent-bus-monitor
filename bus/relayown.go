package bus

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/netbja/agent-bus-monitor/broker"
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
	was, old, now, err := b.relaySnapshot(ctx, e.Owner)
	if err != nil {
		return relayPlan{}, err
	}
	got, err := b.k.Get(ctx, broker.Entries(reportKey, report))
	if err != nil {
		return relayPlan{}, err
	}
	if got.Found[0].Entries[report].Fields["agent"] != e.Owner {
		return refuse("%v", ErrHandoffNotOwnReport), nil
	}
	if old == nil || old.PID != pid || old.PIDStart != start || old.IdentSession != a["session"] {
		return refuse("%v", ErrHandoffNotVerified), nil
	}
	at := now.UnixMilli()
	rec, err := putRows(handoffKey, map[string]Handoff{e.Owner: {Report: report, Session: a["session"], PID: pid, PIDStart: start, At: at}})
	if err != nil {
		return relayPlan{}, err
	}
	msg := handoffIdleMessage(report)
	next := mergeSnapshot(old, AgentSnapshot{State: "idle", Message: msg, TS: at, Pane: old.Pane, Session: a["session"],
		PID: pid, PIDStart: start, BootID: old.BootID, Terminal: old.Terminal, Client: old.Client, Provider: old.Provider,
		Model: old.Model, ClientFP: old.ClientFP, ClaudeConfigDir: old.ClaudeConfigDir, Tier: old.Tier}, false)
	p := relayPlan{Text: "hand-off recorded (report " + report + ")"}
	if err := p.snapshot(e.Owner, was, next); err != nil {
		return relayPlan{}, err
	}
	p.write(appendActivity(statusKey, map[string]string{"agent": e.Owner, "state": "idle", "message": msg}))
	p.write(rec...)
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
	if e.Args["clear"] == "yes" {
		p := relayPlan{Text: "check-back cleared"}
		p.write(broker.Remove(checkbackKey, e.Owner))
		return p, nil
	}
	what := strings.TrimSpace(e.Args["what"])
	d, err := relayFor(e.Args["for"])
	if err == nil {
		err = validCheckback(d, what)
	}
	if err != nil {
		return refuse("%v", err), nil
	}
	got, err := b.k.Get(ctx, broker.Fields(checkbackKey, e.Owner))
	if err != nil {
		return relayPlan{}, err
	}
	had := got.Found[0].Fields
	_, v := nextCheckback(had[e.Owner], d, what)
	p := relayPlan{Text: fmt.Sprintf("check-back set, due in %v", d)}
	p.while(broker.FieldWas(checkbackKey, e.Owner, had), "the check-back changed meanwhile")
	p.write(broker.Put(checkbackKey, broker.T(e.Owner), v.JSON()))
	return p, nil
}

// planBackground is SetBackground's rule (by = the owner), or
// ClearBackground with clear=yes.
func (b *Bus) planBackground(e OutboxEntry) relayPlan {
	p := relayPlan{}
	if e.Args["clear"] == "yes" {
		p.Text = "background cleared"
		p.write(broker.Drop(backgroundKey(e.Owner)))
		return p
	}
	text := strings.TrimSpace(e.Args["text"])
	d, err := relayFor(e.Args["for"])
	switch {
	case err != nil:
		return refuse("%v", err)
	case text == "":
		return refuse("empty background text: say what runs, or clear it")
	case strings.ContainsFunc(text, unicode.IsControl):
		return refuse("the background text is one line, with no control characters")
	case d < time.Millisecond || d > BackgroundMaxFor:
		return refuse("for %v: at least 1ms, at most 24h", d)
	}
	if err := ValidateText(text, BackgroundTextMax); err != nil {
		return refuse("%v", err)
	}
	p.write(backgroundWrites(e.Owner, text, e.Owner, d)...)
	p.Text = fmt.Sprintf("background set for %v", d)
	return p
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
		p.write(broker.Drop(bgTasksKey(e.Owner, ProcID{PID: int(pid), Start: start})))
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
	if err := validBgRecord(rec.Tasks, rec.Crons); err != nil {
		return refuse("%v", err), nil
	}
	k := bgTasksKey(e.Owner, ProcID{PID: rec.PID, Start: start})
	got, err := b.k.Get(ctx, broker.Value(k))
	if err != nil {
		return relayPlan{}, err
	}
	v, err := nextBgTasks(got.Found[0].Value, rec)
	if err != nil {
		return relayPlan{}, err
	}
	p.while(broker.ValueWas(k, got.Found[0]), "the background tasks changed meanwhile")
	p.write(broker.Set(k, v.JSON(), BgTasksRelayTTL))
	p.Text = fmt.Sprintf("%d background tasks recorded", len(rec.Tasks))
	return p, nil
}

// planHelpers is WriteHelper's rule: a valid record, its at Redis TIME.
func (b *Bus) planHelpers(e OutboxEntry) (relayPlan, error) {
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
	v, err := stamped(rec)
	if err != nil {
		return relayPlan{}, err
	}
	p := relayPlan{Text: "helper " + rec.State}
	p.write(broker.Put(helpersKey, broker.T(e.Owner), v.JSON()))
	return p, nil
}

// planUsage is SetUsage's: a usage snapshot, the owner's field.
func (b *Bus) planUsage(e OutboxEntry) (relayPlan, error) {
	var snap UsageSnapshot
	if err := json.Unmarshal([]byte(e.Args["snapshot"]), &snap); err != nil {
		return refuse("usage: the snapshot is not JSON (%v)", err), nil
	}
	w, err := putRows(usageKey, map[string]UsageSnapshot{e.Owner: snap})
	if err != nil {
		return relayPlan{}, err
	}
	p := relayPlan{Text: "usage recorded"}
	p.write(w...)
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
	was, old, _, err := b.relaySnapshot(ctx, e.Owner)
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
	rec, err := stamped(ResumeRecord{Session: session, Profile: profile})
	if err != nil {
		return relayPlan{}, err
	}
	p := relayPlan{Text: "resume recorded"}
	p.while(broker.FieldWas(agentsKey, e.Owner, was), e.Owner+"'s entry in agents changed meanwhile")
	p.write(broker.Put(resumeKey, broker.T(e.Owner), rec.JSON()))
	return p, nil
}
