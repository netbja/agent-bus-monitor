package bus

import (
	"cmp"
	"context"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/netbja/agent-bus-monitor/broker"
)

// DormantAfter: an agent silent this long is dormant. busmon hides it (when
// not listening, not the pilot and owed nothing) and the stall guard leaves it
// out of the team: one value for both.
const DormantAfter = 24 * time.Hour

// DefaultHorizon is the age beyond which a cmd entry never triggers a wake on
// its own (spec section 3.1).
const DefaultHorizon = 24 * time.Hour

// ServerTime is Redis TIME. Anything compared across restarts uses it, never
// the local clock.
func (b *Bus) ServerTime(ctx context.Context) (time.Time, error) {
	h, err := b.k.Hello(ctx)
	return h.Time, err
}

// EnsureGroup creates the agent's consumer group on {p}:cmd at the horizon
// floor (<nowMs-horizonMs>-0), so a command sent before the agent first
// subscribed is still inside its group. An existing group is left untouched.
func (b *Bus) EnsureGroup(ctx context.Context, agent string, horizon time.Duration) error {
	return b.ensureGroup(ctx, "", agent, horizon)
}

func (b *Bus) ensureGroup(ctx context.Context, token, agent string, horizon time.Duration) error {
	if !ValidName(agent) {
		return fmt.Errorf("invalid agent %q", agent)
	}
	return b.openReader(ctx, token, cmdKey, agent, func(now time.Time, _ string) string { return horizonFloor(now, horizon) })
}

// horizonFloor is the id a horizon before now.
func horizonFloor(now time.Time, horizon time.Duration) string {
	return strconv.FormatInt(max(now.UnixMilli()-horizon.Milliseconds(), 0), 10) + "-0"
}

// openReader makes a reader of the journal k, and k with it, placed after what from
// says of the broker's time and the last id k gave ("0-0" for none). One there
// already stays where it is. With a token, only while it holds the dispatch lease.
func (b *Bus) openReader(ctx context.Context, token string, k broker.Key, reader string, from func(now time.Time, last string) string) error {
	reads := []broker.Read{broker.Reader(k, reader), broker.Tail(k)}
	if token != "" {
		reads = append(reads, broker.Value(dispatchKey))
	}
	got, err := b.k.Get(ctx, reads...)
	if err != nil {
		return err
	}
	if token != "" && !leaseIs(got.Found[2], token) {
		return ErrNotHolder
	}
	if got.Found[0].Cursor != "" {
		return nil
	}
	c := broker.Change{Writes: []broker.Write{broker.OpenReader(k, reader, from(got.Time, cmp.Or(got.Found[1].LastID, "0-0")))}}
	if token != "" {
		return b.fenced(ctx, token, c)
	}
	_, err = b.k.Apply(ctx, c)
	return err
}

// Armed reports whether a subscriber currently holds the agent's receiver lease.
func (b *Bus) Armed(ctx context.Context, agent string) (bool, error) {
	if !ValidName(agent) {
		return false, fmt.Errorf("invalid agent %q", agent)
	}
	got, err := b.k.Get(ctx, broker.Value(receiverKey(agent)))
	if err != nil {
		return false, err
	}
	return got.Found[0].Exists, nil
}

// GroupNames lists the consumer groups of {p}:cmd. A missing stream yields nil.
func (b *Bus) GroupNames(ctx context.Context) ([]string, error) {
	readers, err := b.cmdReaders(ctx)
	if err != nil || len(readers) == 0 {
		return nil, err
	}
	names := make([]string, len(readers))
	for i, r := range readers {
		names[i] = r.Name
	}
	return names, nil
}

// SystemTarget reports a name a cmd can be addressed to that no agent holds:
// people (an ask's answers), and agentbus and retro, the senders of the
// requests and asks agentbus makes itself (retros, friction signals, trust
// reminders, the updater's drain ask), which a reply to them names (escalate-agentbus-noise). rolecfg
// refuses them as roles; the dispatcher never wakes, groups or escalates them.
func SystemTarget(name string) bool {
	return name == PeopleTarget || ReservedSender(name)
}

// CmdTargets returns the distinct valid targets present in the retained
// {p}:cmd stream (capped near streamMaxLen, so a full XRANGE is cheap).
func (b *Bus) CmdTargets(ctx context.Context) ([]string, error) {
	targets, _, err := b.CmdTargetsAndHumanSenders(ctx)
	return targets, err
}

// CmdTargetsAndHumanSenders returns the distinct valid command targets and
// the sender names on retained human=yes commands. The dispatcher uses the
// latter to avoid treating a person's identity as a missing agent.
func (b *Bus) CmdTargetsAndHumanSenders(ctx context.Context) (targets, humanSenders []string, err error) {
	es, err := b.span(ctx, cmdKey)
	if err != nil {
		return nil, nil, err
	}
	seenTargets, seenHumans := map[string]bool{}, map[string]bool{}
	for _, e := range es {
		if t := e.Fields["target"]; !SystemTarget(t) && ValidName(t) {
			seenTargets[t] = true
		}
		if from := e.Fields["from"]; e.Fields["human"] == "yes" && ValidName(from) {
			seenHumans[from] = true
		}
	}
	if len(seenTargets) > 0 {
		targets = make([]string, 0, len(seenTargets))
		for name := range seenTargets {
			targets = append(targets, name)
		}
	}
	if len(seenHumans) > 0 {
		humanSenders = make([]string, 0, len(seenHumans))
		for name := range seenHumans {
			humanSenders = append(humanSenders, name)
		}
	}
	sort.Strings(targets)
	sort.Strings(humanSenders)
	return targets, humanSenders, nil
}

// Obligation is what an agent still owes the bus: commands addressed to it
// that are worth waking it for.
type Obligation struct {
	GroupExists   bool
	Pending       int64  // PEL entries that are wake-relevant
	PendingTotal  int64  // raw XPENDING count, for progress
	Unread        int    // wake-relevant entries after the group's cursor
	Stale         int    // addressed, wake-eligible entries older than the horizon (not counted above)
	GapPossible   bool   // entries may have been trimmed before the agent read them
	OldestID      string // oldest wake-relevant id (PEL + unread)
	HighID        string // newest wake-relevant id
	LastDelivered string
	PendingIDs    []string // every entry in the group's pending list (busmon's Requests: delivered, not acknowledged)
	// Owed is each wake-relevant entry, oldest first: its id, type, sender
	// as written (unverified) and, for a verdict, its decision; never its
	// text. A pending entry whose body was trimmed has its id only. The
	// dispatcher's auto-pop reads it (auto-pop §3).
	Owed []OwedEntry
}

// OwedEntry is one entry an agent owes the bus, without its text.
type OwedEntry struct {
	ID, Type, From string
	Decision       string // a verdict's approve or reject, read from its text's first word; else ""
	Human          bool   // human=yes: written as the person's; unproven, any agent can write it
	Task           string // a directive's: the tracked request it is, whose state is the board's
}

// owedOf is the entry's OwedEntry.
func owedOf(id string, f map[string]string) OwedEntry {
	e := OwedEntry{ID: id, Type: f["type"], From: f["from"], Human: f["human"] == "yes"}
	if e.Type == CmdDirective {
		e.Task = f["task"]
	}
	if e.Type == CmdVerdict {
		word, _, _ := strings.Cut(f["command"], ":")
		if w := strings.TrimSpace(word); w == "approve" || w == "reject" {
			e.Decision = w
		}
	}
	return e
}

// Wakes reports whether anything is worth waking the agent for.
func (o Obligation) Wakes() bool { return o.Pending+int64(o.Unread) > 0 }

// Size is the number of wake-relevant messages.
func (o Obligation) Size() int64 { return o.Pending + int64(o.Unread) }

// Obligation computes the agent's obligation. Wake-relevant means addressed to
// agent, not wake=no, and not older than horizon (server time).
func (b *Bus) Obligation(ctx context.Context, agent string, horizon time.Duration) (Obligation, error) {
	var o Obligation
	if !ValidName(agent) {
		return o, fmt.Errorf("invalid agent %q", agent)
	}
	got, err := b.records(ctx, []broker.Read{broker.Reader(cmdKey, agent), broker.Tail(cmdKey)})
	if err != nil {
		return o, err
	}
	reader := got.Found[0]
	o.GroupExists, o.LastDelivered = reader.Cursor != "", reader.Cursor
	o.PendingTotal = int64(len(reader.Pending))
	o.PendingIDs = reader.Pending[:min(len(reader.Pending), obligationPending)]

	cutoff := got.Time.UnixMilli() - horizon.Milliseconds()
	// owes counts an entry worth a wake, one of a pending id with no body too: what
	// it said is unknowable.
	owes := func(id string, f map[string]string) bool {
		if f != nil && (f["target"] != agent || f["wake"] == "no") {
			return false
		}
		if ms, _ := splitID(id); ms < cutoff {
			o.Stale++
			return false
		}
		o.Owed = append(o.Owed, owedOf(id, f))
		return true
	}
	if len(o.PendingIDs) > 0 {
		bodies, err := b.k.Get(ctx, broker.Entries(cmdKey, o.PendingIDs...))
		if err != nil {
			return o, err
		}
		for _, id := range o.PendingIDs {
			if owes(id, bodies.Found[0].Entries[id].Fields) {
				o.Pending++
			}
		}
	}
	unread, err := b.k.Read(ctx, broker.ReadRequest{After: []broker.From{{Journal: cmdKey, ID: reader.Cursor}}})
	if err != nil {
		return o, err
	}
	for _, e := range unread {
		if owes(e.ID, e.Fields) {
			o.Unread++
		}
	}
	sort.SliceStable(o.Owed, func(i, j int) bool { return idLess(o.Owed[i].ID, o.Owed[j].ID) })
	if n := len(o.Owed); n > 0 {
		o.OldestID, o.HighID = o.Owed[0].ID, o.Owed[n-1].ID
	}
	o.GapPossible = o.GroupExists && gapPossible(got.Found[1], reader.Cursor)
	return o, nil
}

// obligationPending is how many of an agent's pending entries Obligation reads.
const obligationPending = 1000

// gapPossible is deliberately conservative: it is true only when the group's
// cursor is older than the oldest retained entry (or the stream is empty past
// the cursor) AND the stream has dropped entries (more were added than it has).
// A group at "0-0" on a stream that was never trimmed is therefore false.
func gapPossible(cmd broker.Found, lastDelivered string) bool {
	return cmd.Added > cmd.Length && idLess(lastDelivered, cmp.Or(cmd.FirstID, cmd.LastID))
}

// BorrowedTerminal reports a snapshot written from another agent's terminal:
// name's entry names a terminal that another entry in snaps names too. A
// person's name given to a command run in an agent's terminal (agentbus ask
// <person> in master's) leaves such an entry; it is no agent of its own
// (human-not-an-agent).
func BorrowedTerminal(name string, snaps map[string]AgentSnapshot) bool {
	s, ok := snaps[name]
	if !ok || s.Pane == "" {
		return false
	}
	for other, o := range snaps {
		if other != name && o.Pane == s.Pane {
			return true
		}
	}
	return false
}
