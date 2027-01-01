package main

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/internal/textfmt"
)

// request is busmon's read-only view of one tracked request on the board.
//
// It mirrors Coordination v1's RequestInfo field for field. busmon parses the
// board hash JSON itself (see boardRequests) rather than waiting for the typed
// bus.Board() reader, so the follow-up view works against a broker as soon as
// an agent starts publishing requests. The contract's snake_case names are the
// interface; when bus.BoardEntry.Request reaches this tree, boardRequests is
// the one function that changes.
type request struct {
	Task   string
	Owner  string
	Branch string // the board entry's
	// ReqBranch is the request's own branch (request review --branch, done
	// --branch): the progress's branch step reads either (board-plan-chat-r3 §3.1).
	ReqBranch string
	// WorkBranch is the branch its target works on (request accept --branch), before
	// any review: the branch step reads it first.
	WorkBranch string
	Commit     string // the head recorded by request review or done --commit: the review's head (busmon-three-tabs §4.3)
	State      string // requested | accepted | blocked | done (board state)
	Updated    time.Time

	Tracked bool // false: an ordinary board task, with no request metadata
	ID      string
	Thread  string
	From    string
	Target  string

	Created   time.Time
	Expires   time.Time // zero = no deadline. NEVER defaulted to anything.
	Accepted  time.Time // zero = the target has not explicitly accepted
	Responded time.Time // zero = no explicit completion reply
	Reported  time.Time // the last report naming it (report --task, board-drift §4), zero = none

	Delivery          string // queued | uncertain | output_written | expired | missing | "" unknown
	Availability      string // retained | archived | missing | expired | "" unknown (derived read-side)
	ClosedUnaccepted  string // why it was closed without an accept: nothing delivered (request-lost-body)
	Attempts          int64
	DuplicatePossible bool
	BlockedReason     string
	ResponseID        string
	// MergedHead and MergedBase: the dispatcher closed it, its branch's head
	// delivered into the base (board-drift §3.3), with no reply.
	MergedHead, MergedBase string

	Priority   string    // high | low | "" normal (request-priority: set only by the person)
	PriorityBy string    // who set it
	PriorityAt time.Time // when (Redis TIME)
	// Parallel is the sender's or the person's exception's reason
	// (sibling-enforce §3): "" none.
	Parallel string
	// Own is the reason of a request its sender sent on its own initiative
	// (provenance own, status-summary §4.3), shown as own: <reason>; "" for
	// a request from an entry or the plan.
	Own string
}

// msTime converts a Unix-millisecond stamp, keeping 0 as the zero time so
// "absent" never renders as 1970.
func msTime(ms int64) time.Time {
	if ms <= 0 {
		return time.Time{}
	}
	return time.UnixMilli(ms)
}

// boardRequests turns the board into view models. It reads bus.BoardEntry
// directly: the typed reader also derives Availability, which the raw hash
// cannot carry because it is computed at read time and never persisted.
func boardRequests(m map[string]bus.BoardEntry) []request {
	out := make([]request, 0, len(m))
	for task, e := range m {
		r := request{
			Task: task, Owner: e.Owner, Branch: e.Branch, State: e.State,
			Updated: time.Unix(e.Updated, 0),
		}
		if q := e.Request; q != nil {
			r.Tracked = true
			r.Commit, r.ReqBranch, r.WorkBranch = q.Commit, q.Branch, q.WorkBranch
			r.ID, r.Thread, r.From, r.Target = q.ID, q.Thread, q.From, q.Target
			r.Created, r.Expires = msTime(q.CreatedAt), msTime(q.ExpiresAt)
			r.Accepted, r.Responded, r.Reported = msTime(q.AcceptedAt), msTime(q.RespondedAt), msTime(q.ReportedAt)
			r.Delivery, r.Availability = q.Delivery, q.Availability
			r.Attempts, r.DuplicatePossible = q.Attempts, q.DuplicatePossible
			r.BlockedReason, r.ResponseID = q.BlockedReason, q.ResponseID
			r.Priority, r.PriorityBy, r.PriorityAt = q.Priority, q.PriorityBy, msTime(q.PriorityAt)
			if q.Parallel != nil {
				r.Parallel = q.Parallel.Reason
			}
			r.ClosedUnaccepted = q.ClosedUnaccepted
			if q.Provenance == "own" {
				r.Own = q.Reason
			}
			if m := q.ClosedOnMerge; m != nil {
				r.MergedHead, r.MergedBase = m.Head, m.Base
			}
		}
		out = append(out, r)
	}
	sort.Slice(out, func(i, j int) bool { return requestLess(out[i], out[j]) })
	return out
}

// waiting reports whether this request still needs somebody to act. Only the
// recorded state answers that — never the agent's presence, never a delivery
// flag, never the age of the entry.
func (r request) waiting() bool { return r.State != "done" && r.State != "superseded" }

// trackedOnly keeps the board entries that actually carry request metadata.
// Everything downstream counts and renders requests; a plain board task has no
// acceptance, no response and no deadline to report.
func trackedOnly(reqs []request) []request {
	out := make([]request, 0, len(reqs))
	for _, r := range reqs {
		if r.Tracked {
			out = append(out, r)
		}
	}
	return out
}

// requestRank orders the follow-up view by what needs attention: blocked (an
// agent has said it cannot proceed), then requested (no acceptance recorded),
// then accepted (someone is on it), then done.
func requestRank(r request) int {
	switch r.State {
	case "blocked":
		return 0
	case "requested":
		return 1
	case "done":
		return 3
	}
	return 2
}

func requestLess(a, b request) bool {
	if ra, rb := requestRank(a), requestRank(b); ra != rb {
		return ra < rb
	}
	if !a.Updated.Equal(b.Updated) {
		return a.Updated.Before(b.Updated) // oldest first: it has waited longest
	}
	return a.Task < b.Task
}

// deliveryWords spells out a delivery disposition. The wording is deliberate
// and was agreed with the protocol owner: writing bytes towards a subscriber is
// not the same as an agent reading them, and neither is acceptance.
func deliveryWords(d string) string {
	switch d {
	case "queued":
		// Deliberately about the record, not the world: a writer that crashed
		// before recording leaves a request queued, so "nothing was attempted"
		// would be a stronger claim than the data supports. Acceptance is a
		// separate axis — a request can be accepted and still read queued here.
		return "queued — no delivery attempt recorded"
	case "output_written":
		return "written to subscriber output (not proof it was read)"
	case "uncertain":
		return "delivery uncertain — may be redelivered"
	case "expired":
		return "expired before it was delivered"
	case "missing":
		return "body missing from the cmd stream"
	case "":
		return "delivery unknown"
	}
	return d
}

// nextAction is the line that answers "so what now?". Every branch states a
// recorded fact; none of them infers acceptance, completion or a deadline.
func nextAction(r request, now time.Time) (text, tone string) {
	switch r.State {
	case "requested":
		return fmt.Sprintf("no acceptance recorded from %s", r.Target), "yellow"
	case "blocked":
		reason := r.BlockedReason
		if reason == "" {
			reason = "no reason recorded"
		}
		return "blocked by " + r.Target + ": " + reason, "red"
	case "accepted":
		if r.Accepted.IsZero() {
			return "marked accepted, but no acceptance time was recorded", "yellow"
		}
		return fmt.Sprintf("accepted %s ago by %s — no response recorded yet",
			humanAge(now.Sub(r.Accepted)), r.Target), "aqua"
	case "done":
		if r.ClosedUnaccepted != "" {
			return fmt.Sprintf("closed unaccepted: %s; nothing delivered (%s)", r.ClosedUnaccepted, r.ResponseID), "yellow"
		}
		if r.MergedHead != "" { // where a reply would be (board-drift §3.3)
			return fmt.Sprintf("closed on merge %s into %s %s ago", short7(r.MergedHead), r.MergedBase, humanAge(now.Sub(r.Responded))), "green"
		}
		if r.Responded.IsZero() {
			return "marked done, but no response entry was recorded", "yellow"
		}
		return fmt.Sprintf("answered %s ago (%s)", humanAge(now.Sub(r.Responded)), r.ResponseID), "green"
	}
	return "state " + r.State + " — not a tracked request state", "gray"
}

// deadlineWords renders a deadline ONLY when the request carries one. A request
// with expires_at == 0 has no deadline, and busmon says exactly that rather
// than inventing a default window.
func deadlineWords(r request, now time.Time) (text, tone string) {
	if r.Expires.IsZero() {
		return "no deadline set", "gray"
	}
	if d := r.Expires.Sub(now); d >= 0 {
		return "deadline in " + humanAge(d), "yellow"
	}
	return "deadline passed " + humanAge(now.Sub(r.Expires)) + " ago", "red"
}

// requestBlock renders one request as two lines: who owes what, then the
// evidence. Blocks rather than a table because the follow-up view has to stay
// readable in a narrow pane, where columns would collapse into noise.
// The two prose lines are NOT clipped to the pane width: the REQUESTS overlay
// wraps, and clipping them cost exactly the wrong words — the caveat sits at the
// end of the longest sentence, so "reads back empty, cause unknown" truncated to
// "reads back empty,…" turned a careful statement into a bare claim.
func requestBlock(r request, now time.Time) []Line {
	// Every field below is free text from the bus: one line, no controls.
	r.Task, r.Target, r.Owner, r.State = Preview(r.Task), Preview(r.Target), Preview(r.Owner), Preview(r.State)
	r.BlockedReason = Preview(r.BlockedReason)
	var b body
	b.text(clip(r.Task, 24)).text(" ").seg(RoleMuted, "→").text(" ").seg(RoleAccent, clip(target(r), 14)).text(" ").
		seg(colorRole(stateColor(boardStateColorKey(r.State))), r.State)
	age := "updated " + humanAge(now.Sub(r.Updated)) + " ago"
	if r.Tracked && !r.Created.IsZero() {
		age = "asked " + humanAge(now.Sub(r.Created)) + " ago"
	}
	b.text("  ").seg(RoleMuted, age).text("\n")

	next, tone := nextAction(r, now)
	b.text("   ").seg(colorRole(tone), next).text("\n")

	facts := []string{}
	if r.Own != "" { // status-summary §4.3: the sender's own idea, in plain sight
		facts = append(facts, "own: "+Preview(r.Own))
	}
	if d, _ := deadlineWords(r, now); d != "" {
		facts = append(facts, d)
	}
	facts = append(facts, deliveryWords(r.Delivery))
	if r.Attempts > 1 {
		facts = append(facts, fmt.Sprintf("%d delivery attempts", r.Attempts))
	}
	if r.DuplicatePossible {
		facts = append(facts, "may have been delivered twice")
	}
	if av := availabilityWords(r.Availability); av != "" {
		facts = append(facts, av)
	}
	b.text("   ").seg(RoleMuted, strings.Join(facts, " · ")).text("\n")
	if line := priorityLine(r); line != "" { // request-priority §6
		role := RoleMuted
		if r.Priority == "high" {
			role = RoleAttention
		}
		b.text("   ").seg(role, line).text("\n")
	}
	return b.Lines()
}

// availabilityWords describes whether the request body can still be read back.
// An unknown availability says so: it is derived at read time by the typed
// board reader, and busmon's own hash read cannot compute it.
func availabilityWords(a string) string {
	switch a {
	case "retained":
		return "body still on the bus"
	case "missing":
		// Read-time derivation: the cmd entry holding the body came back empty.
		// That is the observation; trimming, deletion and an id that never
		// existed are indistinguishable from here, and none of them says the
		// work was or was not done.
		return "body not retained — reads back empty, cause unknown (never means done)"
	case "archived":
		// body-lost-fix: the stream trimmed it, the history archive holds it
		// (agentbus thread reads it back): nothing is lost.
		return "body archived"
	case "expired":
		return "body expired"
	case "":
		return "availability unknown"
	}
	return a
}

// boardStateColorKey maps request states onto the palette the agent chips use,
// so one colour means one thing across the whole screen.
func boardStateColorKey(state string) string {
	switch state {
	case "requested":
		return "idle" // yellow: waiting on someone
	case "accepted":
		return "working"
	case "blocked":
		return "blocked"
	case "done":
		return "done"
	}
	return state
}

func target(r request) string {
	if r.Target != "" {
		return r.Target
	}
	return r.Owner
}

// openThread is a cmd exchange with no recorded answer, reconstructed from the
// retained cmd stream. These are NOT tracked requests: nothing in the protocol
// records whether the target accepted them, so they are listed apart and say so.
type openThread struct {
	ID      string
	Type    string
	From    string
	Target  string
	Message string
	At      time.Time
	Replies int
}

// openThreads finds directives and challenges in the retained cmd history that
// carry no reply or verdict. "No reply in the retained history" is the only
// claim made — an answer that has been trimmed away is indistinguishable from
// one that never came, and the rendering says so.
//
// tracked filters out the cmd entries that a tracked request already accounts
// for: a request publishes a directive, so without this every tracked request
// would also appear here and be counted as waiting a second time.
func openThreads(cmds []bus.Event, tracked []request) []openThread {
	known := make(map[string]bool, 2*len(tracked))
	for _, r := range tracked {
		if r.Thread != "" {
			known[r.Thread] = true
		}
		if r.ID != "" {
			known[r.ID] = true
		}
	}
	roots := map[string]bus.Event{}
	replies := map[string]int{}
	for _, e := range cmds {
		if e.Kind != "cmd" {
			continue
		}
		id := threadID(e)
		if known[id] || known[e.ID] {
			continue
		}
		switch e.Type {
		case bus.CmdDirective, bus.CmdChallenge:
			if _, seen := roots[id]; !seen {
				roots[id] = e
			}
		case bus.CmdReply, bus.CmdVerdict:
			replies[id]++
		}
	}
	out := make([]openThread, 0, len(roots))
	for id, e := range roots {
		if replies[id] > 0 {
			continue
		}
		out = append(out, openThread{
			ID: id, Type: e.Type, From: e.From, Target: e.Target,
			Message: textfmt.OneLine(messageBody(e)), At: entryTime(e.ID),
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].At.Before(out[j].At) })
	return out
}

// recentThreads keeps the open threads started after since (the dispatcher's
// horizon): an unanswered directive older than that wakes nobody, and in a
// long-lived project hundreds of them, answered by a status or a report rather
// than a reply, would otherwise read as work waiting.
func recentThreads(threads []openThread, since time.Time) []openThread {
	out := threads[:0:0]
	for _, t := range threads {
		if t.At.After(since) {
			out = append(out, t)
		}
	}
	return out
}
