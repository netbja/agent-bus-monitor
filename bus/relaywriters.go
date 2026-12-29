package bus

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/netbja/agent-bus-monitor/broker"
)

// The reviewer's own keys through its outbox (reviewer-acl-user §3, PR 3b):
// a bus connected as rev:<p>:<role> may write only its outbox, so each
// writer of the owner's own state (Status, TurnState, ProveSession,
// DeclareHandoff, SetCheckback, ClearCheckback, SetBackground,
// ClearBackground, WriteBgTasks, DropBgTasks, WriteHelper, SetUsage,
// RecordResume) sends its verb there and waits for the relay's answer
// (bus/relaystatus.go, bus/relayown.go plan it). The writer takes that path
// itself: the CLI, the hooks and the peer runner reach it alike, never with
// a direct write the broker refuses.

// RelayWait bounds a relayed write's wait for the relay's answer (§3: 10 s).
var RelayWait = 10 * time.Second

// ErrRelayQueued: the entry is in the outbox, but no answer came in time.
// It is not applied yet; the relay applies or refuses it later. Never
// success.
var ErrRelayQueued = errors.New("queued, not applied yet")

// ErrRelayFailed: a relayed write whose outbox could not be written, or
// whose answer could not be read (reviewer-codex on 3b r1): a runtime
// failure, not known to be applied.
var ErrRelayFailed = errors.New("the relay could not be reached")

// ErrRelayedUnread: the relay applied the write, but the record it stored
// could not be read back, or another stands in its place: what was stored
// is not known.
var ErrRelayedUnread = errors.New("applied by the relay, but not read back")

// RelayRefusedError is the relay's refusal of an entry, with its reason.
type RelayRefusedError struct{ Verb, Reason string }

func (e RelayRefusedError) Error() string {
	return fmt.Sprintf("%s: refused by the relay: %s", e.Verb, e.Reason)
}

// relayedFor is the reviewer role this bus writes agent's state as: ok is
// false when the bus is not a reviewer's (it writes directly); an error when
// it is, but agent is not its role, or its role writes nothing.
func (b *Bus) relayedFor(agent string) (bool, error) {
	role, ok := b.RelayedRole()
	switch {
	case !ok:
		return false, nil
	case role == ReviewerAnonymous:
		return true, fmt.Errorf("this process connects as %s, which writes nothing (no reviewer user for its role in this project yet: ./setup.sh acl on adds it)", ReviewerUser(b.project, role))
	case agent != role:
		return true, fmt.Errorf("this process writes as %s, not %s", role, agent)
	}
	return true, nil
}

// viaRelay writes verb to the owner's outbox and waits RelayWait for its
// answer: nil when applied, RelayRefusedError when refused, ErrRelayQueued
// (wrapped, naming the entry) when none came; a failed read is an error,
// not known to be applied.
func (b *Bus) viaRelay(ctx context.Context, verb string, args map[string]string) error {
	role, _ := b.RelayedRole()
	id, err := b.SendOutbox(ctx, role, verb, args)
	if err != nil {
		return fmt.Errorf("%s: %w: writing the outbox of %s: %v", verb, ErrRelayFailed, role, err)
	}
	r, ok, err := b.AwaitRelay(ctx, role, id, RelayWait)
	switch {
	case err != nil:
		return fmt.Errorf("%s: %w: entry %s is in the outbox of %s, but its answer cannot be read (%v): not known to be applied", verb, ErrRelayFailed, id, role, err)
	case !ok:
		return fmt.Errorf("%s: %w: entry %s waits in the outbox of %s (the relay, in the dispatch service, applies or refuses it later)", verb, ErrRelayQueued, id, role)
	case r.State != RelayApplied:
		return RelayRefusedError{Verb: verb, Reason: r.Text}
	}
	return nil
}

// relayIdent is a status's identity as planStatus reads it.
func relayIdent(args map[string]string, who AgentIdent) {
	if who.PID > 0 {
		args["pid"], args["pid_start"] = strconv.Itoa(who.PID), strconv.FormatUint(who.PIDStart, 10)
	}
	for k, v := range map[string]string{"pane": who.Pane, "session": who.Session, "boot_id": who.BootID, "terminal": who.Terminal,
		"client": who.Client, "provider": who.Provider, "model": who.Model, "client_fp": who.ClientFP, "tier": who.Tier,
		"endpoint": who.Endpoint, "endpoint_fp": who.EndpointFP, "claude_config_dir": who.ClaudeConfigDir} {
		if v != "" {
			args[k] = v
		}
	}
}

func relayProc(pid int, start uint64) map[string]string {
	return map[string]string{"pid": strconv.Itoa(pid), "pid_start": strconv.FormatUint(start, 10)}
}

func relayStatus(ctx context.Context, b *Bus, state, message string, who AgentIdent) error {
	args := map[string]string{"state": state, "message": message}
	relayIdent(args, who)
	return b.viaRelay(ctx, "status", args)
}

func relayTurn(ctx context.Context, b *Bus, state string, who AgentIdent) error {
	args := relayProc(who.PID, who.PIDStart)
	args["state"] = state
	return b.viaRelay(ctx, "turn", args)
}

func relayProve(ctx context.Context, b *Bus, pid int, start uint64, session string, at int64) error {
	args := relayProc(pid, start)
	args["session"], args["at"] = session, strconv.FormatInt(at, 10)
	return b.viaRelay(ctx, "prove-session", args)
}

// relayHandoff returns the record as stored: the relay stamps its time.
func relayHandoff(ctx context.Context, b *Bus, agent, report string, who AgentIdent) (Handoff, error) {
	args := relayProc(who.PID, who.PIDStart)
	args["report"], args["session"] = report, who.Session
	if err := b.viaRelay(ctx, "handoff", args); err != nil {
		return Handoff{}, err
	}
	var h Handoff
	if err := relayReadBack(ctx, b, handoffKey, agent, &h); err != nil {
		return Handoff{}, fmt.Errorf("handoff: %w (%v)", ErrRelayedUnread, err)
	}
	if h.Report != report {
		return Handoff{}, fmt.Errorf("handoff: %w: report %s stands in its place", ErrRelayedUnread, h.Report)
	}
	return h, nil
}

// relayCheckback returns the record as stored: its count and first set are
// the relay's.
func relayCheckback(ctx context.Context, b *Bus, agent string, d time.Duration, what string) (Checkback, error) {
	if err := b.viaRelay(ctx, "checkback", map[string]string{"for": d.String(), "what": what}); err != nil {
		return Checkback{}, err
	}
	var c Checkback
	if err := relayReadBack(ctx, b, checkbackKey, agent, &c); err != nil {
		return Checkback{}, fmt.Errorf("checkback: %w (%v)", ErrRelayedUnread, err)
	}
	if !c.complete() || c.What != what {
		return Checkback{}, fmt.Errorf("checkback: %w: %q stands in its place", ErrRelayedUnread, c.What)
	}
	c.Agent = agent
	return c, nil
}

// relayReadBack reads the owner's field of k into v: only its own, so a
// corrupt field of another agent never fails it.
func relayReadBack(ctx context.Context, b *Bus, k broker.Key, agent string, v any) error {
	got, err := b.k.Get(ctx, broker.Fields(k, agent))
	if err != nil {
		return err
	}
	raw, ok := got.Found[0].Fields[agent]
	if !ok {
		return fmt.Errorf("%s has no field %s", k, agent)
	}
	return json.Unmarshal([]byte(raw), v)
}

// relayClearCheckback says whether one stood: read before, as HDEL's count
// says it on a direct write.
func relayClearCheckback(ctx context.Context, b *Bus, agent string) (bool, error) {
	got, err := b.k.Get(ctx, broker.Fields(checkbackKey, agent))
	if err != nil {
		return false, fmt.Errorf("checkback: %w: reading the check-back before clearing it: %v", ErrRelayFailed, err)
	}
	if _, had := got.Found[0].Fields[agent]; !had {
		return false, nil
	}
	return true, b.viaRelay(ctx, "checkback", map[string]string{"clear": "yes"})
}

func relayRecord(ctx context.Context, b *Bus, verb, field string, v any) error {
	raw, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return b.viaRelay(ctx, verb, map[string]string{field: string(raw)})
}

func relayResume(ctx context.Context, b *Bus, chain []ProcID, profile, session string) error {
	links := make([]string, len(chain))
	for i, l := range chain {
		links[i] = strconv.Itoa(l.PID) + ":" + strconv.FormatUint(l.Start, 10)
	}
	args := map[string]string{"session": session, "chain": strings.Join(links, ",")}
	if profile != "" {
		args["profile"] = profile
	}
	return b.viaRelay(ctx, "resume", args)
}
