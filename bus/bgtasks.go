package bus

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"
)

// An agent's background tasks as its client's hooks report them
// (background-work-visible §4): one record per process,
// {p}:bgtasks:<agent>:<pid>-<start> (holder-drain-auto §3.1 B), apart from
// the declared record {p}:background:<agent> (the agent's words), so neither
// replaces nor clears the other. Written by the process's own Stop and
// SubagentStop hooks, dropped at its SessionStart. A local agent's record has
// no TTL: the dispatcher's pass deletes the key of an ended process
// (FencedDropBgTasks); a relayed agent's keeps BgTasksRelayTTL. A record
// listing running work and written more than BgTasksStale ago is not read.
//
// Never stored: a task's command line or description, a cron's prompt, a
// task's raw id (only its digest, which keeps first_seen across turn ends).
// Of the command, only its program's basename is kept (argv[0], path stripped,
// no argument: the person's choice, agents-bg-flags).

// BgTasksKey is the observed background tasks of agent's process p.
func BgTasksKey(project, agent string, p ProcID) string {
	return bgTasksPrefix(project) + agent + ":" + strconv.Itoa(p.PID) + "-" + strconv.FormatUint(p.Start, 10)
}

func bgTasksPrefix(project string) string { return project + ":bgtasks:" }

// bgKeyRE is the key's tail: a name, then digits only (no sign, no leading
// zero, no exponent); ParseBgTasksKey checks the name and the ranges.
var bgKeyRE = regexp.MustCompile(`^([a-z][a-z0-9_-]{0,31}):([1-9][0-9]{0,18})-([1-9][0-9]{0,19})$`)

// ParseBgTasksKey is BgTasksKey read back, strictly: project's prefix, a
// ValidName agent, a pid and a start in range. Anything else (the old
// per-agent key included) does not parse.
func ParseBgTasksKey(project, key string) (string, ProcID, bool) {
	tail, ok := strings.CutPrefix(key, bgTasksPrefix(project))
	if !ok || !ValidName(project) {
		return "", ProcID{}, false
	}
	m := bgKeyRE.FindStringSubmatch(tail)
	if m == nil || !ValidName(m[1]) {
		return "", ProcID{}, false
	}
	pid, err := strconv.ParseInt(m[2], 10, 32)
	if err != nil {
		return "", ProcID{}, false
	}
	start, err := strconv.ParseUint(m[3], 10, 64)
	if err != nil {
		return "", ProcID{}, false
	}
	return m[1], ProcID{PID: int(pid), Start: start}, true
}

// BgTasksStale is how long a record listing running work is read after its
// write (the hour the key's TTL gave before holder-drain-auto); one listing
// none is read at any age.
const BgTasksStale = time.Hour

// BgTasksRelayTTL is a relayed agent's record's life: its pid is another
// host's, never judged by the dispatcher's pass.
const BgTasksRelayTTL = 7 * 24 * time.Hour

// BgTasks is the record.
type BgTasks struct {
	Source string `json:"source"` // "hooks"
	Event  string `json:"event"`  // Stop or SubagentStop
	At     int64  `json:"at"`     // that event's write, Redis TIME, Unix ms
	PID    int    `json:"pid"`    // the agent's proved process (the parent's, for a SubagentStop)
	// Mono is the hook's CLOCK_MONOTONIC reading, ms (holder-drain-auto §3.1
	// B); 0: not read.
	Mono int64 `json:"mono,omitempty"`
	// Session is the session the hook's event names (its session_id), ""
	// when it named none that is one (ValidSessionID).
	Session string   `json:"session,omitempty"`
	Tasks   []BgTask `json:"tasks"`
	Crons   []BgCron `json:"crons"`
}

// BgTask is one task in flight, its labels sanitised by the hook.
type BgTask struct {
	IDHash    string `json:"id_hash"`
	Type      string `json:"type"`
	AgentType string `json:"agent_type,omitempty"` // a subagent's, [A-Za-z0-9_-]{1,32}
	Program   string `json:"program,omitempty"`    // argv[0]'s basename (BgProgram), "" when none
	Status    string `json:"status"`
	FirstSeen int64  `json:"first_seen"` // Redis TIME, Unix ms: when agentbus first saw it
	// Proc (additive, dispatch-bg-tasks): the task runs as a process of the
	// client, a monitor no MCP server serves; a shell is one without it
	// (RunsProcess).
	Proc bool `json:"proc,omitempty"`
}

// RunsProcess is whether the task runs as a process of the client, so the
// process tree can disprove it (dispatch-bg-tasks): a shell, or a task its
// hook marked (Proc). A record written before the mark knows only its shells.
func (t BgTask) RunsProcess() bool { return t.Proc || t.Type == "shell" }

// BgCron is one scheduled wakeup: never counted as running work.
type BgCron struct {
	IDHash    string `json:"id_hash"`
	Schedule  string `json:"schedule"`
	Recurring bool   `json:"recurring"`
}

// BgIDHash is a task's or a cron's id as stored: a digest, never the id.
func BgIDHash(id string) string {
	sum := sha256.Sum256([]byte(id))
	return hex.EncodeToString(sum[:8])
}

var (
	bgHashRE  = regexp.MustCompile(`^[0-9a-f]{16}$`)
	bgLabelRE = regexp.MustCompile(`^[a-z][a-z ]{0,31}$`)       // Claude's types and statuses: "shell", "cloud session", "running"
	bgAgentRE = regexp.MustCompile(`^[A-Za-z0-9_-]{1,32}$`)     // a sub-agent's name
	bgCronRE  = regexp.MustCompile(`^(\S+ ){4}\S+$`)            // the five-field shape
	bgCronOK  = regexp.MustCompile(`^[0-9*/,\- A-Za-z]{1,64}$`) // and only cron's characters
)

var (
	bgProgRE = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9._+-]{0,31}$`) // a program's basename
	bgEnvRE  = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*=`)            // a leading NAME=value
)

// BgProgram is a command's program as stored: the basename of its first word
// after any leading NAME=value assignments (skipped unread: a value can be a
// secret), or "" when that word is not a plain name of up to 32 characters
// (quoted, a subshell, an expansion). Never an argument.
func BgProgram(command string) string {
	for _, w := range strings.Fields(command) {
		if bgEnvRE.MatchString(w) {
			continue
		}
		if i := strings.LastIndexByte(w, '/'); i >= 0 {
			w = w[i+1:]
		}
		if bgProgRE.MatchString(w) {
			return w
		}
		return ""
	}
	return ""
}

// BgTaskTypes are Claude Code's task types (its hook reference, 2026-11-18);
// any other is stored as "other" (Claude falls back to its raw discriminant).
var BgTaskTypes = map[string]bool{"shell": true, "subagent": true, "monitor": true, "workflow": true,
	"teammate": true, "cloud session": true, "MCP task": true, "other": true}

// BgTaskStatuses are the statuses the recorded payloads showed
// (cmd/agentbus/testdata/hooks, 2026-11-20); any other is stored as "other".
var BgTaskStatuses = map[string]bool{"running": true, "other": true}

// BgLabel is a type or a status as stored: known, else "other".
func BgLabel(known map[string]bool, v string) string {
	if known[v] {
		return v
	}
	return "other"
}

// BgAgentType is a sub-agent's name as stored: its name when it is one, else
// "" (the row then reads "subagent" only: a name the person wrote can be
// anything).
func BgAgentType(v string) string {
	if bgAgentRE.MatchString(v) {
		return v
	}
	return ""
}

// BgSchedule reports whether s has a cron expression's shape and characters.
func BgSchedule(s string) bool {
	s = strings.TrimSpace(s)
	return bgCronRE.MatchString(s) && bgCronOK.MatchString(s)
}

// validBgRecord refuses what the hook must have cleaned: the writer is the
// last line before Redis.
func validBgRecord(tasks []BgTask, crons []BgCron) error {
	for _, t := range tasks {
		if !bgHashRE.MatchString(t.IDHash) || !BgTaskTypes[t.Type] || !BgTaskStatuses[t.Status] ||
			(t.AgentType != "" && !bgAgentRE.MatchString(t.AgentType)) || (t.Program != "" && !bgProgRE.MatchString(t.Program)) {
			return fmt.Errorf("background task not sanitised: %+v", t)
		}
	}
	for _, c := range crons {
		if !bgHashRE.MatchString(c.IDHash) || !bgCronRE.MatchString(c.Schedule) || !bgCronOK.MatchString(c.Schedule) {
			return fmt.Errorf("scheduled wakeup not sanitised: %+v", c)
		}
	}
	return nil
}

// validProc refuses a process not named: a pid and its start, both set.
func validProc(agent string, p ProcID) error {
	if !ValidName(agent) || p.PID <= 0 || p.Start == 0 {
		return fmt.Errorf("invalid background record: agent %q, process %d-%d", agent, p.PID, p.Start)
	}
	return nil
}

// validBgHeader refuses an event, a mono or a session the hook must have
// cleaned.
func validBgHeader(rec BgTasks) error {
	switch {
	case rec.Event != "Stop" && rec.Event != "SubagentStop":
		return fmt.Errorf("invalid background record: event %q", rec.Event)
	case rec.Mono < 0:
		return fmt.Errorf("invalid background record: mono %d", rec.Mono)
	case rec.Session != "" && !ValidSessionID(rec.Session):
		return fmt.Errorf("invalid background record: session not a session id")
	}
	return nil
}

// WriteBgTasks records what rec's event reported for agent's process p: its
// Event, Mono, Session, Tasks and Crons (Source, At and PID are the
// writer's). One script: the event's Redis TIME is its at; a task seen before
// (by id hash) keeps its first_seen, a new one takes at; an empty list is a
// reading too (none in flight). A local agent's key has no TTL.
func (b *Bus) WriteBgTasks(ctx context.Context, agent string, p ProcID, rec BgTasks) error {
	if err := validProc(agent, p); err != nil {
		return err
	}
	if err := validBgHeader(rec); err != nil {
		return err
	}
	if err := validBgRecord(rec.Tasks, rec.Crons); err != nil {
		return err
	}
	if rec.Tasks == nil {
		rec.Tasks = []BgTask{}
	}
	if rec.Crons == nil {
		rec.Crons = []BgCron{}
	}
	rec.Source, rec.At, rec.PID = "hooks", 0, p.PID
	if relayed, err := b.relayedFor(agent); relayed || err != nil {
		if err != nil {
			return err
		}
		raw, err := json.Marshal(rec)
		if err != nil {
			return err
		}
		return b.viaRelay(ctx, "bgtasks", map[string]string{"record": string(raw), "start": strconv.FormatUint(p.Start, 10)})
	}
	in, err := json.Marshal(rec)
	if err != nil {
		return err
	}
	return bgTasksWrite.Run(ctx, b.r, []string{BgTasksKey(b.project, agent, p)}, string(in)).Err()
}

var bgTasksWrite = redis.NewScript(`
local t = redis.call('TIME')
local now = tonumber(t[1]) * 1000 + math.floor(tonumber(t[2]) / 1000)
local rec = cjson.decode(ARGV[1])
local seen = {}
local old = redis.call('GET', KEYS[1])
if old then
  local ok, o = pcall(cjson.decode, old)
  if ok and type(o) == 'table' and o.pid == rec.pid and type(o.tasks) == 'table' then
    for _, x in ipairs(o.tasks) do seen[x.id_hash] = x.first_seen end
  end
end
for _, x in ipairs(rec.tasks) do x.first_seen = seen[x.id_hash] or now end
rec.at = now
local out = cjson.encode(rec)
out = string.gsub(out, '"tasks":{}', '"tasks":[]')
out = string.gsub(out, '"crons":{}', '"crons":[]')
redis.call('SET', KEYS[1], out)
return 1`)

// DropBgTasks forgets agent's process p's record (its SessionStart: nothing
// in flight yet in a new session, and no proof until its next Stop).
func (b *Bus) DropBgTasks(ctx context.Context, agent string, p ProcID) error {
	if err := validProc(agent, p); err != nil {
		return err
	}
	if relayed, err := b.relayedFor(agent); relayed || err != nil {
		if err != nil {
			return err
		}
		return b.viaRelay(ctx, "bgtasks", map[string]string{"drop": "yes", "pid": strconv.Itoa(p.PID), "start": strconv.FormatUint(p.Start, 10)})
	}
	return b.r.Del(ctx, BgTasksKey(b.project, agent, p)).Err()
}

// bgRead decodes a record of process p as read at now: ok is false when it
// does not decode, names another pid, or lists running work and was written
// more than BgTasksStale ago.
func bgRead(raw string, p ProcID, now time.Time) (BgTasks, bool) {
	var r BgTasks
	if json.Unmarshal([]byte(raw), &r) != nil {
		return BgTasks{}, false
	}
	return r, bgLive(r, p, now)
}

// bgLive is whether a decoded record is read: its pid is p's, and it lists
// no running work or was written within BgTasksStale.
func bgLive(r BgTasks, p ProcID, now time.Time) bool {
	return r.PID == p.PID && (len(r.Tasks) == 0 || now.Sub(time.UnixMilli(r.At)) <= BgTasksStale)
}

// BgTasks reads agent's process p's record; ok is false when there is none
// (never reported, dropped, its process ended) or when it is not read (it
// lists running work and is older than BgTasksStale). A record that does not
// decode is an error.
func (b *Bus) BgTasks(ctx context.Context, agent string, p ProcID) (BgTasks, bool, error) {
	if err := validProc(agent, p); err != nil {
		return BgTasks{}, false, err
	}
	pipe := b.r.Pipeline()
	get := pipe.Get(ctx, BgTasksKey(b.project, agent, p))
	clock := pipe.Time(ctx)
	if _, err := pipe.Exec(ctx); err != nil && !errors.Is(err, redis.Nil) {
		return BgTasks{}, false, err
	}
	raw, err := get.Result()
	if errors.Is(err, redis.Nil) {
		return BgTasks{}, false, nil
	}
	if err != nil {
		return BgTasks{}, false, err
	}
	now, err := clock.Result()
	if err != nil {
		return BgTasks{}, false, err
	}
	var r BgTasks
	if err := json.Unmarshal([]byte(raw), &r); err != nil {
		return BgTasks{}, false, fmt.Errorf("background record of %s: %w", agent, err)
	}
	if !bgLive(r, p, now) {
		return BgTasks{}, false, nil
	}
	return r, true, nil
}

// BgTasksOf reads each agent's record of its process in one round trip, for
// busmon's poll: an agent without one (or with one that does not decode, or
// is not read by the hour rule), an invalid name or a process not named is
// left out.
func (b *Bus) BgTasksOf(ctx context.Context, procs map[string]ProcID) (map[string]BgTasks, error) {
	pipe := b.r.Pipeline()
	cmds := map[string]*redis.StringCmd{}
	for a, p := range procs {
		if validProc(a, p) == nil {
			cmds[a] = pipe.Get(ctx, BgTasksKey(b.project, a, p))
		}
	}
	out := map[string]BgTasks{}
	if len(cmds) == 0 {
		return out, nil
	}
	clock := pipe.Time(ctx)
	if _, err := pipe.Exec(ctx); err != nil && !errors.Is(err, redis.Nil) {
		return nil, err
	}
	now, err := clock.Result()
	if err != nil {
		return nil, err
	}
	for a, c := range cmds {
		raw, err := c.Result()
		if err != nil {
			continue
		}
		if r, ok := bgRead(raw, procs[a], now); ok {
			out[a] = r
		}
	}
	return out, nil
}

// BgTasksKeys lists every key under {p}:bgtasks: (SCAN, the project a
// ValidName so the pattern holds no glob of its own), for the dispatcher's
// pass.
func (b *Bus) BgTasksKeys(ctx context.Context) ([]string, error) {
	if !ValidName(b.project) {
		return nil, fmt.Errorf("invalid project %q", b.project)
	}
	var out []string
	iter := b.r.Scan(ctx, 0, bgTasksPrefix(b.project)+"*", 200).Iterator()
	for iter.Next(ctx) {
		out = append(out, iter.Val())
	}
	return out, iter.Err()
}

// FencedDropBgTasks deletes key, one of BgTasksKeys, fenced by the dispatch
// lease (ErrNotHolder when token does not hold it). judged says the pass
// judged it by a local process (its process ended): the script then keeps a
// key with a TTL, a relayed agent's (BgTasksRelayTTL), whose pid is
// another host's. A key that does not parse is deleted whatever its TTL.
// dropped is whether it was deleted.
func (b *Bus) FencedDropBgTasks(ctx context.Context, token, key string, judged bool) (bool, error) {
	if !strings.HasPrefix(key, bgTasksPrefix(b.project)) || !ValidName(b.project) {
		return false, fmt.Errorf("not a background record of %s: %q", b.project, key)
	}
	mode := "any"
	if judged {
		mode = "local"
	}
	res, err := fencedDropBgTasks.Run(ctx, b.r, []string{DispatchKey(b.project), key}, token, mode).Text()
	if err != nil {
		return false, err
	}
	switch res {
	case "not-holder":
		return false, ErrNotHolder
	case "dropped":
		return true, nil
	}
	return false, nil
}

var fencedDropBgTasks = redis.NewScript(`
if redis.call('GET', KEYS[1]) ~= ARGV[1] then return 'not-holder' end
if ARGV[2] == 'local' and redis.call('PTTL', KEYS[2]) > 0 then return 'kept' end
if redis.call('DEL', KEYS[2]) == 1 then return 'dropped' end
return 'gone'`)
