package bus

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"

	"github.com/netbja/agent-bus-monitor/health"
	"github.com/redis/go-redis/v9"
)

const healthLogMaxLen = 1000

// LegacyPassword is the historical default every install shared. It is public
// (it was in the README), so comparing a credential with it discloses nothing.
const LegacyPassword = "AgentBus2025!"

// LegacyPasswordInUse reports whether the credential Connect would use is the
// historical default: no password anywhere, or one equal to it in REDIS_URL,
// REDIS_PASSWORD or the password file. A file that cannot be read is not
// claimed as legacy. It never returns or logs a credential.
func LegacyPasswordInUse(getenv func(string) string) bool {
	if raw := getenv("REDIS_URL"); raw != "" {
		u, err := url.Parse(raw)
		if err != nil || u.User == nil {
			return false
		}
		pw, _ := u.User.Password()
		return pw == LegacyPassword
	}
	pw, err := resolvePassword(getenv)
	return err == nil && pw == LegacyPassword
}

type CmdDeliveryGroup struct {
	Group    string
	Pending  int64
	OldestAt int64
	Lag      int64
}

// CmdDeliveryGroups reads only consumer-group metadata and pending IDs; it
// never reads command bodies.
func (b *Bus) CmdDeliveryGroups(ctx context.Context) ([]CmdDeliveryGroup, error) {
	stream := StreamKey(b.project, "cmd")
	groups, err := b.r.XInfoGroups(ctx, stream).Result()
	if err != nil {
		if strings.Contains(err.Error(), "no such key") {
			return nil, nil
		}
		return nil, err
	}
	out := make([]CmdDeliveryGroup, 0, len(groups))
	for _, group := range groups {
		row := CmdDeliveryGroup{Group: group.Name, Lag: group.Lag}
		pending, err := b.r.XPending(ctx, stream, group.Name).Result()
		if err != nil {
			return nil, err
		}
		row.Pending = pending.Count
		if pending.Count > 0 {
			row.OldestAt, _ = splitID(pending.Lower)
		}
		out = append(out, row)
	}
	return out, nil
}

var ErrProjectNotInstalled = errors.New("project services are not installed")

func HealthKey(project string) string      { return project + ":health" }
func HealthLogKey(project string) string   { return project + ":health:log" }
func HealthNotesKey(project string) string { return project + ":health:notes" }
func HealthDailyKey(project string) string { return project + ":health:daily" }

// fencedHealthPut updates one measurement, transition record and fail wake in
// a single lease-fenced operation. Key types and the services marker are
// checked before any mutation, since Redis scripts are atomic but do not roll
// back commands after a runtime error.
var fencedHealthPut = redis.NewScript(`
local function keytype(key, expected)
  local t = redis.call('TYPE', key).ok
  return t == 'none' or t == expected
end
if not keytype(KEYS[1], 'string') then return -3 end
if not keytype(KEYS[2], 'hash') or not keytype(KEYS[3], 'stream') or
   not keytype(KEYS[4], 'hash') or not keytype(KEYS[5], 'stream') then return -3 end
if redis.call('GET', KEYS[1]) ~= ARGV[1] then return 0 end
if redis.call('HEXISTS', KEYS[6], 'installed') == 0 then return -2 end
local old = redis.call('HGET', KEYS[2], ARGV[2])
local previous, since, known = '', 0, ''
if old then
  local ok, rec = pcall(cjson.decode, old)
  if ok and type(rec) == 'table' then
    previous = rec.status or ''
    since = tonumber(rec.since or '0') or 0
    known = rec.last_known or previous
  end
end
-- The fail episode follows the last KNOWN status: fail, unknown (a failed read), fail
-- is still one episode, so a flaky read never wakes sentinel twice.
local wake = ARGV[4] == 'fail' and known ~= 'fail'
local t = redis.call('TIME')
local now = tonumber(t[1]) * 1000 + math.floor(tonumber(t[2]) / 1000)
if previous ~= ARGV[4] or since == 0 then since = now end
local rec = cjson.decode(ARGV[3])
rec.observed_at = now
rec.since = since
rec.last_known = known
if ARGV[4] ~= 'unknown' then rec.last_known = ARGV[4] end
redis.call('HSET', KEYS[2], ARGV[2], cjson.encode(rec))
if previous ~= ARGV[4] then
  local target = ''
  if wake then
    target = ARGV[7]
    if redis.call('HEXISTS', KEYS[4], 'sentinel') == 1 then target = 'sentinel' end
  end
  redis.call('XADD', KEYS[3], 'MAXLEN', '~', ARGV[8], '*',
    'check', ARGV[2], 'previous', previous, 'status', ARGV[4],
    'fingerprint', ARGV[5], 'target', target, 'at', tostring(now))
  if wake then
    local message = 'Health check ' .. ARGV[2] .. ' entered fail (' .. ARGV[5] .. '); inspect with agentbus --project ' .. ARGV[6] .. ' health detail ' .. ARGV[2]
    redis.call('XADD', KEYS[5], 'MAXLEN', '~', '1000', '*',
      'from', 'dispatch', 'target', target, 'type', 'directive', 'ref', '',
      'command', message, 'text_complete', 'yes')
  end
end
return 1
`)

// FencedHealthPut stores one check and atomically logs/wakes on a status
// transition. A fail wake is published only when entering fail, never on a
// repeated observation of the same failure.
func (b *Bus) FencedHealthPut(ctx context.Context, token, fallback string, rec health.Record) error {
	if !ValidName(fallback) {
		return fmt.Errorf("invalid health escalation recipient")
	}
	if _, ok := health.ByID(rec.ID); !ok {
		return fmt.Errorf("unknown health check")
	}
	if rec.Status != health.OK && rec.Status != health.Warn && rec.Status != health.Fail && rec.Status != health.Unknown {
		return fmt.Errorf("invalid health status")
	}
	if !health.SafeText(rec.Detail) {
		return fmt.Errorf("health detail contains unsafe text")
	}
	rec.ObservedAt, rec.Since = 0, 0 // Redis stamps both values in the script.
	raw, err := json.Marshal(rec)
	if err != nil {
		return err
	}
	n, err := fencedHealthPut.Run(ctx, b.r, []string{
		DispatchKey(b.project), HealthKey(b.project), HealthLogKey(b.project), AgentsKey(b.project),
		StreamKey(b.project, "cmd"), ServicesKey(b.project),
	}, token, rec.ID, string(raw), string(rec.Status), rec.Fingerprint, b.project, fallback, healthLogMaxLen).Int()
	if err != nil {
		return err
	}
	switch n {
	case 1:
		return nil
	case 0:
		return ErrNotHolder
	case -2:
		return ErrProjectNotInstalled
	default:
		return fmt.Errorf("health keys have unexpected Redis types")
	}
}

var fencedHealthDaily = redis.NewScript(`
local function keytype(key, expected)
  local t = redis.call('TYPE', key).ok
  return t == 'none' or t == expected
end
if not keytype(KEYS[1], 'string') or not keytype(KEYS[2], 'stream') or
   not keytype(KEYS[3], 'hash') or not keytype(KEYS[4], 'string') or
   not keytype(KEYS[5], 'hash') then return -3 end
if redis.call('GET', KEYS[1]) ~= ARGV[1] then return 0 end
if redis.call('HEXISTS', KEYS[3], 'installed') == 0 then return -2 end
local t = redis.call('TIME')
local now = tonumber(t[1]) * 1000 + math.floor(tonumber(t[2]) / 1000)
local day = math.floor(now / 86400000)
if redis.call('GET', KEYS[4]) == tostring(day) then return 0 end
redis.call('SET', KEYS[4], tostring(day), 'EX', 172800)
-- The daily round is sentinel's alone: without a registered sentinel nobody is woken
-- (a daily directive would cost master tokens for nothing); the next pass checks again.
if redis.call('HEXISTS', KEYS[5], 'sentinel') == 0 then return 0 end
local target = 'sentinel'
local message = 'Daily health review; run agentbus --project ' .. ARGV[2] .. ' health'
redis.call('XADD', KEYS[2], 'MAXLEN', '~', '1000', '*', 'from', 'dispatch',
  'target', target, 'type', 'directive', 'ref', '', 'command', message,
  'text_complete', 'yes')
return 1
`)

// FencedHealthDailyWake records a once-per-Redis-day mark and its directive
// atomically, only when sentinel is registered: target is kept for the signature.
func (b *Bus) FencedHealthDailyWake(ctx context.Context, token, target string) (bool, error) {
	if !ValidName(target) {
		return false, fmt.Errorf("invalid health escalation recipient")
	}
	n, err := fencedHealthDaily.Run(ctx, b.r, []string{
		DispatchKey(b.project), StreamKey(b.project, "cmd"), ServicesKey(b.project),
		HealthDailyKey(b.project), AgentsKey(b.project),
	}, token, b.project, target).Int()
	if err != nil {
		return false, err
	}
	switch n {
	case 1:
		return true, nil
	case 0:
		return false, nil
	case -2:
		return false, ErrProjectNotInstalled
	default:
		return false, fmt.Errorf("health keys have unexpected Redis types")
	}
}

// Health returns every well-formed current record. Unknown check ids are
// ignored so a newer writer remains readable by an older client.
func (b *Bus) Health(ctx context.Context) (map[string]health.Record, error) {
	raw, err := b.r.HGetAll(ctx, HealthKey(b.project)).Result()
	if err != nil {
		return nil, err
	}
	out := make(map[string]health.Record, len(raw))
	for id, value := range raw {
		var rec health.Record
		if json.Unmarshal([]byte(value), &rec) == nil && rec.ID == id {
			if _, ok := health.ByID(id); ok {
				out[id] = rec
			}
		}
	}
	return out, nil
}

// HealthNotes returns each well-formed annotation keyed by check id.
func (b *Bus) HealthNotes(ctx context.Context) (map[string]health.Note, error) {
	raw, err := b.r.HGetAll(ctx, HealthNotesKey(b.project)).Result()
	if err != nil {
		return nil, err
	}
	out := make(map[string]health.Note, len(raw))
	for id, value := range raw {
		var note health.Note
		if json.Unmarshal([]byte(value), &note) == nil && note.ID == id {
			out[id] = note
		}
	}
	return out, nil
}

// HealthTransitions returns events after afterID (or the newest limit events
// when empty), plus the retained history floor ID.
func (b *Bus) HealthTransitions(ctx context.Context, afterID string, limit int64) ([]health.Transition, string, error) {
	if limit <= 0 || limit > healthLogMaxLen {
		limit = healthLogMaxLen
	}
	floor, err := b.r.XRangeN(ctx, HealthLogKey(b.project), "-", "+", 1).Result()
	if err != nil && err != redis.Nil {
		return nil, "", err
	}
	floorID := ""
	if len(floor) > 0 {
		floorID = floor[0].ID
	}
	var rows []redis.XMessage
	if afterID == "" {
		rows, err = b.r.XRevRangeN(ctx, HealthLogKey(b.project), "+", "-", limit).Result()
		for i, j := 0, len(rows)-1; i < j; i, j = i+1, j-1 {
			rows[i], rows[j] = rows[j], rows[i]
		}
	} else {
		rows, err = b.r.XRangeN(ctx, HealthLogKey(b.project), "("+afterID, "+", limit).Result()
	}
	if err != nil && err != redis.Nil {
		return nil, floorID, err
	}
	out := make([]health.Transition, 0, len(rows))
	for _, row := range rows {
		f := toStringMap(row.Values)
		at, _ := strconv.ParseInt(f["at"], 10, 64)
		out = append(out, health.Transition{ID: f["check"], Previous: health.Status(f["previous"]),
			Status: health.Status(f["status"]), Target: f["target"], At: at, Fingerprint: f["fingerprint"], StreamID: row.ID})
	}
	return out, floorID, nil
}

var putHealthNote = redis.NewScript(`
local t = redis.call('TYPE', KEYS[1]).ok
if t ~= 'none' and t ~= 'hash' then return -3 end
if redis.call('HEXISTS', KEYS[2], 'installed') == 0 then return -2 end
local now = redis.call('TIME')
local ms = tonumber(now[1]) * 1000 + math.floor(tonumber(now[2]) / 1000)
local note = cjson.decode(ARGV[2])
note.at = ms
redis.call('HSET', KEYS[1], ARGV[1], cjson.encode(note))
return 1
`)

// healthAcceptField is where a person's accept of a check's warn lives in
// the notes hash: apart from the check's note (a sentinel note never
// replaces it), and invisible to HealthNotes, which keeps only fields named
// by their note's ID.
func healthAcceptField(id string) string { return "accept:" + id }

// PutHealthAccept stores the person's explicit accept of a check's current
// warn, with its reason (sentinel-warn-digest): the digest holds the warn
// back for health.AcceptFor, then reports it again. It changes no measured
// status. The time is Redis TIME.
func (b *Bus) PutHealthAccept(ctx context.Context, note health.Note) error {
	return b.putNote(ctx, healthAcceptField(note.ID), note)
}

// HealthAccepts is each check's accept, by check id.
func (b *Bus) HealthAccepts(ctx context.Context) (map[string]health.Note, error) {
	raw, err := b.r.HGetAll(ctx, HealthNotesKey(b.project)).Result()
	if err != nil {
		return nil, err
	}
	out := map[string]health.Note{}
	for field, value := range raw {
		id, ok := strings.CutPrefix(field, "accept:")
		var note health.Note
		if ok && json.Unmarshal([]byte(value), &note) == nil && note.ID == id {
			out[id] = note
		}
	}
	return out, nil
}

// PutHealthNote stores a bounded sentinel annotation separately from measured
// records. It has no ability to alter status or append transitions.
func (b *Bus) PutHealthNote(ctx context.Context, note health.Note) error {
	return b.putNote(ctx, note.ID, note)
}

func (b *Bus) putNote(ctx context.Context, field string, note health.Note) error {
	if _, ok := health.ByID(note.ID); !ok || !ValidName(note.Author) {
		return fmt.Errorf("invalid health note identity")
	}
	if !health.SafeText(note.Text) || strings.TrimSpace(note.Text) == "" {
		return fmt.Errorf("health note is empty or contains unsafe text")
	}
	note.At = 0
	raw, err := json.Marshal(note)
	if err != nil {
		return err
	}
	n, err := putHealthNote.Run(ctx, b.r, []string{HealthNotesKey(b.project), ServicesKey(b.project)}, field, string(raw)).Int()
	if err != nil {
		return err
	}
	switch n {
	case 1:
		return nil
	case -2:
		return ErrProjectNotInstalled
	default:
		return fmt.Errorf("health note key has unexpected Redis type")
	}
}

// The mining wake (claude-bp §6): every mining.every_days days or
// mining.every_prs merged PRs, whichever first, one fixed directive to
// sentinel. {p}:mining is the window's start, Redis ms; the health loop
// reads it, counts the merges since (a forge read, -1 when unknown) and
// calls FencedMiningWake, which compares the start it read before it acts:
// a window moved since is stale, so one window sends once.
func MiningKey(project string) string { return project + ":mining" }

// What FencedMiningWake did.
const (
	MiningStarted    = "started"     // no window yet: started now, nothing sent
	MiningNotDue     = "not-due"     // neither trigger reached
	MiningNoSentinel = "no-sentinel" // due, but no sentinel registered: the window is kept
	MiningSent       = "sent"        // the directive sent, the window restarted
	MiningStale      = "stale"       // the window moved since the caller's read
)

// MiningDefaultPRs is the directive's --since when mining.every_prs is 0;
// MiningMaxPRs the largest window agentbus mine reads (mergequeue's
// MergedLastMax) and so the setting's bound (reviewer-codex r1 F1).
const (
	MiningDefaultPRs = 50
	MiningMaxPRs     = 500
)

var fencedMiningWake = redis.NewScript(`
local function keytype(key, expected)
  local t = redis.call('TYPE', key).ok
  return t == 'none' or t == expected
end
if not keytype(KEYS[1], 'string') or not keytype(KEYS[2], 'stream') or
   not keytype(KEYS[3], 'hash') or not keytype(KEYS[4], 'string') or
   not keytype(KEYS[5], 'hash') then return 'bad-type' end
if redis.call('GET', KEYS[1]) ~= ARGV[1] then return 'not-holder' end
if redis.call('HEXISTS', KEYS[3], 'installed') == 0 then return 'not-installed' end
local t = redis.call('TIME')
local now = tonumber(t[1]) * 1000 + math.floor(tonumber(t[2]) / 1000)
local cur = redis.call('GET', KEYS[4])
if ARGV[3] == '0' then
  if cur then return 'stale' end
  redis.call('SET', KEYS[4], tostring(now))
  return 'started'
end
if cur ~= ARGV[2] then return 'stale' end
local days, prs, merged = tonumber(ARGV[5]), tonumber(ARGV[6]), tonumber(ARGV[4])
local due = (days > 0 and now - tonumber(cur) >= days * 86400000) or (prs > 0 and merged >= prs)
if not due then return 'not-due' end
if redis.call('HEXISTS', KEYS[5], 'sentinel') == 0 then return 'no-sentinel' end
redis.call('SET', KEYS[4], tostring(now))
redis.call('XADD', KEYS[2], 'MAXLEN', '~', '1000', '*', 'from', 'dispatch',
  'target', 'sentinel', 'type', 'directive', 'ref', '', 'command', ARGV[7],
  'text_complete', 'yes')
return 'sent'
`)

// MiningStart is the mining window's start (Redis ms); has is false before
// the first window.
func (b *Bus) MiningStart(ctx context.Context) (start int64, has bool, err error) {
	raw, err := b.r.Get(ctx, MiningKey(b.project)).Result()
	if errors.Is(err, redis.Nil) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, err
	}
	start, err = strconv.ParseInt(raw, 10, 64)
	if err != nil || start <= 0 {
		return 0, false, fmt.Errorf("the mining window's start is not a time")
	}
	return start, true, nil
}

// FencedMiningWake judges the window the caller read (start, has) with merged
// PRs since it (-1 unknown: only the days trigger), under the dispatch lease.
// The directive's text is fixed: no ledger or forge text goes into it.
func (b *Bus) FencedMiningWake(ctx context.Context, token string, start int64, has bool, merged, everyDays, everyPRs int) (string, error) {
	if everyDays < 0 || everyPRs < 0 || everyPRs > MiningMaxPRs {
		return "", fmt.Errorf("mining: every_days must be 0 or more, every_prs 0 to %d", MiningMaxPRs)
	}
	since := everyPRs
	if since == 0 {
		since = MiningDefaultPRs
	}
	text := fmt.Sprintf("Mine the last %d merged PRs: run agentbus --project %s mine --since %d", since, b.project, since)
	hasArg := "0"
	if has {
		hasArg = "1"
	}
	v, err := fencedMiningWake.Run(ctx, b.r, []string{
		DispatchKey(b.project), StreamKey(b.project, "cmd"), ServicesKey(b.project), MiningKey(b.project), AgentsKey(b.project),
	}, token, strconv.FormatInt(start, 10), hasArg, merged, everyDays, everyPRs, text).Text()
	if err != nil {
		return "", err
	}
	switch v {
	case "not-holder":
		return "", ErrNotHolder
	case "not-installed":
		return "", ErrProjectNotInstalled
	case "bad-type":
		return "", fmt.Errorf("mining keys have unexpected Redis types")
	}
	return v, nil
}
