package bus

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/netbja/agent-bus-monitor/broker"
)

// ownReads reads what ownTies judges and ownGuards holds.
func ownReads(role string) []broker.Read {
	return []broker.Read{broker.Fields(asksKey, "open:"+role), broker.All(boardKey), broker.All(gateKey(role))}
}

// ownTies is what ties role itself, for a forget and a drain (stale-queue-drain
// §3.2, ties 2, 3 and 5 on the agent): an open ask, a board task it owns that is not
// done, a gate on it. strict: a board record that does not decode is a tie (the
// drain); a forget skips it, as it always has.
func ownTies(own []broker.Found, role string, strict bool) (held []string) {
	if _, open := own[0].Fields["open:"+role]; open {
		held = append(held, "an open ask")
	}
	for _, task := range slices.Sorted(maps.Keys(own[1].Fields)) {
		e := decoded(own[1].Fields[task])
		switch {
		case e == nil && strict:
			held = append(held, "unreadable board record "+task)
		case e["owner"] == role && e["state"] != "done":
			held = append(held, fmt.Sprintf("board task %s (%v)", task, e["state"]))
		}
	}
	if len(own[2].Fields) > 0 {
		held = append(held, "a review gate holds it")
	}
	return held
}

// ownGuards holds what ownTies judged and found no tie in.
func ownGuards(own []broker.Found, role string) []broker.Guard {
	return []broker.Guard{broker.FieldAbsent(asksKey, "open:"+role), broker.Unchanged(boardKey, own[1].Rev), broker.Unchanged(gateKey(role), own[2].Rev)}
}

// The drain's bounds (reviewers' nits on step 1): the entries it judges and the
// stretch of the journal it reads. Reaching one is a tie.
const (
	drainMaxEntries = 500
	drainMaxRange   = 5000
)

// GoneQueue is one drain's judgement, as the pass made it (§3.1).
type GoneQueue struct {
	Agent  string
	HighID string // the newest entry the pass judged: nothing above it is acked
	// Was is the registration judged gone (case a: pane gone, process
	// ended); nil for case b (not registered, not retired).
	Was        *RetiredAs
	Why        string // "pane gone" | "not registered": the notice's word
	EscalateTo string // the notice's and the resolved's recipient
	After      time.Duration
}

// DrainResult is what DrainGoneQueue did: Drained, with every id it
// acknowledged or moved past, or the first Tie it found (nothing written).
// Scanned: the gates and missions it read (logged).
type DrainResult struct {
	Drained  bool
	Tie      string
	Acked    []string
	EscID    string
	Resolved bool
	Scanned  int
}

// DrainGoneQueue acknowledges a gone agent's queue in one fenced change
// (stale-queue-drain §3.3) when nothing ties it: every entry of its group's
// pending list up to q.HighID (whatever its target), its cursor moved forward
// to q.HighID, its wake record cleared; no entry deleted. It also writes, in
// the same change, the escalation's resolved (once, as FencedResolvedOnce
// marks it) and the notice naming every id, so nothing is left for a later
// pass. A tie writes nothing and is returned; a lost lease is ErrNotHolder.
// Every other tie is read here and guarded, so none can appear between its reading
// and the write (§3.2a); the live terminal (tie 10) is the caller's to read before.
func (b *Bus) DrainGoneQueue(ctx context.Context, token string, q GoneQueue) (DrainResult, error) {
	if token == "" {
		return DrainResult{}, fmt.Errorf("drain: token required")
	}
	if !ValidName(b.project) || !ValidName(q.Agent) || !ValidName(q.EscalateTo) {
		return DrainResult{}, fmt.Errorf("drain: invalid project %q, agent %q or target %q", b.project, q.Agent, q.EscalateTo)
	}
	if q.HighID == "" || q.After <= 0 || q.Why == "" {
		return DrainResult{}, fmt.Errorf("drain %s: high id, T and why required", q.Agent)
	}
	role := q.Agent
	wake, swap, mark := wakeKey(role), swapKey(role), ResolvedMark(role)
	reads := append(ownReads(role), broker.Value(dispatchKey), broker.Fields(agentsKey, role), broker.Value(swap),
		broker.Reader(cmdKey, role), broker.Span(cmdKey), broker.Tail(cmdKey), broker.All(wake), broker.Fields(quotaKey, mark))
	var out DrainResult
	err := broker.Retry(ctx, func() error {
		out = DrainResult{}
		got, err := b.k.Get(ctx, reads...)
		if err != nil {
			return err
		}
		own, f := got.Found[:3], got.Found[3:]
		if !leaseIs(f[0], token) {
			return ErrNotHolder
		}
		raw, registered := f[1].Fields[role]
		d := drain{q: q, now: got.Time, refs: map[string]bool{}}
		if out.Tie = d.stillGone(raw, registered); out.Tie != "" {
			return nil
		}
		if f[2].Exists {
			out.Tie = "a swap or retire intent for the role" // tie 8
			return nil
		}
		if held := ownTies(own, role, true); len(held) > 0 {
			out.Tie = held[0]
			return nil
		}
		reader, wakes := f[3], f[6]
		if f[5].LastID == "" {
			out.Tie = "the command stream has no groups"
			return nil
		}
		if out.Tie = d.entries(reader, f[4].Span); out.Tie != "" {
			return nil
		}
		if out.Tie = d.requests(own[1].Fields); out.Tie != "" {
			return nil
		}
		var others []broker.Guard
		if others, out.Scanned, out.Tie, err = b.heldElsewhere(ctx, role); err != nil || out.Tie != "" {
			return err
		}

		// untied: acknowledge, move the cursor forward only, clear the wake record
		c := broker.Change{Guards: slices.Concat(ownGuards(own, role), others, []broker.Guard{
			broker.FieldWas(agentsKey, role, f[1].Fields), broker.Absent(swap), broker.ReaderIs(cmdKey, role, reader.Rev),
			broker.Unchanged(cmdKey, f[5].Rev), broker.Unchanged(wake, wakes.Rev)})}
		for _, id := range d.pending {
			c.Writes = append(c.Writes, broker.Settle(cmdKey, role, id))
		}
		cursor := reader.Cursor
		if idLess(cursor, q.HighID) {
			cursor = q.HighID
			c.Writes = append(c.Writes, broker.MoveReader(cmdKey, role, cursor))
		}
		if len(wakes.Fields) > 0 {
			for _, p := range []broker.Pair{broker.F("state", "clear"), broker.F("tries", "0"), broker.F("escalated", ""), broker.F("esc_cause", ""),
				broker.F("reason", ""), broker.F("high_id", ""), broker.F("esc_id", ""), broker.F("last_delivered", cursor),
				broker.F("pending_total", fmt.Sprint(len(reader.Pending)-len(d.pending)))} {
				c.Writes = append(c.Writes, broker.Put(wake, broker.T(p.Name), p.Value))
			}
		}
		out.EscID, out.Acked = wakes.Fields["esc_id"], d.acked
		out.Resolved = resolve(&c, f[7].Fields, role, out.EscID, q.EscalateTo, "its queue drained")
		c.Writes = append(c.Writes, appendCmd(aboutGone(role, q.EscalateTo, CmdDirective,
			fmt.Sprintf("drained %d message(s) for %s, gone (%s), nothing tied: %s", len(d.acked), role, q.Why, strings.Join(d.acked, " ")))...))
		err = b.fenced(ctx, token, c)
		out.Drained = err == nil
		return err
	})
	if err != nil {
		return DrainResult{}, err
	}
	return out, nil
}

// drain is one judgement of a gone queue. Each of its rules is the tie it finds, ""
// for none.
type drain struct {
	q              GoneQueue
	now            time.Time
	refs           map[string]bool // the ids and refs of the entries judged
	pending, acked []string        // to settle; those and the unread ones
}

// stillGone: the registration judged must still hold.
func (d *drain) stillGone(raw string, registered bool) string {
	was := d.q.Was
	switch {
	case !validStreamID(d.q.HighID):
		return "an unreadable high id"
	case was == nil && registered:
		return "registered since the pass"
	case was == nil:
		return ""
	case !registered:
		return "its registration is gone since the pass"
	}
	switch snap := decoded(raw); {
	case snap == nil:
		return "an unreadable registration"
	case !isNumber(snap["pid"], was.PID) || !isNumber(snap["pid_start"], was.PIDStart):
		return "another process is registered"
	}
	return ""
}

// entries judges what the agent has in the cmd journal: handed out, unread, and
// newer than the high id.
func (d *drain) entries(reader broker.Found, cmds []broker.Entry) string {
	role, high := d.q.Agent, d.q.HighID
	if reader.Cursor == "" {
		return "no consumer group"
	}
	for _, id := range reader.Pending {
		if !idLess(high, id) {
			d.pending = append(d.pending, id)
		}
	}
	if len(d.pending) > drainMaxEntries {
		return fmt.Sprintf("more than %d pending entries", drainMaxEntries)
	}
	byID := make(map[string]broker.Entry, len(cmds))
	var unread, above []broker.Entry
	for _, e := range cmds {
		byID[e.ID] = e
		switch {
		case idLess(high, e.ID):
			above = append(above, e)
		case idLess(reader.Cursor, e.ID):
			unread = append(unread, e)
		}
	}
	judged := 0
	for _, id := range d.pending {
		e, ok := byID[id]
		if !ok {
			return "a pending entry whose body is gone (" + id + ")" // tie 9
		}
		if e.Fields["target"] == role {
			judged++
			if why := d.entry(e); why != "" {
				return why
			}
		}
	}
	d.acked = slices.Clone(d.pending)
	if len(unread) > drainMaxRange {
		return fmt.Sprintf("more than %d unread entries to read", drainMaxRange)
	}
	for _, e := range unread {
		if e.Fields["target"] == role && !slices.Contains(d.pending, e.ID) {
			judged++
			if why := d.entry(e); why != "" {
				return why
			}
			d.acked = append(d.acked, e.ID)
		}
	}
	switch {
	case judged > drainMaxEntries:
		return fmt.Sprintf("more than %d entries to judge", drainMaxEntries)
	case len(d.acked) == 0:
		return "nothing to drain"
	case len(above) > drainMaxRange:
		return fmt.Sprintf("more than %d entries above the high id", drainMaxRange)
	}
	for _, e := range above { // tie 7
		if e.Fields["target"] == role {
			return "an entry newer than the high id (" + e.ID + ")"
		}
	}
	return ""
}

// entry judges one entry addressed to the agent (ties 1 and 11), and keeps its id
// and ref for requests.
func (d *drain) entry(e broker.Entry) string {
	if e.Fields["human"] == "yes" {
		return "an entry from the person (" + e.ID + ")"
	}
	if ms, _ := splitID(e.ID); e.Fields["wake"] != "no" && d.now.UnixMilli()-ms < d.q.After.Milliseconds() {
		return "an entry younger than T (" + e.ID + ")"
	}
	d.refs[e.ID] = true
	if ref := e.Fields["ref"]; ref != "" {
		d.refs[ref] = true
	}
	return ""
}

// requests is tie 4: an open request of the agent, or about one of its entries.
func (d *drain) requests(board map[string]string) string {
	for _, task := range slices.Sorted(maps.Keys(board)) {
		e := decoded(board[task])
		r, ok := e["request"].(map[string]any)
		if !ok || e["state"] == "done" {
			continue
		}
		about := func(n string) bool { id, _ := r[n].(string); return d.refs[id] }
		if r["target"] == d.q.Agent || r["from"] == d.q.Agent || about("thread") || about("id") {
			return fmt.Sprintf("request %s (%v)", task, e["state"])
		}
	}
	return ""
}

// heldElsewhere is the ties in the records of others: a gate role opened (tie 5, by
// it), a mission that names it, as mission.HeldBy judges it (tie 6). It gives the
// guards that hold what it read, and how many records that was.
func (b *Bus) heldElsewhere(ctx context.Context, role string) (guards []broker.Guard, n int, tie string, err error) {
	var reads []broker.Read
	for _, prefix := range []string{"gate:", "missions:"} {
		recs, err := b.k.List(ctx, prefix)
		if err != nil {
			return nil, n, "", err
		}
		n += len(recs)
		guards = append(guards, broker.NamesAre(broker.Key(prefix), recs))
		for _, r := range recs {
			if r.Type != broker.TypeMap || !r.Key.Valid() {
				return nil, n, map[string]string{"gate:": "an unreadable gate ", "missions:": "an unreadable mission hash "}[prefix] + b.project + ":" + string(r.Key), nil
			}
			reads = append(reads, broker.All(r.Key))
		}
	}
	if len(reads) == 0 {
		return guards, n, "", nil
	}
	got, err := b.k.Get(ctx, reads...)
	if err != nil {
		return nil, n, "", err
	}
	for i, r := range reads {
		guards = append(guards, broker.Unchanged(r.Key, got.Found[i].Rev).Reading())
		key, judge := b.project+":"+string(r.Key), missionTie
		if strings.HasPrefix(string(r.Key), "gate:") {
			judge = gateTie
		}
		for _, f := range slices.Sorted(maps.Keys(got.Found[i].Fields)) {
			if tie := judge(role, key, f, got.Found[i].Fields[f]); tie != "" {
				return nil, n, tie, nil
			}
		}
	}
	return guards, n, "", nil
}

func gateTie(role, key, _, v string) string {
	if challenger, _, _ := strings.Cut(v, "|"); challenger == role {
		return "a gate it opened (" + key + ")"
	}
	return ""
}

func missionTie(role, key, field, raw string) string {
	m := decoded(raw)
	if m == nil {
		return "an undecodable mission " + key + " " + field
	}
	switch m["state"] {
	case "requested", "accepted", "delivered", "checking":
		if cur, _ := m["current"].(map[string]any); cur["agent"] == role {
			return fmt.Sprintf("mission %s %s (%v)", key, field, m["state"])
		}
	}
	return ""
}
