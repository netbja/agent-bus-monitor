package main

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/internal/textfmt"
	"github.com/netbja/agent-bus-monitor/memory"
	"github.com/netbja/agent-bus-monitor/plan"
)

// The Work model (requests-plan-redesign, the person's answer of 2026-11-10):
// one producer for who owes what. The Work page (layout A), the Kanban
// (layout B), the header's strip and the For you panel's label all read it,
// so they show one count.
//
// Where an item goes, written down (correction 2):
//   - YOU: what waits on the person. An open ask, a waiting agent or its
//     client's prompt, and a request or directive owed by the person: answer.
//     A change both reviewers approved on its pushed head (the merge queue):
//     merge. A plan task of the person's that nothing blocks: decide. A gate
//     that concerns the person: review. The stall guard: check.
//   - NEXT: the plan's tasks not started, in file order, the person's tasks
//     blocked by other tasks among them; then the tracked requests no plan
//     task names (not in the plan) and not owed by the person (those are YOU).
//   - IDEAS: the ideas still to discuss that no plan task covers, from two
//     sources: the broker's ideas (agentbus idea, {p}:ideas) to discuss, and
//     the idea notes of the project's checkout on this machine
//     (docs/memory/open-questions, status proposed or active, memory.
//     OpenQuestions; views-redesign §7 step 1), a note a broker idea already
//     stands for shown once; ◇ is theirs alone.
//   - TEAM: one row per agent at work (working, or holding a task or a
//     review gate), with its task in hand, the gates it holds as a reviewer,
//     and the reviewers of its own work; the free agents (idle, done) on one
//     line, as they can take a request.

// Verbs, the same on every surface (correction 1).
const (
	verbAnswer = "answer"
	verbMerge  = "merge"
	verbDecide = "decide"
	verbReview = "review"
	verbCheck  = "check"
	verbRead   = "read" // a --needs read report (triage-dedupe §3)
)

// workItem is a row of YOU or NEXT.
type workItem struct {
	Verb  string // YOU's verb; "" in NEXT
	Key   string // the For you key, a Requests thread key (req:<task>, thr:<id>), or plan:<task>
	Who   string // the asker, the owner, plan.Person for the person
	Text  string
	At    time.Time
	Plan  string   // the plan task's id, when one names it
	Req   *request // a tracked request: + and - act on it
	After []string // NEXT: the tasks it waits on
}

// teamRow is an agent at work.
type teamRow struct {
	Agent     string
	Word      string   // its state's word (stateLook)
	Task      *request // its accepted tracked request, nil when none
	Plan      string   // the plan task naming that request
	Message   string   // its status message
	Reviewing []teamGate
	Reviewers []teamGate // gates opened by this agent: who reviews its work
}

// teamGate is an open 4-eyes gate: the other side and since when.
type teamGate struct {
	Who, Subject string
	Since        time.Time
}

// workIdea is a row of IDEAS: an idea still to discuss, the broker's (By
// set) or a note of the repository (Path set).
type workIdea struct {
	ID, Title, By string
	Path          string // a note's path, relative to the checkout; "" for a broker idea
}

// key is the row's key: a note's and a broker idea's ids may be the same.
func (i workIdea) key() string {
	if i.Path != "" {
		return workNotePrefix + i.ID
	}
	return workIdeaPrefix + i.ID
}

// workModel is the computed page.
type workModel struct {
	You      []workItem
	Team     []teamRow
	Idle     []string
	Next     []workItem
	Ideas    []workIdea
	IdeasErr bool // the ideas could not be read: the page says so, never "none"
	NotesErr bool // the idea notes could not be read: said the same way
	Between  int  // threads between agents nobody waits on the person for
	Done     int  // plan tasks done
	Planned  bool // a plan is loaded
}

// youCount is the one counter (correction 3).
func (w workModel) youCount() int { return len(w.You) }

// decideCount is YOU's decide rows: the person's plan tasks nothing blocks.
func (w workModel) decideCount() int {
	n := 0
	for _, it := range w.You {
		if it.Verb == verbDecide {
			n++
		}
	}
	return n
}

// strip is the header's chips from the model: merge, and decide for every
// other YOU row, so decide + merge is YOU's count.
func (w workModel) strip(unread int) queueStrip {
	q := queueStrip{unread: unread}
	for _, it := range w.You {
		if it.Verb == verbMerge {
			q.merge++
		} else {
			q.decide++
		}
	}
	return q
}

// workInput is what the model reads, all of it already in busmon.
type workInput struct {
	forYou   []attentionItem
	reqs     reqView
	requests []request
	plan     planState
	agents   map[string]*agentState
	pilot    string
	ideas    []bus.Idea
	ideasErr bool
	notes    []memory.Question // the checkout's idea notes, none without a checkout
	notesErr bool
	now      time.Time
}

// workVerbOf is a For you rank's verb.
func workVerbOf(it attentionItem) string {
	switch it.Rank {
	case rankMerge:
		return verbMerge
	case rankGate:
		return verbReview
	case rankHealth:
		return verbCheck
	case rankReport:
		if it.Needs == bus.NeedsRead {
			return verbRead
		}
	}
	return verbAnswer
}

// youOf is YOU, in its order: For you's items (no unread line, no unknown
// merge queue), the threads the person owes (a gate on the person is For
// you's review row), then the person's plan tasks nothing blocks (decide),
// one not already listed as the request the person answers. workOf and
// nowOf both count with it (busmon-three-tabs §4.1).
func youOf(in workInput) []workItem {
	var you []workItem
	for _, it := range in.forYou {
		if it.Rank == rankUnread || it.Key == mergeUnknownKey {
			continue
		}
		text := it.Text
		if it.Rank == rankAsk && it.Count > 1 { // as For you's row says it
			text += fmt.Sprintf(" (%d questions)", it.Count)
		}
		you = append(you, workItem{Verb: workVerbOf(it), Key: it.Key, Who: it.Agent, Text: text, At: it.At})
	}
	for _, g := range in.reqs.groups[secOwed] {
		for _, th := range g.Threads {
			if th.Kind == kindChallenge { // a gate on the person: For you's review row
				continue
			}
			you = append(you, workItem{Verb: verbAnswer, Key: threadKey(th), Who: th.From, Text: th.Subject, At: th.At, Req: th.Request})
		}
	}
	owed := owedTasks(you)
	if in.plan.loaded {
		for _, r := range in.plan.rows {
			if youDecides(r, owed) {
				you = append(you, workItem{Verb: verbDecide, Key: "plan:" + r.Task.ID, Who: plan.Person,
					Text: r.Task.Title, At: msTime(r.LastFact), Plan: r.Task.ID})
			}
		}
	}
	return you
}

// owedTasks are the board tasks the person owes: their answer row stands
// for their plan task.
func owedTasks(you []workItem) map[string]bool {
	owed := map[string]bool{}
	for _, it := range you {
		if it.Req != nil {
			owed[it.Req.Task] = true
		}
	}
	return owed
}

// youDecides: a plan task of the person's that waits on them, nothing
// blocking it, its ask not the row, and not already the request they answer.
func youDecides(r plan.Row, owed map[string]bool) bool {
	if r.Task.Board != "" && owed[r.Task.Board] && r.State != plan.Done {
		return false // listed once, as the request the person answers (reviewer-codex)
	}
	return r.Task.Owner == plan.Person && r.State == plan.Waiting && r.Ask == ""
}

func workOf(in workInput) workModel {
	var w workModel
	w.You = youOf(in)
	links := planLinks(in.plan)
	owed := owedTasks(w.You)
	w.Planned = in.plan.loaded
	if in.plan.loaded {
		for _, r := range in.plan.rows {
			switch {
			case r.Task.Board != "" && owed[r.Task.Board] && r.State != plan.Done:
				// listed once, as the request the person answers (reviewer-codex)
			case r.State == plan.Done:
				w.Done++
			case youDecides(r, owed):
				// YOU's decide row (youOf)
			case r.State == plan.Upcoming:
				w.Next = append(w.Next, workItem{Key: "plan:" + r.Task.ID, Who: r.Task.Owner, Text: r.Task.Title,
					Plan: r.Task.ID, After: r.WaitingOn, Req: boardRequest(in.requests, r.Task.Board)})
			}
		}
	}
	for i := range in.requests {
		r := in.requests[i]
		if !r.Tracked || r.State != "requested" {
			continue
		}
		if in.reqs.self != "" && target(r) == in.reqs.self { // owed by the person: YOU's answer row (reviewer-codex)
			continue
		}
		if _, named := links[r.Task]; named {
			continue
		}
		at := r.Created
		if at.IsZero() {
			at = r.Updated
		}
		w.Next = append(w.Next, workItem{Key: "req:" + r.Task, Who: target(r), Text: r.Task, At: at, Req: &r})
	}
	w.Between = in.reqs.count(secTracked) + in.reqs.count(secReviews) + in.reqs.count(secDirectives)
	w.Team, w.Idle = teamOf(in, links)
	w.IdeasErr = in.ideasErr
	for _, it := range in.ideas {
		if it.State == bus.IdeaToDiscuss && !ideaPlanned(it.ID, it.Title, in.plan) {
			w.Ideas = append(w.Ideas, workIdea{ID: it.ID, Title: it.Title, By: it.By})
		}
	}
	w.NotesErr = in.notesErr
	for _, q := range in.notes {
		if !ideaPlanned(q.ID, q.Title, in.plan) && !noteHasIdea(q, in.ideas) {
			w.Ideas = append(w.Ideas, workIdea{ID: q.ID, Title: q.Title, Path: q.Path})
		}
	}
	return w
}

// boardRequest is the tracked request on a board task, nil when none.
func boardRequest(reqs []request, task string) *request {
	if task == "" {
		return nil
	}
	for i := range reqs {
		if reqs[i].Tracked && reqs[i].Task == task {
			r := reqs[i]
			return &r
		}
	}
	return nil
}

// teamOf is TEAM: the agents at work, then the idle ones' names. The person
// and an agent never seen are left out.
func teamOf(in workInput, links map[string]planLink) ([]teamRow, []string) {
	names, _ := visibleAgents(in.agents, in.pilot, false, in.now)
	reviewers := map[string][]teamGate{} // challenger -> its reviewers
	reviewing := map[string][]teamGate{}
	for _, n := range names {
		for ref, meta := range in.agents[n].gates {
			g := bus.ParseGateMeta(meta)
			subject := g.Subject
			if subject == "" {
				subject = textfmt.OneLine(g.Text)
			}
			since := bus.IDTime(ref)
			reviewing[n] = append(reviewing[n], teamGate{Who: g.Challenger, Subject: subject, Since: since})
			if g.Challenger != "" {
				reviewers[g.Challenger] = append(reviewers[g.Challenger], teamGate{Who: n, Subject: subject, Since: since})
			}
		}
	}
	var team []teamRow
	var idle []string
	for _, n := range names {
		a := in.agents[n]
		_, word, _, _ := stateLook(a)
		row := teamRow{Agent: n, Word: word, Message: a.message, Reviewing: sortGates(reviewing[n]), Reviewers: sortGates(reviewers[n])}
		var inReview *request // its request in review: shown only while it works (work-view-polish §1)
		for i := range in.requests {
			r := in.requests[i]
			if !r.Tracked || reqOwner(r) != n {
				continue
			}
			if r.State == "accepted" {
				row.Task = &r
				row.Plan = links[r.Task].id
				break
			}
			if r.State == "review" && inReview == nil {
				inReview = &r
			}
		}
		free := word == "idle" || word == "done" || word == "answered"
		switch {
		case word != "working" && !free:
			// waiting, blocked, held or paused: neither, whatever it holds
			// (the Agents panel says which; a wait on the person is YOU's;
			// reviewer-codex)
		case word == "working" || row.Task != nil || len(row.Reviewing) > 0:
			if row.Task == nil && inReview != nil && word == "working" { // work in review is not in hand: an idle agent stays free
				row.Task, row.Plan = inReview, links[inReview.Task].id
			}
			team = append(team, row) // at work
		default:
			idle = append(idle, n) // free: it can take a request
		}
	}
	// By name, whatever the states and gates (the person, 2026-11-11): a row
	// keeps its place between redraws, in the list and the Kanban alike.
	sort.Slice(team, func(i, j int) bool { return team[i].Agent < team[j].Agent })
	sort.Strings(idle)
	return team, idle
}

func sortGates(gs []teamGate) []teamGate {
	sort.Slice(gs, func(i, j int) bool {
		if !gs[i].Since.Equal(gs[j].Since) {
			return gs[i].Since.Before(gs[j].Since)
		}
		return gs[i].Who < gs[j].Who
	})
	return gs
}

// ideaWords are a title's words, lowercased, for the dedupe.
var ideaWords = regexp.MustCompile(`[a-z0-9]+`)

func ideaKey(s string) string {
	s = strings.TrimSpace(s)
	if rest, ok := strings.CutPrefix(s, "Decide:"); ok {
		s = rest
	}
	return strings.Join(ideaWords.FindAllString(strings.ToLower(s), -1), " ")
}

// ideaPlanned says a plan task covers the idea (Q2: an idea never shows
// twice): a task whose board or id names the idea's id, or whose title,
// without "Decide:", is the idea's title.
func ideaPlanned(id, title string, p planState) bool {
	if !p.loaded {
		return false
	}
	key := ideaKey(title)
	for _, r := range p.rows {
		if r.Task.Board == id || r.Task.ID == id || (key != "" && ideaKey(r.Task.Title) == key) {
			return true
		}
	}
	return false
}

// noteHasIdea says a broker idea already stands for the note, whatever its
// state (a decided or dropped idea has been discussed): its id, its title,
// or its source is the note's path.
func noteHasIdea(q memory.Question, ideas []bus.Idea) bool {
	key := ideaKey(q.Title)
	for _, it := range ideas {
		if it.ID == q.ID || it.Source == q.Path || (key != "" && ideaKey(it.Title) == key) {
			return true
		}
	}
	return false
}
