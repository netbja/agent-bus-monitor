package plan

import (
	"sort"
	"strconv"
	"strings"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/mission"
)

// State is where a plan task stands, derived, never typed.
type State string

const (
	Done       State = "done"
	Waiting    State = "waiting"  // waiting for the person
	Answered   State = "answered" // a person task answered, master to record it
	Blocked    State = "blocked"
	InReview   State = "review"
	InProgress State = "progress"
	Upcoming   State = "upcoming"
	Unknown    State = "?" // a read the deciding rule depends on never succeeded
)

// Order is the display order of the states (spec: waiting for you first,
// done last).
var Order = []State{Waiting, Answered, Blocked, InReview, InProgress, Upcoming, Unknown, Done}

// Verdict labels of a task's review.
const (
	NoVerdict    = "no verdict yet"
	Pending      = "pending"
	Approved     = "approved"
	ChangesAsked = "changes asked"
	// A task with a check (onboarding §9.2): approved, yet not proven.
	CheckNotRun = "approved, check not run"
	CheckFailed = "check failed"
	HeadChanged = "approved, head changed"
)

// Fact is what master recorded about a task in {p}:plan:facts.
type Fact = bus.PlanFact

// Inputs are the facts Derive reads, as already read. Each *OK says whether
// that read has ever succeeded; a kept older value is still OK.
type Inputs struct {
	Board    map[string]bus.BoardEntry
	Facts    map[string]Fact
	Verdicts map[string][]bus.Verdict // by subject, ledger order
	Asks     []bus.Ask
	Missions map[string]mission.State // by "<change>/<id>"
	// Merge is the merge queue by subject (merge-queue §8, decision 6): an
	// approved merge task whose subject is queued waits for the person even
	// with no PR linked. nil = no queue read: today's rule alone.
	Merge map[string]bus.MergeItem

	BoardOK, FactsOK, VerdictsOK, AsksOK, MissionsOK bool
}

// Row is one derived task.
type Row struct {
	Task      Task
	State     State
	Verdict   string // a label above, "" when the task has no review
	PR        int
	Ref       string // <branch>@<sha>: delivered with no PR (forge-delivery)
	DoneAt    int64
	Recorded  bool // done because master recorded it: a claim, shown with its age
	Note      string
	Reason    string // why blocked, or a note on the state
	WaitingOn []string
	Ask       string // the open ask that makes it wait for the person
	LastFact  int64  // Unix ms of its newest fact, 0 if none
}

// Derive computes every task's row, in file order. Pure: no I/O.
func Derive(f File, in Inputs) []Row {
	rows := map[string]Row{}
	byID := map[string]Task{}
	for _, t := range f.Tasks {
		byID[t.ID] = t
	}
	var get func(id string) Row
	get = func(id string) Row {
		if r, ok := rows[id]; ok {
			return r
		}
		t := byID[id]
		var waiting []string
		for _, a := range t.After {
			if get(a).State != Done {
				waiting = append(waiting, a)
			}
		}
		r := derive(f, t, in, waiting)
		rows[id] = r
		return r
	}
	out := make([]Row, 0, len(f.Tasks))
	for _, t := range f.Tasks {
		out = append(out, get(t.ID))
	}
	return out
}

func derive(f File, t Task, in Inputs, waitingOn []string) Row {
	r := Row{Task: t, WaitingOn: waitingOn}
	fact := in.Facts[t.ID]
	r.PR, r.Ref, r.Note, r.LastFact = fact.PR, fact.Ref, fact.Note, fact.At
	switch fact.Priority { // the person's level over the file's (views-redesign §4, step 4b)
	case bus.PriorityHigh, bus.PriorityLow:
		r.Task.Priority = fact.Priority
	case bus.PriorityNormal:
		r.Task.Priority = ""
	}
	linked := fact.PR > 0 || fact.Ref != "" // a ref reads as a PR does; only a PR adds its pr:<n> subject
	if t.Mission != "" {
		return deriveMission(r, in)
	}
	gated := Gated(t)                                 // §9.2
	personCheck := t.Owner == Person && t.Check != "" // §9.4: the person's passes, at the current check
	if in.FactsOK && fact.Done > 0 && personCheck {
		if fact.Approved != "" && fact.ApprovedQID == PersonCheckQID(f, t) {
			r.State, r.DoneAt, r.Recorded = Done, fact.Done, true
		} else {
			r.State, r.Reason = Answered, "recorded done without the person's passes to the current check"
		}
		return r
	}
	// plan-lifecycle §A2: a merge task with work found by provenance or
	// attachment takes its state from that work (linked.go).
	if t.MergeTask() && !gated && t.Owner != Person && in.FactsOK && in.BoardOK && in.VerdictsOK {
		if links := newWorkLinks(t, fact, in); links != nil {
			return deriveLinked(r, fact, in, links)
		}
	}
	if in.FactsOK && fact.Done > 0 && !gated {
		r.State, r.DoneAt, r.Recorded = Done, fact.Done, true
		return r
	}
	if !in.FactsOK || !in.BoardOK || !in.VerdictsOK || !in.AsksOK {
		r.State = Unknown
		return r
	}
	e, onBoard := in.Board[t.Board]
	if onBoard {
		r.LastFact = max(r.LastFact, boardTime(e))
	}
	review, reviewed := rollUp(t, fact, in)
	var held string // why a gated task stays in review
	if gated {
		review, held = checkGate(t, fact, in, review)
	}
	if t.Owner != Person && (reviewed || delivered(e) || e.State == "review" || linked) {
		r.Verdict = review
	}
	for _, v := range subjectsVerdicts(t, fact, in) {
		r.LastFact = max(r.LastFact, v.TS)
	}
	ask := openAsk(t.ID, in.Asks)
	if ask != nil {
		r.LastFact = max(r.LastFact, ask.CreatedAt)
	}
	if gated && fact.Done > 0 && held == "" {
		r.State, r.DoneAt, r.Recorded = Done, fact.Done, true
		return r
	}
	if held != "" {
		r.State, r.Reason = InReview, held
		return r
	}

	switch {
	case t.Owner == Person && onBoard && delivered(e) && !personCheck:
		r.State = Done
	// Delivery alone is never done: an unreviewed merge:false task waits for
	// master's 'plan done' (the spec's "no verdict and no review set" case
	// cannot be told apart, since the subject defaults to the board task).
	case !t.MergeTask() && t.Owner != Person && delivered(e) && review == Approved:
		r.State = Done
	case ask != nil:
		r.State, r.Ask = Waiting, ask.ID
	// The merge is the person's only once there is something to merge, a PR
	// or a delivered ref (plan-view): approved with neither, it stays with
	// the team.
	case t.MergeTask() && review == Approved && linked:
		r.State, r.Reason = Waiting, mergeReason(fact)
	case t.MergeTask() && review == Approved && queuedFor(t, in.Merge) != nil:
		it := queuedFor(t, in.Merge)
		r.State, r.Reason = Waiting, "merge "+it.Branch
		if it.Number > 0 {
			r.PR, r.Reason = it.Number, "merge PR "+strconv.Itoa(it.Number)
		}
	// The person answered and nothing is open: master records it.
	case t.Owner == Person && answeredAsk(t.ID, in.Asks):
		r.State = Answered
	case t.Owner == Person && len(waitingOn) == 0:
		r.State = Waiting
	case onBoard && (e.State == "blocked" || (e.Request != nil && e.Request.BlockedReason != "")):
		r.State = Blocked
		if e.Request != nil {
			r.Reason = e.Request.BlockedReason
		}
	case t.Owner != Person && (delivered(e) || e.State == "review" || linked):
		r.State = InReview
	case onBoard && (e.State == "accepted" || e.State == "working"):
		r.State = InProgress
	case t.Owner != Person && reviewed: // a verdict and no board entry: reviewed, so in review
		r.State = InReview
	default:
		r.State = Upcoming
	}
	return r
}

// checkGate is a gated task's review label and, when it is not proven,
// why it stays in review (§9.2): approved only when the deciding approval
// quotes the check at its head, that head is the task's result when one is
// read, a merge:false task names its commit, and a recorded done names
// that head.
func checkGate(t Task, fact Fact, in Inputs, review string) (string, string) {
	const recorded = "recorded done without an approved check at the merged head"
	if review != Approved {
		if fact.Done > 0 {
			return review, recorded
		}
		return review, ""
	}
	vs := subjectsVerdicts(t, fact, in)
	_, i := bus.RollUp(vs)
	d := vs[i]
	switch evidenceOf(d, t.Check) {
	case evidenceFailed:
		return CheckFailed, "the approving verdict quotes the check failing at its head"
	case evidenceNone:
		return CheckNotRun, "the approving verdict does not quote the check at its head"
	}
	if fact.Done > 0 {
		if fact.Head != d.Head {
			return review, recorded
		}
		return review, ""
	}
	head, known := ResultHead(t, fact, in)
	switch {
	case known && head != d.Head:
		return HeadChanged, "re-review: approved at " + sha7(d.Head) + ", now " + sha7(head)
	case !known && !t.MergeTask() && delivered(in.Board[t.Board]):
		return review, "delivered without --commit: the checked head is unknown"
	}
	return review, ""
}

func deriveMission(r Row, in Inputs) Row {
	if !in.MissionsOK {
		r.State = Unknown
		return r
	}
	s, ok := in.Missions[r.Task.Mission]
	if !ok {
		r.State, r.Reason = Upcoming, "mission not loaded"
		return r
	}
	switch s {
	case mission.Integrated:
		r.State = Done
	case mission.Aborted:
		r.State, r.Reason = Done, "aborted"
	case mission.InReview, mission.Approved, mission.Integrating:
		r.State = InReview
	case mission.Requested, mission.Accepted, mission.Delivered, mission.Checking:
		r.State = InProgress
	case mission.Blocked:
		r.State = Blocked
	default:
		r.State = Upcoming
	}
	return r
}

// delivered: the board request is done, i.e. delivered by its owner, which
// is not finished (review, PR and merge come after). A request closed
// unaccepted (its body lost to retention, or expired: request-lost-body)
// is done but delivered nothing: its task is to be sent again (foureyes).
func delivered(e bus.BoardEntry) bool {
	return e.State == "done" && (e.Request == nil || e.Request.ClosedUnaccepted == "")
}

func boardTime(e bus.BoardEntry) int64 {
	t := e.Updated * 1000
	if q := e.Request; q != nil {
		t = max(t, q.CreatedAt, q.AcceptedAt, q.RespondedAt)
	}
	return t
}

// rollUp is bus.RollUp over the union of the task's subjects' verdicts in
// ledger order: its review subject (default its board task) and pr:<n>.
func rollUp(t Task, fact Fact, in Inputs) (string, bool) {
	vs := subjectsVerdicts(t, fact, in)
	if len(vs) == 0 {
		return NoVerdict, false
	}
	switch s, _ := bus.RollUp(vs); s {
	case "APPROVED":
		return Approved, true
	case "REJECTED":
		return ChangesAsked, true
	default:
		return Pending, true
	}
}

// Subjects are the verdict subjects a task's review reads.
func Subjects(t Task, fact Fact) []string {
	var out []string
	if s := t.ReviewSubject(); s != "" {
		out = append(out, s)
	}
	if fact.PR > 0 {
		out = append(out, "pr:"+strconv.Itoa(fact.PR))
	}
	return out
}

func subjectsVerdicts(t Task, fact Fact, in Inputs) []bus.Verdict {
	var vs []bus.Verdict
	for _, s := range Subjects(t, fact) {
		vs = append(vs, in.Verdicts[s]...)
	}
	sort.SliceStable(vs, func(i, j int) bool { return IDLess(vs[i].ID, vs[j].ID) })
	return vs
}

func openAsk(id string, asks []bus.Ask) *bus.Ask {
	for i := range asks {
		if asks[i].Task == id && asks[i].State == "open" {
			return &asks[i]
		}
	}
	return nil
}

// mergeReason is what the person merges: the PR, else the delivered ref,
// its commit shortened.
func mergeReason(f Fact) string {
	if f.PR > 0 {
		return "merge PR " + strconv.Itoa(f.PR)
	}
	i := strings.LastIndex(f.Ref, "@") // a branch may hold @ (PlanLinkRef splits on the last)
	if i < 0 {
		return "merge " + f.Ref
	}
	branch, sha := f.Ref[:i], f.Ref[i+1:]
	if len(sha) > 7 {
		sha = sha[:7]
	}
	return "merge " + branch + "@" + sha
}

// answeredAsk: an ask about the task was answered (openAsk found none open).
func answeredAsk(id string, asks []bus.Ask) bool {
	for i := range asks {
		if asks[i].Task == id && asks[i].State == "answered" {
			return true
		}
	}
	return false
}

// IDLess orders stream ids (<ms>-<seq>) numerically.
func IDLess(a, b string) bool {
	am, as := splitID(a)
	bm, bs := splitID(b)
	if am != bm {
		return am < bm
	}
	return as < bs
}

func splitID(id string) (int64, int64) {
	m, s, _ := strings.Cut(id, "-")
	ms, _ := strconv.ParseInt(m, 10, 64)
	seq, _ := strconv.ParseInt(s, 10, 64)
	return ms, seq
}

// MergeBySubject indexes the merge queue's items by each of their subjects.
func MergeBySubject(items []bus.MergeItem) map[string]bus.MergeItem {
	out := map[string]bus.MergeItem{}
	for _, it := range items {
		for _, s := range it.Subjects {
			out[s] = it
		}
	}
	return out
}

// queuedFor is the merge-queue item for t's review subject, or nil.
func queuedFor(t Task, merge map[string]bus.MergeItem) *bus.MergeItem {
	if s := t.ReviewSubject(); s != "" {
		if it, ok := merge[s]; ok {
			return &it
		}
	}
	return nil
}
