package bus

import (
	"context"
	"encoding/json"
	"time"

	"github.com/netbja/agent-bus-monitor/config"
	"github.com/redis/go-redis/v9"
)

// Context fill (context-alert, ca1): each agent's context fill as its
// client gave it (Claude Code's statusLine used_percentage, recorded locally
// by agentbus statusline), published by the dispatcher. An agent with no
// reading is absent: unknown, never 0.

// ContextKey is the {p}:context hash: agent → ContextFill JSON. Replaced
// whole by the dispatcher and expiring ContextTTL after its last write, like
// {p}:observed; not in projectKinds.
func ContextKey(project string) string { return project + ":context" }

// ContextTTL bounds how long a published fill outlives its dispatcher.
const ContextTTL int64 = 120000 // ms

// ContextAlertDefault is the fill, in percent, at which an agent is told to
// hand off (context-alert ca2), unless AGENT_BUS_CONTEXT_ALERT says otherwise.
const ContextAlertDefault = 80.0

// ContextMaxAge is the oldest reading that counts: older, the fill is aged
// and reads unknown (no alert, no display, no health verdict).
const ContextMaxAge = 30 * time.Minute

// ContextAlert is dispatch.context_alert for the process whose environment is
// getenv: AGENT_BUS_CONTEXT_ALERT (a percent in 0-100, 0 = off; empty or
// invalid is skipped), else its config.toml, else ContextAlertDefault.
func ContextAlert(getenv func(string) string) float64 {
	return config.Machine(getenv).Float("dispatch.context_alert")
}

// ContextUrgent is dispatch.context_urgent for the process whose
// environment is getenv: AGENT_BUS_CONTEXT_URGENT, else its config.toml,
// else 90 (busmon's context ramp turns red there).
func ContextUrgent(getenv func(string) string) float64 {
	return config.Machine(getenv).Float("dispatch.context_urgent")
}

// Known: the fill names its session and was at most ContextMaxAge old when
// it was published.
func (f ContextFill) Known() bool {
	return f.Session != "" && f.At-f.ObservedAt <= ContextMaxAge.Milliseconds()
}

// AlertAt is the threshold the fill is judged against: the published one,
// else fallback (a dispatcher that did not publish it).
func (f ContextFill) AlertAt(fallback float64) float64 {
	if f.Alert != nil {
		return *f.Alert
	}
	return fallback
}

// ContextFill is one agent's last context fill.
type ContextFill struct {
	Pct        float64 `json:"pct"`         // 0-100, as the client computed it
	ObservedAt int64   `json:"observed_at"` // Unix ms, when the client's status line gave it
	Session    string  `json:"session"`     // the session it belongs to (a new session is a new episode)
	At         int64   `json:"at"`          // Unix ms, Redis TIME of the publication
	// Alert is the dispatcher's alert threshold for this fill (0 = off), so
	// a reader shows the dispatcher's and not its own; nil from a dispatcher
	// before it was published.
	Alert *float64 `json:"alert,omitempty"`
}

// contextReplace: 0 not the holder, else 1; the hash becomes exactly the
// given agent/fill pairs (none = deleted) and expires after ARGV[2] ms.
var contextReplace = redis.NewScript(`
if redis.call('GET', KEYS[1]) ~= ARGV[1] then return 0 end
redis.call('DEL', KEYS[2])
if #ARGV > 2 then
  redis.call('HSET', KEYS[2], unpack(ARGV, 3))
  redis.call('PEXPIRE', KEYS[2], ARGV[2])
end
return 1`)

// FencedPutContext replaces {p}:context while token holds the dispatch lease.
func (b *Bus) FencedPutContext(ctx context.Context, token string, fills map[string]ContextFill) error {
	argv := []interface{}{token, ContextTTL}
	for a, f := range fills {
		if !ValidName(a) {
			continue
		}
		v, err := json.Marshal(f)
		if err != nil {
			return err
		}
		argv = append(argv, a, string(v))
	}
	n, err := contextReplace.Run(ctx, b.r, []string{DispatchKey(b.project), ContextKey(b.project)}, argv...).Int()
	if err != nil {
		return err
	}
	if n != 1 {
		return ErrNotHolder
	}
	return nil
}

// Context reads {p}:context; a malformed entry is skipped.
func (b *Bus) Context(ctx context.Context) (map[string]ContextFill, error) {
	raw, err := b.r.HGetAll(ctx, ContextKey(b.project)).Result()
	if err != nil {
		return nil, err
	}
	out := make(map[string]ContextFill, len(raw))
	for a, v := range raw {
		var f ContextFill
		if json.Unmarshal([]byte(v), &f) == nil {
			out[a] = f
		}
	}
	return out, nil
}

// The {p}:quota fields of an agent's context episode (context-alert,
// context-escalation §3); each holds the episode's session. ContextMark is
// the alert (with <mark>:at, its time), ContextNoticeMark master's wake=no
// notice, ContextEscalateMark master's waking directive at the escalation,
// ContextPersonMark the person's notice.
func ContextMark(agent string) string         { return "context:" + agent }
func ContextNoticeMark(agent string) string   { return "context-notice:" + agent }
func ContextEscalateMark(agent string) string { return "context-escalate:" + agent }
func ContextPersonMark(agent string) string   { return "context-person:" + agent }

// ContextCompactedMark is the compaction notice's mark (§3.5), its episode
// <session>|<alert at>: not an episode mark, never deleted with them.
func ContextCompactedMark(agent string) string { return "context-compacted:" + agent }

// BgSkipMark is the {p}:quota field of an agent's background-skip episode for
// one dispatcher action (auto-clear, pop-retire): "<start ms>:<pid>", the
// pass's Redis TIME when the skips began and the agent's process.
// BgSkipNoticeMark is the episode's once mark: its value is the start mark's
// (background-work-visible §4a). The episode's end deletes both.
func BgSkipMark(agent, action string) string       { return "bgskip:" + agent + ":" + action }
func BgSkipNoticeMark(agent, action string) string { return "bgskip-notice:" + agent + ":" + action }

// MemoryMark is the {p}:quota field of an agent's memory episode as step 3e
// wrote it (the agent's pid): no longer written since memory-alert-noise,
// whose dispatcher removes those it finds.
func MemoryMark(agent string) string { return "memory:" + agent }

// MemoryUnitMark and MemoryWakeMark are the {p}:quota fields of a holder
// unit's memory episodes (memory-alert-noise), by its build key: the quiet
// notice at limits.warn_at and the wake near the cap. Each holds the
// episode's start, Redis TIME in ms, then "ended|<ms>" once it ends, so the
// cooldown survives a dispatcher restart. MemoryMark's agent episodes are
// no longer written.
func MemoryUnitMark(key string) string { return "memory-unit:" + key }

func MemoryWakeMark(key string) string { return "memory-wake:" + key }

// The auto-compact's marks (auto-compact): CompactSinceMark holds
// "<session>|<ms>", the Redis time the fill was first seen at the urgent
// threshold in that session (deleted when a fresh reading falls below it);
// CompactMark the session /compact was reserved for, typed at most once.
// CompactTypedMark "<session>|<ms>|<pct>|<min>", a /compact typed and its
// notice not yet delivered; CompactNoticeMark "<session>|<ms>", the notice
// delivered (master's wake=no notice). Neither ends with the episode: a
// notice refused while master is swapped is delivered on a later pass, even
// once the fill has fallen (reviewer-codex).
func CompactSinceMark(agent string) string  { return "compact-since:" + agent }
func CompactMark(agent string) string       { return "compact:" + agent }
func CompactTypedMark(agent string) string  { return "compact-typed:" + agent }
func CompactNoticeMark(agent string) string { return "compact-notice:" + agent }

// ContextEpisodeMarks are the fields an episode's end deletes (§3.3), the
// auto-compact's with them: the next rise may compact again.
func ContextEpisodeMarks(agent string) []string {
	return []string{ContextMark(agent), ContextMark(agent) + MarkAtSuffix, ContextNoticeMark(agent),
		ContextEscalateMark(agent), ContextPersonMark(agent),
		CompactSinceMark(agent), CompactMark(agent)}
}

// ContextEscalated: agent's escalation was sent in session's episode.
func ContextEscalated(marks map[string]string, agent, session string) bool {
	return session != "" && marks[ContextPersonMark(agent)] == session
}
