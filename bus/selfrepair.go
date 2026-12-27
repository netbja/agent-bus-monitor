package bus

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/netbja/agent-bus-monitor/broker"
)

// Self-repair's intent (docs/superpowers/specs/2026-11-09-self-repair-watcher-design.md,
// 4.1, delivery step 2). The dispatcher's watcher holds the role's swap
// intent ({p}:swap:<role>) while it relaunches a dead agent, so a reload, a
// swap, a retire, another self-repair or an `up` never relaunches next to
// it. Unlike a swap's, the intent is fenced: taken, checked and ended only
// by the dispatch lease holder, and ended only by its own nonce. Its TTL
// (SwapTTL) outlives a lost runner: a dispatcher that takes the lease over
// sees the intent and waits for its expiry.

// SwapKindSelfRepair marks a self-repair's intent and ledger entries.
const SwapKindSelfRepair = "self-repair"

// ErrNotOwnIntent: the role's intent is not this operation's own (another
// kind, or another nonce); nothing was changed.
var ErrNotOwnIntent = errors.New("the role's intent is not this operation's own")

// selfRepairListMax bounds a role's failed episodes in {p}:selfrepair
// (newest kept: only the current death's is read).
const selfRepairListMax = 64

// selfRepairDayMs is how long an attempt counts (the per-day budget, 4.5):
// the begin drops older ones. No count cap below a day's budget,
// which takes any positive number (reviewer-codex); attemptsHardMax only
// bounds the field far above the most a role can make in a day (one per
// project pause of 2 min: 720).
const (
	selfRepairDayMs = 24 * 60 * 60 * 1000
	attemptsHardMax = 4096
)

// BeginSelfRepair takes role's intent for a self-repair holding the
// dispatch lease token, with nonce, and logs its begin (ev's details, kind
// self-repair) in the same change. ErrNotHolder without the lease,
// ErrNoSnapshot for a role with no snapshot, ErrSwapInProgress when any
// intent holds the role; nothing is written then.
func (b *Bus) BeginSelfRepair(ctx context.Context, token, role, nonce string, ev SwapEvent) error {
	return b.beginSelfRepair(ctx, token, role, nonce, "", ev)
}

// BeginRebootRelaunch is BeginSelfRepair for a reboot death (reboot-resume
// §3.1): its attempt spaces the project's relaunches but is never counted in
// the role's own budget (R5); the reboot counter counts it instead.
func (b *Bus) BeginRebootRelaunch(ctx context.Context, token, role, nonce string, ev SwapEvent) error {
	return b.beginSelfRepair(ctx, token, role, nonce, "r", ev)
}

// BeginParkWake is BeginSelfRepair for the relaunch of a parked agent
// (cleaning-up-agents §5): its begin spaces the project's relaunches but is
// not counted in the role's budget, since a wake that works is no repair;
// one that fails its proof counts, by its episode (ParkWakeEpisode).
func (b *Bus) BeginParkWake(ctx context.Context, token, role, nonce string, ev SwapEvent) error {
	return b.beginSelfRepair(ctx, token, role, nonce, "r", ev)
}

// ParkWakeEpisode is the episode of one relaunch of the agent parked at
// parkedAt (its record's), begun at now (Redis TIME). A failed one, kept with
// the role's failed episodes, is an attempt of its budget (SelfRepairPast).
func ParkWakeEpisode(parkedAt int64, now time.Time) string {
	return ParkWakePrefix(parkedAt) + strconv.FormatInt(now.UnixMilli(), 10)
}

// ParkWakePrefix is what every episode of that park starts with.
func ParkWakePrefix(parkedAt int64) string {
	return "park:" + strconv.FormatInt(parkedAt, 10) + ":"
}

// parkWakeTime is when the relaunch of a ParkWakeEpisode began.
func parkWakeTime(episode string) (time.Time, bool) {
	parts := strings.Split(episode, ":")
	if len(parts) != 3 || parts[0] != "park" {
		return time.Time{}, false
	}
	ms, err := strconv.ParseInt(parts[2], 10, 64)
	return time.UnixMilli(ms), err == nil && ms > 0
}

// beginSelfRepair counts the attempt too, in the role's "attempts:<role>": the
// broker's time (ms) after prefix, "" for the role's own or "r" for a relaunch
// after a reboot (reboot-resume §3.1). Those a day old go, and past
// attemptsHardMax the oldest.
func (b *Bus) beginSelfRepair(ctx context.Context, token, role, nonce, prefix string, ev SwapEvent) error {
	if !ValidName(role) {
		return fmt.Errorf("invalid role %q", role)
	}
	if token == "" || nonce == "" {
		return fmt.Errorf("self-repair intent: token and nonce required")
	}
	v, err := json.Marshal(SwapIntent{By: ev.By, OldPID: ev.OldPID, Kind: SwapKindSelfRepair, Nonce: nonce})
	if err != nil {
		return err
	}
	ev.Role, ev.Event, ev.Kind = role, SwapBegin, SwapKindSelfRepair
	if err := ev.valid(); err != nil {
		return err
	}
	field := "attempts:" + role
	return broker.Retry(ctx, func() error {
		got, err := b.k.Get(ctx, broker.Fields(selfRepairKey, field))
		if err != nil {
			return err
		}
		was, now := got.Found[0].Fields, got.Time.UnixMilli()
		var keep []string
		for _, v := range commaList(was[field]) {
			if at, err := strconv.ParseInt(strings.TrimPrefix(v, "r"), 10, 64); err == nil && now-at < selfRepairDayMs {
				keep = append(keep, v)
			}
		}
		keep = append(keep[max(0, len(keep)+1-attemptsHardMax):], prefix)
		c := takeIntent(string(v), ev, true)
		c.Guards = append(c.Guards, broker.FieldWas(selfRepairKey, field, was))
		c.Writes = append(c.Writes, broker.Put(selfRepairKey, broker.T(field), broker.Join(broker.T(strings.Join(keep, ",")), broker.Now())))
		return notTaken(b.fenced(ctx, token, c), c, 1)
	})
}

// commaList is the items of a field that holds them between commas.
func commaList(v string) []string {
	return strings.FieldsFunc(v, func(r rune) bool { return r == ',' })
}

// SelfRepairHeld reports whether role's intent is still this self-repair's
// (its nonce) and token still holds the dispatch lease: read right before
// the split, else the repair stops with nothing done.
func (b *Bus) SelfRepairHeld(ctx context.Context, token, role, nonce string) (bool, error) {
	return b.holdsIntent(ctx, token, role, SwapKindSelfRepair, nonce)
}

// EndSelfRepair ends role's intent, only by the lease holder and only when it
// is this self-repair's (its nonce): ErrNotHolder, ErrNotOwnIntent otherwise,
// nothing changed. An intent already gone (expired) is no error.
func (b *Bus) EndSelfRepair(ctx context.Context, token, role, nonce string) error {
	_, err := b.ownIntent(ctx, token, role, SwapKindSelfRepair, nonce, true)
	return err
}

// SwapIntentOf is role's intent, if one is held (of any kind: a swap, a
// reload, a retire or a self-repair); an unreadable one counts as a swap.
func (b *Bus) SwapIntentOf(ctx context.Context, role string) (SwapIntent, bool, error) {
	if !ValidName(role) {
		return SwapIntent{}, false, fmt.Errorf("invalid role %q", role)
	}
	got, err := b.k.Get(ctx, broker.Value(swapKey(role)))
	if err != nil || !got.Found[0].Exists {
		return SwapIntent{}, false, err
	}
	var in SwapIntent
	_ = json.Unmarshal([]byte(got.Found[0].Value), &in)
	return in, true, nil
}

// SwapKindWord names a ledger entry's or an intent's kind as the person
// reads it: "reload", "retire", "self-repair", "pop", else "swap".
func SwapKindWord(kind string) string {
	switch kind {
	case SwapKindReload, SwapKindRetire, SwapKindSelfRepair, SwapKindPop:
		return kind
	}
	return "swap"
}

// LogWouldRelaunch records what the self-repair shadow would do (delivery
// step 6): a would-relaunch ledger entry, kind self-repair, for ev's role and
// death episode (the dead process, "pid:start"), written only by the
// dispatch lease holder (ErrNotHolder otherwise). It changes nothing else.
func (b *Bus) LogWouldRelaunch(ctx context.Context, token string, ev SwapEvent) error {
	ev.Event, ev.Kind = SwapWouldRelaunch, SwapKindSelfRepair
	if ev.Episode == "" {
		return errors.New("would-relaunch: no death episode")
	}
	return b.FencedLogSwap(ctx, token, ev)
}

// WouldRelaunchLogged reports whether role's death episode already has its
// would-relaunch entry among the ledger's last 1000, so the shadow records
// a death once, not once a pass.
func (b *Bus) WouldRelaunchLogged(ctx context.Context, role, episode string) (bool, error) {
	evs, err := b.SwapLog(ctx, role, 0)
	if err != nil {
		return false, err
	}
	for _, e := range evs {
		if e.Event == SwapWouldRelaunch && e.Episode == episode {
			return true, nil
		}
	}
	return false, nil
}

// SelfRepairKey is the hash of self-repair's per-role state (step 7), the
// budget's own record (the ledger's window is no budget: reviewer-codex):
// "attempts:<role>" its self-repair begins (Redis TIME, ms, comma-separated,
// oldest first), "failed:<role>" the death episodes whose relaunch failed
// its proof, "crashloop:<role>" the Redis TIME (ms) the dispatcher marked a
// crash loop. Written only by the fenced changes that begin and end a
// self-repair and mark a crash loop; cleared by a reset.
func SelfRepairKey(project string) string { return project + ":selfrepair" }

const selfRepairKey broker.Key = "selfrepair"

// FinishSelfRepair ends a self-repair: ev (relaunched, the proof; failed, no
// proof; or warning, nothing was started, no failure), kind self-repair, appended to the ledger and the role's intent
// ended, in one change, only by the dispatch lease holder (ErrNotHolder) and
// only while the intent is this self-repair's (ErrNotOwnIntent; nothing
// written). An intent already expired still gets its entry: the relaunch
// happened.
func (b *Bus) FinishSelfRepair(ctx context.Context, token, nonce string, ev SwapEvent) error {
	return b.FinishSelfRepairOwing(ctx, token, nonce, ev, "")
}

// FinishSelfRepairOwing is FinishSelfRepair that also records, in the same
// change, what the self-repair owes master (owed, opaque to the bus) in
// "owed:<role>:<ledger id>" of the self-repair hash: one field per end, its
// own ledger entry's id, so a later end (another death, or the same one
// after a reset) never replaces an earlier one still owed. It stays, of any
// age, until AckSelfRepairOwed (reviewer-codex on 7b).
func (b *Bus) FinishSelfRepairOwing(ctx context.Context, token, nonce string, ev SwapEvent, owed string) error {
	if ev.Event != SwapRelaunched && ev.Event != SwapFailed && ev.Event != SwapWarning {
		return fmt.Errorf("a self-repair ends relaunched, failed or warning, not %q", ev.Event)
	}
	ev.Kind = SwapKindSelfRepair
	if err := ev.valid(); err != nil {
		return err
	}
	if token == "" || nonce == "" {
		return fmt.Errorf("self-repair finish: token and nonce required")
	}
	failed := ""
	if ev.Event == SwapFailed {
		if strings.Contains(ev.Episode, ",") {
			return fmt.Errorf("self-repair finish: episode %q", ev.Episode)
		}
		failed = ev.Episode
	}
	intent, field := swapKey(ev.Role), "failed:"+ev.Role
	return broker.Retry(ctx, func() error {
		got, err := b.k.Get(ctx, broker.Value(dispatchKey), broker.Value(intent), broker.Fields(selfRepairKey, field))
		if err != nil {
			return err
		}
		if !leaseIs(got.Found[0], token) {
			return ErrNotHolder
		}
		held, was := got.Found[1], got.Found[2].Fields
		c := broker.Change{Guards: []broker.Guard{broker.ValueWas(intent, held)}, Writes: []broker.Write{appendSwap(ev)}}
		if held.Exists {
			if !isIntent(held.Value, SwapKindSelfRepair, nonce) {
				return ErrNotOwnIntent
			}
			c.Writes = append(c.Writes, broker.Drop(intent))
		}
		if failed != "" {
			keep := append(commaList(was[field]), failed)
			keep = keep[max(0, len(keep)-selfRepairListMax):]
			c.Guards = append(c.Guards, broker.FieldWas(selfRepairKey, field, was))
			c.Writes = append(c.Writes, broker.Put(selfRepairKey, broker.T(field), broker.T(strings.Join(keep, ","))))
		}
		if owed != "" {
			c.Writes = append(c.Writes, broker.Put(selfRepairKey, broker.Join(broker.T("owed:"+ev.Role+":"), broker.Ref(0)), broker.T(owed)))
		}
		return b.fenced(ctx, token, c)
	})
}

// SelfRepairRecord is what the budget reads of one role (4.5), since its
// last reset: its self-repair attempts (their begins, and the begins of a
// parked agent's relaunches that failed their proof, oldest first), the
// death episodes whose relaunch failed its proof (no retry for those), and a
// crash loop the dispatcher marked.
type SelfRepairRecord struct {
	Attempts       []time.Time
	RebootAttempts []time.Time // relaunches after an unplanned reboot, and a parked agent's: the project's pause only
	Failed         map[string]bool
	CrashLoop      bool
	CrashLoopAt    int64 // the mark's Redis TIME (ms): the crash loop's episode
}

// SelfRepairPast reads every role's SelfRepairRecord from {p}:selfrepair. A
// role with nothing to tell is absent.
func (b *Bus) SelfRepairPast(ctx context.Context) (map[string]SelfRepairRecord, error) {
	st, err := b.fields(ctx, selfRepairKey)
	if err != nil {
		return nil, err
	}
	out := map[string]SelfRepairRecord{}
	for f, v := range st {
		kind, role, ok := strings.Cut(f, ":")
		if !ok || !ValidName(role) {
			continue
		}
		r := out[role]
		if r.Failed == nil {
			r.Failed = map[string]bool{}
		}
		switch kind {
		case "crashloop":
			r.CrashLoop = true
			r.CrashLoopAt, _ = strconv.ParseInt(v, 10, 64)
		case "attempts":
			for _, ms := range strings.Split(v, ",") {
				reboot := strings.HasPrefix(ms, "r")
				if n, err := strconv.ParseInt(strings.TrimPrefix(ms, "r"), 10, 64); err == nil && n > 0 {
					if reboot {
						r.RebootAttempts = append(r.RebootAttempts, time.UnixMilli(n))
					} else {
						r.Attempts = append(r.Attempts, time.UnixMilli(n))
					}
				}
			}
			sort.Slice(r.RebootAttempts, func(i, j int) bool { return r.RebootAttempts[i].Before(r.RebootAttempts[j]) })
		case "failed":
			for _, ep := range strings.Split(v, ",") {
				if ep == "" {
					continue
				}
				r.Failed[ep] = true
				if at, ok := parkWakeTime(ep); ok {
					r.Attempts = append(r.Attempts, at)
				}
			}
		default:
			continue
		}
		sort.Slice(r.Attempts, func(i, j int) bool { return r.Attempts[i].Before(r.Attempts[j]) }) // of two fields, read in any order
		out[role] = r
	}
	return out, nil
}

// MarkCrashLoop marks role's crash loop (a spent day, 4.5), only by the
// dispatch lease holder; fresh is true the first time, so the escalation is
// sent once. The mark holds until ResetSelfRepair.
func (b *Bus) MarkCrashLoop(ctx context.Context, token, role string) (fresh bool, err error) {
	if !ValidName(role) {
		return false, fmt.Errorf("invalid role %q", role)
	}
	field := "crashloop:" + role
	err = b.fenced(ctx, token, broker.Change{
		Guards: []broker.Guard{broker.FieldAbsent(selfRepairKey, field)},
		Writes: []broker.Write{broker.Put(selfRepairKey, broker.T(field), broker.Now())},
	})
	if failed(err, 1) {
		return false, nil
	}
	return err == nil, err
}

// ResetSelfRepair is `agentbus self-repair reset <agent>` (4.5): the person
// or master clears role's crash loop and restarts its budget, the failed
// proofs included. wasLoop: a crash loop was marked. Not the dispatcher's
// write: the CLI's, as a pause is.
func (b *Bus) ResetSelfRepair(ctx context.Context, role string) (wasLoop bool, err error) {
	if !ValidName(role) {
		return false, fmt.Errorf("invalid role %q", role)
	}
	loop := "crashloop:" + role
	err = broker.Retry(ctx, func() error {
		got, err := b.k.Get(ctx, broker.Fields(selfRepairKey, loop))
		if err != nil {
			return err
		}
		_, wasLoop = got.Found[0].Fields[loop]
		_, err = b.k.Apply(ctx, broker.Change{
			Guards: []broker.Guard{broker.FieldWas(selfRepairKey, loop, got.Found[0].Fields)},
			Writes: []broker.Write{broker.Remove(selfRepairKey, "attempts:"+role), broker.Remove(selfRepairKey, "failed:"+role), broker.Remove(selfRepairKey, loop)},
		})
		return err
	})
	return wasLoop && err == nil, err
}

// Owed is one message a self-repair owes master: its role, the ledger id of
// the end it tells (unique, ordered: what a send dedups on), the field it
// waits in, and its value (opaque to the bus).
type Owed struct {
	Role, ID, Field, Value string
}

// SelfRepairOwed is every unacknowledged message, oldest end first.
func (b *Bus) SelfRepairOwed(ctx context.Context) ([]Owed, error) {
	all, err := b.fields(ctx, selfRepairKey)
	if err != nil {
		return nil, err
	}
	var out []Owed
	for f, v := range all {
		rest, ok := strings.CutPrefix(f, "owed:")
		if !ok {
			continue
		}
		role, id, ok := strings.Cut(rest, ":")
		if ok && ValidName(role) && id != "" {
			out = append(out, Owed{Role: role, ID: id, Field: f, Value: v})
		}
	}
	sort.Slice(out, func(i, j int) bool { return idLess(out[i].ID, out[j].ID) })
	return out, nil
}

// AckSelfRepairOwed acknowledges one death's message once written, only by
// the dispatch lease holder and only while it is still o.Value.
func (b *Bus) AckSelfRepairOwed(ctx context.Context, token string, o Owed) error {
	if !strings.HasPrefix(o.Field, "owed:") {
		return fmt.Errorf("invalid owed field %q", o.Field)
	}
	err := b.fenced(ctx, token, broker.Change{
		Guards: []broker.Guard{broker.FieldIs(selfRepairKey, o.Field, o.Value)},
		Writes: []broker.Write{broker.Remove(selfRepairKey, o.Field)},
	})
	if failed(err, 1) {
		return nil
	}
	return err
}
