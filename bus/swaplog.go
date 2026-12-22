package bus

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/redis/go-redis/v9"
)

// The swap ledger and the fallback state (v0.15.1, spec
// 2026-10-17-swaps-history-and-model-drift-design.md §3, §11.2). Written by
// `agentbus swap` and `agentbus retire` themselves, never by the dispatcher.

// SwapsKey is the append-only swap ledger (a stream, MAXLEN ~ like the others).
func SwapsKey(project string) string { return project + ":swaps" }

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

func (e SwapEvent) fields() []interface{} {
	out := []interface{}{"role", e.Role, "event", e.Event}
	add := func(k, v string) {
		if v != "" {
			out = append(out, k, v)
		}
	}
	addInt := func(k string, v int) {
		if v != 0 {
			out = append(out, k, strconv.Itoa(v))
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

// beginSwap: 0 an intent exists (nothing written); 1 intent set and begin
// logged, in one script; -1 (a reload, given the agents hash and the role as
// KEYS[3] and ARGV[4]) the role has no snapshot: the project was deleted.
var beginSwap = redis.NewScript(`
local first = 4
if #KEYS > 2 then
  if redis.call('HEXISTS', KEYS[3], ARGV[4]) == 0 then return -1 end
  first = 5
end
if redis.call('SET', KEYS[1], ARGV[1], 'NX', 'PX', ARGV[2]) == false then return 0 end
redis.call('XADD', KEYS[2], 'MAXLEN', '~', ARGV[3], '*', unpack(ARGV, first))
return 1`)

// BeginSwap writes the intent (SET NX PX) and the ledger's begin entry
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
	keys := []string{SwapKey(b.project, role), SwapsKey(b.project)}
	args := []interface{}{string(v), SwapTTL.Milliseconds(), streamMaxLen}
	if in.Kind == SwapKindReload {
		// Tab mode (up --tabs) writes no services marker, so a reload is fenced
		// by the role's own snapshot: what it reloads, and what a deleted
		// project no longer has (reviewer-codex's review of lifecycle-3a).
		e.Kind = SwapKindReload
		keys = append(keys, AgentsKey(b.project))
		args = append(args, role)
	}
	args = append(args, e.fields()...)
	n, err := beginSwap.Run(ctx, b.r, keys, args...).Int()
	if err != nil {
		return err
	}
	switch n {
	case 0:
		return ErrSwapInProgress
	case -1:
		return ErrNoSnapshot
	}
	return nil
}

// LogSwap appends one ledger entry (failed, warning, retire, ...).
func (b *Bus) LogSwap(ctx context.Context, e SwapEvent) error {
	if err := e.valid(); err != nil {
		return err
	}
	args := append([]interface{}{SwapsKey(b.project), "MAXLEN", "~", streamMaxLen, "*"}, e.fields()...)
	return b.r.Do(ctx, append([]interface{}{"XADD"}, args...)...).Err()
}

// swapDone: the done (or back) entry and the fallback set (ARGV[2] != ”)
// or cleared, in one script. KEYS: ledger, fallback. ARGV: role, record
// JSON or ”, maxlen, fields... The record's since is Redis TIME.
var swapDone = redis.NewScript(`
local t = redis.call('TIME')
local now = tonumber(t[1]) * 1000 + math.floor(tonumber(t[2]) / 1000)
if ARGV[2] ~= '' then
  local r = cjson.decode(ARGV[2])
  r['since'] = now
  redis.call('HSET', KEYS[2], ARGV[1], cjson.encode(r))
else
  redis.call('HDEL', KEYS[2], ARGV[1])
end
return redis.call('XADD', KEYS[1], 'MAXLEN', '~', ARGV[3], '*', unpack(ARGV, 4))`)

// FinishSwap records the proof: the done entry (back when fb is nil, the
// role being on its own profile again) and the fallback state, together.
func (b *Bus) FinishSwap(ctx context.Context, e SwapEvent, fb *FallbackRecord) error {
	e.Event = SwapDone
	rec := ""
	if fb == nil {
		e.Event = SwapBack
	} else {
		v, err := json.Marshal(fb)
		if err != nil {
			return err
		}
		rec = string(v)
	}
	if err := e.valid(); err != nil {
		return err
	}
	args := append([]interface{}{e.Role, rec, streamMaxLen}, e.fields()...)
	return swapDone.Run(ctx, b.r, []string{SwapsKey(b.project), FallbackKey(b.project)}, args...).Err()
}

// Fallbacks returns role → record.
func (b *Bus) Fallbacks(ctx context.Context) (map[string]FallbackRecord, error) {
	raw, err := b.r.HGetAll(ctx, FallbackKey(b.project)).Result()
	if err != nil {
		return nil, err
	}
	out := make(map[string]FallbackRecord, len(raw))
	for role, v := range raw {
		var r FallbackRecord
		if ValidName(role) && json.Unmarshal([]byte(v), &r) == nil {
			out[role] = r
		}
	}
	return out, nil
}

// SwapLog returns up to n ledger entries, newest first, for role ("" = all).
func (b *Bus) SwapLog(ctx context.Context, role string, n int) ([]SwapEvent, error) {
	msgs, err := b.r.XRevRangeN(ctx, SwapsKey(b.project), "+", "-", 1000).Result()
	if err != nil {
		return nil, err
	}
	var out []SwapEvent
	for _, m := range msgs {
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

func swapEventFrom(m redis.XMessage) SwapEvent {
	s := func(k string) string { v, _ := m.Values[k].(string); return v }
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
// removed, in one script (a retired agent runs on no profile at all).
func (b *Bus) RetireSwap(ctx context.Context, e SwapEvent) error {
	e.Event = SwapRetire
	if err := e.valid(); err != nil {
		return err
	}
	args := append([]interface{}{e.Role, "", streamMaxLen}, e.fields()...)
	return swapDone.Run(ctx, b.r, []string{SwapsKey(b.project), FallbackKey(b.project)}, args...).Err()
}

// SwapEventsAfter reads the ledger forward from the cursor after (exclusive,
// "0-0" from the start), oldest first, page entries at a time (busmon-notice).
// It ends at the last-generated-id read together with entries-added, so an
// entry appended in between is read next time and never counted as lost:
// entries were trimmed unread when added grew by more than the events read.
// An absent ledger reads as no events, added 0, last "0-0". An empty after is
// the baseline read: the count and the last id only, no events.
func (b *Bus) SwapEventsAfter(ctx context.Context, after string, page int) (events []SwapEvent, added int64, last string, err error) {
	info, err := b.r.XInfoStream(ctx, SwapsKey(b.project)).Result()
	if err != nil {
		if strings.Contains(err.Error(), "no such key") {
			return nil, 0, "0-0", nil
		}
		return nil, 0, "", err
	}
	last = info.LastGeneratedID
	if after == "" {
		return nil, info.EntriesAdded, last, nil
	}
	if page <= 0 {
		page = 50
	}
	for from := after; from != last; {
		msgs, err := b.r.XRangeN(ctx, SwapsKey(b.project), "("+from, last, int64(page)).Result()
		if err != nil {
			return nil, 0, "", err
		}
		for _, m := range msgs {
			events = append(events, swapEventFrom(m))
		}
		if len(msgs) < page {
			break
		}
		from = msgs[len(msgs)-1].ID
	}
	return events, info.EntriesAdded, last, nil
}
