package bus

// The scripts of the missions conductor and of the relayed host operations, word for
// word as the builds before the broker interface ran them: a service or an agent of
// such a build still does. TestConductorAndHostLikeTheOldScripts runs them beside
// the Go rules.

import (
	"encoding/json"
	"errors"
	"slices"
	"time"

	"github.com/redis/go-redis/v9"
)

var fencedHSet = redis.NewScript(fenceCheck + `return redis.call('HSET', KEYS[2], ARGV[2], ARGV[3])`)

// fencedPublishRequest is Bus.publish (requests.go) in one script, behind the lease check:
// KEYS = lease, board, cmd; ARGV = token, task, from, target, ref, body, maxlen.
var fencedPublishRequest = redis.NewScript(fenceCheck + `
if redis.call('EXISTS',KEYS[4])==1 then return redis.error_reply('SWAPPING') end
local raw=redis.call('HGET',KEYS[2],ARGV[2])
if raw then
 local e=cjson.decode(raw)
 local id='';if e.request then id=e.request.id end
 return redis.error_reply('board task already exists: '..ARGV[2]..' request='..id)
end
local t=redis.call('TIME');local now=t[1]*1000+math.floor(t[2]/1000)
local id=redis.call('XADD',KEYS[3],'MAXLEN','~',ARGV[7],'*','from',ARGV[3],'target',ARGV[4],'type','directive','ref',ARGV[5],'command',ARGV[6],'task',ARGV[2],'expires_at',0,'text_complete','yes')
local thread=ARGV[5];if thread=='' then thread=id end
local e={owner=ARGV[4],state='requested',updated=math.floor(now/1000),request={id=id,thread=thread,from=ARGV[3],target=ARGV[4],created_at=now,expires_at=0,delivery='queued'}}
redis.call('HSET',KEYS[2],ARGV[2],cjson.encode(e))
return id`)

var fencedBoardState = redis.NewScript(fenceCheck + `
local raw=redis.call('HGET',KEYS[2],ARGV[2]);if not raw then return redis.error_reply('unknown board task '..ARGV[2]) end
local e=cjson.decode(raw);local t=redis.call('TIME')
e.state=ARGV[3];e.updated=tonumber(t[1])
redis.call('HSET',KEYS[2],ARGV[2],cjson.encode(e))
return 1`)

// KEYS = lease, gate, cmd; ARGV = token, ref, meta, maxlen, from, target, message.
var fencedChallenge = redis.NewScript(fenceCheck + `
if redis.call('EXISTS',KEYS[4])==1 or redis.call('EXISTS',KEYS[5])==1 then return redis.error_reply('SWAPPING') end
redis.call('HSET',KEYS[2],ARGV[2],ARGV[3])
return redis.call('XADD',KEYS[3],'MAXLEN','~',ARGV[4],'*','from',ARGV[5],'target',ARGV[6],'type','challenge','ref',ARGV[2],'command',ARGV[7],'text_complete','yes')`)

var fencedHDel = redis.NewScript(fenceCheck + `return redis.call('HDEL', KEYS[2], ARGV[2])`)

var fencedXAck = redis.NewScript(fenceCheck + `return redis.call('XACK', KEYS[2], ARGV[2], ARGV[3])`)

// KEYS = lease, missions, change; ARGV = token, changeRecord, then mission
// field/value pairs.
var fencedMissionBatch = redis.NewScript(fenceCheck + `
for i = 3, #ARGV, 2 do redis.call('HSET', KEYS[2], ARGV[i], ARGV[i+1]) end
redis.call('HSET', KEYS[3], '` + ChangeRecordField + `', ARGV[2])
return 1`)

// KEYS = lease, cmd stream, change; ARGV = token, maxlen, changeRecord, then
// the cmd field/value pairs. A record already stored means this exact signal
// was sent: a retried script (its reply lost) appends nothing and returns "".
var fencedCmdWithChange = redis.NewScript(fenceCheck + `
if redis.call('HGET', KEYS[3], '` + ChangeRecordField + `') == ARGV[3] then return '' end
local id = redis.call('XADD', KEYS[2], 'MAXLEN', '~', ARGV[2], '*', unpack(ARGV, 4))
redis.call('HSET', KEYS[3], '` + ChangeRecordField + `', ARGV[3])
return id`)

// KEYS = lease, cmd stream, change; ARGV = token, maxlen, changeRecord, then
// from/target/type/command for each cmd. Idempotent like fencedCmdWithChange:
// the record is the marker that the batch was sent.
var fencedCmdsWithChange = redis.NewScript(fenceCheck + `
if redis.call('HGET', KEYS[3], '` + ChangeRecordField + `') == ARGV[3] then return 0 end
for i = 4, #ARGV, 4 do
  redis.call('XADD', KEYS[2], 'MAXLEN', '~', ARGV[2], '*', 'from', ARGV[i], 'target', ARGV[i+1],
    'type', ARGV[i+2], 'ref', '', 'command', ARGV[i+3], 'text_complete', 'yes')
end
redis.call('HSET', KEYS[3], '` + ChangeRecordField + `', ARGV[3])
return 1`)

// hostAccept: KEYS[1] the lease, KEYS[2] {p}:cmd, KEYS[3] {p}:hostops;
// ARGV[1] token, ARGV[2] the directive id, ARGV[3] the window ms, ARGV[4]
// its sender, ARGV[5] the stream cap, ARGV[6] the record kept when
// accepted (JSON, without its time). A directive already in {p}:hostops is
// seen; one whose id is more than a second ahead of Redis TIME (an explicit
// XADD id: security S10a-1) is refused; past the window by Redis TIME it is
// expired; else it is accepted. The record and the reply are written in
// this one step.
var hostAccept = redis.NewScript(fenceCheck + `
local t = redis.call('TIME')
local now = tonumber(t[1]) * 1000 + math.floor(tonumber(t[2]) / 1000)
local ms = tonumber(string.match(ARGV[2], '^(%d+)%-%d+$'))
if not ms then return redis.error_reply('host: bad directive id') end
if redis.call('HEXISTS', KEYS[3], ARGV[2]) == 1 then return 'seen' end
local state, text = 'accepted', 'accepted: queued; its outcome follows as a reply'
if ms - now > 1000 then
  state, text = 'refused', "refused: the directive's id is ahead of the server clock"
elseif now - ms > tonumber(ARGV[3]) then
  state, text = 'expired', 'expired'
end
local rec = cjson.decode(ARGV[6])
rec['state'], rec['at'] = state, now
redis.call('HSET', KEYS[3], ARGV[2], cjson.encode(rec))
redis.call('XADD', KEYS[2], 'MAXLEN', '~', ARGV[5], '*', 'from', 'dispatch', 'target', ARGV[4], 'type', 'reply', 'ref', ARGV[2],
  'command', text, 'text_complete', 'yes', 'wake', 'no')
return state`)

// hostClose: KEYS as hostAccept; ARGV[1] token, ARGV[2] the id, ARGV[3] the
// sender, ARGV[4] the cap, ARGV[5] the new state, ARGV[6] the reply text,
// ARGV[7] "yes" when the reply wakes the sender, ARGV[8] "1" when only a
// directive never handled may be closed (a refusal before acceptance),
// ARGV[9] the record when there is none. Returns 0 when that rule left it.
var hostClose = redis.NewScript(fenceCheck + `
local t = redis.call('TIME')
local now = tonumber(t[1]) * 1000 + math.floor(tonumber(t[2]) / 1000)
local raw = redis.call('HGET', KEYS[3], ARGV[2])
if ARGV[8] == '1' and raw then return 0 end
local rec = cjson.decode(raw or ARGV[9])
rec['state'], rec['at'] = ARGV[5], now
redis.call('HSET', KEYS[3], ARGV[2], cjson.encode(rec))
local f = {'from', 'dispatch', 'target', ARGV[3], 'type', 'reply', 'ref', ARGV[2], 'command', ARGV[6], 'text_complete', 'yes'}
if ARGV[7] ~= 'yes' then table.insert(f, 'wake'); table.insert(f, 'no') end
redis.call('XADD', KEYS[2], 'MAXLEN', '~', ARGV[4], '*', unpack(f))
return 1`)

// hostRunning: KEYS[1] the lease, KEYS[2] {p}:hostops; ARGV[1] token,
// ARGV[2] the id. Only an accepted directive becomes running.
var hostRunning = redis.NewScript(fenceCheck + `
local t = redis.call('TIME')
local raw = redis.call('HGET', KEYS[2], ARGV[2])
if not raw then return redis.error_reply('host: no such operation') end
local rec = cjson.decode(raw)
if rec['state'] ~= 'accepted' then return redis.error_reply('host: the operation is ' .. tostring(rec['state']) .. ', not accepted') end
rec['state'], rec['at'] = 'running', tonumber(t[1]) * 1000 + math.floor(tonumber(t[2]) / 1000)
redis.call('HSET', KEYS[2], ARGV[2], cjson.encode(rec))
return 1`)

// hostWithdraw: KEYS[1] {p}:hostops; ARGV[1] the id, ARGV[2] its record
// (JSON, without its time). It writes the record as withdrawn only when the
// directive was never handled, and says whether it did.
var hostWithdraw = redis.NewScript(`
if redis.call('HEXISTS', KEYS[1], ARGV[1]) == 1 then return 0 end
local t = redis.call('TIME')
local rec = cjson.decode(ARGV[2])
rec['state'], rec['at'] = 'withdrawn', tonumber(t[1]) * 1000 + math.floor(tonumber(t[2]) / 1000)
redis.call('HSET', KEYS[1], ARGV[1], cjson.encode(rec))
return 1`)

// hostPrune: KEYS[1] the lease, KEYS[2] {p}:hostops; ARGV[1] token, ARGV[2]
// the age ms. It deletes each finished record older than the age, and each
// unreadable one; an accepted or running record is kept, whatever its age,
// for the next sweep to report.
var hostPrune = redis.NewScript(fenceCheck + `
local t = redis.call('TIME')
local before = tonumber(t[1]) * 1000 + math.floor(tonumber(t[2]) / 1000) - tonumber(ARGV[2])
local h = redis.call('HGETALL', KEYS[2])
local n = 0
for i = 1, #h, 2 do
  local ok, rec = pcall(cjson.decode, h[i + 1])
  local drop = not ok or type(rec) ~= 'table'
  if not drop and rec['state'] ~= 'accepted' and rec['state'] ~= 'running' then
    drop = tonumber(rec['at']) == nil or tonumber(rec['at']) < before
  end
  if drop then
    redis.call('HDEL', KEYS[2], h[i])
    n = n + 1
  end
end
return n`)

// What the callers of the scripts made of their answers, on the project of b.

func wasDone(b *Bus, s *redis.Script, keys []string, args ...any) error {
	_, err := wasRun(b, s, keys, args...)
	return err
}

func wasFencedAdd(b *Bus, lease, journal, token string, entry ...any) (string, error) {
	v, err := wasRun(b, fencedAdd, []string{lease, journal}, append([]any{token, streamMaxLen}, entry...)...)
	if err != nil {
		return "", err
	}
	id, ok := v.(string)
	if !ok {
		return "", ErrNotHolder
	}
	return id, nil
}

func wasRequest(b *Bus, token, task, from, target, ref, body string) (string, error) {
	v, err := wasRun(b, fencedPublishRequest, []string{"conductor", "board", "cmd", "swap:" + target}, token, task, from, target, ref, body, streamMaxLen)
	id, _ := v.(string)
	return id, swapping(notHolder(err), target)
}

func wasChallenge(b *Bus, token, reviewer, ref, from, msg string) error {
	return swapping(notHolder(wasDone(b, fencedChallenge, []string{"conductor", "gate:" + reviewer, "cmd", "swap:" + reviewer, "swap:" + from},
		token, ref, from+"|"+msg, streamMaxLen, from, reviewer, msg)), reviewer+" or "+from)
}

func wasBatch(b *Bus, token, change string, missions map[string]string, record string) error {
	args := []any{token, record}
	for id, m := range missions {
		args = append(args, id, m)
	}
	return wasDone(b, fencedMissionBatch, []string{"conductor", "missions:" + change, "change:" + change}, args...)
}

func wasSignal(b *Bus, token, change string, c CmdSpec, record string) (string, error) {
	v, err := wasRun(b, fencedCmdWithChange, []string{"conductor", "cmd", "change:" + change}, token, streamMaxLen, record,
		"from", c.From, "target", c.Target, "type", c.Type, "ref", "", "command", c.Command, "text_complete", "yes")
	id, _ := v.(string)
	return id, err
}

func wasSignals(b *Bus, token, change string, cmds []CmdSpec, record string) error {
	args := []any{token, streamMaxLen, record}
	for _, c := range cmds {
		args = append(args, c.From, c.Target, c.Type, c.Command)
	}
	return wasDone(b, fencedCmdsWithChange, []string{"conductor", "cmd", "change:" + change}, args...)
}

func wasHostRecord(o HostOp) string {
	raw, _ := json.Marshal(struct {
		State string `json:"state"`
		At    int64  `json:"at"`
		Op    string `json:"op"`
		Agent string `json:"agent"`
		From  string `json:"from"`
	}{Op: o.Op, Agent: o.Agent, From: o.From})
	return string(raw)
}

func wasHostAccept(b *Bus, token string, o HostOp, window time.Duration) (string, error) {
	v, err := wasRun(b, hostAccept, []string{"dispatch", "cmd", "hostops"}, token, o.ID, window.Milliseconds(), o.From, streamMaxLen, wasHostRecord(o))
	state, _ := v.(string)
	return state, err
}

func wasHostClose(b *Bus, token string, o HostOp, state, text string, wake, onlyNew bool) error {
	w, n := "", "0"
	if wake {
		w = "yes"
	}
	if onlyNew {
		n = "1"
	}
	return wasDone(b, hostClose, []string{"dispatch", "cmd", "hostops"}, token, o.ID, o.From, streamMaxLen, state, text, w, n, wasHostRecord(o))
}

func wasHostOutcome(b *Bus, token string, o HostOp, state, text string) error {
	if !slices.Contains([]string{HostDone, HostRefused, HostFailed, HostNotRun, HostUnknown}, state) {
		return errors.New("no outcome")
	}
	return wasHostClose(b, token, o, state, state+": "+text, state != HostDone, false)
}

func wasWithdraw(b *Bus, o HostOp) (bool, error) {
	n, err := wasRun(b, hostWithdraw, []string{"hostops"}, o.ID, wasHostRecord(o))
	return n == int64(1), err
}

func wasHostPrune(b *Bus, token string, age time.Duration) (int, error) {
	v, err := wasRun(b, hostPrune, []string{"dispatch", "hostops"}, token, age.Milliseconds())
	n, _ := v.(int64)
	return int(n), err
}
