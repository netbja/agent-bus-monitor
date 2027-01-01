package main

import (
	"cmp"
	"strings"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/internal/finedraw"
	"github.com/netbja/agent-bus-monitor/review"
)

// A tracked card's progress (board-plan-chat-r3 §3 C13, §3.1, D§PR5): eight
// lifecycle steps, each read from one field and never inferred from another.
// A step with no fact is ·, one whose source is silent ?, a red one ✗.

// stepMark is one step's state.
type stepMark uint8

const (
	stepNone    stepMark = iota // no fact
	stepYes                     // its field holds the fact
	stepUnknown                 // its source is silent: CI with no entry, merged on a task closed with no merge record
	stepRed                     // CI red
)

// stepGlyph is each mark as drawn.
var stepGlyph = map[stepMark]string{stepNone: GlyphNone, stepYes: GlyphDone, stepUnknown: "?", stepRed: GlyphCross}

// progressSteps are the steps, in the directive's order.
var progressSteps = [8]string{"accepted", "branch", "commits", "PR opened", "CI green", "review", "approved", "merged"}

// cardProgress is a card's eight marks, in progressSteps' order.
type cardProgress [8]stepMark

// filled is how many cells the bar fills: up to the last step with a ✓.
func (p cardProgress) filled() int {
	n := 0
	for i, s := range p {
		if s == stepYes {
			n = i + 1
		}
	}
	return n
}

// current is the step after the last ✓, the one under way (the last when
// every step is done).
func (p cardProgress) current() int { return min(p.filled(), len(p)-1) }

// progress is the request's steps, each from its one field (§3.1); its
// review and approved steps come from reviewSteps (now_model.go, which alone
// reads the review counter).
func (b *nowBuilder) progress(r request) cardProgress {
	var p cardProgress
	set := func(i int, ok bool) {
		if ok {
			p[i] = stepYes
		}
	}
	set(0, !r.Accepted.IsZero())
	set(1, cmp.Or(r.WorkBranch, r.ReqBranch, r.Branch) != "")
	set(2, r.Commit != "")
	item, hasItem := b.itemOfBranch(r)
	switch {
	case hasItem && item.Number > 0:
		p[3] = stepYes
	case hasItem: // the git fallback: a branch, not an opened PR
		p[3] = stepUnknown
	}
	head := cmp.Or(r.MergedHead, r.Commit) // the merge record's full head, else the recorded commit
	if hasItem {
		head = item.Head
	}
	p[4] = stepUnknown
	if e, ok := ciHistAt(b.in.ciHist, head); ok { // the history alone decides (§5)
		p[4] = map[bool]stepMark{false: stepYes, true: stepRed}[e.Red]
	} else if hasItem && item.CI == "green" {
		p[4] = stepYes
	} else if hasItem && item.CI == "red" {
		p[4] = stepRed
	}
	class := review.None
	if hasItem && item.Class != "" {
		class = review.Class(item.Class)
	}
	asked, approved := b.reviewSteps(r, review.Need(class).Approvals)
	set(5, asked)
	set(6, approved)
	switch {
	case r.MergedHead != "":
		p[7] = stepYes
	case r.State == "done": // closed with no merge record: the source is silent
		p[7] = stepUnknown
	}
	return p
}

// ciHistAt is the history's entry for head: {p}:cihist is keyed by full
// heads, a recorded commit may be short (request done --commit, 7-64 hex):
// a short head matches by prefix, one entry only (foureyes r1 F1).
func ciHistAt(hist map[string]bus.CIHistEntry, head string) (bus.CIHistEntry, bool) {
	if head == "" {
		return bus.CIHistEntry{}, false
	}
	if e, ok := hist[head]; ok {
		return e, true
	}
	var found bus.CIHistEntry
	n := 0
	for h, e := range hist {
		if strings.HasPrefix(h, head) {
			found, n = e, n+1
		}
	}
	return found, n == 1
}

// itemOfBranch is the merge item of the request's branch (§3.1: the item's
// Branch is the request's).
func (b *nowBuilder) itemOfBranch(r request) (item mergeItemView, ok bool) {
	for _, it := range b.in.merge.Items {
		if it.Branch != "" && (it.Branch == r.Branch || it.Branch == r.ReqBranch) {
			return mergeItemView{Number: it.Number, Head: it.Head, CI: it.CI, Class: it.Class}, true
		}
	}
	return mergeItemView{}, false
}

// mergeItemView is what the steps read of a merge item.
type mergeItemView struct {
	Number   int
	Head, CI string
	Class    string
}

// stepsBar is a card's bar: 8 cells, ▰ filled to the last ✓, ▱ the rest dim
// (# and - without UTF-8). It stands still, each filled cell in its step's
// shade of stepsRamp (dev-review §A.1 rule 6); below 256 colours the fill is
// one green.
func stepsBar(p cardProgress) Line {
	ascii, n := drawCaps().Mode == finedraw.ModeASCII, p.filled()
	l := Line{{Text: strings.Repeat(pick(ascii, "#", GlyphProgFull), n), Role: RoleOK},
		{Text: strings.Repeat(pick(ascii, "-", GlyphProgEmpty), len(p)-n), Role: RoleDim}}
	return inked(l, len(p), RoleOK, stepsRamp())
}

// stepsRamp is the bar's gradient: a light green on the first step to a dark
// one on "merged".
func stepsRamp() rampSpec {
	return rampSpec{g: finedraw.Ramp{th.Hue(RoleStepFirst, 100), th.Hue(RoleStepLast, 100)}, roles: []Role{RoleOK}}
}

// stepsCardLine is an In progress card's second line (D§PR5): its owner, the
// bar, the step under way; the card's words instead when the line has no
// room for the bar.
func stepsCardLine(c boardCard, p cardProgress, w int) (Line, markSpan) {
	var l Line
	if c.Owner != "" {
		l = Line{{Text: Preview(c.Owner) + " " + GlyphNone + " ", Role: RoleDim}}
	}
	var warn Line
	if len(c.Marks) > 0 {
		warn = Line{{Text: " " + GlyphWarn, Role: RoleAttention}}
	}
	mark := cardAttnMark(c)
	room := w - warn.Width()
	if mark != "" { // the step's name is cut before the mark is
		room -= 1 + Width(mark)
	}
	if l.Width()+len(p) > room {
		return cardBody(c, w)
	}
	l = append(append(l, stepsBar(p)...), Seg{Text: " " + progressSteps[p.current()], Role: RoleText})
	if l.Width() > room {
		l = FitLine(l, room)
	}
	return fitMarked(l, mark, warn, w)
}

// progressLines are the inspector's step lines: each step's mark and name,
// the step under way marked ▸ (D§PR5).
func progressLines(p cardProgress, w int) []Line {
	out := []Line{{{Text: "Progress", Role: RoleMuted, Bold: true}}}
	for i, st := range progressSteps {
		lead := "  "
		if i == p.current() && p[i] != stepYes {
			lead = GlyphCardFocus + " "
		}
		role := map[stepMark]Role{stepNone: RoleDim, stepYes: RoleOK, stepUnknown: RoleMuted, stepRed: RoleError}[p[i]]
		out = append(out, FitLine(Line{{Text: lead, Role: RoleAccent}, {Text: stepGlyph[p[i]], Role: role}, {Text: " " + st, Role: RoleText}}, w))
	}
	return out
}
