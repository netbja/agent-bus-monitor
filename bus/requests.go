package bus

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/netbja/agent-bus-monitor/config"
	"strconv"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"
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
	// literal prefixes (PathPrefix), computed at send, which the accept
	// script compares. Absent: none declared, overlapping nothing.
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
	// script's cjson round trip.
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
// gone (cleaning-up-agents §8.1). PIDStart is a JSON string: every board
// script re-encodes the entry with cjson, which would print a macOS start
// (µs, 16 digits) as a float Go cannot read.
type AcceptedBy struct {
	PID      int    `json:"pid"`
	PIDStart uint64 `json:"pid_start,string"`
	Session  string `json:"session,omitempty"`
}

// ErrTaskExists: the board already holds a task of that name (Request).
var ErrTaskExists = errors.New("board task already exists")

// taskExists is the script's refusal, its message unchanged (it names the
// existing request's id), marked as ErrTaskExists.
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

// retroExists: the publish script found a retro of the same task (an open
// one, or any with openOnly false); nothing was written.
type retroExists struct{ name, owner string }

func (e retroExists) Error() string { return "a retro exists: " + e.name + " for " + e.owner }

// requestBy is RequestBy; retroOf, when not "", marks the request as that
// task's retro (RequestInfo.RetroOf), and the same script refuses it when the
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
	// The run and the plan are read here, not in the script (ACL answer a,
	// broker-hardening step 4): any agent sends a request, and a script's
	// declared keys need write, which an agent has on neither. The drain
	// check is defence in depth, so a read just before the script is enough;
	// a run that starts draining in between lets one request through.
	if !person { // the person's own request is never refused for a drain
		if state, err := b.r.HGet(ctx, RunKey(b.project), "state").Result(); err != nil && !errors.Is(err, redis.Nil) {
			return "", err
		} else if state == RunDraining {
			return "", ErrRunDraining
		}
	}
	prio, by, err := b.planPriorityOf(ctx, task)
	if err != nil {
		return "", err
	}
	id, err := publishRequest.Run(ctx, b.r, []string{BoardKey(b.project), StreamKey(b.project, "cmd"), SwapKey(b.project, target)},
		task, from, target, ref, body, ttl.Milliseconds(), streamMaxLen, prio, by, retroOf, openOnly, prov, reason, pathsArg, prefixesArg).Text()
	if err != nil && strings.Contains(err.Error(), "RUNDRAINING") {
		return "", ErrRunDraining
	}
	if err != nil && strings.HasPrefix(err.Error(), "PLANOPEN ") { // plan-lifecycle §A1: a task's work is one request
		return "", fmt.Errorf("%s has request %s open: add a step to it (request step), or close it first",
			strings.TrimPrefix(prov, "plan:"), strings.TrimPrefix(err.Error(), "PLANOPEN "))
	}
	if err != nil && strings.HasPrefix(err.Error(), "RETROEXISTS ") {
		f := strings.Fields(err.Error())
		if len(f) == 3 {
			return "", retroExists{name: f[1], owner: f[2]}
		}
	}
	if err != nil && strings.HasPrefix(err.Error(), ErrTaskExists.Error()+":") {
		return "", taskExists{msg: err.Error()}
	}
	return id, swapping(err, target)
}

// planPriorityOf is the priority a request for task starts at (views-redesign
// §4, step 4b): the plan task is the one whose board field names task, else
// the one with its id and no board field; its level is the person's (the
// plan facts, normal included), else the plan file's. No plan, or one that
// does not decode, is normal ("", ""); only a failed read is an error.
func (b *Bus) planPriorityOf(ctx context.Context, task string) (level, by string, err error) {
	raw, err := b.r.Get(ctx, PlanKey(b.project)).Result()
	if errors.Is(err, redis.Nil) {
		return "", "", nil
	}
	if err != nil {
		return "", "", err
	}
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
	fraw, err := b.r.HGet(ctx, PlanFactsKey(b.project), *t.ID).Result()
	if err != nil && !errors.Is(err, redis.Nil) {
		return "", "", err
	}
	var f PlanFact
	if err == nil && json.Unmarshal([]byte(fraw), &f) == nil {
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

// publishRequest records a request: KEYS board, cmd, the target's swap;
// ARGV task, from, target, ref, body, ttl ms, maxlen, then the priority and
// who set it (planPriorityOf, read by the caller), the task a retro is of
// and whether only an open retro of it refuses this one ('1'), then its
// provenance and reason (status-summary §4.3, "" none), then its paths and
// their prefixes as JSON arrays (claude-bp §5, "" none). A plan:<task>
// provenance is refused while another request of that provenance is open
// (plan-lifecycle §A1), in the same script as the write (reviewer-codex).
var publishRequest = redis.NewScript(`
if redis.call('EXISTS',KEYS[3])==1 then return redis.error_reply('SWAPPING') end
if ARGV[10]~='' then
 local all=redis.call('HGETALL',KEYS[1])
 for i=1,#all,2 do
  local ok,o=pcall(cjson.decode,all[i+1])
  if ok and type(o)=='table' and type(o.request)=='table' and o.request.retro_of==ARGV[10] and (ARGV[11]~='1' or o.state~='done') then
   return redis.error_reply('RETROEXISTS '..all[i]..' '..tostring(o.request.target))
  end
 end
end
if string.sub(ARGV[12],1,5)=='plan:' then
 local all=redis.call('HGETALL',KEYS[1])
 for i=1,#all,2 do
  local ok,o=pcall(cjson.decode,all[i+1])
  if ok and type(o)=='table' and type(o.request)=='table' and o.request.provenance==ARGV[12] and o.state~='done' then
   return redis.error_reply('PLANOPEN '..all[i])
  end
 end
end
local raw=redis.call('HGET',KEYS[1],ARGV[1])
if raw then
 local e=cjson.decode(raw)
 local id='';if e.request then id=e.request.id end
 return redis.error_reply('board task already exists: '..ARGV[1]..' request='..id)
end
local t=redis.call('TIME');local now=t[1]*1000+math.floor(t[2]/1000)
local expires=0;if tonumber(ARGV[6])>0 then expires=now+tonumber(ARGV[6]) end
local id=redis.call('XADD',KEYS[2],'MAXLEN','~',ARGV[7],'*','from',ARGV[2],'target',ARGV[3],'type','directive','ref',ARGV[4],'command',ARGV[5],'task',ARGV[1],'expires_at',expires,'text_complete','yes')
local thread=ARGV[4];if thread=='' then thread=id end
local e={owner=ARGV[3],state='requested',updated=math.floor(now/1000),request={id=id,thread=thread,from=ARGV[2],target=ARGV[3],created_at=now,expires_at=expires,delivery='queued'}}
local prio,by=ARGV[8],ARGV[9]
if prio=='high' or prio=='low' then e.request.priority=prio;e.request.priority_at=now;if by~='' then e.request.priority_by=by end end
if ARGV[10]~='' then e.request.retro_of=ARGV[10] end
if ARGV[12]~='' then e.request.provenance=ARGV[12] end
if ARGV[13]~='' then e.request.reason=ARGV[13] end
if ARGV[14]~='' then e.request.paths=cjson.decode(ARGV[14]);e.request.prefixes=cjson.decode(ARGV[15]) end
redis.call('HSET',KEYS[1],ARGV[1],cjson.encode(e))
return id`)

func (b *Bus) AcceptRequest(ctx context.Context, task, agent string) error {
	return b.AcceptRequestLimit(ctx, task, agent, 0)
}

// AcceptRequestLimit is AcceptRequest under a work-in-progress limit
// (wip-limit §3.3, board.wip_limit): a first accept is refused while agent
// holds limit or more other requests accepted, unless the person set this
// one high (priority high with priority_by). A resume (a request accepted
// before, back from review or blocked) is never refused, so resumes can
// take an agent above the limit; a first accept then waits until it is
// under again. 0 is no limit. The count is read in the script that writes.
func (b *Bus) AcceptRequestLimit(ctx context.Context, task, agent string, limit int) error {
	return b.AcceptRequestBranch(ctx, task, agent, limit, "")
}

// AcceptRequestBranch is AcceptRequestLimit that also declares the work
// branch (code-intel §7), "" none (a work branch declared before is kept).
// A branch another agent's open request (accepted, review or blocked)
// declares, as its work branch or its review branch, refuses the whole
// accept, in the same script that reads the board.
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

// AcceptRequestOpts is request accept with every check in the one script
// that writes: the WIP limit, the work branch's one owner, the coder cap,
// and the declared paths (claude-bp §5): a first accept of a request with
// paths is refused while another accepted request of the project declares
// paths one of whose literal prefixes is a prefix of one of this one's, or
// the reverse; the refusal names that request and its holder. A request
// without paths overlaps nothing. A board entry the script cannot decode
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
	gated, err := json.Marshal(append([]string{}, o.Gated...)) // [] not null: cjson reads null as a userdata
	if err != nil {
		return err
	}
	_, err = b.transitionRequestCap(ctx, task, agent, o.Entry, o.Branch, strconv.Itoa(o.Limit), strconv.Itoa(o.CoderCap), string(gated))
	return err
}

// OwnsWorkBranch reports whether branch is agent's own task branch
// (code-intel §7, the relay's check at each rename): the work_branch of a
// request agent holds, accepted or in review, which no other agent's open
// request (accepted, review or blocked) names as its work_branch or its
// review branch. The board script that records work_branch refuses the same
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
	_, err := b.transitionRequest(ctx, task, agent, "branch", "", "", branch)
	return err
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
	more := ""
	if o.More {
		more = "1"
	}
	judged, n, err := o.Steps.args()
	if err != nil {
		return err
	}
	_, err = b.transitionRequest(ctx, task, agent, "review", o.Note, o.Commit, o.Branch, "0", o.ReviewBase, more, judged, n)
	return err
}
func (b *Bus) BlockRequest(ctx context.Context, task, agent, reason string) error {
	if reason == "" {
		return fmt.Errorf("block reason required")
	}
	_, err := b.transitionRequest(ctx, task, agent, "block", reason)
	return err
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
	return b.transitionEntry(ctx, task, entry, agent, "done", body)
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
	judged, n, err := steps.args()
	if err != nil {
		return "", err
	}
	return b.transitionRequest(ctx, task, agent, "done", body, commit, branch, "0", "", "", judged, n)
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

// note runs the script's note: reportID "" checks only.
func (b *Bus) note(ctx context.Context, task, agent, reportID string, done bool) error {
	if !ValidName(task) || !ValidName(agent) {
		return fmt.Errorf("invalid task or agent")
	}
	d := ""
	if done {
		d = "1"
	}
	_, err := requestTransition.Run(ctx, b.r, []string{BoardKey(b.project), StreamKey(b.project, "cmd"), AgentsKey(b.project)}, task, agent, "note", reportID, streamMaxLen, "", "", "0", "", "", d).Text()
	return requestError(err)
}

func (b *Bus) transitionRequest(ctx context.Context, task, agent, op, body string, extra ...string) (string, error) {
	return b.transitionEntry(ctx, task, "", agent, op, body, extra...)
}

// transitionEntry is transitionRequest on the request that is cmd entry
// entry, "" whatever request the task holds (AcceptOpts.Entry).
func (b *Bus) transitionEntry(ctx context.Context, task, entry, agent, op, body string, extra ...string) (string, error) {
	commit, branch, limit, base, more := "", "", "0", "", ""
	if len(extra) >= 2 {
		commit, branch = extra[0], extra[1]
	}
	if len(extra) >= 3 {
		limit = extra[2]
	}
	if len(extra) >= 5 { // review: the base tip read, --more
		base, more = extra[3], extra[4]
	}
	judged, readN := "", ""
	if len(extra) == 7 { // review and done: the open steps judged, the review_n read
		judged, readN = extra[5], extra[6]
	}
	if !ValidName(task) || !ValidName(agent) {
		return "", fmt.Errorf("invalid task or agent")
	}
	if err := ValidateText(body, CmdMaxRunes); err != nil {
		return "", err
	}
	// Only a done without an accept asks for the body here (closed_unaccepted).
	return b.withArchivedBody(ctx, task, entry, func(id, archived string) (string, error) {
		out, err := requestTransition.Run(ctx, b.r, []string{BoardKey(b.project), StreamKey(b.project, "cmd"), AgentsKey(b.project)}, task, agent, op, body, streamMaxLen, commit, branch, limit, base, more, "", judged, readN, "0", "[]", id, archived).Text()
		return out, requestError(err)
	})
}

// transitionRequestCap is transitionRequest's accept with the coder cap and
// the gated roles (ARGV 14 and 15, a JSON array). A request whose body left
// the cmd stream is accepted when the history archive holds it (ARGV 16 and
// 17, the id asked and the answer: withArchivedBody).
func (b *Bus) transitionRequestCap(ctx context.Context, task, agent, entry, branch, limit, coderCap, gated string) (string, error) {
	if !ValidName(task) || !ValidName(agent) {
		return "", fmt.Errorf("invalid task or agent")
	}
	return b.withArchivedBody(ctx, task, entry, func(id, archived string) (string, error) {
		out, err := requestTransition.Run(ctx, b.r, []string{BoardKey(b.project), StreamKey(b.project, "cmd"), AgentsKey(b.project)}, task, agent, "accept", "", streamMaxLen, "", branch, limit, "", "", "", "", "", coderCap, gated, id, archived).Text()
		return out, requestError(err)
	})
}

// ErrRequestRefused: the request's own state refuses the transition (unknown,
// not a tracked request, another target, done, expired, its body gone, not
// accepted, blocked). Retrying changes nothing; any other error may heal.
var ErrRequestRefused = errors.New("request refused")

// ErrRequestReplaced: the refusal, an ErrRequestRefused too, of an act on one
// request whose task was dropped and sent again since: it is another request.
var ErrRequestReplaced = errors.New("request replaced")

// requestRefusals are the request script's own error replies.
var requestRefusals = []string{"unknown request", "board task is not a tracked request", "only the target agent may",
	"request already completed", "request expired", "request body missing", "request must be explicitly accepted", "blocked request",
	"wip limit reached", "only an accepted request goes to review",
	// claude-bp §5: declared paths and the coder cap.
	"paths overlap ", "coder cap reached", "board entry ",
	// sibling-enforce §3: the open steps' refusals, and parallel's and abandon's.
	"step ", "a step is open on ", "request changed since its steps were judged",
	"only the request's sender or the person may", "no such open step",
	// code-intel §7: one owner per work branch.
	"branch ", "only an accepted request records a work branch",
	// body-lost-accept: sent again while its archive was read.
	requestReplaced,
	// cleaning-up-agents §8.5: reopen.
	"only a request closed on merge reopens"}

const requestReplaced = "request replaced"

// refusal is a script refusal, its message unchanged.
type refusal struct{ msg string }

func (r refusal) Error() string { return r.msg }
func (r refusal) Is(target error) bool {
	return target == ErrRequestRefused || target == ErrRequestReplaced && strings.HasPrefix(r.msg, requestReplaced)
}

// requestError marks the script's own refusals as ErrRequestRefused.
func requestError(err error) error {
	if err == nil {
		return nil
	}
	for _, p := range requestRefusals {
		if strings.HasPrefix(err.Error(), p) {
			return refusal{msg: err.Error()}
		}
	}
	return err
}

var requestTransition = redis.NewScript(requestTransitionSrc)

// requestTransitionSrc is the script's source: its error_reply literals are
// the refusals requestError marks (a test holds the list to them).
const requestTransitionSrc = `
local function steps_rest(r)
 local open=r.open_steps;if type(open)~='table' then open={} end
 local judged={};local jr=ARGV[12] or ''
 if jr~='' then judged=cjson.decode(jr) end
 if #judged>0 and (tonumber(r.review_n) or 0)~=tonumber(ARGV[13]) then return 'request changed since its steps were judged: run it again' end
 local js={};for _,j in ipairs(judged) do js[j.branch]=true end
 local rest={};for _,s in ipairs(open) do if not js[s.branch] then rest[#rest+1]=s end end
 return rest,judged,open
end
local function steps_apply(r,judged,rest,open)
 local listed={};for _,s in ipairs(open) do listed[s.branch]=true end
 local ms=r.merged_steps;if type(ms)~='table' then ms={} end
 local have={};for _,h in ipairs(ms) do have[h]=true end
 for _,j in ipairs(judged) do
  if listed[j.branch] and not have[j.head] then ms[#ms+1]=j.head;have[j.head]=true end
 end
 if #ms>0 then r.merged_steps=ms end
 if #rest>0 then r.open_steps=rest else r.open_steps=nil end
end
local function branch_owner(b)
 local all=redis.call('HGETALL',KEYS[1])
 for i=1,#all,2 do
  local ok,o=pcall(cjson.decode,all[i+1])
  if ok and type(o)=='table' and type(o.request)=='table' and o.request.target~=ARGV[2] and (o.state=='accepted' or o.state=='review' or o.state=='blocked') and (o.request.work_branch==b or o.request.branch==b) then return o.request.target.."'s request "..all[i] end
 end
 return nil
end
local raw=redis.call('HGET',KEYS[1],ARGV[1]);if not raw then return redis.error_reply('unknown request') end
local e=cjson.decode(raw);local r=e.request
if not r then return redis.error_reply('board task is not a tracked request') end
if (ARGV[16] or '')~='' and r.id~=ARGV[16] then return redis.error_reply('request replaced: '..ARGV[1]..' was sent again meanwhile; read it, then run it again') end
local bysender=false
if r.target~=ARGV[2] then
 if ARGV[3]~='done' or r.from~=ARGV[2] or r.accepted_at then return redis.error_reply('only the target agent may accept/block/complete this request') end
 bysender=true
end
if e.state=='done' then
 if ARGV[3]=='done' then return r.response_id or '' end
 return redis.error_reply('request already completed')
end
local t=redis.call('TIME');local now=t[1]*1000+math.floor(t[2]/1000)
local result=''
if ARGV[3]=='note' then
 if ARGV[11]=='1' then
  if not r.accepted_at then return redis.error_reply('request must be explicitly accepted before completion') end
  if e.state=='blocked' then return redis.error_reply('blocked request: accept to resume before completion') end
 end
 if ARGV[4]=='' then return '' end
 r.reported_at=now;r.report_id=ARGV[4]
 redis.call('HSET',KEYS[1],ARGV[1],cjson.encode(e))
 return ''
end
if ARGV[3]=='branch' then
 if e.state~='accepted' then return redis.error_reply('only an accepted request records a work branch') end
 local owner=branch_owner(ARGV[7])
 if owner then return redis.error_reply('branch '..ARGV[7]..' belongs to '..owner) end
 r.work_branch=ARGV[7];e.updated=math.floor(now/1000)
 redis.call('HSET',KEYS[1],ARGV[1],cjson.encode(e))
 return ''
end
if ARGV[3]=='accept' then
 if not r.accepted_at then
  if r.expires_at and r.expires_at>0 and r.expires_at<=now then return redis.error_reply('request expired; cannot accept (its target or sender closes it: agentbus request done <task> <why>)') end
  if #redis.call('XRANGE',KEYS[2],r.id,r.id)==0 and ARGV[17]~='archived' then return redis.error_reply('request body missing (id '..r.id..'); cannot accept (its target or sender closes it: agentbus request done <task> <why>)') end
  local high=r.priority=='high' and r.priority_by and r.priority_by~=''
  local lim=tonumber(ARGV[8]) or 0
  if lim>0 and not high then
   local held={}
   local all=redis.call('HGETALL',KEYS[1])
   for i=1,#all,2 do
    local ok,o=pcall(cjson.decode,all[i+1])
    if ok and type(o)=='table' and o.state=='accepted' and type(o.request)=='table' and o.request.target==ARGV[2] then held[#held+1]=all[i] end
   end
   if #held>=lim then
    table.sort(held)
    return redis.error_reply('wip limit reached for '..ARGV[2]..' ('..#held..' of '..lim..' accepted: '..table.concat(held,', ')..'): finish one, or mark it review (agentbus request review <task>) or blocked; then accept '..ARGV[1])
   end
  end
  -- claude-bp §5: the coder cap, over the check-gated roles' accepted requests.
  local cap=tonumber(ARGV[14] or '') or 0
  if cap>0 and not high then
   local gated={};local gl=cjson.decode(ARGV[15] or '[]')
   for _,g in ipairs(gl) do gated[g]=true end
   if gated[ARGV[2]] then
    local held={}
    local all=redis.call('HGETALL',KEYS[1])
    for i=1,#all,2 do
     local ok,o=pcall(cjson.decode,all[i+1])
     if not ok or type(o)~='table' then return redis.error_reply('board entry '..all[i]..' unreadable: cannot count the coder cap; repair or drop it (agentbus board drop '..all[i]..'), then accept '..ARGV[1]) end
     if o.state=='accepted' and type(o.request)=='table' and gated[o.request.target] then held[#held+1]=all[i]..' ('..o.request.target..')' end
    end
    if #held>=cap then
     table.sort(held)
     return redis.error_reply('coder cap reached ('..#held..' of '..cap..' accepted by check-gated roles: '..table.concat(held,', ')..'): finish one, or mark it review (agentbus request review <task>) or blocked; then accept '..ARGV[1])
    end
   end
  end
  -- claude-bp §5: declared paths, by literal prefix (one a prefix of the other).
  if type(r.prefixes)=='table' and #r.prefixes>0 then
   local all=redis.call('HGETALL',KEYS[1])
   local hits={}
   for i=1,#all,2 do
    if all[i]~=ARGV[1] then
     local ok,o=pcall(cjson.decode,all[i+1])
     if not ok or type(o)~='table' then return redis.error_reply('board entry '..all[i]..' unreadable: cannot judge '..ARGV[1].."'s paths; repair or drop it (agentbus board drop "..all[i]..'), then accept '..ARGV[1]) end
     if o.state=='accepted' and type(o.request)=='table' and type(o.request.prefixes)=='table' then
      local mine,theirs=r.paths or {},o.request.paths or {}
      for a,p in ipairs(r.prefixes) do
       for c,q in ipairs(o.request.prefixes) do
        if type(p)=='string' and type(q)=='string' and (string.sub(p,1,#q)==q or string.sub(q,1,#p)==p) then
         hits[#hits+1]={all[i],tostring(o.request.target),tostring(mine[a] or p),tostring(theirs[c] or q)}
        end
       end
      end
     end
    end
   end
   if #hits>0 then
    table.sort(hits,function(x,y) if x[1]~=y[1] then return x[1]<y[1] end if x[3]~=y[3] then return x[3]<y[3] end return x[4]<y[4] end)
    local h=hits[1]
    return redis.error_reply('paths overlap '..h[2].."'s accepted request "..h[1]..' ('..h[3]..' against '..h[4]..'): wait for '..h[1]..', or narrow '..ARGV[1].."'s paths")
   end
  end
  r.accepted_at=now
 end
 if ARGV[7]~='' then
  local owner=branch_owner(ARGV[7])
  if owner then return redis.error_reply('branch '..ARGV[7]..' belongs to '..owner) end
  r.work_branch=ARGV[7]
 end
 -- The accepting process (cleaning-up-agents §8.1): from a verified snapshot
 -- only, else none (an unverified resume clears the old one). pid_start is
 -- kept as its digits in a string: cjson prints 14 significant digits, and a
 -- macOS start (µs since the epoch) would come back 1.79e+15.
 r.accepted_by=nil
 local sraw=redis.call('HGET',KEYS[3],ARGV[2])
 if sraw then
  local ok,s=pcall(cjson.decode,sraw)
  local start=string.match(sraw,'"pid_start":(%d+)[,}]') -- whole digits only: a start already printed as a float is not proof
  if ok and type(s)=='table' and tonumber(s.pid) and tonumber(s.pid)>0 and start then
   r.accepted_by={pid=s.pid,pid_start=start,session=s.ident_session}
  end
 end
 e.state='accepted';r.blocked_reason=nil
elseif ARGV[3]=='review' then
 if e.state~='accepted' then return redis.error_reply('only an accepted request goes to review') end
 local rest,judged,open=steps_rest(r)
 if type(rest)=='string' then return redis.error_reply(rest) end
 if #rest>0 and ARGV[7]=='' then
  local s=rest[1].branch
  return redis.error_reply('a step is open on '..s..': name the branch (--branch '..s..' for '..s..' itself)')
 end
 if type(r.parallel)~='table' then
  for _,s in ipairs(rest) do
   if s.branch~=ARGV[7] then return redis.error_reply('step '..s.branch..' of '..ARGV[1]..' is not merged yet: sibling steps run in series (merge-conflicts §3); take another task, or ask '..(r.from or '')..' for agentbus request parallel '..ARGV[1]) end
  end
 end
 steps_apply(r,judged,rest,open)
 e.state='review'
 if ARGV[7]~='' then r.branch=ARGV[7] end
 if ARGV[4]~='' then r.review_note=ARGV[4] end
 r.commit=nil;r.review_base=nil;r.review_more=nil;r.review_n=(tonumber(r.review_n) or 0)+1
 if ARGV[6]~='' then r.commit=ARGV[6] end
 if ARGV[9]~='' then r.review_base=ARGV[9] end
 if ARGV[10]=='1' then r.review_more=true end
 if r.branch then
  local steps=r.open_steps;if type(steps)~='table' then steps={} end
  local kept={}
  for _,s in ipairs(steps) do if s.branch~=r.branch then kept[#kept+1]=s end end
  if ARGV[10]=='1' and ARGV[9]~='' then kept[#kept+1]={branch=r.branch,commit=r.commit} end
  if #kept>0 then r.open_steps=kept else r.open_steps=nil end
 end
elseif ARGV[3]=='block' then
 if e.state~='blocked' or r.blocked_reason~=ARGV[4] then
  redis.call('XADD',KEYS[2],'MAXLEN','~',ARGV[5],'*','from',ARGV[2],'target',r.from,'type','blocked','ref',r.thread,'command',ARGV[4],'task',ARGV[1],'text_complete','yes')
 end
 e.state='blocked';r.blocked_reason=ARGV[4]
else
 if not r.accepted_at then
  local why=''
  if r.expires_at and r.expires_at>0 and r.expires_at<=now then why='expired'
  elseif #redis.call('XRANGE',KEYS[2],r.id,r.id)==0 then
   if (ARGV[17] or '')=='' then return redis.error_reply('request body missing (id '..r.id..'); its archive was not asked') end
   if ARGV[17]=='missing' then why='body missing' end
  end
  if why=='' then return redis.error_reply('request must be explicitly accepted before completion') end
  r.closed_unaccepted=why
 elseif e.state=='blocked' then return redis.error_reply('blocked request: accept to resume before completion') end
 if not bysender then
  local rest,judged,open=steps_rest(r)
  if type(rest)=='string' then return redis.error_reply(rest) end
  if #rest>0 then return redis.error_reply('step '..rest[1].branch..' of '..ARGV[1]..' is not merged yet: done once it merges, or ask '..(r.from or '')..' to abandon it') end
  steps_apply(r,judged,rest,open)
 end
 local to=r.from
 if bysender then to=r.target end
 result=redis.call('XADD',KEYS[2],'MAXLEN','~',ARGV[5],'*','from',ARGV[2],'target',to,'type','reply','ref',r.thread,'command',ARGV[4],'text_complete','yes')
 r.response_id=result;r.responded_at=now;e.state='done'
 if ARGV[6]~='' then r.commit=ARGV[6] end
 if ARGV[7]~='' then r.branch=ARGV[7] end
end
e.updated=math.floor(now/1000)
redis.call('HSET',KEYS[1],ARGV[1],cjson.encode(e))
return result`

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
	pipe := b.r.Pipeline()
	checks := make(map[string]*redis.XMessageSliceCmd)
	for task, e := range entries {
		if e.Request != nil {
			checks[task] = pipe.XRangeN(ctx, StreamKey(b.project, "cmd"), e.Request.ID, e.Request.ID, 1)
		}
	}
	if len(checks) == 0 {
		return nil
	}
	if _, err := pipe.Exec(ctx); err != nil {
		return err
	}
	serverTime, err := b.r.Time(ctx).Result()
	if err != nil {
		return err
	}
	now := serverTime.UnixMilli()
	for task, check := range checks {
		r := entries[task].Request
		r.Availability = "retained"
		if len(check.Val()) == 0 {
			r.Availability = "missing"
			if st := entries[task].State; st != "done" && st != "superseded" {
				r.Availability = b.trimmedAvailability(ctx, r.ID)
			}
		}
		if (r.Availability == "retained" || r.Availability == "archived") && r.ExpiresAt > 0 && now >= r.ExpiresAt {
			r.Availability = "expired"
		}
	}
	return nil
}
