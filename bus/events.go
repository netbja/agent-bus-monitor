package bus

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/netbja/agent-bus-monitor/broker"
	"github.com/netbja/agent-bus-monitor/broker/redisbroker"
)

// {p}:events (herdr exit step 8, spec 2026-11-10-herdr-exit-design.md 6.5):
// the terminal-lifecycle facts the terminal host adds — a wake typed or
// refused, blocked and unblocked, a draft waiting, an action skipped for
// background work, attach and detach, relaunch, the holder's life. One stream
// per project, its time the entry id (Redis TIME). A timeline, never a source
// of truth: state stays in {p}:agents, {p}:observed and {p}:resume. Not an
// activity stream (a wake attempt must not date a project as active), and not
// part of busmon's ACTIVITY feed.

// EventsKey is the project's event stream.
func EventsKey(project string) string { return project + ":events" }

// The event kinds (spec 6.5); AppendEvent refuses any other.
const (
	EventWakeTyped       = "wake"
	EventWakeRefused     = "wake-refused"
	EventWakeNotLanded   = "wake-not-landed"
	EventBlocked         = "blocked"
	EventUnblocked       = "unblocked"
	EventDraftWaiting    = "draft-waiting"
	EventBackgroundSkip  = "background-skip"
	EventAttach          = "attach"
	EventDetach          = "detach"
	EventRelaunch        = "relaunch"
	EventHolderStarted   = "holder-started"
	EventHolderRestarted = "holder-restarted"
	EventHolderDraining  = "holder-draining"
	EventHolderDrained   = "holder-drained"
	EventHolderGC        = "holder-gc"
	EventHostOp          = "host-op" // a relayed host operation: accepted, then its outcome (§4.2)
	// EventRequestMerged: a review request's branch merged; the dispatcher
	// closed it or sent its step back (board-drift §3.3), no reply written.
	EventRequestMerged = "request-merged"
	// EventRequestOrphaned: a lost owner's open request no link closes; the
	// dispatcher blocked it (cleaning-up-agents §8.4), no cmd entry written.
	EventRequestOrphaned = "request-orphaned"
)

var eventKinds = map[string]bool{
	EventWakeTyped: true, EventWakeRefused: true, EventWakeNotLanded: true, EventBlocked: true, EventUnblocked: true,
	EventDraftWaiting: true, EventBackgroundSkip: true, EventAttach: true, EventDetach: true, EventRelaunch: true,
	EventHolderStarted: true, EventHolderRestarted: true, EventHolderDraining: true, EventHolderDrained: true, EventHolderGC: true, EventHostOp: true, EventRequestMerged: true, EventRequestOrphaned: true,
}

// eventsMaxLen caps the stream (XADD MAXLEN ~).
const eventsMaxLen = redisbroker.EventEntries

// eventDetailMax caps a detail, which may quote an agent's screen.
const eventDetailMax = 300

// termNamePattern is a terminal's name, as the holder will give it.
var termNamePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:-]{0,63}$`)

// TermEvent is one entry. Agent, Term and By may be empty (a holder's gc
// names no agent); At and ID are the entry's, set on reading.
type TermEvent struct {
	ID     string
	At     time.Time
	Kind   string
	Agent  string
	Term   string
	By     string
	Detail string
}

// eventDetail makes a detail one line of data: control and format
// characters dropped, line breaks as spaces, capped.
func eventDetail(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r == '\n' || r == '\r' || r == '\t':
			b.WriteRune(' ')
		case unicode.IsControl(r) || unicode.Is(unicode.Cf, r):
		default:
			b.WriteRune(r)
		}
	}
	out := strings.Join(strings.Fields(b.String()), " ")
	if rs := []rune(out); len(rs) > eventDetailMax {
		out = string(rs[:eventDetailMax-1]) + "…"
	}
	return out
}

// AppendEvent writes one event, unfenced: for a person's own process
// (attach, detach) and the commands a person runs (up, holder drain, service
// gc). The dispatcher's go through FencedAppendEvent.
func (b *Bus) AppendEvent(ctx context.Context, e TermEvent) (string, error) {
	if err := e.check(); err != nil {
		return "", err
	}
	e.Detail = eventDetail(e.Detail)
	return appended(b.k.Apply(ctx, broker.Change{Writes: []broker.Write{appendEvent(e)}}))
}

// FencedAppendEvent is AppendEvent written only while token holds the
// dispatch lease (herdr exit step 9): the dispatcher's events.
func (b *Bus) FencedAppendEvent(ctx context.Context, token string, e TermEvent) (string, error) {
	if err := e.check(); err != nil {
		return "", err
	}
	e.Detail = eventDetail(e.Detail)
	return b.fencedAppend(ctx, token, appendEvent(e))
}

// check is what an event must be to be written.
func (e TermEvent) check() error {
	switch {
	case !eventKinds[e.Kind]:
		return fmt.Errorf("event: unknown kind %q", e.Kind)
	case e.Agent != "" && !ValidName(e.Agent):
		return fmt.Errorf("event: invalid agent %q", e.Agent)
	case e.Term != "" && !termNamePattern.MatchString(e.Term):
		return fmt.Errorf("event: invalid terminal %q", e.Term)
	case e.By != "" && !ValidName(e.By):
		return fmt.Errorf("event: invalid author %q", e.By)
	}
	return nil
}

// RecentEvents are the last n events, newest first.
func (b *Bus) RecentEvents(ctx context.Context, n int64) ([]TermEvent, error) {
	if n <= 0 {
		return nil, errors.New("events: n must be positive")
	}
	es, err := b.newest(ctx, eventsKey, int(n))
	if err != nil {
		return nil, err
	}
	out := make([]TermEvent, 0, len(es))
	for _, e := range slices.Backward(es) {
		v := e.Fields
		ms, _ := splitID(e.ID)
		out = append(out, TermEvent{ID: e.ID, At: time.UnixMilli(ms), Kind: v["kind"], Agent: v["agent"], Term: v["term"], By: v["by"], Detail: v["detail"]})
	}
	return out, nil
}

// ResetKinds are the streams busmon --reset trims (XTRIM, groups kept):
// the activity streams and the event timeline. SurvivesReset is every other
// project kind, named on purpose: a reset trims history, it never forgets
// state (resume above all: how to resume each agent).
// TestEveryProjectKindIsResetOrSurvives fails on a project kind in neither.
var (
	ResetKinds    = []string{"status", "report", "notify", "cmd", "events"}
	SurvivesReset = []string{"agents", "usage", "budget", "verdicts", "pilot", "board", "dispatch", "conductor",
		"missionops", "services", "pause", "quota", "asks", "ideas", "retros", "resume", "audit", "project-id", "project-copy"}
)
