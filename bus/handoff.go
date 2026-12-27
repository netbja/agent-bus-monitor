package bus

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/netbja/agent-bus-monitor/broker"
)

// Hand-off records (lifecycle spec, part A): an agent near a full context
// publishes its hand-off as a report, then declares it with `agentbus handoff
// <self> --report <id>`. The declaration is a fact of its own, tied to the
// verified identity, so nothing acts on a report's wording.

// HandoffKey is the {p}:handoff hash: agent → Handoff JSON. Like {p}:observed
// it proves nothing about the project: it is not in projectKinds and
// HasKeysBesidesDispatch ignores it.
func HandoffKey(project string) string { return project + ":handoff" }

const handoffKey broker.Key = "handoff"

// Handoff is one declared hand-off: the report that carries it, and the
// process and session that declared it. At is Redis TIME (ms).
type Handoff struct {
	Report   string `json:"report"`
	Session  string `json:"session"`
	PID      int    `json:"pid"`
	PIDStart uint64 `json:"pid_start"`
	At       int64  `json:"at"`
}

var (
	// ErrHandoffNotOwnReport: the report does not exist (or is trimmed), or
	// another agent wrote it.
	ErrHandoffNotOwnReport = errors.New("handoff: the report is not one of this agent's")
	// ErrHandoffNotVerified: the caller is not the agent's verified process in
	// its proved session.
	ErrHandoffNotVerified = errors.New("handoff: not the agent's verified process and session")
)

var streamIDPattern = regexp.MustCompile(`^[0-9]{1,20}-[0-9]{1,20}$`)

// ValidStreamID: id is a stream entry id, "<ms>-<seq>" with each part a
// number Redis accepts (an ask's or a report's, handoff-clear D3, D6): the
// pattern's 20 digits pass 18446744073709551616, which XRANGE refuses.
func ValidStreamID(id string) bool { return validStreamID(id) }

// isProcess is whether the registration raw is who's process, in its proved session.
func isProcess(raw string, who AgentIdent) bool {
	s := decoded(raw)
	return s["pid"] == float64(who.PID) && s["pid_start"] == float64(who.PIDStart) && s["ident_session"] == who.Session
}

// DeclareHandoff records agent's hand-off, carried by its report reportID, in
// one change: only when the report is the agent's own and who (the caller's
// ambient identity, read as `status` reads it) is the stored verified process
// in its proved session. A new declaration replaces the agent's last one.
// The declaration is the agent's idle (chain-reliability): its idle status
// entry goes with it, of the same time, so the clear's "idle since its hand-off"
// never waits for another status.
func (b *Bus) DeclareHandoff(ctx context.Context, agent, reportID string, who AgentIdent) (Handoff, error) {
	if !ValidName(agent) {
		return Handoff{}, fmt.Errorf("invalid agent %q", agent)
	}
	if !streamIDPattern.MatchString(reportID) {
		return Handoff{}, fmt.Errorf("handoff: %q is not a report id", reportID)
	}
	if who.PID <= 0 || who.PIDStart == 0 || !ValidSessionID(who.Session) {
		return Handoff{}, ErrHandoffNotVerified
	}
	if relayed, err := b.relayedFor(agent); relayed || err != nil {
		if err != nil {
			return Handoff{}, err
		}
		return relayHandoff(ctx, b, agent, reportID, who)
	}
	h := Handoff{Report: reportID, Session: who.Session, PID: who.PID, PIDStart: who.PIDStart}
	rec, err := stamped(h)
	if err != nil {
		return Handoff{}, err
	}
	err = broker.Retry(ctx, func() error {
		got, err := b.k.Get(ctx, broker.Entries(reportKey, reportID), broker.Fields(agentsKey, agent))
		if err != nil {
			return err
		}
		registered := got.Found[1].Fields
		if got.Found[0].Entries[reportID].Fields["agent"] != agent {
			return ErrHandoffNotOwnReport
		}
		if !isProcess(registered[agent], who) {
			return ErrHandoffNotVerified
		}
		done, err := b.k.Apply(ctx, broker.Change{
			Guards: []broker.Guard{broker.EntryPresent(reportKey, reportID), broker.FieldWas(agentsKey, agent, registered)},
			Writes: []broker.Write{
				broker.Append(statusKey, broker.AppendOptions{Keep: broker.KeepActivity}, broker.F("agent", agent), broker.F("state", "idle"), broker.F("message", handoffIdleMessage(reportID))),
				broker.Put(handoffKey, broker.T(agent), rec.JSON()),
			},
		})
		h.At = done.Time.UnixMilli()
		return err
	})
	if err != nil {
		return Handoff{}, err
	}
	// The snapshot follows the status entry, as Status's does, but here a
	// failure is said: without it the clear waits for an idle status.
	snap := AgentSnapshot{State: "idle", Message: handoffIdleMessage(reportID), TS: h.At, Pane: who.Pane, Session: who.Session,
		PID: who.PID, PIDStart: who.PIDStart, BootID: who.BootID, Terminal: who.Terminal, Client: who.Client, Provider: who.Provider, Model: who.Model, ClientFP: who.ClientFP, ClaudeConfigDir: who.ClaudeConfigDir, Tier: who.Tier}
	if err := b.putSnapshot(ctx, agent, snap, false); err != nil {
		return h, fmt.Errorf("handoff: recorded, but the idle snapshot failed (%w): run agentbus status %s idle", err, agent)
	}
	return h, nil
}

// handoffIdleMessage is the idle status a hand-off declares.
func handoffIdleMessage(reportID string) string { return "hand-off declared (report " + reportID + ")" }

// Handoffs is every declared hand-off, void ones included; an unreadable
// field is skipped.
func (b *Bus) Handoffs(ctx context.Context) (map[string]Handoff, error) {
	rows, err := readRows[Handoff](ctx, b, handoffKey)
	if err != nil {
		return nil, err
	}
	return named(rows), nil
}

// VoidFor reports whether the record no longer stands for snap, the agent's
// current snapshot (ok false: none), and why. A void record is never acted
// on: the agent declared working after it, or its verified process or its
// proved session changed (it cleared or was relaunched by other means).
func (h Handoff) VoidFor(snap AgentSnapshot, ok bool) (bool, string) {
	switch {
	case !ok:
		return true, "no snapshot"
	case snap.PID != h.PID || snap.PIDStart != h.PIDStart:
		return true, "another process"
	case snap.IdentSession != h.Session:
		return true, "another session"
	case snap.State == "working" && snap.TS > h.At:
		return true, "working since"
	}
	return false, ""
}

// in is whether the record raw is h: the same report and time.
func (h Handoff) in(raw string) bool {
	is := decoded(raw)
	return is["report"] == h.Report && is["at"] == float64(h.At)
}

// FencedDeleteHandoff deletes agent's record h while token holds the dispatch
// lease and the field still holds h (a newer declaration survives).
func (b *Bus) FencedDeleteHandoff(ctx context.Context, token, agent string, h Handoff) error {
	if !ValidName(agent) {
		return fmt.Errorf("invalid agent %q", agent)
	}
	return broker.Retry(ctx, func() error {
		got, err := b.k.Get(ctx, broker.Value(dispatchKey), broker.Fields(handoffKey, agent))
		if err != nil {
			return err
		}
		if !leaseIs(got.Found[0], token) {
			return ErrNotHolder
		}
		raw := got.Found[1].Fields[agent]
		if !h.in(raw) {
			return nil
		}
		return b.fenced(ctx, token, broker.Change{
			Guards: []broker.Guard{broker.FieldIs(handoffKey, agent, raw)},
			Writes: []broker.Write{broker.Remove(handoffKey, agent)},
		})
	})
}

// ClearMark is the {p}:quota field of an agent's auto-clear (lifecycle part
// B): "<session>|<at>|<report>|<status id>|<added>", the session of the
// record cleared, the Redis TIME of its reservation, the hand-off's report
// (named again if the record is gone by the proof), and the status stream's
// last id and entries-added counter at the reservation: the boundary a later
// status is told apart by, to the sequence, and how to tell whether anything
// after it was trimmed. One clear per session, whatever the dispatcher's
// restarts.
func ClearMark(agent string) string { return "clear:" + agent }

// ClearReservation is a ClearMark value, read.
type ClearReservation struct {
	Session  string
	At       int64
	Report   string
	StatusID string
	Added    int64
}

// ParseClearMark reads a ClearMark value.
func ParseClearMark(v string) (ClearReservation, bool) {
	parts := strings.Split(v, "|")
	if len(parts) != 5 || parts[0] == "" {
		return ClearReservation{}, false
	}
	at, err1 := strconv.ParseInt(parts[1], 10, 64)
	added, err2 := strconv.ParseInt(parts[4], 10, 64)
	return ClearReservation{Session: parts[0], At: at, Report: parts[2], StatusID: parts[3], Added: added}, err1 == nil && err2 == nil
}

// StatusAfter reports whether agent wrote a status after the stream id after,
// which was taken when the stream's entries-added counter read added: exact
// to the sequence, so two entries in one millisecond are told apart. It
// fails closed: the stream is capped (~1000), and when fewer entries remain
// after the boundary than were added since, some were trimmed away and one
// may have been the agent's, so it reads as written (reviewer-codex). ""
// (no boundary) scans everything, also erring on written.
func (b *Bus) StatusAfter(ctx context.Context, agent, after string, added int64) (bool, error) {
	var since int64 = -1 // entries added after the boundary; -1 = not checked
	if after != "" {
		got, err := b.k.Get(ctx, broker.Tail(statusKey))
		if err != nil || got.Found[0].Rev == "" { // no stream: nothing written since
			return false, err
		}
		since = got.Found[0].Added - added
	}
	var kept int64
	for {
		es, err := b.k.Read(ctx, broker.ReadRequest{After: []broker.From{{Journal: statusKey, ID: after}}, Limit: 200})
		if err != nil {
			return false, err
		}
		for _, e := range es {
			if e.Fields["agent"] == agent {
				return true, nil
			}
		}
		kept += int64(len(es))
		if len(es) < 200 {
			return since >= 0 && kept < since, nil // fewer kept than added: trimmed
		}
		after = es[len(es)-1].ID
	}
}

// FencedReserveClear reserves the clear of agent's record h while token holds
// the lease: only while the record stored is still h, its report is the
// agent's own and its time is not ahead of Redis TIME (ErrHandoffNotOwnReport
// otherwise, handoff-clear D6: agent users write {p}:handoff directly, and only
// the declaration checked the report), and once per h.Session. It returns the
// reservation's Redis TIME and whether it reserved.
func (b *Bus) FencedReserveClear(ctx context.Context, token, agent string, h Handoff) (int64, bool, error) {
	if !ValidName(agent) || !ValidSessionID(h.Session) {
		return 0, false, fmt.Errorf("reserve clear: invalid agent %q or session", agent)
	}
	if !validStreamID(h.Report) { // XRANGE would refuse it: a report that cannot be the agent's
		return 0, false, ErrHandoffNotOwnReport
	}
	var at int64
	mark := ClearMark(agent)
	err := broker.Retry(ctx, func() error {
		got, err := b.k.Get(ctx, broker.Value(dispatchKey), broker.Fields(handoffKey, agent), broker.Entries(reportKey, h.Report), broker.Fields(quotaKey, mark), broker.Tail(statusKey))
		if err != nil {
			return err
		}
		if !leaseIs(got.Found[0], token) {
			return ErrNotHolder
		}
		raw, report, marks, status := got.Found[1].Fields[agent], got.Found[2].Entries[h.Report], got.Found[3].Fields, got.Found[4]
		if !h.in(raw) {
			return nil
		}
		if report.Fields["agent"] != agent || h.At > got.Time.UnixMilli() {
			return ErrHandoffNotOwnReport
		}
		if strings.HasPrefix(marks[mark], h.Session+"|") {
			return nil
		}
		last := "0-0"
		if status.Last != nil {
			last = status.Last.ID
		}
		done, err := b.fencedDone(ctx, token, broker.Change{
			Guards: []broker.Guard{broker.FieldIs(handoffKey, agent, raw), broker.EntryPresent(reportKey, h.Report), broker.FieldWas(quotaKey, mark, marks), broker.Unchanged(statusKey, status.Rev)},
			Writes: []broker.Write{broker.Put(quotaKey, broker.T(mark), broker.Join(broker.T(h.Session+"|"), broker.Now(), broker.T(fmt.Sprintf("|%s|%s|%d", h.Report, last, status.Added))))},
		})
		if err == nil {
			at = done.Time.UnixMilli()
		}
		return err
	})
	return at, at > 0, err
}
