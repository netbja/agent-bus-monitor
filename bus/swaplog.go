package bus

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/netbja/agent-bus-monitor/broker"
)

// The swap ledger and the fallback state (v0.15.1, spec
// 2026-10-17-swaps-history-and-model-drift-design.md §3, §11.2). Written by
// `agentbus swap` and `agentbus retire` themselves, never by the dispatcher.

// SwapsKey is the append-only swap ledger (a stream, MAXLEN ~ like the others).
func SwapsKey(project string) string { return project + ":swaps" }

const (
	swapsKey    broker.Key = "swaps"
	fallbackKey broker.Key = "fallback"
)

// FallbackKey is the hash role → FallbackRecord of roles running on a
// profile other than their own.
func FallbackKey(project string) string { return project + ":fallback" }

// Swap ledger events.
const (
	SwapBegin   = "begin"
	SwapDone    = "done"
	SwapFailed  = "failed"
	SwapWarning = "warning"
	SwapBack    = "back"
	SwapRetire  = "retire"
	// SwapReloaded ends a reload (lifecycle part C): the new process proved;
	// unlike done and back, it never touches the fallback state.
	SwapReloaded = "reloaded"
	// SwapWouldRelaunch is the self-repair shadow's record (step 6): what the
	// watcher would have done, never done.
	SwapWouldRelaunch = "would-relaunch"
	// SwapRelaunched ends a self-repair (step 7): the new process proved. A
	// self-repair that failed its proof ends with SwapFailed, kind
	// self-repair.
	SwapRelaunched = "relaunched"
)

// SwapEvent is one ledger entry. Empty fields are not written.
type SwapEvent struct {
	ID           string `json:"id,omitempty"` // stream id, on read
	Role         string `json:"role"`
	Event        string `json:"event"`
	FromProfile  string `json:"from_profile,omitempty"`
	ToProfile    string `json:"to_profile,omitempty"`
	FromProvider string `json:"from_provider,omitempty"`
	ToProvider   string `json:"to_provider,omitempty"`
	ToModel      string `json:"to_model,omitempty"`
	By           string `json:"by,omitempty"`
	Reason       string `json:"reason,omitempty"`
	OldPID       int    `json:"old_pid,omitempty"`
	OldPane      string `json:"old_pane,omitempty"`
	NewPID       int    `json:"new_pid,omitempty"`
	NewPane      string `json:"new_pane,omitempty"`
	Episode      string `json:"episode,omitempty"`
	Error        string `json:"error,omitempty"`
	Kind         string `json:"kind,omitempty"` // "" a swap, SwapKindReload a reload
	// Forgot (pop-auto-retire) is set on a retire --forget's retired entry:
	// "true" unregistered, "false" kept (Error says why).
	Forgot string `json:"forgot,omitempty"`
}

// Record: the entry is a record, and says nothing of the role's own state:
// the self-repair shadow's would-relaunch, and a pop's begin and end (its
// start is not proved, and a refused one changed nothing). Whoever judges a
// role by its last entry looks past it (dev-review D.6): a pop of a retired
// role leaves it retired until it registers.
func (e SwapEvent) Record() bool {
	return e.Event == SwapWouldRelaunch || e.Kind == SwapKindPop
}

// SwapReasonMax bounds a ledger reason or error.
const SwapReasonMax = 200

func (e SwapEvent) fields() []broker.Pair {
	out := []broker.Pair{broker.F("role", e.Role), broker.F("event", e.Event)}
	add := func(k, v string) {
		if v != "" {
			out = append(out, broker.F(k, v))
		}
	}
	addInt := func(k string, v int) {
		if v != 0 {
			out = append(out, broker.F(k, strconv.Itoa(v)))
		}
	}
	add("from_profile", e.FromProfile)
	add("to_profile", e.ToProfile)
	add("from_provider", e.FromProvider)
	add("to_provider", e.ToProvider)
	add("to_model", e.ToModel)
	add("by", e.By)
	add("reason", clip(e.Reason, SwapReasonMax))
	addInt("old_pid", e.OldPID)
	add("old_pane", e.OldPane)
	addInt("new_pid", e.NewPID)
	add("new_pane", e.NewPane)
	add("episode", e.Episode)
	add("error", clip(e.Error, SwapReasonMax))
	add("kind", e.Kind)
	add("forgot", e.Forgot)
	return out
}

// appendSwap is e's ledger entry.
func appendSwap(e SwapEvent) broker.Write {
	return broker.Append(swapsKey, broker.AppendOptions{Keep: broker.KeepActivity}, e.fields()...)
}

func clip(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > n {
		return string(r[:n])
	}
	return s
}

func (e SwapEvent) valid() error {
	if !ValidName(e.Role) {
		return fmt.Errorf("invalid role %q", e.Role)
	}
	switch e.Event {
	case SwapBegin, SwapDone, SwapFailed, SwapWarning, SwapBack, SwapRetire, SwapReloaded, SwapWouldRelaunch, SwapRelaunched:
		return nil
	}
	return fmt.Errorf("invalid swap event %q", e.Event)
}

// FallbackRecord is a role running on another profile than its own.
type FallbackRecord struct {
	OwnProfile  string `json:"own_profile"`
	OwnProvider string `json:"own_provider"`
	Profile     string `json:"profile"`
	Provider    string `json:"provider"`
	Since       int64  `json:"since"` // Unix ms, Redis TIME
	By          string `json:"by,omitempty"`
	Reason      string `json:"reason,omitempty"`
	// HeldEpisode is hold:<own_provider> at the swap's begin: the episode
	// whose release earns master the swap-back notice; empty if not held.
	HeldEpisode string `json:"held_episode,omitempty"`
}

// takeIntent gives begin's role to intent for SwapTTL, with begin logged, when no
// other intent holds it; when registered, only a role that has a snapshot.
func takeIntent(intent string, begin SwapEvent, registered bool) broker.Change {
	c := broker.Change{Writes: []broker.Write{broker.Set(swapKey(begin.Role), broker.T(intent), SwapTTL), appendSwap(begin)}}
	if registered {
		c.Guards = append(c.Guards, broker.FieldPresent(agentsKey, begin.Role))
	}
	c.Guards = append(c.Guards, broker.Absent(swapKey(begin.Role)))
	return c
}

// notTaken is err, or what the guard of takeIntent's c that it names says. before
// is how many guards c was applied after.
func notTaken(err error, c broker.Change, before int) error {
	var refused *broker.Conflict
	if errors.As(err, &refused) && refused.Guard >= before {
		switch g := c.Guards[refused.Guard-before]; {
		case g.Kind == broker.GuardHasField:
			return ErrNoSnapshot
		case g.Kind == broker.GuardAbsent:
			return ErrSwapInProgress
		}
	}
	return err
}

// BeginSwap writes the intent and the ledger's begin entry
// together; a second swap of the role is refused with nothing written. ev
// (optional) carries the begin entry's details.
func (b *Bus) BeginSwap(ctx context.Context, role string, in SwapIntent, ev ...SwapEvent) error {
	if !ValidName(role) {
		return fmt.Errorf("invalid role %q", role)
	}
	v, err := json.Marshal(in)
	if err != nil {
		return err
	}
	e := SwapEvent{ToProfile: in.ToProfile, By: in.By, OldPID: in.OldPID}
	if len(ev) > 0 {
		e = ev[0]
	}
	e.Role, e.Event = role, SwapBegin
	// Tab mode (up --tabs) writes no services marker, so a reload is fenced
	// by the role's own snapshot: what it reloads, and what a deleted
	// project no longer has (reviewer-codex's review of lifecycle-3a).
	reload := in.Kind == SwapKindReload
	if reload {
		e.Kind = SwapKindReload
	}
	c := takeIntent(string(v), e, reload)
	_, err = b.k.Apply(ctx, c)
	return notTaken(err, c, 0)
}

// LogSwap appends one ledger entry (failed, warning, retire, ...).
func (b *Bus) LogSwap(ctx context.Context, e SwapEvent) error {
	if err := e.valid(); err != nil {
		return err
	}
	_, err := b.k.Apply(ctx, broker.Change{Writes: []broker.Write{appendSwap(e)}})
	return err
}

// FinishSwap records the proof: the done entry (back when fb is nil, the
// role being on its own profile again) and the fallback state, together.
func (b *Bus) FinishSwap(ctx context.Context, e SwapEvent, fb *FallbackRecord) error {
	e.Event = SwapDone
	set := broker.Remove(fallbackKey, e.Role)
	if fb == nil {
		e.Event = SwapBack
	} else {
		rec, err := broker.ObjectOf(fb)
		if err != nil {
			return err
		}
		rec["since"] = broker.Now()
		set = broker.Put(fallbackKey, broker.T(e.Role), rec.JSON())
	}
	return b.endSwap(ctx, e, set)
}

// endSwap logs e and changes the role's fallback state, together.
func (b *Bus) endSwap(ctx context.Context, e SwapEvent, fallback broker.Write) error {
	if err := e.valid(); err != nil {
		return err
	}
	_, err := b.k.Apply(ctx, broker.Change{Writes: []broker.Write{fallback, appendSwap(e)}})
	return err
}

// Fallbacks returns role → record.
func (b *Bus) Fallbacks(ctx context.Context) (map[string]FallbackRecord, error) {
	rows, err := readRows[FallbackRecord](ctx, b, fallbackKey)
	if err != nil {
		return nil, err
	}
	return named(rows), nil
}

// SwapLog returns up to n ledger entries, newest first, for role ("" = all).
func (b *Bus) SwapLog(ctx context.Context, role string, n int) ([]SwapEvent, error) {
	es, err := b.k.Read(ctx, broker.ReadRequest{Newest: swapsKey, Limit: 1000})
	if err != nil {
		return nil, err
	}
	var out []SwapEvent
	for _, m := range slices.Backward(es) {
		e := swapEventFrom(m)
		if role != "" && e.Role != role {
			continue
		}
		out = append(out, e)
		if n > 0 && len(out) == n {
			break
		}
	}
	return out, nil
}

func swapEventFrom(m broker.Entry) SwapEvent {
	s := func(k string) string { return m.Fields[k] }
	i := func(k string) int { v, _ := strconv.Atoi(s(k)); return v }
	return SwapEvent{ID: m.ID, Role: s("role"), Event: s("event"), FromProfile: s("from_profile"), ToProfile: s("to_profile"),
		FromProvider: s("from_provider"), ToProvider: s("to_provider"), ToModel: s("to_model"), By: s("by"), Reason: s("reason"),
		OldPID: i("old_pid"), OldPane: s("old_pane"), NewPID: i("new_pid"), NewPane: s("new_pane"), Episode: s("episode"), Error: s("error"),
		Kind: s("kind"), Forgot: s("forgot")}
}

// RetiredForgotten reports whether role's last ledger entry (records looked
// past: SwapEvent.Record) is a retire that unregistered it: retire
// --forget, by master or the dispatcher. Its consumer group is kept by
// design; the dispatcher does not count what lands there as a stall.
func (b *Bus) RetiredForgotten(ctx context.Context, role string) (bool, error) {
	evs, err := b.SwapLog(ctx, role, 0)
	if err != nil {
		return false, err
	}
	for _, e := range evs {
		if !e.Record() {
			return e.Event == SwapRetire && e.Forgot == "true", nil
		}
	}
	return false, nil
}

// Interrupted reports whether role's last ledger entry is a begin with no
// live intent: a swap whose caller died before a terminal entry (§11.2).
// Records (SwapEvent.Record) are not ends: they are looked past (foureyes,
// self-repair 6a), or one written after a dead caller's begin would hide it.
func (b *Bus) Interrupted(ctx context.Context, role string) (bool, SwapEvent, error) {
	evs, err := b.SwapLog(ctx, role, 0)
	if err != nil {
		return false, SwapEvent{}, err
	}
	var last []SwapEvent
	for _, e := range evs {
		if !e.Record() {
			last = append(last, e)
			break
		}
	}
	if len(last) == 0 || last[0].Event != SwapBegin {
		return false, SwapEvent{}, nil
	}
	live, err := b.Swapping(ctx, role)
	if err != nil {
		return false, SwapEvent{}, err
	}
	return !live, last[0], nil
}

// FinishReload records a reload's proof: the reloaded entry, and nothing
// else (the fallback state is a swap's, never a reload's).
func (b *Bus) FinishReload(ctx context.Context, e SwapEvent) error {
	e.Event, e.Kind = SwapReloaded, SwapKindReload
	return b.LogSwap(ctx, e)
}

// RetireSwap ends a retire: the retire entry and the role's fallback record
// removed, in one change (a retired agent runs on no profile at all).
func (b *Bus) RetireSwap(ctx context.Context, e SwapEvent) error {
	e.Event = SwapRetire
	return b.endSwap(ctx, e, broker.Remove(fallbackKey, e.Role))
}

// SwapEventsAfter reads the ledger forward from the cursor after (exclusive,
// "0-0" from the start), oldest first, page entries at a time (busmon-notice).
// It ends at the last-generated-id read together with entries-added, so an
// entry appended in between is read next time and never counted as lost:
// entries were trimmed unread when added grew by more than the events read.
// An absent ledger reads as no events, added 0, last "0-0". An empty after is
// the baseline read: the count and the last id only, no events.
func (b *Bus) SwapEventsAfter(ctx context.Context, after string, page int) (events []SwapEvent, added int64, last string, err error) {
	got, err := b.k.Get(ctx, broker.Tail(swapsKey))
	if err != nil {
		return nil, 0, "", err
	}
	ledger := got.Found[0]
	if ledger.Rev == "" { // none
		return nil, 0, "0-0", nil
	}
	last = ledger.LastID
	if after == "" {
		return nil, ledger.Added, last, nil
	}
	if page <= 0 {
		page = 50
	}
	for from := after; from != last; {
		es, err := b.k.Read(ctx, broker.ReadRequest{After: []broker.From{{Journal: swapsKey, ID: from}}, Limit: page})
		if err != nil {
			return nil, 0, "", err
		}
		for _, e := range es {
			if idLess(last, e.ID) { // appended since
				return events, ledger.Added, last, nil
			}
			events = append(events, swapEventFrom(e))
		}
		if len(es) < page {
			break
		}
		from = es[len(es)-1].ID
	}
	return events, ledger.Added, last, nil
}
