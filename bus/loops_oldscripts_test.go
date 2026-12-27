package bus

// The scripts of the health loop, the CI loop, the conflict record, the entries
// written once and the audit line, word for word as the builds before the broker
// interface ran them: an agent of such a build still does. TestLoopsLikeTheOldScripts
// runs them beside the Go rules.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/netbja/agent-bus-monitor/health"
	"github.com/redis/go-redis/v9"
)

// auditFencedLua is auditLua with the line of a fenced script.
const auditFencedLua = auditLua + `
-- audit_fenced writes the line of the ARGV block from i that fencedAudit
-- built and checked in Go: ARGV[i] '1' a line ('0' none), then the
-- retention and the fields; the detail is ARGV[i+9], or ARGV[i+9] .. n ..
-- ARGV[i+10] when ARGV[i+11] is '1' (n: the count the script computed).
local function audit_fenced(key, i, n)
  if ARGV[i] ~= '1' then return end
  local d = ARGV[i + 9]
  if ARGV[i + 11] == '1' then d = d .. n .. ARGV[i + 10] end
  audit_try(key, ARGV[i + 1], {ARGV[i + 2], ARGV[i + 3], ARGV[i + 4], ARGV[i + 5], ARGV[i + 6], ARGV[i + 7], ARGV[i + 8], d})
end
`

// AuditCountMark marks, in a fenced line's detail, where the script puts the
// count it computes (a hand-off's number): the only part not built in Go.
const AuditCountMark = "{n}"

// fencedAuditArgs is the length of a fencedAudit block.
const fencedAuditArgs = 12

// fencedAudit is e as a fenced script's ARGV block (audit_fenced): e checked
// and redacted in Go by auditArgs, step 1's one path (foureyes), with 999
// standing for the count; the detail split at AuditCountMark. A refused e
// gives a block that writes no line, said on AuditWarn: the act is never
// refused for its line. A detail redacted whole takes no count.
func fencedAudit(e AuditEntry) []any {
	pre, post, mark := strings.Cut(e.Detail, AuditCountMark)
	probe := e
	if mark {
		probe.Detail = pre + "999" + post
	}
	args, err := auditArgs(probe, AuditRetention(os.Getenv))
	if err != nil {
		AuditWarn(fmt.Errorf("%s by %s: %w", e.Action, e.Actor, err))
		out := make([]any, fencedAuditArgs)
		out[0] = "0"
		for i := 1; i < len(out); i++ {
			out[i] = ""
		}
		return out
	}
	out := append([]any{"1"}, args[:8]...) // the flag, the retention, action ... outcome
	if detail, _ := args[8].(string); detail == health.Redacted || !mark {
		return append(out, detail, "", "0")
	}
	return append(out, pre, post, "1")
}

// auditAppend is audit_append alone: KEYS[1] the stream, ARGV[1] the
// retention in ms, ARGV[2..9] the fields.
var auditAppend = redis.NewScript(auditLua + `
return audit_append(KEYS[1], ARGV[1], {ARGV[2], ARGV[3], ARGV[4], ARGV[5], ARGV[6], ARGV[7], ARGV[8], ARGV[9]})`)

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

// ciStepScript, in order (§4 Writes): the lease; the types; the field
// (stopped: finish its own stop or nothing; the same complete episode:
// nothing); the swaps of the missing parts' recipients; the decision, once
// per episode, written before any entry; each missing part, XADD then its
// done mark.
//
// KEYS: dispatch lease, {p}:ci, cmd, notify, swap:<owner>, swap:<master>.
// ARGV: token, field, digest, cap, owner, master, owner-is-master, maxlen,
// episode, handoff pre/post, copy pre/post, stop master, stop notice, then
// two fencedAudit blocks: the hand-off's (16-27) and the stop's (28-39).
// KEYS[7] is {p}:audit: the owner's hand-off and the stop each write their
// audit line there, in the same step (audit step 2); the script puts in
// only the count.
var ciStepScript = redis.NewScript(auditFencedLua + `
if redis.call('GET', KEYS[1]) ~= ARGV[1] then return 'not-holder' end
local t = redis.call('TYPE', KEYS[2]).ok
if t ~= 'hash' and t ~= 'none' then return 'bad-type' end
for i = 3, 4 do
  t = redis.call('TYPE', KEYS[i]).ok
  if t ~= 'stream' and t ~= 'none' then return 'bad-type' end
end
local dig, count, stopped, done = ARGV[3], 0, '0', ''
local new = true
local v = redis.call('HGET', KEYS[2], ARGV[2])
if v then
  local d, c, s, dn = string.match(v, '^([^|]*)|([^|]*)|([^|]*)|(.*)$')
  if d then
    count = tonumber(c) or 0
    if s == '1' then
      if d ~= dig then return 'stopped-before' end
      stopped, done, new = '1', dn, false
    elseif d == dig then
      done, new = dn, false
    end
  end
end
if new then
  if count >= tonumber(ARGV[4]) then stopped = '1' else stopped = '0'; count = count + 1 end
end
local parts
if stopped == '1' then parts = {'m', 'n'} elseif ARGV[7] == '1' then parts = {'o'} else parts = {'o', 'm'} end
local missing = {}
for _, p in ipairs(parts) do
  if not string.find(done, p, 1, true) then table.insert(missing, p) end
end
if #missing == 0 then
  if stopped == '1' then return 'stopped-before' end
  return 'same'
end
for _, p in ipairs(missing) do
  if p == 'o' and redis.call('EXISTS', KEYS[5]) == 1 then return 'swap' end
  if p == 'm' and redis.call('EXISTS', KEYS[6]) == 1 then return 'swap' end
end
local val = function() return dig .. '|' .. count .. '|' .. stopped .. '|' .. done end
if new then redis.call('HSET', KEYS[2], ARGV[2], val()) end
local ord = tostring(count)
for _, p in ipairs(missing) do
  if p == 'o' then
    redis.call('XADD', KEYS[3], 'MAXLEN', '~', ARGV[8], '*', 'from', 'dispatch', 'target', ARGV[5], 'type', 'directive', 'ref', '',
      'command', ARGV[10] .. ord .. ARGV[11], 'text_complete', 'yes', 'episode', ARGV[9])
    audit_fenced(KEYS[7], 16, ord)
  elseif p == 'm' and stopped == '1' then
    redis.call('XADD', KEYS[3], 'MAXLEN', '~', ARGV[8], '*', 'from', 'dispatch', 'target', ARGV[6], 'type', 'directive', 'ref', '',
      'command', ARGV[14], 'text_complete', 'yes', 'episode', ARGV[9], 'wake', 'no')
  elseif p == 'm' then
    redis.call('XADD', KEYS[3], 'MAXLEN', '~', ARGV[8], '*', 'from', 'dispatch', 'target', ARGV[6], 'type', 'directive', 'ref', '',
      'command', ARGV[12] .. ord .. ARGV[13], 'text_complete', 'yes', 'episode', ARGV[9], 'wake', 'no')
  else
    redis.call('XADD', KEYS[4], 'MAXLEN', '~', ARGV[8], '*', 'from', 'dispatch', 'message', ARGV[15], 'for', 'person')
    audit_fenced(KEYS[7], 28, tostring(count))
  end
  done = done .. p
  redis.call('HSET', KEYS[2], ARGV[2], val())
end
if stopped == '1' then return 'stopped' end
return 'sent'`)

// ciForgetScript deletes the given fields, fenced.
var ciForgetScript = redis.NewScript(`
if redis.call('GET', KEYS[1]) ~= ARGV[1] then return -1 end
for i = 2, #ARGV do redis.call('HDEL', KEYS[2], ARGV[i]) end
return 1`)

// conflictTrackScript: the lease; the type; the field (made with first from
// TIME); an escalated field is never counted again; count when the digest is
// not the last counted; escalate. It returns the field.
//
// KEYS: dispatch lease, {p}:conflicts. ARGV: token, field, digest, count, escalate.
var conflictTrackScript = redis.NewScript(`
if redis.call('GET', KEYS[1]) ~= ARGV[1] then return 'not-holder' end
local t = redis.call('TYPE', KEYS[2]).ok
if t ~= 'hash' and t ~= 'none' then return 'bad-type' end
local last, count, first, esc = '', 0, nil, '0'
local v = redis.call('HGET', KEYS[2], ARGV[2])
if v then
  local l, c, f, e = string.match(v, '^([^|]*)|([^|]*)|([^|]*)|(.*)$')
  if l then last, count, first, esc = l, tonumber(c) or 0, f, e end
end
if not first or first == '' then first = tostring(redis.call('TIME')[1]) end
if esc ~= '1' then
  if ARGV[4] == '1' and last ~= ARGV[3] then
    count = count + 1
    last = ARGV[3]
  end
  if ARGV[5] == '1' then esc = '1' end
end
local val = last .. '|' .. count .. '|' .. first .. '|' .. esc
redis.call('HSET', KEYS[2], ARGV[2], val)
return val`)

// conflictForgetScript deletes fields of {p}:conflicts and marks of
// {p}:quota, fenced. KEYS: lease, {p}:conflicts, {p}:quota. ARGV: token,
// the number of fields, the fields, then the marks.
var conflictForgetScript = redis.NewScript(`
if redis.call('GET', KEYS[1]) ~= ARGV[1] then return -1 end
local n = tonumber(ARGV[2])
for i = 3, 2 + n do redis.call('HDEL', KEYS[2], ARGV[i]) end
for i = 3 + n, #ARGV do redis.call('HDEL', KEYS[3], ARGV[i]) end
return 1`)

// fencedEntryOnce: -1 not the holder; 0 the mark already holds ARGV[3] (sent
// in this episode); 2 the recipient is being swapped (KEYS[4] exists: the
// swap sends it, v0.15 §3.3); 1 XADDed and marked.
var fencedEntryOnce = redis.NewScript(`
if redis.call('GET', KEYS[1]) ~= ARGV[1] then return -1 end
if redis.call('EXISTS', KEYS[4]) == 1 then return 2 end
if redis.call('HGET', KEYS[2], ARGV[2]) == ARGV[3] then return 0 end
redis.call('XADD', KEYS[3], 'MAXLEN', '~', ARGV[4], '*', unpack(ARGV, 5))
redis.call('HSET', KEYS[2], ARGV[2], ARGV[3])
return 1`)

// fencedEntryOnceMarks is fencedEntryOnce that also sets the extra marks
// ARGV[6..5+n] to the episode, in the same script, only when it writes:
// -1, 0, 2 and 1 as there.
var fencedEntryOnceMarks = redis.NewScript(`
if redis.call('GET', KEYS[1]) ~= ARGV[1] then return -1 end
if redis.call('EXISTS', KEYS[4]) == 1 then return 2 end
if redis.call('HGET', KEYS[2], ARGV[2]) == ARGV[3] then return 0 end
local n = tonumber(ARGV[5])
redis.call('XADD', KEYS[3], 'MAXLEN', '~', ARGV[4], '*', unpack(ARGV, 6 + n))
redis.call('HSET', KEYS[2], ARGV[2], ARGV[3])
for i = 1, n do redis.call('HSET', KEYS[2], ARGV[5 + i], ARGV[3]) end
return 1`)

// fencedEntryOnceAt is fencedEntryOnce that also sets ARGV[2]..':at' to the
// id XADD returned, and returns that id: -1 not the holder, 0 the episode
// already marked, 2 the recipient being swapped.
var fencedEntryOnceAt = redis.NewScript(`
if redis.call('GET', KEYS[1]) ~= ARGV[1] then return -1 end
if redis.call('EXISTS', KEYS[4]) == 1 then return 2 end
if redis.call('HGET', KEYS[2], ARGV[2]) == ARGV[3] then return 0 end
local id = redis.call('XADD', KEYS[3], 'MAXLEN', '~', ARGV[4], '*', unpack(ARGV, 5))
redis.call('HSET', KEYS[2], ARGV[2], ARGV[3], ARGV[2] .. ':at', id)
return id`)

// cmdOnce: 0 the mark already holds ARGV[2]; 1 XADDed and marked. No lease:
// `agentbus swap` shares the dispatcher's resume mark (§3.3) so a release in
// the same instant sends one resume, not two.
var cmdOnce = redis.NewScript(`
if redis.call('HGET', KEYS[1], ARGV[1]) == ARGV[2] then return 0 end
redis.call('XADD', KEYS[2], 'MAXLEN', '~', ARGV[3], '*', unpack(ARGV, 4))
redis.call('HSET', KEYS[1], ARGV[1], ARGV[2])
return 1`)

// What the callers of the scripts made of their answers, on the project of b.

func wasRun(b *Bus, s *redis.Script, keys []string, args ...any) (any, error) {
	for i := range keys {
		keys[i] = b.project + ":" + keys[i]
	}
	return s.Run(context.Background(), b.r, keys, args...).Result()
}

func wasHealthPut(b *Bus, token, fallback string, rec health.Record) error {
	raw, _ := json.Marshal(rec)
	n, err := wasRun(b, fencedHealthPut, []string{"dispatch", "health", "health:log", "agents", "cmd", "services"},
		token, rec.ID, string(raw), string(rec.Status), rec.Fingerprint, b.project, fallback, 1000)
	return wasInstalled(n, err)
}

// wasInstalled is the error of a health script's number.
func wasInstalled(n any, err error) error {
	switch {
	case err != nil:
		return err
	case n == int64(0):
		return ErrNotHolder
	case n == int64(-2):
		return ErrProjectNotInstalled
	case n == int64(-3):
		return errors.New("health keys have unexpected Redis types")
	}
	return nil
}

func wasHealthDaily(b *Bus, token string) (bool, error) {
	n, err := wasRun(b, fencedHealthDaily, []string{"dispatch", "cmd", "services", "health:daily", "agents"}, token, b.project, "master")
	if err = wasInstalled(n, err); errors.Is(err, ErrNotHolder) { // or the day done: one answer for both
		return false, nil
	}
	return err == nil, err
}

func wasMiningWake(b *Bus, token string, start int64, has bool, merged, days, prs int) (string, error) {
	since := prs
	if since == 0 {
		since = MiningDefaultPRs
	}
	v, err := wasRun(b, fencedMiningWake, []string{"dispatch", "cmd", "services", "mining", "agents"}, token, start, map[bool]string{true: "1", false: "0"}[has],
		merged, days, prs, fmt.Sprintf("Mine the last %d merged PRs: run agentbus --project %s mine --since %d", since, b.project, since))
	if err != nil {
		return "", err
	}
	switch v {
	case "not-holder":
		return "", ErrNotHolder
	case "not-installed":
		return "", ErrProjectNotInstalled
	}
	return v.(string), nil
}

func wasCIStep(b *Bus, token string, s CIStep) (string, error) {
	field, pr := "pr:"+strconv.Itoa(s.PR), "pr "+strconv.Itoa(s.PR)
	args := []any{token, field, s.Digest, s.Cap, s.Owner, s.Master, map[bool]string{true: "1", false: "0"}[s.Owner == s.Master], streamMaxLen, "ci:" + field + "=" + s.Digest,
		s.Handoff[0], s.Handoff[1], s.MasterCopy[0], s.MasterCopy[1], s.StopMaster, s.StopNotice}
	args = append(args, fencedAudit(AuditEntry{Action: "ci-handoff", Actor: "dispatch", Target: pr, Outcome: AuditOK,
		Detail: "hand-off " + AuditCountMark + " of " + strconv.Itoa(s.Cap) + " to " + s.Owner + ", head " + s.Digest[:8]})...)
	args = append(args, fencedAudit(AuditEntry{Action: "ci-handoff", Actor: "dispatch", Target: pr, Outcome: AuditRefused,
		Detail: "stopped after " + AuditCountMark + " hand-offs, head " + s.Digest[:8]})...)
	v, err := wasRun(b, ciStepScript, []string{"dispatch", "ci", "cmd", "notify", "swap:" + s.Owner, "swap:" + s.Master, "audit"}, args...)
	if err != nil {
		return "", err
	}
	switch v {
	case "not-holder":
		return "", ErrNotHolder
	case "swap":
		return "", ErrSwapInProgress
	case "bad-type":
		return "", ErrCIBadType
	}
	return v.(string), nil
}

func wasConflictTrack(b *Bus, token string, tr ConflictTrack) (ConflictEntry, error) {
	flag := map[bool]string{true: "1", false: "0"}
	v, err := wasRun(b, conflictTrackScript, []string{"dispatch", "conflicts"}, token, tr.Field, tr.Digest, flag[tr.Count], flag[tr.Escalate])
	if err != nil {
		return ConflictEntry{}, err
	}
	if v == "not-holder" {
		return ConflictEntry{}, ErrNotHolder
	}
	e, ok := parseConflict(v.(string))
	if !ok {
		return ConflictEntry{}, fmt.Errorf("conflict track: unreadable field %q", v)
	}
	return e, nil
}

func wasForget(b *Bus, s *redis.Script, keys []string, args ...any) error {
	if n, err := wasRun(b, s, keys, args...); err != nil || n != int64(-1) {
		return err
	}
	return ErrNotHolder
}

func wasConflictForget(b *Bus, token string, fields ...string) error {
	args := []any{token, len(fields)}
	for _, f := range fields {
		args = append(args, f)
	}
	for _, f := range fields {
		for _, m := range ConflictMarks(f) {
			args = append(args, m)
		}
	}
	return wasForget(b, conflictForgetScript, []string{"dispatch", "conflicts", "quota"}, args...)
}

// wasOnce is an entry written once by script, whose arguments after the
// retention are more: the entry's id, or "1" where the script gives none.
func wasOnce(b *Bus, script *redis.Script, token, mark, episode, kind, recipient string, more ...any) (string, error) {
	v, err := wasRun(b, script, []string{"dispatch", "quota", kind, "swap:" + recipient}, append([]any{token, mark, episode, streamMaxLen}, more...)...)
	switch {
	case err != nil:
		return "", err
	case v == int64(-1):
		return "", ErrNotHolder
	case v == int64(2):
		return "", ErrSwapInProgress
	case v == int64(0):
		return "", nil
	}
	return fmt.Sprint(v), nil
}
