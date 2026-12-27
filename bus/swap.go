package bus

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/netbja/agent-bus-monitor/broker"
)

// Swap intent (v0.15 §6.2): while `agentbus swap` replaces an agent by the
// same role on another profile, {p}:swap:<role> holds the intent, so the
// dispatcher never prompts the pane being closed and the release of a hold
// does not send a second resume. Two colons, like a wake record: it cannot
// forge a project, and it is not a project marker.

// SwapKey is the swap intent of one role.
func SwapKey(project, role string) string { return project + ":swap:" + role }

func swapKey(role string) broker.Key { return broker.Key("swap:" + role) }

// SwapTTL bounds an intent whose caller died mid-swap.
const SwapTTL = 3 * time.Minute

// SwapIntent is the value of a swap intent.
type SwapIntent struct {
	ToProfile string `json:"to_profile"`
	By        string `json:"by"`
	OldPID    int    `json:"old_pid"`
	OldStart  uint64 `json:"old_start"`
	// Kind is "" for a swap, SwapKindReload for `agentbus reload` (lifecycle
	// spec, part C): the same intent, so the dispatcher's rules for a swap
	// (no prompt, escalation, resume or clear) apply to a reload unchanged.
	Kind string `json:"kind,omitempty"`
	// Nonce is drawn by each run of the command that holds it, so it
	// recognises, renews and ends its own intent and no other.
	Nonce string `json:"nonce,omitempty"`
}

// SwapKindReload marks a reload's intent and ledger entries.
const SwapKindReload = "reload"

// SwapKindPop marks agentbus pop's intent and ledger entries (dev-review
// D.6): held from before the strict look until the holder answered.
const SwapKindPop = "pop"

// ErrNoSnapshot: a reload's intent is refused for a role with no snapshot in
// {p}:agents (checked in the intent's change), so a deleted project is never
// revived; tab mode, which writes no services marker, still reloads.
var ErrNoSnapshot = fmt.Errorf("the role has no snapshot in {p}:agents (project deleted?)")

// ErrSwapInProgress: another swap of the same role holds the intent.
var ErrSwapInProgress = fmt.Errorf("a swap of this role is already in progress")

// EndSwap deletes the intent, whoever holds it: what a test needs once a
// caller died. A command ends its own (EndOwnSwap).
func (b *Bus) EndSwap(ctx context.Context, role string) error {
	return b.drop(ctx, swapKey(role))
}

// RenewSwap gives role's intent its whole SwapTTL again, only while it is
// still in, which carries a nonce: ErrNotOwnIntent when it is another's or
// gone (dev-review D.5).
func (b *Bus) RenewSwap(ctx context.Context, role string, in SwapIntent) error {
	had, err := b.ownSwap(ctx, role, in, broker.Expire(swapKey(role), SwapTTL))
	if err == nil && !had {
		return ErrNotOwnIntent
	}
	return err
}

// EndOwnSwap is EndSwap for the holder of in only: ErrNotOwnIntent, nothing
// changed, when the intent is another's; one already gone is no error.
func (b *Bus) EndOwnSwap(ctx context.Context, role string, in SwapIntent) error {
	_, err := b.ownSwap(ctx, role, in, broker.Drop(swapKey(role)))
	return err
}

// ownSwap makes write while role's intent is in, byte for byte: false when there is
// none, ErrNotOwnIntent when it is another's.
func (b *Bus) ownSwap(ctx context.Context, role string, in SwapIntent, write broker.Write) (had bool, err error) {
	if !ValidName(role) {
		return false, fmt.Errorf("invalid role %q", role)
	}
	if in.Nonce == "" {
		return false, fmt.Errorf("an intent with no nonce is nobody's own")
	}
	err = broker.Retry(ctx, func() error {
		got, err := b.k.Get(ctx, broker.Value(swapKey(role)))
		if err != nil {
			return err
		}
		if had = got.Found[0].Exists; !had {
			return nil
		}
		if got.Found[0].Value != in.Encode() {
			return ErrNotOwnIntent
		}
		_, err = b.k.Apply(ctx, broker.Change{Guards: []broker.Guard{broker.ValueIs(swapKey(role), in.Encode())}, Writes: []broker.Write{write}})
		return err
	})
	return had, err
}

// ownIntent is whether role's intent is the one of kind and nonce, for the holder of
// the dispatch lease (ErrNotHolder), who ends it when end; false when there is none,
// ErrNotOwnIntent when it is another's.
func (b *Bus) ownIntent(ctx context.Context, token, role, kind, nonce string, end bool) (had bool, err error) {
	if !ValidName(role) {
		return false, fmt.Errorf("invalid role %q", role)
	}
	if token == "" || nonce == "" {
		return false, fmt.Errorf("%s intent: token and nonce required", kind)
	}
	err = broker.Retry(ctx, func() error {
		got, err := b.k.Get(ctx, broker.Value(dispatchKey), broker.Value(swapKey(role)))
		if err != nil {
			return err
		}
		if !leaseIs(got.Found[0], token) {
			return ErrNotHolder
		}
		intent := got.Found[1]
		switch had = intent.Exists; {
		case !had:
			return nil
		case !isIntent(intent.Value, kind, nonce):
			return ErrNotOwnIntent
		case !end:
			return nil
		}
		return b.fenced(ctx, token, broker.Change{Guards: []broker.Guard{broker.ValueIs(swapKey(role), intent.Value)}, Writes: []broker.Write{broker.Drop(swapKey(role))}})
	})
	return had, err
}

// holdsIntent is ownIntent as a question: a lost lease and another's intent are no.
func (b *Bus) holdsIntent(ctx context.Context, token, role, kind, nonce string) (bool, error) {
	had, err := b.ownIntent(ctx, token, role, kind, nonce, false)
	if errors.Is(err, ErrNotHolder) || errors.Is(err, ErrNotOwnIntent) {
		return false, nil
	}
	return had && err == nil, err
}

// isIntent is whether the intent raw is the one of kind and nonce.
func isIntent(raw, kind, nonce string) bool {
	in := decoded(raw)
	return in["kind"] == kind && in["nonce"] == nonce
}

// Swapping reports whether a swap intent exists for role.
func (b *Bus) Swapping(ctx context.Context, role string) (bool, error) {
	got, err := b.k.Get(ctx, broker.Value(swapKey(role)))
	return err == nil && got.Found[0].Exists, err
}

// Swaps lists the roles under a swap intent (busmon's flag).
func (b *Bus) Swaps(ctx context.Context) (map[string]bool, error) {
	recs, err := b.k.List(ctx, "swap:")
	if err != nil {
		return nil, err
	}
	out := map[string]bool{}
	for _, r := range recs {
		if role := strings.TrimPrefix(string(r.Key), "swap:"); ValidName(role) {
			out[role] = true
		}
	}
	return out, nil
}

// SwapIntents is role → intent of every live intent (busmon tells a reload
// from a swap by its Kind); an unreadable intent counts as a swap.
func (b *Bus) SwapIntents(ctx context.Context) (map[string]SwapIntent, error) {
	roles, err := b.Swaps(ctx)
	if err != nil {
		return nil, err
	}
	out := make(map[string]SwapIntent, len(roles))
	for role := range roles {
		in, held, err := b.SwapIntentOf(ctx, role)
		if err != nil {
			return nil, err
		}
		if held { // else ended since the list
			out[role] = in
		}
	}
	return out, nil
}

// ReviewsOf (v0.15 §6.1.3) lists the open 4-eyes challenges agent takes part
// in: those gating it (the reviewer the gate waits on) and those it opened
// (the challenger, the author). A gate is keyed by the gated agent and its
// meta is "<challenger>|<text>", so every gate is scanned.
func (b *Bus) ReviewsOf(ctx context.Context, agent string) ([]string, error) {
	gates, err := b.AllGates(ctx)
	if err != nil {
		return nil, err
	}
	var out []string
	for gated, h := range gates {
		for ref, meta := range h {
			challenger, _, _ := strings.Cut(meta, "|")
			switch {
			case gated == agent:
				out = append(out, fmt.Sprintf("challenge %s gates %s (opened by %s)", ref, agent, challenger))
			case challenger == agent:
				out = append(out, fmt.Sprintf("challenge %s opened by %s on %s", ref, agent, gated))
			}
		}
	}
	return out, nil
}

// GateRef is one open gate as the clear reads it (handoff-clear D1, D3):
// its ref, the agent it gates and the agent that opened it. Ref and
// Challenger are free text any agent user can write.
type GateRef struct {
	Ref, Gated, Challenger string
}

// Printable: every part is a token, so the gate may be named in a directive
// or a notice (handoff-clear D3).
func (g GateRef) Printable() bool {
	return ValidRef(g.Ref) && ValidName(g.Gated) && ValidName(g.Challenger)
}

// Line names the gate from agent's side: "challenge <ref> on <reviewer>" for
// one agent opened, "challenge <ref> from <challenger>" for one on agent.
// Only for a Printable gate.
func (g GateRef) Line(agent string) string {
	if g.Gated == agent {
		return "challenge " + g.Ref + " from " + g.Challenger
	}
	return "challenge " + g.Ref + " on " + g.Gated
}

var refPattern = regexp.MustCompile(`^[A-Za-z0-9._:-]{1,64}$`)

// ValidRef: a challenge ref that is a token (handoff-clear D3).
func ValidRef(ref string) bool { return refPattern.MatchString(ref) }

// Reviews are an agent's open gates, two lists apart (handoff-clear D1):
// Gating, the gates on it; Opened, the gates it opened. Each sorted.
type Reviews struct {
	Gating, Opened []GateRef
}

// ReviewsOfSince is the agent's open gates without those opened before
// horizon (lifecycle part B, rule 4: stale gates pile up and would hold a
// hand-off forever), the gates on it apart from those it opened
// (handoff-clear D1: only the first hold its clear). A gate's open time is
// its latest challenge entry in :cmd; a gate whose challenge left the capped
// stream is older than everything retained, so it is dropped only when the
// oldest retained entry is itself past the horizon, and otherwise kept (its
// age is unknown).
func (b *Bus) ReviewsOfSince(ctx context.Context, agent string, horizon time.Duration) (Reviews, error) {
	var out Reviews
	now, err := b.ServerNowMS(ctx)
	if err != nil {
		return out, err
	}
	floor := now - horizon.Milliseconds()
	es, err := b.k.Read(ctx, broker.ReadRequest{Range: &broker.Range{Journal: cmdKey}})
	if err != nil {
		return out, err
	}
	opened := map[string]int64{}
	oldest := int64(-1)
	for i, e := range es {
		ms, _ := splitID(e.ID)
		if i == 0 {
			oldest = ms
		}
		if ref := e.Fields["ref"]; e.Fields["type"] == CmdChallenge && ref != "" {
			opened[ref] = ms // the latest wins: a re-opened gate is dated by its last challenge
		}
	}
	gates, err := b.AllGates(ctx)
	if err != nil {
		return out, err
	}
	for gated, h := range gates {
		for ref, meta := range h {
			at, retained := opened[ref]
			switch {
			case retained && at < floor:
				continue
			case !retained && oldest >= 0 && oldest < floor:
				continue // its challenge is older than the oldest retained entry
			}
			challenger, _, _ := strings.Cut(meta, "|")
			g := GateRef{Ref: ref, Gated: gated, Challenger: challenger}
			switch {
			case gated == agent:
				out.Gating = append(out.Gating, g)
			case challenger == agent:
				out.Opened = append(out.Opened, g)
			}
		}
	}
	for _, l := range [][]GateRef{out.Gating, out.Opened} {
		sort.Slice(l, func(i, j int) bool {
			if l[i].Gated != l[j].Gated {
				return l[i].Gated < l[j].Gated
			}
			return l[i].Ref < l[j].Ref
		})
	}
	return out, nil
}

// CmdOnce writes a directive from `from` to target unless {p}:quota's mark
// already holds episode, and sets the mark with it. It reports whether it
// wrote. No lease: `agentbus swap` shares the dispatcher's resume mark (§3.3) so
// a release in the same instant sends one resume, not two.
func (b *Bus) CmdOnce(ctx context.Context, mark, episode, from, target, command string) (bool, error) {
	if err := ValidateText(command, CmdMaxRunes); err != nil {
		return false, err
	}
	if !ValidName(target) || !ValidName(from) {
		return false, fmt.Errorf("invalid sender or target")
	}
	id, err := b.entryOnce(ctx, once{unfenced: true, mark: mark, episode: episode}, cmdKey, cmdOf(from, target, CmdDirective, command)...)
	return id != "", err
}

// beingSwapped refuses work keyed by the name of an agent that `agentbus swap`
// replaces (v0.15 §6.1.3), judged in the same change as its write.
func beingSwapped(who string) error {
	return fmt.Errorf("%s is being swapped (agentbus swap): retry in a minute", who)
}

// PendingFor reports whether entry id of the cmd stream is in agent's
// pending list (delivered, not acknowledged): the next read reclaims it.
func (b *Bus) PendingFor(ctx context.Context, agent, id string) (bool, error) {
	got, err := b.k.Get(ctx, broker.Reader(cmdKey, agent))
	if err != nil {
		return false, err
	}
	return slices.Contains(got.Found[0].Pending, id), nil
}

// EpisodeEntry is the id of the newest cmd entry to agent written under
// {p}:quota mark = episode (FencedCmdOnce's "episode" field), within the
// retained stream (all of it: MAXLEN ~ keeps more than its nominal cap);
// "" if none.
func (b *Bus) EpisodeEntry(ctx context.Context, agent, mark, episode string) (string, error) {
	want := mark + "=" + episode
	es, err := b.k.Read(ctx, broker.ReadRequest{Range: &broker.Range{Journal: cmdKey}})
	if err != nil {
		return "", err
	}
	for _, e := range slices.Backward(es) {
		if e.Fields["target"] == agent && e.Fields["episode"] == want {
			return e.ID, nil
		}
	}
	return "", nil
}
