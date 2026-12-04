package bus

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"

	"github.com/redis/go-redis/v9"
)

// status, the turn hooks' flip and the session proof through the relay
// (reviewer-acl-user §3, PR 2b): each changes the owner's own {p}:agents
// entry by putSnapshot's rule (mergeSnapshot, turnChange, proveChange),
// planned in Go on the entry as read and applied only while that entry is
// unchanged. A status's process counts as verified only when it is the
// owner's own (security r1: existing proves nothing): the dispatcher's
// host, the same boot, shows it in the owner's live terminal of this
// project on the holder, that terminal's program or below it, both start
// times matching (termHosts' proof); the pane is that terminal's, never the
// payload's. Unverified, the status is applied without the identity or a
// pane, so it never replaces a verified one. A pid and start another
// agent's entry holds are refused.

// HostProc is the dispatcher's host as the relay checks a process on it.
type HostProc interface {
	BootID() string
	// OwnerTerm is the terminal (its pane) of owner's in this project on
	// the holder that runs pid, started at start: its program, or one of
	// that program's descendants, both start times matching. "" with why
	// when none does, or it cannot be told.
	OwnerTerm(ctx context.Context, owner string, pid int, start uint64) (pane, why string)
}

// relaySnapshot reads the owner's entry: its raw value ("" absent) and
// parsed snapshot (nil absent or unparseable, as updateSnapshot).
func (b *Bus) relaySnapshot(ctx context.Context, agent string) (string, *AgentSnapshot, error) {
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
func (b *Bus) snapshotOps(p *relayPlan, agent, raw string, next AgentSnapshot) error {
	out, err := json.Marshal(next)
	if err != nil {
		return err
	}
	k := p.key(AgentsKey(b.project))
	p.Pre = append(p.Pre, relayPre{K: k, F: agent, V: raw, Absent: raw == "", Why: agent + "'s entry in agents changed meanwhile"})
	p.Ops = append(p.Ops, relayOp{Op: "hset", K: k, F: agent, V: string(out)})
	return nil
}

// relayPID parses a pid and its start: 0, 0 when both are absent.
func relayPID(a map[string]string) (int, uint64, error) {
	if a["pid"] == "" && a["pid_start"] == "" {
		return 0, 0, nil
	}
	pid, err := strconv.Atoi(a["pid"])
	if err != nil || pid <= 0 {
		return 0, 0, fmt.Errorf("pid %q: a process id", a["pid"])
	}
	start, err := strconv.ParseUint(a["pid_start"], 10, 64)
	if err != nil || start == 0 {
		return 0, 0, fmt.Errorf("pid_start %q: the process's start time", a["pid_start"])
	}
	return pid, start, nil
}

// ownedOn is the pane of owner's terminal running pid (started at start)
// on host now, or "" and why not.
func ownedOn(ctx context.Context, host HostProc, owner string, pid int, start uint64, boot string) (string, string) {
	switch {
	case host == nil:
		return "", "no host to check it on"
	case pid <= 0 || start == 0:
		return "", "no process named"
	case boot == "" || boot != host.BootID():
		return "", "not this boot"
	}
	return host.OwnerTerm(ctx, owner, pid, start)
}

func (b *Bus) planStatus(ctx context.Context, e OutboxEntry, host HostProc) (relayPlan, error) {
	a := e.Args
	state, msg := a["state"], a["message"]
	if !ValidStates[state] {
		return refuse("invalid state %q (working|idle|blocked|waiting|done)", state), nil
	}
	if err := ValidateText(msg, CmdMaxRunes); err != nil {
		return refuse("%v", err), nil
	}
	pid, start, err := relayPID(a)
	if err != nil {
		return refuse("%v", err), nil
	}
	who := AgentIdent{Pane: a["pane"], Session: a["session"], PID: pid, PIDStart: start, BootID: a["boot_id"], Terminal: a["terminal"],
		Client: a["client"], Provider: a["provider"], Model: a["model"], ClientFP: a["client_fp"], Tier: a["tier"],
		Endpoint: a["endpoint"], EndpointFP: a["endpoint_fp"], ClaudeConfigDir: a["claude_config_dir"]}
	for _, v := range []string{who.Pane, who.Session, who.BootID, who.Terminal, who.Client, who.Provider, who.Model, who.ClientFP, who.Tier, who.Endpoint, who.EndpointFP, who.ClaudeConfigDir} {
		if err := ValidateText(v, 512); err != nil {
			return refuse("identity: %v", err), nil
		}
	}
	text := "status " + state + " recorded"
	if pid > 0 {
		agents, err := b.Agents(ctx)
		if err != nil {
			return relayPlan{}, err
		}
		for name, s := range agents {
			if name != e.Owner && s.PID == pid && s.PIDStart == start {
				return refuse("pid %d (start %d) is %s's process, not %s's", pid, start, name, e.Owner), nil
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
		return relayPlan{}, err
	}
	raw, old, err := b.relaySnapshot(ctx, e.Owner)
	if err != nil {
		return relayPlan{}, err
	}
	next := mergeSnapshot(old, AgentSnapshot{State: state, Message: msg, TS: now.UnixMilli(), Pane: who.Pane, Session: who.Session,
		PID: who.PID, PIDStart: who.PIDStart, BootID: who.BootID, Terminal: who.Terminal, Client: who.Client, Provider: who.Provider,
		Model: who.Model, ClientFP: who.ClientFP, ClaudeConfigDir: who.ClaudeConfigDir, Tier: who.Tier, Endpoint: who.Endpoint, EndpointFP: who.EndpointFP}, false)
	p := relayPlan{Text: text}
	if err := b.snapshotOps(&p, e.Owner, raw, next); err != nil {
		return relayPlan{}, err
	}
	p.xadd(StreamKey(b.project, "status"), streamMaxLen, map[string]string{"agent": e.Owner, "state": state, "message": msg})
	if state != "idle" { // what an agent declares right after its hand-off: the record stands
		p.Ops = append(p.Ops, relayOp{Op: "hdel", K: p.key(HandoffKey(b.project)), F: e.Owner})
	}
	return p, nil
}

func (b *Bus) planTurn(ctx context.Context, e OutboxEntry) (relayPlan, error) {
	state := e.Args["state"]
	if state != "idle" && state != "working" {
		return refuse("turn: idle or working"), nil
	}
	pid, start, err := relayPID(e.Args)
	if err != nil || pid == 0 {
		return refuse("turn: %v", cmpErr(err, ErrNotProved)), nil
	}
	now, err := b.ServerTime(ctx)
	if err != nil {
		return relayPlan{}, err
	}
	return b.planSnapshotChange(ctx, e.Owner, "turned "+state, turnChange(state, pid, start, now.UnixMilli()))
}

func (b *Bus) planProveSession(ctx context.Context, e OutboxEntry) (relayPlan, error) {
	a := e.Args
	pid, start, err := relayPID(a)
	if err != nil || pid == 0 {
		return refuse("prove session: %v", cmpErr(err, errors.New("no process"))), nil
	}
	if !ValidSessionID(a["session"]) {
		return refuse("prove session: %q is not a session id", a["session"]), nil
	}
	at, err := strconv.ParseInt(a["at"], 10, 64)
	if err != nil || at <= 0 {
		return refuse("prove session: no stamp"), nil
	}
	return b.planSnapshotChange(ctx, e.Owner, "session proved", proveChange(e.Owner, pid, start, a["session"], at))
}

// planSnapshotChange plans change on the owner's entry as read; the
// change's refusal refuses the entry.
func (b *Bus) planSnapshotChange(ctx context.Context, agent, text string, change func(*AgentSnapshot) (AgentSnapshot, error)) (relayPlan, error) {
	raw, old, err := b.relaySnapshot(ctx, agent)
	if err != nil {
		return relayPlan{}, err
	}
	next, err := change(old)
	if err != nil {
		return refuse("%v", err), nil
	}
	p := relayPlan{Text: text}
	if err := b.snapshotOps(&p, agent, raw, next); err != nil {
		return relayPlan{}, err
	}
	return p, nil
}

func cmpErr(err, or error) error {
	if err != nil {
		return err
	}
	return or
}
