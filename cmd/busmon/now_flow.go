package main

import (
	"cmp"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
)

// The Flow line (busmon-future §5): the open rows by stage, and the queue
// of each reviewer, counted from what nowOf already built (no read).

// Flow's reviewer thresholds: the two the mock-up showed the person ("file
// de plus de 3, attente de plus d'une heure"). Constants, not settings.
const (
	flowQueueWarn = 3
	flowAgeWarn   = time.Hour
	flowReviewsAt = 100 // below this width the reviews part goes first
)

// nowFlow is the Flow line's counts.
type nowFlow struct {
	Build, Review, MergeReady, Blocked int
	Reviewers                          []flowReviewer // the warned first, then by count, then by name
}

// flowReviewer is one reviewer's queue: the open gates between agents on
// it, the oldest one's age, and whether it is marked.
type flowReviewer struct {
	Name   string
	Open   int
	Oldest time.Duration // 0 when no gate's time can be read
	Warn   bool
}

// flow counts rows by stage and each reviewer's open gates. A row counts in
// every stage it is in (a review whose PR is merge-ready is both); system
// rows are the alert line's, done rows none.
func (b *nowBuilder) flow(rows []nowRow) nowFlow {
	var f nowFlow
	for _, r := range rows {
		if r.System || r.Section == nowDone {
			continue
		}
		state := ""
		if r.request != nil {
			state = r.request.State
		}
		for _, rec := range r.Records {
			if rec.Kind == "board" && rec.Word == "working" {
				state = cmp.Or(state, "working")
			}
		}
		switch {
		case state == "accepted" || state == "working":
			f.Build++
		case state == "review" && (r.State == "review" || strings.HasPrefix(r.State, "review ")):
			// as the row reads (an open gate, or a verdict count): the board's
			// word alone is no review, it outlives a merge; that row is an
			// unclosed review, counted blocked (busmon-agy-fixes-1)
			f.Review++
		}
		if r.Mergeable {
			f.MergeReady++
		}
		if r.Section == nowAttention {
			f.Blocked++
		}
	}
	for _, name := range slices.Sorted(maps.Keys(b.in.agents)) {
		if name == b.in.self {
			continue
		}
		var rv flowReviewer
		var oldest time.Time
		for ref, meta := range b.in.agents[name].gates {
			if g := bus.ParseGateMeta(meta); g.Challenger == b.in.self { // the person's own: Needs you's, no queue
				continue
			}
			rv.Open++
			if at := b.gateAt(name, ref); !at.IsZero() && (oldest.IsZero() || at.Before(oldest)) {
				oldest = at
			}
		}
		if rv.Open == 0 {
			continue
		}
		rv.Name = name
		if !oldest.IsZero() {
			rv.Oldest = b.in.now.Sub(oldest)
		}
		rv.Warn = rv.Open > flowQueueWarn || rv.Oldest > flowAgeWarn
		f.Reviewers = append(f.Reviewers, rv)
	}
	slices.SortStableFunc(f.Reviewers, func(a, b flowReviewer) int {
		switch {
		case a.Warn != b.Warn:
			if a.Warn {
				return -1
			}
			return 1
		case a.Open != b.Open:
			return b.Open - a.Open
		}
		return strings.Compare(a.Name, b.Name)
	})
	return f
}

// flowLine is the Flow line at width: the stages, then the reviews; below
// 100 columns the reviews go first, then the stage words shorten to their
// first letter.
func flowLine(f nowFlow, width int) Line {
	stages := func(short bool) Line {
		l := Line{{Text: "Flow   ", Role: RoleText, Bold: true}}
		for i, st := range []struct {
			word string
			n    int
			role Role
		}{{"build", f.Build, RoleText}, {"review", f.Review, RoleDim}, {"merge-ready", f.MergeReady, RoleOK}, {"blocked", f.Blocked, RoleText}} { // step 1b §7: green only for ready, no blue
			if i > 0 {
				l = append(l, Seg{Text: " " + GlyphStage + " ", Role: RoleMuted})
			}
			word := st.word
			if short {
				word = word[:1]
			}
			role := st.role
			if st.n == 0 {
				role = RoleMuted
			}
			l = append(l, Seg{Text: word + " ", Role: RoleMuted}, Seg{Text: strconv.Itoa(st.n), Role: role})
		}
		return l
	}
	l := stages(false)
	if len(f.Reviewers) > 0 && width >= flowReviewsAt {
		r := Line{{Text: "    reviews: ", Role: RoleMuted}}
		for i, rv := range f.Reviewers {
			if i > 0 {
				r = append(r, Seg{Text: " " + GlyphNone + " ", Role: RoleMuted})
			}
			text := rv.Name + " " + strconv.Itoa(rv.Open)
			role := RoleText
			if rv.Warn {
				text += " " + GlyphWarn
				if rv.Oldest > 0 {
					text += " " + humanAge(rv.Oldest)
				}
			}
			r = append(r, Seg{Text: text, Role: role}) // orange is the person's alone (step 1b §7)
		}
		if l.Width()+r.Width() <= width {
			l = append(l, r...)
		}
	}
	if l.Width() > width {
		l = stages(true)
	}
	return FitLine(l, width)
}

// nowFirstLine is s's first non-blank line, trimmed.
func nowFirstLine(s string) string {
	for _, line := range strings.Split(s, "\n") {
		if t := strings.TrimSpace(line); t != "" {
			return t
		}
	}
	return ""
}
