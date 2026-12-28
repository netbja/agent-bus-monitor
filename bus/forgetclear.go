package bus

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"

	"github.com/netbja/agent-bus-monitor/broker"
)

// SwapKindRetire marks the intent `retire --forget` holds (pop-auto-retire
// §4): a swap to the dispatcher, recognised exactly by its Nonce.
const SwapKindRetire = "retire"

// NewIntentNonce is 16 random bytes in hex, drawn once per retire run.
func NewIntentNonce() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// Encode is the intent as BeginSwap stores it: the bytes retire --forget
// keeps as its own intent and compares the stored one with.
func (in SwapIntent) Encode() string {
	v, _ := json.Marshal(in)
	return string(v)
}

// SwapIntentRaw is role's stored intent, exactly as stored ("" = none).
func (b *Bus) SwapIntentRaw(ctx context.Context, role string) (string, error) {
	got, err := b.k.Get(ctx, broker.Value(swapKey(role)))
	if err != nil {
		return "", err
	}
	return got.Found[0].Value, nil
}

// PopDoneMark is the {p}:quota mark of the dispatcher's pop-end directive
// (pop-auto-retire §3); its value is the episode it was sent for, which
// busmon reads to flag the pop done.
func PopDoneMark(agent string) string { return "popdone:" + agent }

// PopStrandedMark is the {p}:quota mark of the dispatcher's notice that a
// closed pop still owns open requests (board-drift §6); its value is the
// episode it was sent for.
func PopStrandedMark(agent string) string { return "popstranded:" + agent }

// BoardOwes reports whether a board task in state still owes work: any
// state but done (the board's states are free words, only done is special;
// foureyes on pop-auto-retire-code), so an unknown word fails closed.
func BoardOwes(state string) bool { return state != "done" }

// RetiredAs is the registration retire --forget judged and closed: the old
// process and the episode it was told. ForgetIfClear deletes only that one.
type RetiredAs struct {
	PID      int
	PIDStart uint64
	Episode  int64 // the snapshot's declaration time (dispatch.PopEpisode)
}

// ForgetResult is what ForgetIfClear did: Forgot, or Held with what it found.
type ForgetResult struct {
	Forgot bool
	Held   []string
	// EscID: the escalation id of the wake record the forget deleted, "" for
	// none; Resolved: the fenced forget wrote its resolved cmd in the same
	// change (stale-queue-drain §2), false when it was already resolved, or
	// for master's unfenced retire, which never writes one.
	EscID    string
	Resolved bool
}

// ForgetIfClear unregisters a retired pop in one change (pop-auto-retire §4
// step 3): only while own is still its stored intent, the registration is
// still the one retired (was: a respawn's is kept whole, reviewer-codex), and
// nothing waits for it (pending or unread waking entries with no floor, an
// open ask, an owned board task not done, a gate). It deletes what
// ForgetAgent deletes but the consumer group, whose cursor a later spawn
// reads on from.
func (b *Bus) ForgetIfClear(ctx context.Context, role, own string, was RetiredAs) (ForgetResult, error) {
	return b.forgetIfClear(ctx, "", role, own, was, "")
}

// ForgetIfClearFenced is ForgetIfClear for the dispatcher (pop-retire-auto):
// the same rule, refused (ErrNotHolder, nothing changed) unless token
// holds the dispatch lease. When the deleted wake record names an
// escalation not yet resolved, it writes that escalation's resolved cmd to
// resolveTo (the escalation target) in the same change: nothing is left for a
// later pass to send, since the registration is gone (stale-queue-drain §2).
func (b *Bus) ForgetIfClearFenced(ctx context.Context, token, role, own string, was RetiredAs, resolveTo string) (ForgetResult, error) {
	if token == "" {
		return ForgetResult{}, fmt.Errorf("fenced forget: token required")
	}
	if !ValidName(resolveTo) {
		return ForgetResult{}, fmt.Errorf("fenced forget: invalid escalation target %q", resolveTo)
	}
	return b.forgetIfClear(ctx, token, role, own, was, resolveTo)
}

func (b *Bus) forgetIfClear(ctx context.Context, token, role, own string, was RetiredAs, resolveTo string) (ForgetResult, error) {
	if !ValidName(role) {
		return ForgetResult{}, fmt.Errorf("invalid agent %q", role)
	}
	swap, wake := swapKey(role), wakeKey(role)
	reads := append(ownReads(role), broker.Value(swap), broker.Fields(agentsKey, role), broker.Reader(cmdKey, role),
		broker.Span(cmdKey), broker.Tail(cmdKey), broker.Fields(wake, "esc_id"))
	// Only the dispatcher's fenced forget reads the lease and the quota marks:
	// master's retire must not need the right to them (ACL answer c).
	if token != "" {
		reads = append(reads, broker.Value(dispatchKey), broker.Fields(quotaKey, ResolvedMark(role)))
	}
	var out ForgetResult
	err := broker.Retry(ctx, func() error {
		got, err := b.k.Get(ctx, reads...)
		if err != nil {
			return err
		}
		own3, f := got.Found[:3], got.Found[3:]
		if token != "" && !leaseIs(f[6], token) {
			return ErrNotHolder
		}
		out = ForgetResult{}
		raw, registered := f[1].Fields[role]
		if why := notRetired(f[0], own, raw, registered, was); why != "" {
			out.Held = []string{why}
			return nil
		}
		if out.Held = append(owed(role, f[2], f[3].Span), ownTies(own3, role, false)...); len(out.Held) > 0 {
			return nil
		}
		c := broker.Change{Guards: append(ownGuards(own3, role), broker.ValueIs(swap, own), broker.FieldIs(agentsKey, role, raw),
			broker.ReaderIs(cmdKey, role, f[2].Rev), broker.Unchanged(cmdKey, f[4].Rev), broker.FieldWas(wake, "esc_id", f[5].Fields))}
		out.EscID = f[5].Fields["esc_id"]
		if token != "" {
			out.Resolved = resolve(&c, f[7].Fields, role, out.EscID, resolveTo, "forgotten: its pop ended")
		}
		for _, k := range []broker.Key{agentsKey, usageKey, checkbackKey, helpersKey} {
			c.Writes = append(c.Writes, broker.Remove(k, role))
		}
		for _, k := range []broker.Key{wake, armedKey(role), receiverKey(role)} {
			c.Writes = append(c.Writes, broker.Drop(k))
		}
		if token != "" {
			err = b.fenced(ctx, token, c)
		} else {
			_, err = b.k.Apply(ctx, c)
		}
		out.Forgot = err == nil
		return err
	})
	if err != nil {
		return ForgetResult{}, err
	}
	return out, nil
}

// notRetired is why the role's intent and registration are no more those was
// retired, "" when they are.
func notRetired(intent broker.Found, own, raw string, registered bool, was RetiredAs) string {
	if !intent.Exists || intent.Value != own {
		return "its retire intent no longer holds"
	}
	if !registered {
		return "no registration"
	}
	snap := decoded(raw)
	switch {
	case snap == nil:
		return "an unreadable registration"
	case !isNumber(snap["pid"], was.PID) || !isNumber(snap["pid_start"], was.PIDStart):
		return "another process is registered (a respawn): kept"
	case !isNumber(snap["ts"], was.Episode):
		return "another episode (declared again since): kept"
	}
	return ""
}

// owed is what the cmd journal still has for role: entries handed out and not
// acknowledged, waking ones not read.
func owed(role string, r broker.Found, cmds []broker.Entry) (held []string) {
	if n := len(r.Pending); n > 0 {
		held = append(held, fmt.Sprintf("%d pending (delivered, not acknowledged)", n))
	}
	if r.Cursor == "" {
		return append(held, "no consumer group")
	}
	unread := "unread"
	for _, e := range cmds {
		if idLess(r.Cursor, e.ID) && e.Fields["target"] == role && e.Fields["wake"] != "no" {
			unread += " " + e.ID
		}
	}
	if unread != "unread" {
		held = append(held, unread)
	}
	return held
}

// resolve adds to c the resolved cmd of agent's escalation esc, sent to target, with
// its mark, once as FencedResolvedOnce marks it: marks are quota's as read. It
// reports whether it did.
func resolve(c *broker.Change, marks map[string]string, agent, esc, target, why string) bool {
	mark := ResolvedMark(agent)
	if esc == "" {
		return false
	}
	c.Guards = append(c.Guards, broker.FieldWas(quotaKey, mark, marks))
	if marks[mark] == esc {
		return false
	}
	c.Writes = append(c.Writes,
		appendCmd(append(aboutGone(agent, target, CmdResolved, agent+": escalation "+esc+" is over ("+why+")"), broker.F("ref", esc))...),
		broker.Put(quotaKey, broker.T(mark), broker.T(esc)))
	return true
}

// aboutGone is the dispatcher's cmd to target about a gone agent: it wakes nobody.
func aboutGone(agent, target, typ, command string) []broker.Pair {
	return []broker.Pair{broker.F("from", "dispatch"), broker.F("target", target), broker.F("type", typ), broker.F("command", command),
		broker.F("text_complete", "yes"), broker.F("agent", agent), broker.F("wake", "no")}
}
