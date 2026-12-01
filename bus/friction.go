package bus

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/redis/go-redis/v9"
)

// Friction kinds (self-improving loop spec §3.1): the facts the bus already
// holds that say a task went badly. Counted, never guessed.
const (
	FrictionReject = "reject" // a reject verdict on the owner's work
	FrictionCI     = "ci"     // a CI hand-off to the owner
	FrictionStall  = "stall"  // a blocked or wake-not-landed event, or an escalation naming the owner
	FrictionPerson = "person" // the person asked for a retro (agentbus retro request)
)

var frictionOrder = []string{FrictionReject, FrictionCI, FrictionStall, FrictionPerson}

// The streams a signal is read from: ids are unique only within a stream.
const (
	SignalVerdicts = "verdicts"
	SignalCmd      = "cmd"
	SignalEvents   = "events"
)

// FrictionSignal is one signal: its kind, the id that holds it and that id's
// stream ("" for the person's signal).
type FrictionSignal struct {
	Kind   string `json:"kind"`
	ID     string `json:"id"`
	Stream string `json:"stream,omitempty"`
}

func (s FrictionSignal) String() string {
	if s.Stream == "" {
		return s.Kind + " " + s.ID
	}
	return s.Kind + " " + s.ID + " (" + s.Stream + ")"
}

// TaskFriction is task's friction: the signals of its owner (the request's
// target) inside the request's life, from its accept to its done (to now
// while it is open), oldest first. A reject counts only on the task's own
// verdict subject, the task name or pr-<task>: a long-open window holds the
// owner's rejects on its other work too (retro-friction-subject). A request never accepted has none. Only
// what the capped streams still hold is read.
func (b *Bus) TaskFriction(ctx context.Context, task string) ([]FrictionSignal, error) {
	raw, err := b.r.HGet(ctx, BoardKey(b.project), task).Result()
	if errors.Is(err, redis.Nil) {
		return nil, fmt.Errorf("friction: unknown task %q", task)
	}
	if err != nil {
		return nil, err
	}
	var e BoardEntry
	if err := json.Unmarshal([]byte(raw), &e); err != nil {
		return nil, fmt.Errorf("friction: task %q: %w", task, err)
	}
	r := e.Request
	if r == nil || r.AcceptedAt == 0 {
		return nil, nil
	}
	end := r.RespondedAt
	if end == 0 {
		now, err := b.r.Time(ctx).Result()
		if err != nil {
			return nil, err
		}
		end = now.UnixMilli()
	}
	owner := r.Target
	from, to := strconv.FormatInt(r.AcceptedAt, 10), strconv.FormatInt(end, 10)

	var out []FrictionSignal
	verdicts, err := b.r.XRange(ctx, VerdictsKey(b.project), from, to).Result()
	if err != nil {
		return nil, err
	}
	for _, m := range verdicts {
		v := toStringMap(m.Values)
		if v["decision"] == "reject" && v["author"] == owner && (v["subject"] == task || v["subject"] == "pr-"+task) {
			out = append(out, FrictionSignal{FrictionReject, m.ID, SignalVerdicts})
		}
	}
	cmds, err := b.r.XRange(ctx, StreamKey(b.project, "cmd"), from, to).Result()
	if err != nil {
		return nil, err
	}
	for _, m := range cmds {
		v := toStringMap(m.Values)
		switch {
		case isCIHandoff(v) && v["target"] == owner:
			out = append(out, FrictionSignal{FrictionCI, m.ID, SignalCmd})
		case v["type"] == CmdEscalation && v["agent"] == owner:
			out = append(out, FrictionSignal{FrictionStall, m.ID, SignalCmd})
		}
	}
	events, err := b.r.XRange(ctx, EventsKey(b.project), from, to).Result()
	if err != nil {
		return nil, err
	}
	for _, m := range events {
		v := toStringMap(m.Values)
		if (v["kind"] == EventBlocked || v["kind"] == EventWakeNotLanded) && v["agent"] == owner {
			out = append(out, FrictionSignal{FrictionStall, m.ID, SignalEvents})
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return idLess(out[i].ID, out[j].ID) })
	return out, nil
}

// isCIHandoff: the CI loop's directive to a branch's owner (FencedCIStep):
// from dispatch, episode ci:…, and not master's wake=no copy.
func isCIHandoff(v map[string]string) bool {
	return v["from"] == dispatchFrom && v["type"] == CmdDirective && strings.HasPrefix(v["episode"], "ci:") && v["wake"] != "no"
}

const dispatchFrom = "dispatch"

// FrictionSummary counts signals per kind, in a fixed order: "2 reject, 1 ci".
func FrictionSummary(sigs []FrictionSignal) string {
	n := map[string]int{}
	for _, s := range sigs {
		n[s.Kind]++
	}
	var parts []string
	for _, k := range frictionOrder {
		if n[k] > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", n[k], k))
		}
	}
	return strings.Join(parts, ", ")
}

// RetroPrefix starts a retro's task name. A retro is known by its board
// entry's retro_of, never by this prefix: a real task may start with it.
const RetroPrefix = "retro-"

// RetroTaskName is retro-<task>. For a task too long for a valid name (32
// characters) it is retro-<the task's first 17 characters>-<8 hex of the
// task's sha256>, so two long tasks never share a retro.
func RetroTaskName(task string) string {
	name := RetroPrefix + task
	if len(name) <= 32 {
		return name
	}
	sum := sha256.Sum256([]byte(task))
	return RetroPrefix + task[:17] + "-" + hex.EncodeToString(sum[:4])
}

// retroNames are the names a retro of task may take, in order: its
// RetroTaskName, then, when another task holds that, the same with -2..-9
// (cut to stay a valid name).
func retroNames(task string) []string {
	base := RetroTaskName(task)
	out := []string{base}
	for i := 2; i <= 9; i++ {
		n := base
		if len(n) > 30 {
			n = n[:30]
		}
		out = append(out, n+"-"+strconv.Itoa(i))
	}
	return out
}

// Retro is what RetroDue found: the retro's task ("" when none is due), the
// signals, its owner (To), and whether this call sent its request (false
// when it existed).
type Retro struct {
	Task    string
	Signals []FrictionSignal
	To      string
	Sent    bool
}

// RetroDue runs after a task's done (§3.2): with no friction, or for a retro
// itself, nothing; otherwise one tracked request, from agentbus to the
// task's owner, listing the signals. A retro already there, open or closed
// (a repeated done), is not sent again.
func (b *Bus) RetroDue(ctx context.Context, task string) (Retro, error) {
	e, err := b.boardRequest(ctx, task)
	if err != nil || e.Request.RetroOf != "" {
		return Retro{}, err
	}
	sigs, err := b.TaskFriction(ctx, task)
	if err != nil || len(sigs) == 0 {
		return Retro{}, err
	}
	return b.sendRetro(ctx, task, e.Request.Target, sigs, false)
}

// RetroRequest is the person's retro of task (§3.3): its friction plus the
// person's own signal, sent to to (the owner, or master for an ended pop).
func (b *Bus) RetroRequest(ctx context.Context, task, to string) (Retro, error) {
	e, err := b.boardRequest(ctx, task)
	if err != nil {
		return Retro{}, err
	}
	if e.Request.RetroOf != "" {
		return Retro{}, fmt.Errorf("retro: %s is itself the retro of %s", task, e.Request.RetroOf)
	}
	sigs, err := b.TaskFriction(ctx, task)
	if err != nil {
		return Retro{}, err
	}
	sigs = append(sigs, FrictionSignal{Kind: FrictionPerson, ID: "-"})
	return b.sendRetro(ctx, task, to, sigs, true)
}

// boardRequest is task's board entry, which must be a tracked request.
func (b *Bus) boardRequest(ctx context.Context, task string) (BoardEntry, error) {
	var e BoardEntry
	raw, err := b.r.HGet(ctx, BoardKey(b.project), task).Result()
	if errors.Is(err, redis.Nil) {
		return e, fmt.Errorf("retro: unknown task %q", task)
	}
	if err != nil {
		return e, err
	}
	if err := json.Unmarshal([]byte(raw), &e); err != nil || e.Request == nil {
		return BoardEntry{}, fmt.Errorf("retro: task %q is not a tracked request", task)
	}
	return e, nil
}

// RetroOwner is the task's owner: the target of its tracked request.
func (b *Bus) RetroOwner(ctx context.Context, task string) (string, error) {
	e, err := b.boardRequest(ctx, task)
	if err != nil {
		return "", err
	}
	return e.Request.Target, nil
}

// FindRetro is the board name of task's open retro and its owner, "" when
// it has none: the entry not done whose request has retro_of = task (only
// sendRetro sets it).
func (b *Bus) FindRetro(ctx context.Context, task string) (name, owner string, err error) {
	all, err := b.r.HGetAll(ctx, BoardKey(b.project)).Result()
	if err != nil {
		return "", "", err
	}
	for n, raw := range all {
		var e BoardEntry
		if json.Unmarshal([]byte(raw), &e) == nil && e.Request != nil && e.Request.RetroOf == task && e.State != "done" {
			return n, e.Request.Target, nil
		}
	}
	return "", "", nil
}

// sendRetro sends task's retro unless one is there (the publish script
// checks, so concurrent sends make one): any retro, closed ones included,
// for done's automatic retro (a repeated done never sends a
// second); only an open one for the person's request (openOnly), which a
// closed retro never swallows.
func (b *Bus) sendRetro(ctx context.Context, task, to string, sigs []FrictionSignal, openOnly bool) (Retro, error) {
	var lines []string
	for _, s := range sigs {
		lines = append(lines, "- "+s.String())
	}
	body := fmt.Sprintf("retro due for %s (%s). Read its history with: agentbus retro evidence %s\n"+
		"Then file at most three proposals, or close it with: agentbus retro none %s \"<root cause>\"\nSignals:\n%s",
		task, FrictionSummary(sigs), task, task, strings.Join(lines, "\n"))
	for _, name := range retroNames(task) {
		_, err := b.requestBy(ctx, name, SystemSender, to, "", body, 0, false, task, openOnly)
		var ex retroExists
		if errors.As(err, &ex) { // checked in the write's own script: one retro, however many send
			return Retro{Task: ex.name, Signals: sigs, To: ex.owner}, nil
		}
		if errors.Is(err, ErrTaskExists) { // another task holds the name: take the next
			continue
		}
		if err != nil {
			return Retro{}, err
		}
		return Retro{Task: name, Signals: sigs, To: to, Sent: true}, nil
	}
	return Retro{}, fmt.Errorf("retro: no free name for the retro of %s (%s taken)", task, strings.Join(retroNames(task), ", "))
}

// SignalText is what a signal's entry says, for retro evidence: a reject's
// review message, a CI hand-off's or an escalation's text, an event's kind
// and detail, read from the signal's own stream only (ids repeat across
// streams). "" for the person's signal; an error when the entry is gone from
// its capped stream.
func (b *Bus) SignalText(ctx context.Context, s FrictionSignal) (string, error) {
	var keys []string
	switch s.Stream {
	case SignalVerdicts:
		keys = []string{VerdictsKey(b.project)}
	case SignalCmd:
		keys = []string{StreamKey(b.project, "cmd")}
	case SignalEvents:
		keys = []string{EventsKey(b.project)}
	default:
		return "", nil
	}
	for _, k := range keys {
		msgs, err := b.r.XRange(ctx, k, s.ID, s.ID).Result()
		if err != nil {
			return "", err
		}
		if len(msgs) == 0 {
			continue
		}
		v := toStringMap(msgs[0].Values)
		switch {
		case s.Kind == FrictionReject:
			msg := v["full"]
			if msg == "" {
				msg = v["message"]
			}
			return fmt.Sprintf("%s rejected %s's %s: %s", v["reviewer"], v["author"], v["subject"], msg), nil
		case v["kind"] != "":
			return strings.TrimSpace(v["kind"] + " " + v["detail"]), nil
		default:
			return v["command"], nil
		}
	}
	return "", fmt.Errorf("%s %s: no longer in its stream", s.Kind, s.ID)
}
