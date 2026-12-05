package plan

import (
	"slices"
	"strconv"
	"strings"
)

// EventKind is a kind of timeline event (plan-lifecycle §B7, the mini
// timeline), in the spec's order of kinds, which also breaks a tie in time.
type EventKind string

const (
	EventRequested EventKind = "requested"
	EventAccepted  EventKind = "accepted"
	EventPR        EventKind = "pr" // the PR opened (delivered, or linked)
	EventReview    EventKind = "review"
	EventApproved  EventKind = "approved"
	EventRejected  EventKind = "rejected"
	EventWaiting   EventKind = "waiting" // on the person, from At to now
	EventCIRed     EventKind = "ci-red"
	EventCIGreen   EventKind = "ci-green"
	EventMerged    EventKind = "merged"
	EventDone      EventKind = "done"
)

var eventOrder = []EventKind{EventRequested, EventAccepted, EventPR, EventReview, EventApproved, EventRejected,
	EventWaiting, EventCIRed, EventCIGreen, EventMerged, EventDone}

// Event is one fact of a task's timeline: when (Unix ms), what, who (an
// agent or reviewer, "" none), and its text (a PR number, CI's checks).
type Event struct {
	At   int64
	Kind EventKind
	Who  string
	Text string
}

// Timeline is r's events, oldest first, from the facts Derive reads: its
// linked requests (requested, accepted, review asked, PR delivered,
// merged), a PR linked by hand, its verdicts, CI from the merge queue,
// done; the wait on the person last, while it lasts. Pure: no I/O.
func Timeline(r Row, in Inputs) []Event {
	t := r.Task
	fact := in.Facts[t.ID]
	var out []Event
	add := func(at int64, k EventKind, who, text string) {
		if at > 0 {
			out = append(out, Event{At: at, Kind: k, Who: who, Text: text})
		}
	}
	pr := false
	for _, l := range Links(t, fact, in) {
		e, ok := in.Board[l.Task]
		if l.Task == "" || !ok {
			continue
		}
		if q := e.Request; q != nil {
			add(q.CreatedAt, EventRequested, q.From, "")
			add(q.AcceptedAt, EventAccepted, q.Target, "")
			if d := q.Delivered; d != nil && d.PR > 0 {
				add(d.At, EventPR, e.Owner, "#"+strconv.Itoa(d.PR))
				pr = pr || d.At > 0
			}
			if _, at, ok := mergedHead(q); ok {
				add(at, EventMerged, "", "")
			}
		}
		if e.State == "review" {
			add(e.Updated*1000, EventReview, e.Owner, "")
		}
	}
	if !pr && fact.PR > 0 {
		add(fact.Linked, EventPR, "", "#"+strconv.Itoa(fact.PR))
	}
	for _, v := range subjectsVerdicts(t, fact, in) {
		switch v.Decision {
		case "approve":
			add(v.TS, EventApproved, v.Reviewer, "")
		case "reject":
			add(v.TS, EventRejected, v.Reviewer, "")
		}
	}
	if it := queuedFor(t, in.Merge); it != nil { // the merge queue's item, as derive reads it
		switch {
		case it.CI == "red" || len(it.CIRed) > 0:
			text := "CI red"
			if len(it.CIRed) > 0 {
				text += ": " + strings.Join(it.CIRed, ", ")
			}
			add(it.ApprovedAt, EventCIRed, "", text)
		case it.CI == "green":
			add(it.ApprovedAt, EventCIGreen, "", "CI green")
		}
	}
	if r.State == Done {
		add(r.DoneAt, EventDone, "", "")
	}
	slices.SortStableFunc(out, func(a, b Event) int {
		if a.At != b.At {
			return int(max(-1, min(1, a.At-b.At)))
		}
		return slices.Index(eventOrder, a.Kind) - slices.Index(eventOrder, b.Kind)
	})
	if r.State == Waiting { // the current condition: last, whatever its start
		start := r.LastFact
		if a := openAsk(t.ID, in.Asks); a != nil {
			start = a.CreatedAt
		}
		add(start, EventWaiting, "", "")
	}
	return out
}
