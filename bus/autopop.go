package bus

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/netbja/agent-bus-monitor/broker"
)

// The dispatcher's start of a retired pop role (spec
// docs/superpowers/specs/2026-12-08-auto-pop-design.md §4, §5.2, §7). One fenced begin reads
// everything that may forbid it: the lease, the role's auto_pop (from the
// installed manifest, passed in), the person's hold ({p}:pophold,
// person-only), the live-pop count (from the holder's list, passed in), the
// failure streak and the budget ({p}:autopop, dispatcher-only), and the
// role's swap intent. Nothing in an entry decides it: any agent may address
// any role, so the hold and the budget bound what an agent can cause.

// SwapKindAutoPop marks an auto-pop's intent and ledger entries.
const SwapKindAutoPop = "auto-pop"

// PopHoldKey is {p}:pophold, the person's hold: a hash role -> {at, note},
// written by busmon and admin only (aclPersonOnly).
func PopHoldKey(project string) string { return project + ":pophold" }

const (
	popHoldKey broker.Key = "pophold"
	autoPopKey broker.Key = "autopop"
)

// AutoPopKey is {p}:autopop, the dispatcher's: per role, starts:<role> (the
// starts of the last day, Redis TIME ms, comma-separated), fails:<role> (the
// failed starts in a row), end:<role> (the last pop end's entry id),
// rec:<role> (the last decision, for Needs you), and while a start runs
// run:<role> (its nonce) and pend:<role> (its begin, Redis TIME ms: counted
// toward the live limit until its end, or SwapTTL).
func AutoPopKey(project string) string { return project + ":autopop" }

// The budget (§4): one start per role per 10 minutes, 8 per 24 h; two failed
// starts in a row stop it until a verified registration.
const (
	AutoPopSpacing = 10 * time.Minute
	AutoPopDayMax  = 8
	AutoPopFailMax = 2
	autoPopDay     = 24 * time.Hour
)

// The record's states.
const (
	AutoPopStarted  = "started"
	AutoPopDeclined = "declined"
	AutoPopFailed   = "failed"
)

// ErrAutoPopDeclined: the begin refused; its reason follows, and the record
// holds it.
var ErrAutoPopDeclined = errors.New("auto-pop declined")

// AutoPopBegin is what the dispatcher read before the begin.
type AutoPopBegin struct {
	Role    string
	Profile string // the profile the start uses: the role's recorded one, else the manifest's
	AutoPop string // the role's auto_pop from the installed manifest: "any" starts it
	// Live is the pop roles the holder lists live now. The begin adds the
	// other roles' pending starts ({p}:autopop pend:<role>, any dispatcher's,
	// younger than SwapTTL), each role once, before it compares with LiveMax:
	// a start whose terminal is not listed yet still counts, across a lease
	// handoff too (reviewer-codex r4).
	Live        []string
	LiveMax     int    // dispatch.auto_pop_live_max
	TriggerID   string // the obligation's entry id (never its text)
	TriggerType string
	Sender      string // the entry's from, as written: unverified
	Waiting     int    // what waits for the role, for Needs you
	// Registered: the role has a verified registration with a live terminal
	// (§3.3): it resets the failure streak.
	Registered bool
}

// AutoPopRecord is the last decision for a role.
type AutoPopRecord struct {
	State   string `json:"state"`
	Reason  string `json:"reason,omitempty"`
	At      int64  `json:"at,string"` // Redis TIME ms (a string: Lua's cjson rounds large numbers)
	Trigger string `json:"trigger,omitempty"`
	Waiting int    `json:"waiting"`
}

// AutoPopState is a role's {p}:autopop fields.
type AutoPopState struct {
	Starts  []int64
	Fails   int
	LastEnd string
	Record  AutoPopRecord
}

// autoPopRecord writes rec:<role>, at the broker's time.
func autoPopRecord(role, state, reason, trigger string, waiting int) broker.Write {
	return broker.Put(autoPopKey, broker.T("rec:"+role), broker.Object{"state": broker.String(state), "reason": broker.String(reason),
		"at": broker.Quoted(broker.Now()), "trigger": broker.String(trigger), "waiting": broker.Int(int64(waiting))}.JSON())
}

// autoPopAudit is the audit's line of role's auto-pop.
func autoPopAudit(role, trigger, outcome, detail string) broker.Write {
	return auditRow([8]string{"auto-pop", "dispatch", "", "", role, trigger, outcome, detail}, AuditRetention(os.Getenv))
}

// declined is why a's role is not started at now, "" when nothing forbids it, and
// its starts of the last day. was is {p}:autopop.
func (a AutoPopBegin) declined(was map[string]string, held, intent bool, now int64) (starts []string, why string) {
	if a.AutoPop != "any" {
		return nil, "auto_pop is off: master starts it"
	}
	if held {
		return nil, "held by the person"
	}
	live := map[string]bool{}
	for _, r := range a.Live {
		live[r] = true
	}
	for f, v := range was {
		r, pending := strings.CutPrefix(f, "pend:")
		if at, err := strconv.ParseInt(v, 10, 64); pending && r != "" && r != a.Role && err == nil && now-at < SwapTTL.Milliseconds() {
			live[r] = true
		}
	}
	if len(live) >= a.LiveMax {
		return nil, fmt.Sprintf("%d pops live, the limit is %d", len(live), a.LiveMax)
	}
	if v, counted := was["fails:"+a.Role]; counted && !a.Registered {
		fails, err := strconv.ParseInt(v, 10, 64)
		if err != nil {
			return nil, "a corrupt failure count: master resets it"
		}
		if fails >= AutoPopFailMax {
			return nil, "did not start twice in a row: a start by hand resets it"
		}
	}
	var last int64
	for _, v := range commaList(was["starts:"+a.Role]) {
		if at, err := strconv.ParseInt(v, 10, 64); err == nil && now-at < autoPopDay.Milliseconds() {
			starts, last = append(starts, v), max(last, at)
		}
	}
	if len(starts) >= AutoPopDayMax {
		return nil, fmt.Sprintf("%d starts in 24 h, the most a day allows", len(starts))
	}
	if last > 0 && now-last < AutoPopSpacing.Milliseconds() {
		return nil, "started within 10 minutes"
	}
	if intent {
		return nil, "an intent holds the role (a swap, reload or repair)"
	}
	return starts, ""
}

// BeginAutoPop starts role's auto-pop for the dispatch lease holder token,
// with nonce: ErrNotHolder without the lease (nothing written), else
// ErrAutoPopDeclined with its reason (recorded), else nil with the intent
// set, the ledger's begin written and the start counted.
func (b *Bus) BeginAutoPop(ctx context.Context, token, nonce string, a AutoPopBegin) error {
	if !ValidName(a.Role) {
		return fmt.Errorf("invalid role %q", a.Role)
	}
	if token == "" || nonce == "" {
		return errors.New("auto-pop: token and nonce required")
	}
	// The audit line is written as it is, past auditArgs: each field
	// it takes is checked here, and the entry's text is never one.
	if !ValidName(a.Profile) || !validStreamID(a.TriggerID) || !ValidName(a.TriggerType) || a.Waiting < 0 || a.LiveMax < 1 {
		return fmt.Errorf("auto-pop: invalid begin for %s (profile %q, trigger %q %q)", a.Role, a.Profile, a.TriggerID, a.TriggerType)
	}
	for _, r := range a.Live {
		if !ValidName(r) {
			return fmt.Errorf("auto-pop: invalid live role %q", r)
		}
	}
	v, err := json.Marshal(SwapIntent{By: "dispatch", Kind: SwapKindAutoPop, ToProfile: a.Profile, Nonce: nonce})
	if err != nil {
		return err
	}
	sender := a.Sender
	if !ValidName(sender) {
		sender = "unknown"
	}
	ev := SwapEvent{Role: a.Role, Event: SwapBegin, Kind: SwapKindAutoPop, By: "dispatch", ToProfile: a.Profile,
		Reason: "for " + a.TriggerID + " (" + a.TriggerType + ", from " + sender + ", unverified)"}
	if err := ev.valid(); err != nil {
		return err
	}
	detail := "profile " + a.Profile + ", " + a.TriggerType + " from " + sender + " (unverified)"
	return broker.Retry(ctx, func() error {
		got, err := b.k.Get(ctx, broker.Value(dispatchKey), broker.Fields(popHoldKey, a.Role), broker.Value(swapKey(a.Role)), broker.All(autoPopKey))
		if err != nil {
			return err
		}
		if !leaseIs(got.Found[0], token) {
			return ErrNotHolder
		}
		hold, intent, was := got.Found[1].Fields, got.Found[2], got.Found[3]
		_, held := hold[a.Role]
		starts, why := a.declined(was.Fields, held, intent.Exists, got.Time.UnixMilli())
		c := broker.Change{Guards: []broker.Guard{broker.FieldWas(popHoldKey, a.Role, hold).Reading(), broker.ValueWas(swapKey(a.Role), intent), broker.Unchanged(autoPopKey, was.Rev)}}
		if a.Registered {
			c.Writes = append(c.Writes, broker.Remove(autoPopKey, "fails:"+a.Role))
		}
		if why != "" {
			c.Writes = append(c.Writes, autoPopRecord(a.Role, AutoPopDeclined, why, a.TriggerID, a.Waiting))
			if err := b.fenced(ctx, token, c); err != nil {
				return err
			}
			return fmt.Errorf("%w: %s", ErrAutoPopDeclined, why)
		}
		c.Writes = append(c.Writes, takeIntent(string(v), ev, false).Writes...)
		c.Writes = append(c.Writes,
			broker.Put(autoPopKey, broker.T("starts:"+a.Role), broker.Join(broker.T(strings.Join(append(starts, ""), ",")), broker.Now())),
			broker.Put(autoPopKey, broker.T("run:"+a.Role), broker.T(nonce)), // the end's ownership is read here: agents may write the intent
			broker.Put(autoPopKey, broker.T("pend:"+a.Role), broker.Now()),
			autoPopRecord(a.Role, AutoPopStarted, "", a.TriggerID, a.Waiting),
			autoPopAudit(a.Role, a.TriggerID, AutoPopStarted, clip(detail, SwapReasonMax)))
		return b.fenced(ctx, token, c)
	})
}

// EndAutoPop ends role's auto-pop of nonce: started (its proof held) or
// failed with reason. ErrNotHolder without the lease, ErrNotOwnIntent when
// the run is not this auto-pop's (another nonce, or already ended); nothing
// is written then. An intent an agent deleted or replaced does not stop the
// outcome from counting: a failure always counts toward the stop.
func (b *Bus) EndAutoPop(ctx context.Context, token, role, nonce string, started bool, reason string) error {
	if started {
		return b.endAutoPop(ctx, token, role, nonce, "ok", "")
	}
	return b.endAutoPop(ctx, token, role, nonce, "failed", reason)
}

// RefuseAutoPop ends role's auto-pop of nonce whose start was refused with
// reason, nothing started (the role already runs, or a holder gives no
// answer; dev-review D.6). It is recorded like a declined one: no failure is
// counted, and its start leaves the spacing and the day's count. EndAutoPop's
// errors.
func (b *Bus) RefuseAutoPop(ctx context.Context, token, role, nonce, reason string) error {
	return b.endAutoPop(ctx, token, role, nonce, "refused", reason)
}

// endAutoPop ends the run of nonce as outcome says: "ok" resets the failure
// streak, "failed" adds to it, "refused" gives its start back. The run is the one
// {p}:autopop names, the dispatcher's own record: an agent that deletes or replaces
// the intent, which it may write, changes nothing here (foureyes r1).
func (b *Bus) endAutoPop(ctx context.Context, token, role, nonce, outcome, reason string) error {
	if !ValidName(role) {
		return fmt.Errorf("invalid role %q", role)
	}
	ev := SwapEvent{Role: role, Event: SwapFailed, Kind: SwapKindAutoPop, By: "dispatch", Error: reason}
	if outcome == "ok" {
		ev.Event = SwapRelaunched
	}
	reason = clip(reason, SwapReasonMax)
	run, pend, starts, intent := "run:"+role, "pend:"+role, "starts:"+role, swapKey(role)
	return broker.Retry(ctx, func() error {
		got, err := b.k.Get(ctx, broker.Value(dispatchKey), broker.Fields(autoPopKey, run, pend, starts), broker.Value(intent))
		if err != nil {
			return err
		}
		if !leaseIs(got.Found[0], token) {
			return ErrNotHolder
		}
		was, held := got.Found[1].Fields, got.Found[2]
		if now, running := was[run]; !running || now != nonce {
			return ErrNotOwnIntent
		}
		c := broker.Change{
			Guards: []broker.Guard{broker.FieldIs(autoPopKey, run, nonce), broker.FieldWas(autoPopKey, pend, was), broker.ValueWas(intent, held)},
			Writes: []broker.Write{broker.Remove(autoPopKey, run), broker.Remove(autoPopKey, pend), appendSwap(ev)},
		}
		if isIntent(held.Value, SwapKindAutoPop, nonce) {
			c.Writes = append(c.Writes, broker.Drop(intent))
		}
		switch outcome {
		case "ok":
			c.Writes = append(c.Writes, broker.Remove(autoPopKey, "fails:"+role), autoPopRecord(role, AutoPopStarted, "", "", 0), autoPopAudit(role, "", SwapRelaunched, ""))
		case "refused":
			back := broker.Remove(autoPopKey, starts)
			if keep := slices.DeleteFunc(commaList(was[starts]), func(at string) bool { return at == was[pend] }); len(keep) > 0 {
				back = broker.Put(autoPopKey, broker.T(starts), broker.T(strings.Join(keep, ",")))
			}
			c.Guards = append(c.Guards, broker.FieldWas(autoPopKey, starts, was))
			c.Writes = append(c.Writes, back, autoPopRecord(role, AutoPopDeclined, reason, "", 0), autoPopAudit(role, "", "refused", reason))
		default:
			c.Writes = append(c.Writes, broker.Add(autoPopKey, "fails:"+role, 1), autoPopRecord(role, AutoPopFailed, reason, "", 0), autoPopAudit(role, "", "failed", reason))
		}
		return b.fenced(ctx, token, c)
	})
}

// AutoPopEnded records role's last pop end (§3, loop 1): an obligation
// older than it was the previous episode's. The dispatcher's own record,
// never {p}:swaps, which agents write. Fenced.
func (b *Bus) AutoPopEnded(ctx context.Context, token, role, id string) error {
	if !ValidName(role) {
		return fmt.Errorf("invalid role %q", role)
	}
	if !validStreamID(id) {
		return fmt.Errorf("invalid entry id %q", id)
	}
	return b.fencedWrite(ctx, token, broker.Put(autoPopKey, broker.T("end:"+role), broker.T(id)))
}

// AutoPop reads role's fields of {p}:autopop; a corrupt record is an error,
// never an empty one.
func (b *Bus) AutoPop(ctx context.Context, role string) (AutoPopState, error) {
	var st AutoPopState
	got, err := b.k.Get(ctx, broker.Fields(autoPopKey, "starts:"+role, "fails:"+role, "end:"+role, "rec:"+role))
	if err != nil {
		return st, err
	}
	was := got.Found[0].Fields
	for _, f := range strings.Split(was["starts:"+role], ",") {
		if n, err := strconv.ParseInt(f, 10, 64); err == nil {
			st.Starts = append(st.Starts, n)
		}
	}
	if v := was["fails:"+role]; v != "" {
		if st.Fails, err = strconv.Atoi(v); err != nil {
			return st, fmt.Errorf("auto-pop: a corrupt failure count for %s", role)
		}
	}
	st.LastEnd = was["end:"+role]
	if r := was["rec:"+role]; r != "" {
		if err := json.Unmarshal([]byte(r), &st.Record); err != nil {
			return st, fmt.Errorf("auto-pop: a corrupt record for %s: %w", role, err)
		}
	}
	return st, nil
}

// AutoPopRecords are every role's last decision; a corrupt one is an error.
func (b *Bus) AutoPopRecords(ctx context.Context) (map[string]AutoPopRecord, error) {
	was, err := b.fields(ctx, autoPopKey)
	if err != nil {
		return nil, err
	}
	out := map[string]AutoPopRecord{}
	for f, v := range was {
		role, ok := strings.CutPrefix(f, "rec:")
		if !ok {
			continue
		}
		var r AutoPopRecord
		if err := json.Unmarshal([]byte(v), &r); err != nil {
			return nil, fmt.Errorf("auto-pop: a corrupt record for %s: %w", role, err)
		}
		out[role] = r
	}
	return out, nil
}

// PopHolds are the roles the person holds: the dispatcher starts none of them.
func (b *Bus) PopHolds(ctx context.Context) (map[string]bool, error) {
	was, err := b.fields(ctx, popHoldKey)
	if err != nil {
		return nil, err
	}
	out := map[string]bool{}
	for role := range was {
		out[role] = true
	}
	return out, nil
}

// AutoPopDecline records a start the dispatcher declined before the begin
// (a quota or login hold, the holder not answering: §4), for Needs you.
// Fenced; the starts and the streak are left as they are.
func (b *Bus) AutoPopDecline(ctx context.Context, token, role, reason, trigger string, waiting int) error {
	if !ValidName(role) {
		return fmt.Errorf("invalid role %q", role)
	}
	if !validStreamID(trigger) || waiting < 0 {
		return fmt.Errorf("auto-pop: invalid decline for %s (trigger %q)", role, trigger)
	}
	return b.fencedWrite(ctx, token, autoPopRecord(role, AutoPopDeclined, clip(reason, SwapReasonMax), trigger, waiting))
}

// AutoPopRegistered resets role's failure stop (§3.3): the dispatcher saw
// it registered, verified, with a live terminal in the holder's list (a
// start by hand that worked). Fenced.
func (b *Bus) AutoPopRegistered(ctx context.Context, token, role string) error {
	if !ValidName(role) {
		return fmt.Errorf("invalid role %q", role)
	}
	return b.fencedWrite(ctx, token, broker.Remove(autoPopKey, "fails:"+role))
}
