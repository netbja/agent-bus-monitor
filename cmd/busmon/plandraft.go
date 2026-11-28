package main

import (
	"context"
	"fmt"
	"strings"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/internal/textfmt"
	"github.com/netbja/agent-bus-monitor/onboard"
	"github.com/netbja/agent-bus-monitor/plan"
)

// The draft in the Plan tab (onboarding §12.1, §12.3, §12.4, step c1; spec
// docs/superpowers/specs/2026-11-27-project-onboarding-design.md): a draft
// with no active plan is drawn in place of "no plan loaded", every task
// ◇ proposed, muted and italic. busmon reads {p}:plan:draft beside {p}:plan
// on the same tick and with the same error rule; it never calls
// TypedApproval: the approval state comes from the record's ask, which it
// already reads. It writes nothing for a draft. The draft over an active
// plan (§12.2) is step c2.

// draftReader is the draft's read; a reader without it shows none.
type draftReader interface {
	PlanDraft(ctx context.Context) (bus.PlanDraft, bool, error)
}

// draftView is the draft as the Plan tab shows it.
type draftView struct {
	has     bool
	rec     bus.PlanDraft
	file    plan.File
	fileOK  bool // the record's file parsed
	build   onboard.Build
	buildOK bool     // its build sheet parsed (none: false)
	ask     *bus.Ask // the record's ask as this tick read it; nil when not found
	stale   bool     // the last read failed: shown as last read
	// askUnread: the record names an ask no successful asks read has
	// returned yet (a re-draft read on a tick whose asks read failed).
	askUnread bool
}

// planTabDraftAsk is the banner's key in the tab's list.
const planTabDraftAsk = "draft:ask"

// proposedWhy is what +, - and d say on a draft (§12.1).
const proposedWhy = "proposed tasks cannot be prioritised or marked done"

// readDraft is the draft's read of a plan tick.
func readDraft(ctx context.Context, b busReader, r *planReads) {
	dr, ok := b.(draftReader)
	if !ok {
		return
	}
	r.draftPolled = true
	r.draft, r.hasDraft, r.draftErr = dr.PlanDraft(ctx)
}

// foldDraft merges the draft's read (a failed one keeps the last, marked)
// and resolves its ask from the tick's asks.
func (p *planState) foldDraft(r planReads, asks []bus.Ask, asksErr error) {
	if r.draftPolled {
		switch {
		case r.draftErr != nil:
			p.failed["draft"], p.draft.stale = true, p.draft.has
		case !r.hasDraft:
			p.draft, p.failed["draft"] = draftView{}, false
		default:
			p.failed["draft"] = false
			d := draftView{has: true, rec: r.draft}
			if f, err := plan.Parse([]byte(r.draft.File)); err == nil {
				d.file, d.fileOK = f, true
			}
			if r.draft.Build != "" {
				if b, err := onboard.ParseBuild([]byte(r.draft.Build)); err == nil {
					d.build, d.buildOK = b, true
				}
			}
			if a := p.draft.ask; a != nil && a.ID == r.draft.Ask { // only the record's own ask (reviewer-codex on c1)
				d.ask = a
			}
			d.askUnread = d.ask == nil && asksErr != nil
			p.draft = d
		}
	}
	if !p.draft.has || asksErr != nil {
		return // the ask kept with the last good asks read
	}
	p.draft.ask, p.draft.askUnread = nil, false
	if a, ok := findAsk(asks, p.draft.rec.Ask); ok {
		p.draft.ask = &a
	}
}

// draftBanner is the banner's state (§12.1, §12.3): awaiting the person's
// typed yes, or what follows their answer; waiting says the person is to act.
func draftBanner(d draftView) (text string, waiting bool) {
	if d.ask == nil && d.askUnread {
		return "ask " + d.rec.Ask + ": not read yet", false
	}
	if d.ask == nil {
		return "ask " + d.rec.Ask + " not found: the architect asks again (plan draft)", false
	}
	var ans *bus.AskAnswer
	for _, q := range d.ask.Questions {
		if q.ID == d.rec.QID {
			ans = q.Answer
		}
	}
	switch {
	case ans != nil && !ans.Withdrawn && ans.Choice == "yes":
		return "approved: master loads it", false
	case ans != nil && !ans.Withdrawn && ans.Choice == "later":
		return "postponed (later)", false
	case ans != nil && !ans.Withdrawn: // no, or the person's own words
		return "the architect is revising it", false
	case d.ask.State == "open":
		return "inactive " + GlyphNone + " awaiting typed=yes", true
	}
	return "ask " + d.ask.State + ": the architect asks again (plan draft)", false
}

// draftCols are the rows' column widths at this width and tier: the id and
// owner columns, and whether the check and after columns are drawn (the
// check from the medium tier, after at the wide one).
type draftCols struct {
	id, owner    int
	check, after bool
}

func draftColsOf(d draftView, width int, tier Tier) draftCols {
	c := draftCols{check: tier != TierNarrow, after: tier == TierWide && width >= 140}
	for _, t := range d.file.Tasks {
		c.id = max(c.id, Width(Preview(t.ID)))
		c.owner = max(c.owner, Width(draftOwner(t)))
	}
	c.id = min(c.id, 24)
	return c
}

func draftOwner(t plan.Task) string {
	if t.Owner == plan.Person {
		return GlyphHuman + " you"
	}
	return clip(t.Owner, 14)
}

// draftRow is one proposed task, muted and italic: ◇, its id, its title,
// its owner, and by the width its check and its after list.
func draftRow(d draftView, t plan.Task, selected bool, width int, tier Tier, c draftCols) Line {
	it := func(s string) Seg { return Seg{Text: s, Role: RoleMuted, Italic: true} }
	head := append(planMark(selected), it("◇ "), it(padRight(clip(Preview(t.ID), c.id), c.id)+"  "))
	tail := Line{it("  " + padRight(draftOwner(t), c.owner))}
	if c.check {
		tail = append(tail, it("  "+padRight(clip(Preview(t.Check), 36), 36)))
	}
	if c.after && len(t.After) > 0 {
		tail = append(tail, it("  after "+strings.Join(t.After, ", ")))
	}
	titleW := max(8, width-head.Width()-tail.Width()-1)
	return FitLine(append(append(head, it(padRight(clip(Preview(t.Title), titleW), titleW))), tail...), width)
}

// draftGroups are the draft's tasks by group, in the file's group order, the
// tasks of no listed group last under "Other".
func draftGroups(f plan.File) []struct {
	title string
	tasks []plan.Task
} {
	type g = struct {
		title string
		tasks []plan.Task
	}
	var out []g
	at := map[string]int{}
	for _, gr := range f.Groups {
		at[gr.ID] = len(out)
		out = append(out, g{title: gr.Title})
	}
	other := -1
	for _, t := range f.Tasks {
		i, ok := at[t.Group]
		if !ok {
			if other < 0 {
				other = len(out)
				out = append(out, g{title: "Other"})
			}
			i = other
		}
		out[i].tasks = append(out[i].tasks, t)
	}
	kept := out[:0]
	for _, x := range out {
		if len(x.tasks) > 0 {
			kept = append(kept, x)
		}
	}
	return kept
}

// fillPlanDraft fills the tab with the draft alone (§12.1).
func (m *Model) fillPlanDraft(lower int) {
	d, l := m.snap.planState.draft, &m.lists.plan
	title := Line{{Text: "Plan", Role: RoleText}, {Text: "  DRAFT " + Preview(d.rec.Plan), Role: RoleAttention, Bold: true}}
	banner, waiting := draftBanner(d)
	label := draftLabel(d, waiting, lower)
	bannerRole := RoleMuted
	if waiting {
		bannerRole = RoleAttention // the waiting role, as For you's
	}
	head := Line{{Text: "DRAFT " + GlyphNone + " " + banner, Role: bannerRole, Bold: waiting}, {Text: "   " + GlyphHuman + " ask " + d.rec.Ask, Role: bannerRole}}
	if m.layout.Tier != TierNarrow {
		head = append(head, Seg{Text: "   enter answers", Role: RoleDim})
	}
	items := []ListItem{{}, {Key: planTabDraftAsk, Line: FitLine(head, lower), Selectable: true}, {}}
	if !d.fileOK {
		items = append(items, ListItem{Line: Line{{Text: "the draft's file does not parse: the architect re-drafts (plan draft)", Role: RoleError}}})
	} else {
		cols := draftColsOf(d, lower, m.layout.Tier)
		for _, g := range draftGroups(d.file) {
			items = append(items, ListItem{Line: Line{{Text: padRight(Preview(g.title), 18), Role: RoleText, Bold: true}, {Text: fmt.Sprintf(" 0/%d", len(g.tasks)), Role: RoleMuted}}, Wide: true})
			for _, t := range g.tasks {
				items = append(items, ListItem{Key: planTabTask + t.ID, Line: dropCells(draftRow(d, t, false, lower+listGutter, m.layout.Tier, cols), listGutter), Selectable: true})
			}
		}
	}
	if d.stale {
		items = append(items, ListItem{Line: Line{{Text: "the draft's last read failed: shown as last read", Role: RoleMuted}}})
	}
	l.SetItems(items)
	if l.Selected() == "" {
		l.First()
	}
	l.SetFrame(m.lowerTitle(PanelPlan, title), label)
	keysLine := Line{{Text: "↑↓ select  enter task  " + GlyphNone + "  " + proposedWhy, Role: RoleMuted}}
	if m.layout.Tier == TierNarrow {
		keysLine = Line{{Text: "↑↓  enter task (check, BUILD.md)", Role: RoleMuted}}
	}
	if _, detail := planTabWidths(lower, m.layout.Tier); detail {
		l.SetBottom(planDetailRows)
	} else {
		l.SetBottom(0)
	}
	l.SetFooter(keysLine)
}

// draftLabel is the frame's right side: path@commit, tasks, checks, and
// "awaits your yes" while it does. What the tabs leave (about width-60
// cells) takes the parts by importance, "awaits your yes" first, the path
// last (§12.1: clipped so that "awaits your yes" stays).
func draftLabel(d draftView, waiting bool, width int) Line {
	type part struct {
		text string
		rank int // lower is kept first
	}
	parts := []part{{d.rec.Path + "@" + short7(d.rec.Commit), 3}, {planTasks(len(d.file.Tasks)), 1}}
	if d.file.Checks == plan.ChecksRequired {
		parts = append(parts, part{"checks required", 2})
	}
	if waiting {
		parts = append(parts, part{"awaits your yes", 0})
	}
	sep := " " + GlyphNone + " "
	budget := width - 60
	for drop := 3; drop >= 0; drop-- {
		var kept []string
		for _, p := range parts {
			if p.rank <= drop {
				kept = append(kept, p.text)
			}
		}
		if s := strings.Join(kept, sep); Width(s) <= budget || drop == 0 {
			if Width(s) > budget {
				return nil // not even "awaits your yes" fits: the banner says it
			}
			return Line{{Text: s, Role: RoleMuted}}
		}
	}
	return nil
}

// draftStrip is the selected task's detail under the list, and the build
// sheet's summary (§12.1): a rule, the task, the build sheet.
func draftStrip(d draftView, task string, width int) []Line {
	sep := Seg{Text: "  ", Role: RoleMuted}
	var tl Line
	if task == "" && d.ask != nil { // the banner selected: the question it asks
		for _, q := range d.ask.Questions {
			if q.ID == d.rec.QID {
				tl = Line{{Text: "question  ", Role: RoleMuted}, {Text: Preview(q.Question), Role: RoleText}}
			}
		}
	}
	for _, t := range d.file.Tasks {
		if t.ID != task {
			continue
		}
		tl = Line{{Text: Preview(t.ID), Role: RoleText, Bold: true}, sep, {Text: Preview(t.Title), Role: RoleText}}
		if t.Check != "" {
			tl = append(tl, sep, Seg{Text: "check ", Role: RoleMuted}, Seg{Text: Preview(t.Check), Role: RoleText})
		}
		if len(t.After) > 0 {
			tl = append(tl, sep, Seg{Text: "after ", Role: RoleMuted}, Seg{Text: strings.Join(t.After, ", "), Role: RoleText})
		}
		if s := t.ReviewSubject(); t.Review != "" {
			tl = append(tl, sep, Seg{Text: "review ", Role: RoleMuted}, Seg{Text: Preview(s), Role: RoleText})
		}
	}
	return []Line{planRule(width), FitLine(tl, width), FitLine(draftBuildLine(d), width)}
}

// draftBuildLine is the build sheet's summary on one line: the goal, the
// definition of done's count and first items, out of scope, the run line.
func draftBuildLine(d draftView) Line {
	if !d.buildOK {
		if d.rec.Build == "" {
			return Line{{Text: "BUILD.md  none with this draft", Role: RoleMuted}}
		}
		return Line{{Text: "BUILD.md  does not parse", Role: RoleError}}
	}
	b := d.build
	l := Line{{Text: "BUILD.md  ", Role: RoleMuted}, {Text: "Goal: " + Preview(textfmt.OneLine(b.Goal)), Role: RoleText},
		{Text: fmt.Sprintf(" %s Done when: %d checks", GlyphNone, len(b.DoD)), Role: RoleText}}
	if s := draftSection(b, "Out of scope"); s != "" {
		l = append(l, Seg{Text: " " + GlyphNone + " Out of scope: " + Preview(s), Role: RoleMuted})
	}
	if s := draftSection(b, "How to run"); s != "" {
		l = append(l, Seg{Text: " " + GlyphNone + " Run: " + Preview(s), Role: RoleMuted})
	}
	return l
}

// draftSection is a section of the build sheet's text, on one line.
func draftSection(b onboard.Build, heading string) string {
	return textfmt.OneLine(b.Sections[heading])
}

// draftTaskDetail is a proposed task's page (§12.1 at the narrow tier,
// §12.5): proposed, its fields, its check in full, and the build sheet.
func draftTaskDetail(d draftView, id string) (title string, body []Line, plain string) {
	var f fields
	add := func(k, v string) {
		if v != "" {
			f.add(k, S(RoleText, v))
		}
	}
	add("state", "proposed (the draft "+d.rec.Plan+", not active)")
	for _, t := range d.file.Tasks {
		if t.ID != id {
			continue
		}
		add("title", Preview(t.Title))
		owner := t.Owner
		if owner == plan.Person {
			owner = "you"
		}
		add("owner", owner)
		if c := t.Check; c != "" {
			v := []Seg{S(RoleText, Preview(c))}
			if Preview(c) != c {
				v = append(v, S(RoleAttention, "  "+checkAlteredNote))
			}
			f.add("check", v...)
		}
		add("after", strings.Join(t.After, ", "))
		for _, g := range d.file.Groups {
			if g.ID == t.Group {
				add("group", Preview(g.Title))
			}
		}
		if t.Review != "" {
			add("review", Preview(t.ReviewSubject()))
		}
	}
	if d.buildOK {
		add("BUILD.md", Preview(textfmt.OneLine(d.build.Goal)))
		items := make([]string, 0, len(d.build.DoD))
		for _, it := range d.build.DoD {
			items = append(items, it.ID+" "+it.Item)
		}
		add("done when", fmt.Sprintf("%d checks: %s", len(d.build.DoD), Preview(strings.Join(items, " · "))))
		add("out of scope", Preview(draftSection(d.build, "Out of scope")))
		add("run", Preview(draftSection(d.build, "How to run")))
	}
	var lines []string
	for _, l := range f.lines(1 << 20) {
		lines = append(lines, l.text())
	}
	body = f.lines(mdWidth)
	if len(body) == 0 {
		body = []Line{nil}
	}
	return "Plan " + GlyphNone + " DRAFT " + d.rec.Plan + " " + GlyphNone + " " + id, body, strings.Join(lines, "\n")
}
