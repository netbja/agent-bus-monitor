package bus

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"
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

// apRecord is the Lua that writes rec:<role>: state, reason, Redis TIME,
// the trigger and the waiting count.
const apRecord = `
local function rec(key, role, state, reason, trigger, waiting)
  local t = redis.call('TIME')
  local now = string.format('%d', tonumber(t[1]) * 1000 + math.floor(tonumber(t[2]) / 1000))
  redis.call('HSET', key, 'rec:' .. role, cjson.encode({state = state, reason = reason, at = now, trigger = trigger, waiting = tonumber(waiting)}))
  return now
end
`

// beginAutoPop: {-1} the lease is not ARGV[1]'s (nothing written); {0,
// reason} declined (the record written); {1} started, its audit line
// appended in the same step. KEYS: lease, pophold, intent, swaps, autopop,
// audit. ARGV: token, role, intent, ttl ms, maxlen, auto_pop, live, live
// max, spacing ms, day ms, day max, fail max, trigger, waiting, registered
// ("1"), audit retention ms, audit detail, nonce, ledger fields... The
// nonce is kept in run:<role>: the end's ownership is read there, since
// the intent is agent-writable (swap:*).
var beginAutoPop = redis.NewScript(auditLua + apRecord + `
if redis.call('GET', KEYS[1]) ~= ARGV[1] then return {-1} end
local role = ARGV[2]
local function no(reason)
  rec(KEYS[5], role, 'declined', reason, ARGV[13], ARGV[14])
  return {0, reason}
end
if ARGV[15] == '1' then redis.call('HDEL', KEYS[5], 'fails:' .. role) end
if ARGV[6] ~= 'any' then return no('auto_pop is off: master starts it') end
if redis.call('HEXISTS', KEYS[2], role) == 1 then return no('held by the person') end
local t = redis.call('TIME')
local nowms = tonumber(t[1]) * 1000 + math.floor(tonumber(t[2]) / 1000)
local seen, n = {}, 0
for r in string.gmatch(ARGV[7], '[^,]+') do
  if not seen[r] then seen[r] = true; n = n + 1 end
end
local all = redis.call('HGETALL', KEYS[5])
for i = 1, #all, 2 do
  local r = string.match(all[i], '^pend:(.+)$')
  local at = tonumber(all[i + 1])
  if r and r ~= role and not seen[r] and at and nowms - at < tonumber(ARGV[4]) then seen[r] = true; n = n + 1 end
end
if n >= tonumber(ARGV[8]) then return no(n .. ' pops live, the limit is ' .. ARGV[8]) end
local fails = tonumber(redis.call('HGET', KEYS[5], 'fails:' .. role) or '0')
if not fails then return no('a corrupt failure count: master resets it') end
if fails >= tonumber(ARGV[12]) then return no('did not start twice in a row: a start by hand resets it') end
local keep, last = {}, 0
local old = redis.call('HGET', KEYS[5], 'starts:' .. role)
if old then
  for v in string.gmatch(old, '[^,]+') do
    local n = tonumber(v)
    if n and nowms - n < tonumber(ARGV[10]) then
      table.insert(keep, v)
      if n > last then last = n end
    end
  end
end
if #keep >= tonumber(ARGV[11]) then return no(#keep .. ' starts in 24 h, the most a day allows') end
if last > 0 and nowms - last < tonumber(ARGV[9]) then return no('started within 10 minutes') end
if redis.call('SET', KEYS[3], ARGV[3], 'NX', 'PX', ARGV[4]) == false then return no('an intent holds the role (a swap, reload or repair)') end
redis.call('XADD', KEYS[4], 'MAXLEN', '~', ARGV[5], '*', unpack(ARGV, 19))
table.insert(keep, string.format('%d', nowms))
redis.call('HSET', KEYS[5], 'starts:' .. role, table.concat(keep, ','), 'run:' .. role, ARGV[18], 'pend:' .. role, string.format('%d', nowms))
rec(KEYS[5], role, 'started', '', ARGV[13], ARGV[14])
audit_try(KEYS[6], ARGV[16], {'auto-pop', 'dispatch', '', '', role, ARGV[13], 'started', ARGV[17]})
return {1}`)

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
	// The audit line is written by the script, past auditArgs: each field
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
	reg := ""
	if a.Registered {
		reg = "1"
	}
	detail := "profile " + a.Profile + ", " + a.TriggerType + " from " + sender + " (unverified)"
	args := append([]interface{}{token, a.Role, string(v), SwapTTL.Milliseconds(), streamMaxLen, a.AutoPop, strings.Join(a.Live, ","), a.LiveMax,
		AutoPopSpacing.Milliseconds(), autoPopDay.Milliseconds(), AutoPopDayMax, AutoPopFailMax, a.TriggerID, a.Waiting, reg,
		AuditRetention(os.Getenv).Milliseconds(), clip(detail, SwapReasonMax), nonce}, ev.fields()...)
	out, err := beginAutoPop.Run(ctx, b.r, []string{DispatchKey(b.project), PopHoldKey(b.project), SwapKey(b.project, a.Role),
		SwapsKey(b.project), AutoPopKey(b.project), AuditKey(b.project)}, args...).Slice()
	if err != nil {
		return err
	}
	switch code, _ := out[0].(int64); code {
	case -1:
		return ErrNotHolder
	case 0:
		reason, _ := out[1].(string)
		return fmt.Errorf("%w: %s", ErrAutoPopDeclined, reason)
	}
	return nil
}

// endAutoPop: -1 the lease is not ARGV[1]'s; 2 the run is not ARGV[3]'s
// (run:<role> in {p}:autopop, the dispatcher's: an agent that deletes or
// replaces the agent-writable intent changes nothing here, foureyes r1);
// 1 ended: run:<role> cleared, the intent deleted when it is still this
// auto-pop's, the ledger's outcome added, the streak reset (ARGV[4] "ok")
// or counted ("failed"), or neither and its start given back ("refused",
// nothing was started), the record written, the audit line appended.
// KEYS: lease, intent, swaps, autopop, audit. ARGV: token, role, nonce,
// outcome, reason, maxlen, audit retention ms, ledger fields...
var endAutoPop = redis.NewScript(auditLua + apRecord + `
if redis.call('GET', KEYS[1]) ~= ARGV[1] then return -1 end
if redis.call('HGET', KEYS[4], 'run:' .. ARGV[2]) ~= ARGV[3] then return 2 end
local began = redis.call('HGET', KEYS[4], 'pend:' .. ARGV[2])
redis.call('HDEL', KEYS[4], 'run:' .. ARGV[2], 'pend:' .. ARGV[2])
local v = redis.call('GET', KEYS[2])
if v then
  local ok, d = pcall(cjson.decode, v)
  if ok and type(d) == 'table' and d['kind'] == 'auto-pop' and d['nonce'] == ARGV[3] then redis.call('DEL', KEYS[2]) end
end
redis.call('XADD', KEYS[3], 'MAXLEN', '~', ARGV[6], '*', unpack(ARGV, 8))
if ARGV[4] == 'ok' then
  redis.call('HDEL', KEYS[4], 'fails:' .. ARGV[2])
  rec(KEYS[4], ARGV[2], 'started', '', '', 0)
  audit_try(KEYS[5], ARGV[7], {'auto-pop', 'dispatch', '', '', ARGV[2], '', 'relaunched', ''})
elseif ARGV[4] == 'refused' then
  local f, keep = 'starts:' .. ARGV[2], {}
  for n in string.gmatch(redis.call('HGET', KEYS[4], f) or '', '[^,]+') do
    if n ~= began then table.insert(keep, n) end
  end
  if #keep > 0 then redis.call('HSET', KEYS[4], f, table.concat(keep, ',')) else redis.call('HDEL', KEYS[4], f) end
  rec(KEYS[4], ARGV[2], 'declined', ARGV[5], '', 0)
  audit_try(KEYS[5], ARGV[7], {'auto-pop', 'dispatch', '', '', ARGV[2], '', 'refused', ARGV[5]})
else
  redis.call('HINCRBY', KEYS[4], 'fails:' .. ARGV[2], 1)
  rec(KEYS[4], ARGV[2], 'failed', ARGV[5], '', 0)
  audit_try(KEYS[5], ARGV[7], {'auto-pop', 'dispatch', '', '', ARGV[2], '', 'failed', ARGV[5]})
end
return 1`)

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

func (b *Bus) endAutoPop(ctx context.Context, token, role, nonce, outcome, reason string) error {
	if !ValidName(role) {
		return fmt.Errorf("invalid role %q", role)
	}
	ev := SwapEvent{Role: role, Event: SwapFailed, Kind: SwapKindAutoPop, By: "dispatch", Error: reason}
	if outcome == "ok" {
		ev.Event = SwapRelaunched
	}
	args := append([]interface{}{token, role, nonce, outcome, clip(reason, SwapReasonMax), streamMaxLen, AuditRetention(os.Getenv).Milliseconds()}, ev.fields()...)
	n, err := endAutoPop.Run(ctx, b.r, []string{DispatchKey(b.project), SwapKey(b.project, role), SwapsKey(b.project), AutoPopKey(b.project),
		AuditKey(b.project)}, args...).Int()
	if err != nil {
		return err
	}
	switch n {
	case -1:
		return ErrNotHolder
	case 2:
		return ErrNotOwnIntent
	}
	return nil
}

// autoPopEnded: KEYS lease, autopop; ARGV token, role, entry id.
var autoPopEnded = redis.NewScript(`
if redis.call('GET', KEYS[1]) ~= ARGV[1] then return -1 end
redis.call('HSET', KEYS[2], 'end:' .. ARGV[2], ARGV[3])
return 1`)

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
	n, err := autoPopEnded.Run(ctx, b.r, []string{DispatchKey(b.project), AutoPopKey(b.project)}, token, role, id).Int()
	if err != nil {
		return err
	}
	if n == -1 {
		return ErrNotHolder
	}
	return nil
}

// AutoPop reads role's fields of {p}:autopop; a corrupt record is an error,
// never an empty one.
func (b *Bus) AutoPop(ctx context.Context, role string) (AutoPopState, error) {
	var st AutoPopState
	vals, err := b.r.HMGet(ctx, AutoPopKey(b.project), "starts:"+role, "fails:"+role, "end:"+role, "rec:"+role).Result()
	if err != nil {
		return st, err
	}
	s := func(i int) string { v, _ := vals[i].(string); return v }
	for _, f := range strings.Split(s(0), ",") {
		if n, err := strconv.ParseInt(f, 10, 64); err == nil {
			st.Starts = append(st.Starts, n)
		}
	}
	if s(1) != "" {
		if st.Fails, err = strconv.Atoi(s(1)); err != nil {
			return st, fmt.Errorf("auto-pop: a corrupt failure count for %s", role)
		}
	}
	st.LastEnd = s(2)
	if r := s(3); r != "" {
		if err := json.Unmarshal([]byte(r), &st.Record); err != nil {
			return st, fmt.Errorf("auto-pop: a corrupt record for %s: %w", role, err)
		}
	}
	return st, nil
}

// autoPopDecline: KEYS lease, autopop; ARGV token, role, reason, trigger,
// waiting.
var autoPopDecline = redis.NewScript(apRecord + `
if redis.call('GET', KEYS[1]) ~= ARGV[1] then return -1 end
rec(KEYS[2], ARGV[2], 'declined', ARGV[3], ARGV[4], ARGV[5])
return 1`)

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
	n, err := autoPopDecline.Run(ctx, b.r, []string{DispatchKey(b.project), AutoPopKey(b.project)}, token, role,
		clip(reason, SwapReasonMax), trigger, waiting).Int()
	if err != nil {
		return err
	}
	if n == -1 {
		return ErrNotHolder
	}
	return nil
}

// autoPopRegistered: KEYS lease, autopop; ARGV token, role.
var autoPopRegistered = redis.NewScript(`
if redis.call('GET', KEYS[1]) ~= ARGV[1] then return -1 end
redis.call('HDEL', KEYS[2], 'fails:' .. ARGV[2])
return 1`)

// AutoPopRegistered resets role's failure stop (§3.3): the dispatcher saw
// it registered, verified, with a live terminal in the holder's list (a
// start by hand that worked). Fenced.
func (b *Bus) AutoPopRegistered(ctx context.Context, token, role string) error {
	if !ValidName(role) {
		return fmt.Errorf("invalid role %q", role)
	}
	n, err := autoPopRegistered.Run(ctx, b.r, []string{DispatchKey(b.project), AutoPopKey(b.project)}, token, role).Int()
	if err != nil {
		return err
	}
	if n == -1 {
		return ErrNotHolder
	}
	return nil
}
