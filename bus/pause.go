package bus

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"time"

	"github.com/redis/go-redis/v9"
)

// A project pause (v0.12.5): nobody is woken until a deadline, then the
// dispatcher sends one resume directive. It exists for quota windows: agents
// stop, and the resume is a fact on the bus that busmon can show, instead of
// a sleep inside one agent's session.

// PauseKey is the {p}:pause string (a JSON PauseRecord); absent = not paused.
func PauseKey(project string) string { return project + ":pause" }

// PauseRecord is a pause: until (Unix ms, from Redis TIME), why, who set it,
// and who receives the resume directive.
type PauseRecord struct {
	Until  int64  `json:"until"`
	Reason string `json:"reason,omitempty"`
	By     string `json:"by"`
	Notify string `json:"notify"`
	At     int64  `json:"at"`
	// A suspend's fields (suspend.go): additive, so an older reader still
	// decodes the record as a pause.
	Kind     string          `json:"kind,omitempty"`     // "" = a timed pause; PauseKindSuspend
	Services map[string]bool `json:"services,omitempty"` // service kind -> was active before the suspend
	Prev     *PauseRecord    `json:"prev,omitempty"`     // the timed pause the suspend replaced
	Host     string          `json:"host,omitempty"`     // the suspend's host
	Boot     string          `json:"boot,omitempty"`     // that host's boot when it suspended
}

// UntilTime is the deadline as a time.
func (p PauseRecord) UntilTime() time.Time { return time.UnixMilli(p.Until) }

// setPause writes a timed pause unless the project is suspended (0).
var setPause = redis.NewScript(`
local v = redis.call('GET', KEYS[1])
if v then
  local ok, p = pcall(cjson.decode, v)
  if ok and type(p) == 'table' and p['kind'] == 'suspend' then return 0 end
end
redis.call('SET', KEYS[1], ARGV[1])
return 1`)

// SetPause pauses the project until the deadline. A later call replaces it,
// but never a suspend (ErrSuspended).
func (b *Bus) SetPause(ctx context.Context, by, notify, reason string, until time.Time) (PauseRecord, error) {
	if !ValidName(by) || !ValidName(notify) {
		return PauseRecord{}, fmt.Errorf("invalid name %q or %q", by, notify)
	}
	if err := ValidateText(reason, CmdMaxRunes); err != nil {
		return PauseRecord{}, err
	}
	now, err := b.ServerTime(ctx)
	if err != nil {
		return PauseRecord{}, err
	}
	if !until.After(now) {
		return PauseRecord{}, fmt.Errorf("the pause must end in the future (server time %s)", now.Format(time.RFC3339))
	}
	p := PauseRecord{Until: until.UnixMilli(), Reason: reason, By: by, Notify: notify, At: now.UnixMilli()}
	v, _ := json.Marshal(p)
	n, err := setPause.Run(ctx, b.r, []string{PauseKey(b.project)}, v).Int()
	if err != nil {
		return PauseRecord{}, err
	}
	if n == 0 { // the audit line (audit step 2): refused, fixed parts only
		b.AuditAfter(ctx, AuditEntry{Action: "pause", Actor: by, Target: b.project, Outcome: AuditRefused, Detail: "the project is suspended"})
		return PauseRecord{}, ErrSuspended
	}
	b.AuditAfter(ctx, AuditEntry{Action: "pause", Actor: by, Target: b.project, Outcome: AuditOK, Detail: "until " + until.UTC().Format(time.RFC3339)})
	return p, nil
}

// Pause reads the project's pause; nil when it is not paused.
func (b *Bus) Pause(ctx context.Context) (*PauseRecord, error) {
	v, err := b.r.Get(ctx, PauseKey(b.project)).Result()
	if err == redis.Nil {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var p PauseRecord
	if err := json.Unmarshal([]byte(v), &p); err != nil {
		return nil, fmt.Errorf("%s: %w", PauseKey(b.project), err)
	}
	return &p, nil
}

// resumePause deletes a timed pause and returns it: {0} none, {2} a suspend
// (left as it is), {1, record} deleted.
var resumePause = redis.NewScript(`
local v = redis.call('GET', KEYS[1])
if not v then return {0} end
local ok, p = pcall(cjson.decode, v)
if ok and type(p) == 'table' and p['kind'] == 'suspend' then return {2} end
redis.call('DEL', KEYS[1])
return {1, v}`)

// PauseRaw is the pause record as stored, "" when there is none: what a
// compare-and-swap (Unsuspend, SuspendCancel) is given.
func (b *Bus) PauseRaw(ctx context.Context) (string, error) {
	v, err := b.r.Get(ctx, PauseKey(b.project)).Result()
	if err == redis.Nil {
		return "", nil
	}
	return v, err
}

// Resume ends a pause now: it deletes the record and sends its notify target
// the resume directive, from by. It reports false when nothing was paused, and
// ErrSuspended for a suspend, which only the full resume ends (Unsuspend).
func (b *Bus) Resume(ctx context.Context, by, message string) (bool, error) {
	if !ValidName(by) {
		return false, fmt.Errorf("invalid sender %q", by)
	}
	res, err := resumePause.Run(ctx, b.r, []string{PauseKey(b.project)}).Slice()
	if err != nil {
		return false, err
	}
	switch code, _ := res[0].(int64); code {
	case 0:
		return false, nil
	case 2:
		b.AuditAfter(ctx, AuditEntry{Action: "resume", Actor: by, Target: b.project, Outcome: AuditRefused, Detail: "the project is suspended"})
		return false, ErrSuspended
	}
	b.AuditAfter(ctx, AuditEntry{Action: "resume", Actor: by, Target: b.project, Outcome: AuditOK, Detail: "the pause lifted"})
	v, _ := res[1].(string)
	var p PauseRecord
	_ = json.Unmarshal([]byte(v), &p)
	if !ValidName(p.Notify) {
		return true, nil
	}
	_, err = b.cmd(Composed(ctx), by, p.Notify, CmdDirective, "", resumeText(p, message), nil) // composed: the resume notice
	return true, err
}

func resumeText(p PauseRecord, message string) string {
	s := "Project resumed: the pause"
	if p.Reason != "" {
		s += " (" + p.Reason + ")"
	}
	s += " is over. Resume the team's work."
	if message != "" {
		s += " " + message
	}
	return s
}

// fencedResume: -1 not the dispatch holder; 0 nothing to do (no pause, a
// different pause, or not yet due); else the resume entry id. One script, so a
// pause replaced while the dispatcher looked is never ended by it.
var fencedResume = redis.NewScript(`
if redis.call('GET', KEYS[1]) ~= ARGV[1] then return -1 end
local v = redis.call('GET', KEYS[2])
if not v or v ~= ARGV[2] then return 0 end
local t = redis.call('TIME')
local now = tonumber(t[1]) * 1000 + math.floor(tonumber(t[2]) / 1000)
if now < tonumber(ARGV[3]) then return 0 end
redis.call('DEL', KEYS[2])
return redis.call('XADD', KEYS[3], 'MAXLEN', '~', ARGV[4], '*', unpack(ARGV, 5))`)

// FencedResume ends a due pause from the dispatcher (holding token): it
// deletes the record and sends the resume directive in one script. "" = not
// due or not this pause; ErrNotHolder when the lease is lost.
func (b *Bus) FencedResume(ctx context.Context, token, from string) (string, error) {
	raw, err := b.r.Get(ctx, PauseKey(b.project)).Result()
	if err == redis.Nil {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	var p PauseRecord
	if err := json.Unmarshal([]byte(raw), &p); err != nil || !ValidName(p.Notify) {
		return "", fmt.Errorf("%s: unreadable pause record", PauseKey(b.project))
	}
	if p.Suspended() {
		// Never ended by the dispatcher, however due: the script below compares
		// the record byte for byte, so a suspend written after this read is
		// left alone too.
		return "", nil
	}
	res, err := fencedResume.Run(ctx, b.r,
		[]string{DispatchKey(b.project), PauseKey(b.project), StreamKey(b.project, "cmd")},
		token, raw, strconv.FormatInt(p.Until, 10), streamMaxLen,
		"from", from, "target", p.Notify, "type", CmdDirective, "ref", "", "command", resumeText(p, ""), "text_complete", "yes").Result()
	if err != nil {
		return "", err
	}
	switch v := res.(type) {
	case int64:
		if v == -1 {
			return "", ErrNotHolder
		}
		return "", nil
	case string:
		return v, nil
	}
	return "", fmt.Errorf("fencedResume: unexpected %T", res)
}
