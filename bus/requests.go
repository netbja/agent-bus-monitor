package bus

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/netbja/agent-bus-monitor/broker"
	"github.com/netbja/agent-bus-monitor/config"
)

// RequestInfo is metadata in the EXISTING board. It does not duplicate message
// bodies, the cmd thread, ownership or the verdict ledger. Times are Unix ms.
type RequestInfo struct {
	ID                string `json:"id"`
	Thread            string `json:"thread"`
	From              string `json:"from"`
	Target            string `json:"target"`
	CreatedAt         int64  `json:"created_at"`
	ExpiresAt         int64  `json:"expires_at,omitempty"`
	Delivery          string `json:"delivery"`
	OutputWrittenAt   int64  `json:"output_written_at,omitempty"`
	Attempts          int64  `json:"attempts,omitempty"`
	DuplicatePossible bool   `json:"duplicate_possible,omitempty"`
	AcceptedAt        int64  `json:"accepted_at,omitempty"`
	ResponseID        string `json:"response_id,omitempty"`
	RespondedAt       int64  `json:"responded_at,omitempty"`
	BlockedReason     string `json:"blocked_reason,omitempty"`
	Commit            string `json:"commit,omitempty"`      // request done --commit (missions)
	Branch            string `json:"branch,omitempty"`      // request done --branch, request review --branch
	ReviewNote        string `json:"review_note,omitempty"` // request review's note (wip-limit §3.2)
	// WorkBranch is the branch the target works on, declared at request
	// accept --branch or by request branch (code-intel §7): one owner per
	// branch among open requests. Review's Branch is untouched.
	WorkBranch string `json:"work_branch,omitempty"`
	// Provenance is where the request comes from (status-summary §4.3):
	// ref:<id>, plan:<task> or own, with Reason for own; "" for a request
	// the system sent (a retro) or one older than the rule.
	Provenance string `json:"provenance,omitempty"`
	Reason     string `json:"reason,omitempty"`
	// Paths are the files the request declares it touches (claude-bp §5,
	// request send --paths), mission allowed_paths patterns; Prefixes their
	// literal prefixes (PathPrefix), computed at send, which accept
	// compares. Absent: none declared, overlapping nothing.
	Paths    []string `json:"paths,omitempty"`
	Prefixes []string `json:"prefixes,omitempty"`
	// ReviewBase is the base tip request review read (board-drift §3.2): a
	// head already in it is never judged merged. Absent: not judged.
	ReviewBase string `json:"review_base,omitempty"`
	// ReviewMore: request review --more, a step that is not the last (§3.4).
	ReviewMore bool `json:"review_more,omitempty"`
	// ReviewN counts the request's reviews: the merge queue's write applies
	// only to the review it read (reviewer-codex).
	ReviewN int `json:"review_n,omitempty"`
	// MergedSteps are the heads of the --more steps merged so far (§3.4).
	MergedSteps []string `json:"merged_steps,omitempty"`
	// OpenSteps (sibling-enforce §3): every --more step reviewed and not yet
	// judged merged or abandoned; without Parallel, at most one.
	OpenSteps []OpenStep `json:"open_steps,omitempty"`
	// Parallel: the sender's or the person's exception (sibling-enforce §3).
	Parallel *ParallelMark `json:"parallel,omitempty"`
	// AbandonedSteps: open steps closed unmerged by the sender or the person.
	AbandonedSteps []AbandonedStep `json:"abandoned_steps,omitempty"`
	// ClosedOnMerge: the dispatcher closed it, its branch's head delivered
	// into the base (§3.3), with no reply.
	ClosedOnMerge *MergeClose `json:"closed_on_merge,omitempty"`
	// Merged (plan-lifecycle §A2, additive): a request already done whose
	// recorded commit the merge queue's pass found delivered into the base;
	// the dispatcher's record, fenced, written once.
	Merged       *Merged `json:"merged,omitempty"`
	Availability string  `json:"availability,omitempty"` // derived, never persisted: retained, archived, missing, expired, "" unknown
	// ClosedUnaccepted says why a request was closed without an accept:
	// "body missing" (cmd retention removed it) or "expired" (request-lost-body).
	ClosedUnaccepted string `json:"closed_unaccepted,omitempty"`
	// Priority (request-priority, additive): "high" or "low", absent = normal;
	// set only by a person through SetRequestPriority, kept by every board
	// writer.
	Priority   string `json:"priority,omitempty"`
	PriorityBy string `json:"priority_by,omitempty"` // the person who set it
	PriorityAt int64  `json:"priority_at,omitempty"` // Redis TIME, Unix ms
	// ReportedAt and ReportID: the last report that named this request
	// (report --task, board-drift §4), the note transition's, which changes
	// no state; busmon measures "no reply" from it when it is newer than the
	// accept (§7).
	ReportedAt int64  `json:"reported_at,omitempty"`
	ReportID   string `json:"report_id,omitempty"`
	// RetroOf (self-improving loop, additive): on a retro's request, the task
	// it is the retro of. A retro is known by this field, never by its name.
	RetroOf string `json:"retro_of,omitempty"`
	// AcceptedBy is the process that accepted it last (cleaning-up-agents
	// §8.1), from the caller's verified snapshot; absent when the last accept's
	// snapshot was unverified (a resume's clears it), or for a request
	// accepted before the rule.
	AcceptedBy *AcceptedBy `json:"accepted_by,omitempty"`
	// Delivered is what agentbus deliver delivered for it (cleaning-up-agents
	// §8.2): the link the merge queue's pass judges by its pull request.
	Delivered *DeliveredLink `json:"delivered,omitempty"`
	// Reopened: request reopen undid a close on merge (§8.5).
	Reopened *Reopened `json:"reopened,omitempty"`
}

// AcceptedBy is the accepting process: its pid, the pid's start time and the
// session its last proof recorded (AgentSnapshot.IdentSession). A request
// whose owner now runs as another process on another session has its owner
// gone (cleaning-up-agents §8.1). PIDStart is a JSON string: an older build's
// board scripts re-encode the entry with cjson, which would print a macOS start
// (µs, 16 digits) as a float Go cannot read.
type AcceptedBy struct {
	PID      int    `json:"pid"`
	PIDStart uint64 `json:"pid_start,string"`
	Session  string `json:"session,omitempty"`
}

// ErrTaskExists: the board already holds a task of that name (Request).
var ErrTaskExists = errors.New("board task already exists")

// taskExists is publish's refusal: it names the existing request's id.
type taskExists struct{ msg string }

func (e taskExists) Error() string        { return e.msg }
func (e taskExists) Is(target error) bool { return target == ErrTaskExists }

// ErrRunDraining refuses a new task to an agent while the run drains
// (run-budget §3).
var ErrRunDraining = errors.New("run is draining: no new task (agentbus run)")

// Request atomically publishes and records a named request. Reusing a task is
// rejected with its existing ID: retries must inspect it, not create new work.
// ttl is an action deadline; metadata is kept until explicit board removal.
// While the run drains (run-budget §3) it is refused (ErrRunDraining): only
// the person sends a new task then (RequestBy).
func (b *Bus) Request(ctx context.Context, task, from, target, ref, body string, ttl time.Duration) (string, error) {
	return b.RequestBy(ctx, task, from, target, ref, body, ttl, false)
}

// RequestBy is Request; person is true for the person's own request (a caller
// with no AGENT_BUS_AGENT, as deliver recognises them: defence in depth, not
// a boundary), which a draining run does not refuse.
func (b *Bus) RequestBy(ctx context.Context, task, from, target, ref, body string, ttl time.Duration, person bool) (string, error) {
	return b.requestBy(ctx, task, from, target, ref, body, ttl, person, "", false)
}

// retroExists: publish found a retro of the same task (an open
// one, or any with openOnly false); nothing was written.
type retroExists struct{ name, owner string }

func (e retroExists) Error() string { return "a retro exists: " + e.name + " for " + e.owner }

// requestBy is RequestBy; retroOf, when not "", marks the request as that
// task's retro (RequestInfo.RetroOf), and it is refused when the
// board holds a retro of that task already (open ones only with openOnly):
// the check and the write are one, so concurrent sends make one retro.
func (b *Bus) requestBy(ctx context.Context, task, from, target, ref, body string, ttl time.Duration, person bool, retroOf string, openOnly bool) (string, error) {
	return b.requestProv(ctx, task, from, target, ref, body, ttl, person, retroOf, openOnly, "", "", nil)
}

// requestProv is requestBy recording the request's provenance and reason
// (RequestFrom), "" none.
func (b *Bus) requestProv(ctx context.Context, task, from, target, ref, body string, ttl time.Duration, person bool, retroOf string, openOnly bool, prov, reason string, paths []string) (string, error) {
	if !ValidName(task) || !ValidName(from) || !ValidName(target) {
		return "", fmt.Errorf("invalid task, sender or target")
	}
	pathsArg, prefixesArg, err := pathsArgs(paths)
	if err != nil {
		return "", err
	}
	if ttl < 0 || (ttl > 0 && ttl < time.Millisecond) {
		return "", fmt.Errorf("ttl must be zero or at least 1ms")
	}
	if err := ValidateText(body, CmdMaxRunes); err != nil {
		return "", err
	}
	// §7.1: person here is the caller's flag (no AGENT_BUS_AGENT), not a
	// human=yes write, so a request is capped whoever sends it.
	if err := CheckBody(ctx, CapDirective, "request", body, false); err != nil {
		return "", err
	}
	return b.publish(ctx, publication{task: task, from: from, target: target, ref: ref, body: body, ttl: ttl, person: person,
		retroOf: retroOf, openOnly: openOnly, prov: prov, reason: reason, paths: pathsArg, prefixes: prefixesArg})
}

// publication is a request to publish; paths and prefixes are JSON arrays, ""
// none (pathsArgs).
type publication struct {
	task, from, target, ref, body string
	ttl                           time.Duration
	person                        bool
	retroOf                       string // the task this is a retro of (RetroOf)
	openOnly                      bool   // only an open retro of it refuses this one
	prov, reason, paths, prefixes string
	conductor                     *string // the token of the conductor's lease, for a mission's request
}

// publish records the request and sends it to its target, in one change. The
// whole board is read, and guarded, only when the rule searches it: for a retro
// of the same task, and for the open request of a plan task (plan-lifecycle
// §A1). The run and the plan are read with it and not guarded: the drain check
// is defence in depth, so a run that starts draining in between lets one request
// through, and a request starts at the priority its plan task had when read. A
// mission's request asks for the conductor's lease instead: it is refused for no
// drain, and has the normal priority.
func (b *Bus) publish(ctx context.Context, p publication) (string, error) {
	const run, plan broker.Key = "run", "plan"
	swap := broker.Key("swap:" + p.target)
	search := p.retroOf != "" || strings.HasPrefix(p.prov, "plan:")
	board := broker.Fields(boardKey, p.task)
	if search {
		board = broker.All(boardKey)
	}
	reads := []broker.Read{board, broker.Value(swap), broker.Fields(run, "state"), broker.Value(plan)}
	if p.conductor != nil {
		reads = []broker.Read{board, broker.Value(swap), broker.Value(conductorKey)}
	}
	var id string
	err := broker.Retry(ctx, func() error {
		got, err := b.k.Get(ctx, reads...)
		if err != nil {
			return err
		}
		entries := got.Found[0].Fields
		if p.conductor != nil && !leaseIs(got.Found[2], *p.conductor) {
			return ErrNotHolder
		}
		// the person's own request is never refused for a drain
		if !p.person && got.Found[2].Fields["state"] == RunDraining {
			return ErrRunDraining
		}
		if got.Found[1].Exists {
			return beingSwapped(p.target)
		}
		if search {
			if err := p.duplicate(entries); err != nil {
				return err
			}
		}
		had, err := readRecord(entries, p.task)
		if err != nil {
			return err
		}
		if had != nil {
			return taskExists{msg: ErrTaskExists.Error() + ": " + p.task + " request=" + had.req.Str("id")}
		}
		c := broker.Change{Guards: []broker.Guard{broker.Absent(swap), broker.FieldAbsent(boardKey, p.task)}}
		var prio, by string
		if p.conductor != nil {
			c.Guards = append(c.Guards, broker.ValueIs(conductorKey, *p.conductor))
		} else if prio, by, err = b.planPriorityOf(ctx, p.task, got.Found[3].Value); err != nil {
			return err
		}
		if search {
			c.Guards = append(c.Guards, broker.Unchanged(boardKey, got.Found[0].Rev))
		}
		expires := broker.T("0")
		if p.ttl > 0 {
			expires = broker.Later(p.ttl)
		}
		c.Writes = []broker.Write{
			appendCmd(broker.F("from", p.from), broker.F("target", p.target), broker.F("type", CmdDirective), broker.F("ref", p.ref),
				broker.F("command", p.body), broker.F("task", p.task), broker.Pair{Name: "expires_at", Value: expires}, broker.F("text_complete", "yes")),
			broker.Put(boardKey, broker.T(p.task), p.entry(broker.Quoted(broker.Ref(0)), expires, prio, by)),
		}
		done, err := b.k.Apply(ctx, c)
		if err != nil {
			return err
		}
		id = done.Results[0]
		return nil
	})
	return id, err
}

// duplicate refuses a second retro of one task, and a second open request of one
// plan task. An entry that cannot be read is neither.
func (p publication) duplicate(entries map[string]string) error {
	for _, o := range scanBoard(entries) {
		switch {
		case o.req == nil:
		case p.retroOf != "" && str(o.req.RetroOf) == p.retroOf && (!p.openOnly || o.state != "done"):
			return retroExists{name: o.task, owner: str(o.req.Target)}
		case strings.HasPrefix(p.prov, "plan:") && str(o.req.Provenance) == p.prov && o.state != "done":
			// plan-lifecycle §A1: a task's work is one request
			return fmt.Errorf("%s has request %s open: add a step to it (request step), or close it first", strings.TrimPrefix(p.prov, "plan:"), o.task)
		}
	}
	return nil
}

// entry is the board entry of the request whose cmd entry is id (JSON).
func (p publication) entry(id, expires broker.Text, prio, by string) broker.Text {
	thread := id
	if p.ref != "" {
		thread = broker.String(p.ref)
	}
	req := broker.Object{"id": id, "thread": thread, "from": broker.String(p.from), "target": broker.String(p.target),
		"created_at": broker.Now(), "expires_at": expires, "delivery": broker.String("queued")}
	if prio == PriorityHigh || prio == PriorityLow {
		req["priority"], req["priority_at"] = broker.String(prio), broker.Now()
		if by != "" {
			req["priority_by"] = broker.String(by)
		}
	}
	for name, v := range map[string]string{"retro_of": p.retroOf, "provenance": p.prov, "reason": p.reason} {
		if v != "" {
			req[name] = broker.String(v)
		}
	}
	if p.paths != "" {
		req["paths"], req["prefixes"] = broker.T(p.paths), broker.T(p.prefixes)
	}
	return broker.Object{"owner": broker.String(p.target), "state": broker.String("requested"), "updated": broker.Seconds(), "request": req.JSON()}.JSON()
}

// planPriorityOf is the priority a request for task starts at (views-redesign
// §4, step 4b): the plan task is the one whose board field names task, else
// the one with its id and no board field; its level is the person's (the
// plan facts, normal included), else the plan file's. raw is the plan's record:
// none, or one that does not decode, is normal ("", ""); only a failed read of
// the facts is an error.
func (b *Bus) planPriorityOf(ctx context.Context, task, raw string) (level, by string, err error) {
	var rec struct {
		File string `json:"file"`
	}
	var file struct {
		Tasks []struct {
			ID       *string `json:"id"`
			Board    string  `json:"board"`
			Priority string  `json:"priority"`
		} `json:"tasks"`
	}
	if json.Unmarshal([]byte(raw), &rec) != nil || json.Unmarshal([]byte(rec.File), &file) != nil {
		return "", "", nil
	}
	found := -1
	for i, t := range file.Tasks {
		if t.Board == task {
			found = i
			break
		}
	}
	if found < 0 {
		for i, t := range file.Tasks {
			if t.ID != nil && *t.ID == task && t.Board == "" {
				found = i
				break
			}
		}
	}
	if found < 0 || file.Tasks[found].ID == nil {
		return "", "", nil
	}
	t := file.Tasks[found]
	facts, err := b.k.Get(ctx, broker.Fields("plan:facts", *t.ID))
	if err != nil {
		return "", "", err
	}
	var f PlanFact
	if json.Unmarshal([]byte(facts.Found[0].Fields[*t.ID]), &f) == nil {
		switch f.Priority {
		case PriorityHigh, PriorityLow:
			return f.Priority, f.PriorityBy, nil
		case PriorityNormal:
			return "", "", nil
		}
	}
	if t.Priority == PriorityHigh || t.Priority == PriorityLow {
		return t.Priority, "", nil
	}
	return "", "", nil
}

func (b *Bus) AcceptRequest(ctx context.Context, task, agent string) error {
	return b.AcceptRequestLimit(ctx, task, agent, 0)
}

// AcceptRequestLimit is AcceptRequest under a work-in-progress limit
// (wip-limit §3.3, board.wip_limit): a first accept is refused while agent
// holds limit or more other requests accepted, unless the person set this
// one high (priority high with priority_by). A resume (a request accepted
// before, back from review or blocked) is never refused, so resumes can
// take an agent above the limit; a first accept then waits until it is
// under again. 0 is no limit. The count is guarded in the change that writes.
func (b *Bus) AcceptRequestLimit(ctx context.Context, task, agent string, limit int) error {
	return b.AcceptRequestBranch(ctx, task, agent, limit, "")
}

// AcceptRequestBranch is AcceptRequestLimit that also declares the work
// branch (code-intel §7), "" none (a work branch declared before is kept).
// A branch another agent's open request (accepted, review or blocked)
// declares, as its work branch or its review branch, refuses the whole
// accept, the board as read guarded in the write.
func (b *Bus) AcceptRequestBranch(ctx context.Context, task, agent string, limit int, branch string) error {
	return b.AcceptRequestOpts(ctx, task, agent, AcceptOpts{Limit: limit, Branch: branch})
}

// AcceptOpts are request accept's limits and its work branch.
type AcceptOpts struct {
	Limit  int    // board.wip_limit, 0 none (AcceptRequestLimit)
	Branch string // the work branch, "" none (AcceptRequestBranch)
	// CoderCap is board.coder_cap (claude-bp §5), 0 none: a first accept by
	// a role of Gated is refused while CoderCap or more requests are
	// accepted by roles of Gated, project-wide, unless the person set it
	// high. Gated are the roles whose check_gate is on.
	CoderCap int
	Gated    []string
	// Entry is the cmd entry the accept answers, "" the task's request
	// whatever it is: refused (ErrRequestReplaced) when the task was dropped
	// and sent again since, and so is another request.
	Entry string
}

// AcceptRequestOpts is request accept with every check guarded in the one
// change that writes: the WIP limit, the work branch's one owner, the coder cap,
// and the declared paths (claude-bp §5): a first accept of a request with
// paths is refused while another accepted request of the project declares
// paths one of whose literal prefixes is a prefix of one of this one's, or
// the reverse; the refusal names that request and its holder. A request
// without paths overlaps nothing. A board entry that cannot be decoded
// refuses an accept either check applies to, naming it (unknown, never "not
// accepted"). A resume is never refused.
func (b *Bus) AcceptRequestOpts(ctx context.Context, task, agent string, o AcceptOpts) error {
	if o.Limit < 0 {
		return fmt.Errorf("wip limit must be 0 or more")
	}
	if o.CoderCap < 0 {
		return fmt.Errorf("coder cap must be 0 or more")
	}
	if o.Branch != "" && !config.ValidBranchName(o.Branch) {
		return fmt.Errorf("invalid branch %q", o.Branch)
	}
	for _, g := range o.Gated {
		if !ValidName(g) {
			return fmt.Errorf("invalid gated role %q", g)
		}
	}
	if o.Entry != "" && !streamIDPattern.MatchString(o.Entry) {
		return fmt.Errorf("invalid entry id %q", o.Entry)
	}
	return b.accept(ctx, task, agent, o)
}

// OwnsWorkBranch reports whether branch is agent's own task branch
// (code-intel §7, the relay's check at each rename): the work_branch of a
// request agent holds, accepted or in review, which no other agent's open
// request (accepted, review or blocked) names as its work_branch or its
// review branch. The rule that records work_branch refuses the same
// claim; this reads it again where it is used. A detached head ("") is no
// one's.
func OwnsWorkBranch(board map[string]BoardEntry, agent, branch string) bool {
	if branch == "" || !ValidName(agent) {
		return false
	}
	mine := false
	for _, e := range board {
		r := e.Request
		if r == nil {
			continue
		}
		if r.Target == agent {
			mine = mine || (e.State == "accepted" || e.State == "review") && r.WorkBranch == branch
			continue
		}
		if (e.State == "accepted" || e.State == "review" || e.State == "blocked") && (r.WorkBranch == branch || r.Branch == branch) {
			return false
		}
	}
	return mine
}

// SetWorkBranch is request branch (code-intel §7): the target records its
// work branch later, while the request is accepted, under AcceptRequestBranch's
// one-owner rule.
func (b *Bus) SetWorkBranch(ctx context.Context, task, agent, branch string) error {
	if !config.ValidBranchName(branch) {
		return fmt.Errorf("invalid branch %q", branch)
	}
	return b.recordBranch(ctx, task, agent, branch)
}

// ReviewRequest marks an accepted request review (wip-limit §3.2): a step
// or a PR waits on its reviewers, so it is not in flight. By its target
// only, from accepted only; it records branch and note when given and
// writes no stream entry (the review's own challenge tells the reviewers).
// accept resumes it, done and block pass from it.
func (b *Bus) ReviewRequest(ctx context.Context, task, agent, branch, note string) error {
	return b.ReviewRequestOpts(ctx, task, agent, ReviewOpts{Branch: branch, Note: note})
}

// Merged is a done request's delivery (plan-lifecycle §A2): its commit, the
// base it is in, the pull request the merge queue saw for its branch (0
// none), and when the pass found it (Redis TIME, ms).
type Merged struct {
	Head string `json:"head"`
	Base string `json:"base"`
	PR   int    `json:"pr,omitempty"`
	At   int64  `json:"at"`
}

// MergeClose is how a request closed on merge: the head and the base.
type MergeClose struct {
	Head string `json:"head"`
	Base string `json:"base"`
	// Via is the link that closed it (cleaning-up-agents §8.3): branch (its
	// review's branch, board-drift) or delivery (agentbus deliver's, its
	// owner gone); PR the delivery's pull request; OwnerGone the owner was
	// gone at the close. Absent on a close older than the rule.
	Via       string `json:"via,omitempty"`
	PR        int    `json:"pr,omitempty"`
	OwnerGone bool   `json:"owner_gone,omitempty"`
	// From is the state it was closed from (accepted or review), the state
	// request reopen restores (§8.5). Absent on an older close: a branch
	// close was always from review.
	From string `json:"from,omitempty"`
}

// Reopened is request reopen's record (cleaning-up-agents §8.5): the close
// it undid, who reopened it (Person: the person, --as), when (Redis TIME,
// Unix ms) and why.
type Reopened struct {
	ClosedOnMerge *MergeClose `json:"closed_on_merge"`
	By            string      `json:"by"`
	Person        bool        `json:"person,omitempty"`
	At            int64       `json:"at"`
	Reason        string      `json:"reason"`
}

// ReviewOpts are request review's facts (board-drift §3.2, §3.4): the
// branch, the head reviewed (Commit) and the base tip read (ReviewBase), and
// More for a step that is not the last. Each review records its own: a field
// not given is cleared, never the last review's.
type ReviewOpts struct {
	Branch, Note, Commit, ReviewBase string
	More                             bool
	// Steps: the open steps the CLI judged merged (sibling-enforce §3.1).
	Steps StepsJudged
}

// ReviewRequestOpts is ReviewRequest with the close-on-merge facts.
func (b *Bus) ReviewRequestOpts(ctx context.Context, task, agent string, o ReviewOpts) error {
	if o.Branch != "" && !config.ValidBranchName(o.Branch) {
		return fmt.Errorf("invalid branch %q", o.Branch)
	}
	for _, h := range []string{o.Commit, o.ReviewBase} {
		if h != "" && !ValidHead(h) {
			return fmt.Errorf("invalid commit %q", h)
		}
	}
	if err := o.Steps.valid(); err != nil {
		return err
	}
	return b.review(ctx, task, agent, o)
}

func (b *Bus) BlockRequest(ctx context.Context, task, agent, reason string) error {
	if reason == "" {
		return fmt.Errorf("block reason required")
	}
	return b.block(ctx, task, agent, reason)
}

// CompleteRequest publishes a response into the existing thread and marks done
// atomically. Acceptance is required; a generic reply alone never marks done.
func (b *Bus) CompleteRequest(ctx context.Context, task, agent, body string) (string, error) {
	return b.CompleteRequestAt(ctx, task, agent, body, "", "")
}

// CompleteRequestEntry is CompleteRequest of the request that is cmd entry
// entry: refused (ErrRequestReplaced), nothing written, when the task was
// dropped and sent again since.
func (b *Bus) CompleteRequestEntry(ctx context.Context, task, entry, agent, body string) (string, error) {
	if !streamIDPattern.MatchString(entry) {
		return "", fmt.Errorf("invalid entry id %q", entry)
	}
	if body == "" {
		return "", fmt.Errorf("completion response required")
	}
	return b.complete(ctx, task, agent, completion{entry: entry, body: body})
}

// CompleteRequestAt is CompleteRequest that also records the delivered commit
// and branch (missions). A repeated done keeps the first commit and branch.
func (b *Bus) CompleteRequestAt(ctx context.Context, task, agent, body, commit, branch string) (string, error) {
	return b.CompleteRequestSteps(ctx, task, agent, body, commit, branch, StepsJudged{})
}

// CompleteRequestSteps is CompleteRequestAt with the open steps the CLI
// judged merged: the target's done is refused while one stays listed
// (sibling-enforce §3.1).
func (b *Bus) CompleteRequestSteps(ctx context.Context, task, agent, body, commit, branch string, steps StepsJudged) (string, error) {
	if body == "" {
		return "", fmt.Errorf("completion response required")
	}
	if err := steps.valid(); err != nil {
		return "", err
	}
	return b.complete(ctx, task, agent, completion{body: body, commit: commit, branch: branch, steps: steps})
}

// CheckReportTask is report --task's check, before anything is published
// (board-drift §4): the note's refusals (an unknown task, one that is not a
// tracked request, a request whose target is not agent, a done one) and,
// with done (report --done), done's too (not accepted, blocked). It writes
// nothing.
func (b *Bus) CheckReportTask(ctx context.Context, task, agent string, done bool) error {
	return b.note(ctx, task, agent, "", done)
}

// NoteRequest is the note transition (board-drift §4): request.reported_at
// and request.report_id on task, with no state change, no stream entry and
// no Updated change (the last transition stays the Board's CHANGED). Its
// refusals are CheckReportTask's without done: never the WIP limit, an
// expired request or a lost body, since a note changes no state.
func (b *Bus) NoteRequest(ctx context.Context, task, agent, reportID string) error {
	if !streamIDPattern.MatchString(reportID) {
		return fmt.Errorf("invalid report id %q", reportID)
	}
	return b.note(ctx, task, agent, reportID, false)
}

// ErrRequestRefused: the request's own state refuses the transition (unknown,
// not a tracked request, another target, done, expired, its body gone, not
// accepted, blocked). Retrying changes nothing; any other error may heal.
var ErrRequestRefused = errors.New("request refused")

// ErrRequestReplaced: the refusal, an ErrRequestRefused too, of an act on one
// request whose task was dropped and sent again since: it is another request.
var ErrRequestReplaced = errors.New("request replaced")

// refusal is an ErrRequestRefused that says why; replaced, an ErrRequestReplaced
// too.
type refusal struct {
	msg      string
	replaced bool
}

func (r refusal) Error() string { return r.msg }
func (r refusal) Is(target error) bool {
	return target == ErrRequestRefused || target == ErrRequestReplaced && r.replaced
}

func refuseRequest(format string, a ...any) error { return refusal{msg: fmt.Sprintf(format, a...)} }

// trimmedAvailability is a request's availability once {p}:cmd no longer
// holds its entry (body-lost-fix): "archived" when the history archive
// (SetEntryArchive) holds it, "missing" when neither does, "" (unknown) when
// the archive could not be read, never missing. Without an archive, missing.
// Only an open request asks: the board keeps hundreds of closed ones, and no
// alert or drift reads a closed request's body; one stays missing.
func (b *Bus) trimmedAvailability(ctx context.Context, id string) string {
	_, ok, err := b.archivedEntry(ctx, id)
	switch {
	case err != nil:
		return ""
	case ok:
		return "archived"
	}
	return "missing"
}

func (b *Bus) requestAvailability(ctx context.Context, entries map[string]BoardEntry) error {
	var ids []string
	for _, e := range entries {
		if e.Request != nil {
			ids = append(ids, e.Request.ID)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	got, err := b.k.Get(ctx, broker.Entries(cmdKey, ids...))
	if err != nil {
		return err
	}
	now := got.Time.UnixMilli()
	for _, e := range entries {
		r := e.Request
		if r == nil {
			continue
		}
		r.Availability = "retained"
		if _, ok := got.Found[0].Entries[r.ID]; !ok {
			r.Availability = "missing"
			if st := e.State; st != "done" && st != "superseded" {
				r.Availability = b.trimmedAvailability(ctx, r.ID)
			}
		}
		if (r.Availability == "retained" || r.Availability == "archived") && r.ExpiresAt > 0 && now >= r.ExpiresAt {
			r.Availability = "expired"
		}
	}
	return nil
}
