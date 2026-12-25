package bus

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/netbja/agent-bus-monitor/broker"
	"github.com/redis/go-redis/v9"
)

// Parking (cleaning-up-agents §4, spec
// docs/superpowers/specs/2026-11-26-cleaning-up-agents-design.md): an agent
// with nothing in hand declares it is leaving (ParkIntent); the dispatcher
// re-checks and stops it (FencedParkStop, then FencedParkDone once the
// process is gone), keeping its registration and consumer group, so it can
// resume its session on demand.

// ParkKey is the {p}:park hash: role → Park JSON. Like {p}:handoff it proves
// nothing about the project.
func ParkKey(project string) string { return project + ":park" }

// Who parked an agent (§4.2): itself, the idle-park directive it answered,
// or a holder switch.
const (
	ParkBySelf   = "self"
	ParkByIdle   = "idle"
	ParkByHolder = "holder"
)

// Park is one park record: the session to resume and how (profile, client,
// the build it ran), its hand-off report, the process that parked, when
// (Redis TIME, ms) and by what. Stopping: the dispatcher's re-check held and
// it is closing the terminal; Parked: the process is gone.
type Park struct {
	Session  string `json:"session"`
	Profile  string `json:"profile"`
	Client   string `json:"client"`
	Build    string `json:"build"`
	Report   string `json:"report"`
	PID      int    `json:"pid"`
	PIDStart uint64 `json:"pid_start"`
	At       int64  `json:"at"`
	By       string `json:"by"`
	Stopping bool   `json:"stopping,omitempty"`
	Parked   bool   `json:"parked,omitempty"`
	// Tries marks each relaunch from this park (§5) not proved yet, by spaces:
	// the terminal it started, or "?<ms>.<nonce>", begun then with no terminal known
	// (FencedParkTry).
	Tries string `json:"tries,omitempty"`
}

// Names reports whether the record names snap's registration: the same
// process, pid and start time alike (§3, "a park record names this
// registration").
func (p Park) Names(snap AgentSnapshot) bool {
	return p.PID > 0 && p.PID == snap.PID && p.PIDStart == snap.PIDStart
}

var (
	// ErrParkMaster: master is the pilot and the escalation target (§4.1).
	ErrParkMaster = errors.New("park: master is never parked")
	// ErrParkNotOwnReport: the hand-off report does not exist, or another
	// agent wrote it (§4.2 check 4).
	ErrParkNotOwnReport = errors.New("park: the report is not one of this agent's")
	// ErrParkNotVerified: the caller is not the agent's verified process in
	// its proved session.
	ErrParkNotVerified = errors.New("park: not the agent's verified process and session")
	// ErrParkNoResume: no {p}:resume record of the proved session, so the
	// agent could not come back (§4.2 check 5).
	ErrParkNoResume = errors.New("park: no resume record of this session")
	// ErrParkRefused: a request accepted, or an actionable entry waiting
	// (§4.2 checks 1 and 2); the error names what.
	ErrParkRefused = errors.New("park: refused")
)

var buildPattern = regexp.MustCompile(`^[A-Za-z0-9._+-]{0,64}$`)

// ValidBuild: s is a build name a park record takes.
func ValidBuild(s string) bool { return buildPattern.MatchString(s) }

// parkHeld is §4.2's checks 1 and 2 inside a script, as Redis holds them
// now: held(role, board key, cmd key, horizon ms) lists a request targeted
// at role that is accepted, the actionable entries pending in its group and
// those unread (addressed to it, not wake=no, inside the horizon; a pending
// entry whose body was trimmed counts unless provably stale, as Obligation).
const parkHeld = `
local function fields(a)
  local f = {}
  for i = 1, #a, 2 do f[a[i]] = a[i + 1] end
  return f
end
local function held(role, boardKey, cmdKey, horizon)
  local out = {}
  local t = redis.call('TIME')
  local cutoff = tonumber(t[1]) * 1000 + math.floor(tonumber(t[2]) / 1000) - tonumber(horizon)
  local function fresh(id) return tonumber(string.match(id, '^(%d+)-')) >= cutoff end
  local board = redis.call('HGETALL', boardKey)
  for i = 1, #board, 2 do
    local ok, e = pcall(cjson.decode, board[i + 1])
    if ok and type(e) == 'table' and type(e['request']) == 'table' and e['request']['target'] == role and e['state'] == 'accepted' then
      table.insert(out, 'request ' .. board[i] .. ' is accepted')
    end
  end
  local last = nil
  local okg, groups = pcall(redis.call, 'XINFO', 'GROUPS', cmdKey)
  if okg then
    for _, g in ipairs(groups) do
      local info = fields(g)
      if info['name'] == role then last = info['last-delivered-id'] end
    end
  end
  local from = '-'
  if last then
    from = '(' .. last
    local n = 0
    for _, p in ipairs(redis.call('XPENDING', cmdKey, role, '-', '+', 1000)) do
      if fresh(p[1]) then
        local e = redis.call('XRANGE', cmdKey, p[1], p[1])
        if #e == 0 then
          n = n + 1
        else
          local f = fields(e[1][2])
          if f['target'] == role and f['wake'] ~= 'no' then n = n + 1 end
        end
      end
    end
    if n > 0 then table.insert(out, n .. ' pending (delivered, not acknowledged)') end
  end
  local unread = {}
  for _, e in ipairs(redis.call('XRANGE', cmdKey, from, '+')) do
    local f = fields(e[2])
    if f['target'] == role and f['wake'] ~= 'no' and fresh(e[1]) then table.insert(unread, e[1]) end
  end
  if #unread > 0 then table.insert(out, 'unread ' .. table.concat(unread, ' ')) end
  return out
end
`

// parkIntent: KEYS = report stream, agents, resume, board, cmd, park; ARGV =
// role, report, pid, pid_start, session, client, build, by, horizon ms; the
// profile is the resume record's, a name or "" (ValidName, as parseResume). {'report'}, {'ident'}, {'resume'} or {'held', ...} on a
// refusal, else {'ok', record}. The record is built from validated ARGV,
// never cjson.encode, which would rewrite a large pid_start as a float.
var parkIntent = redis.NewScript(parkHeld + `
local e = redis.call('XRANGE', KEYS[1], ARGV[2], ARGV[2])
if #e == 0 or fields(e[1][2])['agent'] ~= ARGV[1] then return {'report'} end
local raw = redis.call('HGET', KEYS[2], ARGV[1])
if not raw then return {'ident'} end
local ok, s = pcall(cjson.decode, raw)
if not ok or type(s) ~= 'table' then return {'ident'} end
if s['pid'] ~= tonumber(ARGV[3]) or s['pid_start'] ~= tonumber(ARGV[4]) or s['ident_session'] ~= ARGV[5] then return {'ident'} end
local rraw = redis.call('HGET', KEYS[3], ARGV[1])
if not rraw then return {'resume'} end
local okr, r = pcall(cjson.decode, rraw)
if not okr or type(r) ~= 'table' or r['session'] ~= ARGV[5] or type(r['profile']) ~= 'string' then return {'resume'} end
local profile = r['profile']
if profile ~= '' and (#profile > 32 or not string.match(profile, '^[a-z][a-z0-9_-]*$')) then return {'resume'} end
local h = held(ARGV[1], KEYS[4], KEYS[5], ARGV[9])
if #h > 0 then
  table.insert(h, 1, 'held')
  return h
end
local t = redis.call('TIME')
local now = tonumber(t[1]) * 1000 + math.floor(tonumber(t[2]) / 1000)
local rec = '{"session":"' .. ARGV[5] .. '","profile":"' .. profile .. '","client":"' .. ARGV[6] .. '","build":"' .. ARGV[7] ..
  '","report":"' .. ARGV[2] .. '","pid":' .. ARGV[3] .. ',"pid_start":' .. ARGV[4] .. ',"at":' .. now .. ',"by":"' .. ARGV[8] .. '"}'
redis.call('HSET', KEYS[6], ARGV[1], rec)
return {'ok', rec}`)

// ParkIntent records role's intent to park (§4.2), carried by its own
// hand-off report reportID, from who (the caller's ambient identity, as
// `status` reads it), in one script: only when the report is the agent's own,
// who is its stored verified process in its proved session, its {p}:resume
// record is that session, no request targeted at it is accepted and nothing
// actionable waits in its group. by is ParkBySelf, ParkByIdle or
// ParkByHolder; build names the binary it ran. A new intent replaces the
// last record.
func (b *Bus) ParkIntent(ctx context.Context, role, reportID string, who AgentIdent, by, build string) (Park, error) {
	switch {
	case !ValidName(role):
		return Park{}, fmt.Errorf("invalid agent %q", role)
	case role == ACLMaster:
		return Park{}, ErrParkMaster
	case !streamIDPattern.MatchString(reportID):
		return Park{}, fmt.Errorf("park: %q is not a report id", reportID)
	case by != ParkBySelf && by != ParkByIdle && by != ParkByHolder:
		return Park{}, fmt.Errorf("park: by %q is not self, idle or holder", by)
	case !buildPattern.MatchString(build):
		return Park{}, fmt.Errorf("park: %q is not a build name", build)
	case who.Client != "" && !ValidName(who.Client):
		return Park{}, fmt.Errorf("park: %q is not a client name", who.Client)
	case who.PID <= 0 || who.PIDStart == 0 || !ValidSessionID(who.Session):
		return Park{}, ErrParkNotVerified
	}
	out, err := parkIntent.Run(ctx, b.r,
		[]string{StreamKey(b.project, "report"), AgentsKey(b.project), ResumeKey(b.project), BoardKey(b.project), StreamKey(b.project, "cmd"), ParkKey(b.project)},
		role, reportID, strconv.Itoa(who.PID), strconv.FormatUint(who.PIDStart, 10), who.Session, who.Client, build, by,
		DefaultHorizon.Milliseconds()).StringSlice()
	if err != nil {
		return Park{}, err
	}
	switch {
	case len(out) == 0:
		return Park{}, fmt.Errorf("park: empty reply")
	case out[0] == "report":
		return Park{}, ErrParkNotOwnReport
	case out[0] == "ident":
		return Park{}, ErrParkNotVerified
	case out[0] == "resume":
		return Park{}, ErrParkNoResume
	case out[0] == "held":
		return Park{}, fmt.Errorf("%w: %s", ErrParkRefused, strings.Join(out[1:], "; "))
	case out[0] != "ok" || len(out) != 2:
		return Park{}, fmt.Errorf("park: unexpected reply %q", out)
	}
	var p Park
	if err := json.Unmarshal([]byte(out[1]), &p); err != nil {
		return Park{}, err
	}
	return p, nil
}

// Parks is every park record, intents included; an unreadable field is
// skipped.
func (b *Bus) Parks(ctx context.Context) (map[string]Park, error) {
	raw, err := b.r.HGetAll(ctx, ParkKey(b.project)).Result()
	if err != nil {
		return nil, err
	}
	out := make(map[string]Park, len(raw))
	for a, v := range raw {
		var p Park
		if ValidName(a) && json.Unmarshal([]byte(v), &p) == nil {
			out[a] = p
		}
	}
	return out, nil
}

// parkSame is a Lua test that the stored record raw is the one judged: its
// at, pid and pid_start (digits the script wrote) are ARGV[3..5].
const parkSame = `
local function same(raw)
  return string.match(raw, '"at":(%d+)') == ARGV[3] and string.match(raw, '"pid":(%d+)') == ARGV[4]
    and string.match(raw, '"pid_start":(%d+)') == ARGV[5]
end
`

// parkStop: KEYS = dispatch lease, park, agents, board, cmd; ARGV = token,
// role, at, pid, pid_start, horizon ms. {'\0notholder'}; a list of what
// holds (the intent dropped, unless it is not the one judged); or {} with
// the intent marked stopping. A retry of a stopping intent (a failed close)
// re-checks all of it, the registration and checks 1 and 2: anything come in
// since drops it (reviewer-codex, twice).
var parkStop = redis.NewScript(parkHeld + parkSame + `
if redis.call('GET', KEYS[1]) ~= ARGV[1] then return {'\0notholder'} end
local raw = redis.call('HGET', KEYS[2], ARGV[2])
if not raw then return {'no park intent'} end
if not same(raw) then return {'another park intent'} end
local sraw = redis.call('HGET', KEYS[3], ARGV[2])
local oks, s = false, nil
if sraw then oks, s = pcall(cjson.decode, sraw) end
if not oks or type(s) ~= 'table' or string.format('%.0f', s['pid'] or 0) ~= ARGV[4] or string.format('%.0f', s['pid_start'] or 0) ~= ARGV[5] then
  redis.call('HDEL', KEYS[2], ARGV[2])
  return {'another process is registered'}
end
local h = held(ARGV[2], KEYS[4], KEYS[5], ARGV[6])
if #h > 0 then
  redis.call('HDEL', KEYS[2], ARGV[2])
  return h
end
if string.find(raw, '"stopping":true', 1, true) then return {} end -- a retry: re-checked, still stopping
redis.call('HSET', KEYS[2], ARGV[2], string.sub(raw, 1, -2) .. ',"stopping":true}')
return {}`)

// FencedParkStop is the dispatcher's re-check before it stops role (§4.3),
// while token holds the dispatch lease: for the intent p only, and only while
// its process is still the one registered, no request targeted at it is
// accepted and nothing actionable waits for it. Then the intent is marked
// stopping and it returns nothing held; otherwise the intent is dropped and
// it returns what came in (a stored intent other than p is left alone).
func (b *Bus) FencedParkStop(ctx context.Context, token, role string, p Park) ([]string, error) {
	if !ValidName(role) {
		return nil, fmt.Errorf("invalid agent %q", role)
	}
	held, err := parkStop.Run(ctx, b.r,
		[]string{DispatchKey(b.project), ParkKey(b.project), AgentsKey(b.project), BoardKey(b.project), StreamKey(b.project, "cmd")},
		token, role, p.At, p.PID, strconv.FormatUint(p.PIDStart, 10), DefaultHorizon.Milliseconds()).StringSlice()
	if err != nil {
		return nil, err
	}
	if len(held) == 1 && held[0] == "\x00notholder" {
		return nil, ErrNotHolder
	}
	return held, nil
}

// parkDone: KEYS = dispatch lease, park; ARGV = token, role, at, pid,
// pid_start. 0 not the holder, 2 no such stopping intent, else 1.
var parkDone = redis.NewScript(parkSame + `
if redis.call('GET', KEYS[1]) ~= ARGV[1] then return 0 end
local raw = redis.call('HGET', KEYS[2], ARGV[2])
if not raw or not same(raw) or not string.find(raw, '"stopping":true', 1, true) then return 2 end
if not string.find(raw, '"parked":true', 1, true) then
  redis.call('HSET', KEYS[2], ARGV[2], string.sub(raw, 1, -2) .. ',"parked":true}')
end
return 1`)

// ErrParkNotStopping: FencedParkDone found no stopping intent p.
var ErrParkNotStopping = errors.New("park: no such intent being stopped")

// FencedParkDone marks role's stopping intent p parked once its process is
// gone (§4.3), while token holds the dispatch lease.
func (b *Bus) FencedParkDone(ctx context.Context, token, role string, p Park) error {
	if !ValidName(role) {
		return fmt.Errorf("invalid agent %q", role)
	}
	n, err := parkDone.Run(ctx, b.r, []string{DispatchKey(b.project), ParkKey(b.project)},
		token, role, p.At, p.PID, strconv.FormatUint(p.PIDStart, 10)).Int()
	switch {
	case err != nil:
		return err
	case n == 0:
		return ErrNotHolder
	case n == 2:
		return ErrParkNotStopping
	}
	return nil
}

// ParkedOf judges each agent of snaps against its park record (§3): parked
// when a stopping or parked record names its registration (a bare intent is
// not: the stop judges it, foureyes on cleaning-5a); unread when its record
// cannot be read, so a reader fails closed for that agent alone. An error:
// the records were not read at all (both nil). An unreadable record of a name
// not registered is no one's.
func (b *Bus) ParkedOf(ctx context.Context, snaps map[string]AgentSnapshot) (parked, unread map[string]bool, err error) {
	raw, err := b.r.HGetAll(ctx, ParkKey(b.project)).Result()
	if err != nil {
		return nil, nil, err
	}
	parked, unread = make(map[string]bool, len(snaps)), map[string]bool{}
	for n, s := range snaps {
		v, ok := raw[n]
		if !ok {
			continue
		}
		var p Park
		if json.Unmarshal([]byte(v), &p) != nil {
			unread[n] = true
			continue
		}
		parked[n] = p.Names(s) && (p.Stopping || p.Parked)
	}
	return parked, unread, nil
}

// ErrParkCorrupt: the record is there and is not one; every read says so.
var ErrParkCorrupt = errors.New("park: unreadable record")

// ParkOf is role's park record, nil when none; an unreadable one is
// ErrParkCorrupt.
func (b *Bus) ParkOf(ctx context.Context, role string) (*Park, error) {
	raw, err := b.r.HGet(ctx, ParkKey(b.project), role).Result()
	if err == redis.Nil {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var p Park
	if err := json.Unmarshal([]byte(raw), &p); err != nil {
		return nil, fmt.Errorf("%w of %s: %v", ErrParkCorrupt, role, err)
	}
	return &p, nil
}

// Leaving reports whether the record is an intent of snap's process the
// dispatcher has not finished stopping (§4.3): no wake line is typed to it.
// A parked record's process is gone (its wake is §5's).
func (p Park) Leaving(snap AgentSnapshot) bool { return p.Names(snap) && !p.Parked }

// tryPattern is a mark of Park.Tries: a terminal id, or "?<ms>.<nonce>".
var tryPattern = regexp.MustCompile(`^(\?[0-9]+\.[A-Za-z0-9]+|[A-Za-z0-9][A-Za-z0-9._+/:-]*)$`)

// ParkTryAt is the mark of the relaunch nonce begun at now (Redis TIME) whose
// terminal is not known: written before its holder is asked, so a dispatcher
// that dies there leaves it.
func ParkTryAt(now time.Time, nonce string) string {
	return "?" + strconv.FormatInt(now.UnixMilli(), 10) + "." + nonce
}

// parkKey is ParkKey's record, for the writes that go through the broker's
// interface.
const parkKey broker.Key = "park"

// FencedParkTry replaces the mark old by next ("" none) in the parked record
// p of role (Park.Tries), while token holds the dispatch lease. The marks are
// part of the record, whose other members stay as written: they go with it,
// and nothing else ages them out.
func (b *Bus) FencedParkTry(ctx context.Context, token, role string, p Park, old, next string) error {
	if !ValidName(role) {
		return fmt.Errorf("invalid agent %q", role)
	}
	if next != "" && !tryPattern.MatchString(next) {
		return fmt.Errorf("park: %q is not a terminal id", next)
	}
	return broker.Retry(ctx, func() error {
		got, err := b.k.Get(ctx, broker.Fields(parkKey, role))
		if err != nil {
			return err
		}
		had := got.Found[0].Fields
		var now Park
		rec, err := broker.ParseObject(had[role])
		if err != nil || json.Unmarshal([]byte(had[role]), &now) != nil || !now.Parked ||
			now.At != p.At || now.PID != p.PID || now.PIDStart != p.PIDStart {
			return errors.New("park: no such parked record")
		}
		tries := slices.DeleteFunc(strings.Fields(now.Tries), func(t string) bool { return t == old || t == next })
		if next != "" {
			tries = append(tries, next)
		}
		if delete(rec, "tries"); len(tries) > 0 {
			rec["tries"] = broker.String(strings.Join(tries, " "))
		}
		return b.fenced(ctx, token, broker.Change{
			Guards: []broker.Guard{broker.FieldWas(parkKey, role, had)},
			Writes: []broker.Write{broker.Put(parkKey, broker.T(role), rec.JSON())},
		})
	})
}

// ParkUnproved reports whether snap is what a relaunch of the agent parked by
// p, its record read after snap, left without its proof (§5.4): p still
// stands then, no wake line is typed to it, and only the proof or a person's
// own start of the role ends it. It is the registration in a terminal such a
// relaunch started; or, when a relaunch's terminal is not known, any whose own
// terminal the ledger does not show started otherwise since that relaunch.
func (b *Bus) ParkUnproved(ctx context.Context, role string, p Park, snap AgentSnapshot) (bool, error) {
	if !p.Parked || snap.PID == 0 || p.Names(snap) {
		return false, nil
	}
	unknown := int64(0) // when the newest relaunch of no known terminal began
	for _, t := range strings.Fields(p.Tries) {
		if t == snap.Pane {
			return true, nil
		}
		if at, ok := strings.CutPrefix(t, "?"); ok {
			ms, _, _ := strings.Cut(at, ".")
			n, _ := strconv.ParseInt(ms, 10, 64)
			unknown = max(unknown, n, 1)
		}
	}
	if unknown == 0 {
		return false, nil
	}
	if snap.Pane == "" { // no start names it
		return true, nil
	}
	evs, err := b.SwapLog(ctx, role, 0)
	if err != nil {
		return false, err
	}
	own := ParkWakePrefix(p.At)
	for _, e := range evs { // newest first, by the ledger's order and no clock
		switch e.Event {
		case SwapBegin:
			if e.Episode == ParkWakeEpisode(p.At, time.UnixMilli(unknown)) {
				return true, nil // what is older says nothing of that relaunch
			}
		case SwapRelaunched, SwapReloaded, SwapDone, SwapBack:
			if e.NewPane == snap.Pane && !strings.HasPrefix(e.Episode, own) {
				return false, nil
			}
		}
	}
	return true, nil
}
