package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/mission"
	"github.com/netbja/agent-bus-monitor/plan"
)

// V's release list, an overlay over the Plan tab (the person's "Re: Plan
// tab, r3", item 5; a column until plan-lifecycle r7 §B10.6):
// the next release with its decided ideas, the current plan highlighted,
// then the past releases, newest first, with their date and their plan's
// planned tasks (a plan file says nothing of what was done). Its source is
// the project's checkout on this machine, read as it is: the release tags (vX.Y.Z) with their date, and docs/plans/*.json by
// plan name. No new store: a busmon with no checkout here lists the next
// and the current release only.

// releaseTag is one release tag and its date (YYYY-MM-DD).
type releaseTag struct{ Name, Date string }

// releaseData is what the checkout said: its release tags, newest first,
// and its plan files by plan name.
type releaseData struct {
	read  bool // a read has succeeded at least once
	err   bool // the last read failed: the kept tags may be old
	tags  []releaseTag
	plans map[string]plan.File
}

// releasesEvery is how often the checkout is read again: tags and plan
// files change at a release, not between two polls.
const releasesEvery = 5 * time.Minute

// releaseTagRe is a release tag: vMAJOR.MINOR.PATCH, nothing after.
var releaseTagRe = regexp.MustCompile(`^v\d+\.\d+\.\d+$`)

// localReleasesOf reads the project's checkout on this machine; nil when
// there is none (projectCheckout).
func localReleasesOf(project string, getenv func(string) string) func(context.Context) (releaseData, error) {
	root := projectCheckout(project, getenv)
	if root == "" {
		return nil
	}
	return func(ctx context.Context) (releaseData, error) { return readReleases(ctx, root) }
}

// readReleases is dir's release tags, newest first, and its plan files. A
// plan file that does not decode, or names no plan, is left out.
func readReleases(ctx context.Context, dir string) (releaseData, error) {
	out, err := mission.Git{Repo: dir}.Run(ctx, "for-each-ref", "--sort=-creatordate", "--format=%(refname:short)%09%(creatordate:short)", "refs/tags")
	if err != nil {
		return releaseData{}, err
	}
	d := releaseData{read: true, plans: map[string]plan.File{}}
	for _, line := range strings.Split(out, "\n") {
		name, date, ok := strings.Cut(strings.TrimSpace(line), "\t")
		if ok && releaseTagRe.MatchString(name) {
			d.tags = append(d.tags, releaseTag{Name: name, Date: date})
		}
	}
	files, _ := filepath.Glob(filepath.Join(dir, "docs", "plans", "*.json"))
	for _, path := range files {
		b, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		var f plan.File // as written then: an older plan may carry fields this one has not
		if json.Unmarshal(b, &f) != nil || f.Plan == "" {
			continue
		}
		d.plans[f.Plan] = f
	}
	return d, nil
}

// readReleasesDue reads the checkout when the last read is releasesEvery
// old, before the lock; a failed read keeps the last tags and flags it.
func readReleasesDue(ctx context.Context, st *shared, now time.Time) {
	st.mu.Lock()
	of, at := st.releasesOf, st.releasesAt
	st.mu.Unlock()
	if of == nil || (!at.IsZero() && now.Sub(at) < releasesEvery) {
		return
	}
	d, err := of(ctx)
	st.mu.Lock()
	defer st.mu.Unlock()
	st.releasesAt = now
	if err != nil {
		st.releases.err = true
		return
	}
	st.releases = d
}

// planOfTag is the plan a release tag closes: v0.28.0 closes v0.28; a
// patch closes none.
func planOfTag(tag string) (string, bool) {
	minor, patch, ok := strings.Cut(strings.TrimPrefix(tag, "v"), ".")
	if !ok {
		return "", false
	}
	mid, patch, ok := strings.Cut(patch, ".")
	if !ok || patch != "0" {
		return "", false
	}
	return "v" + minor + "." + mid, true
}

const (
	releaseNext     = "rel:next"    // the next release's row
	releaseCurrent  = "rel:current" // the current plan's row
	releaseTagKey   = "tag:"        // a past release's row: the prefix, then its tag
	releaseIdeas    = 5             // decided ideas listed under next, then "+N more"
	releaseLatest   = 5             // past releases one per line; the older ones by month (§B5)
	releaseMonthKey = "month:"      // a month's row: the prefix, then YYYY-MM
)

// decidedIdeas are the ideas decided and not yet started: the next
// release's, by id.
func decidedIdeas(ideas []bus.Idea) []bus.Idea {
	var out []bus.Idea
	for _, it := range ideas {
		if it.State == bus.IdeaDecided {
			out = append(out, it)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// releaseItemsOf are the column's rows, width cells wide (plan-lifecycle
// §B5): next and its decided ideas, the current plan, the releaseLatest
// latest past releases one per line, then the older ones grouped by month,
// one line each; the month open (YYYY-MM, "" none) lists its releases
// under its line.
func releaseItemsOf(s snapshot, now time.Time, width int, open string) []ListItem {
	sep := Seg{Text: "  ", Role: RoleMuted}
	ideas := decidedIdeas(s.ideas)
	next := Line{{Text: "next", Role: RoleText, Bold: true}, sep}
	switch {
	case s.ideasErr && len(ideas) == 0:
		next = append(next, Seg{Text: "ideas unreadable", Role: RoleMuted})
	case len(ideas) == 1:
		next = append(next, Seg{Text: "1 decided idea", Role: RoleMuted})
	default:
		next = append(next, Seg{Text: fmt.Sprintf("%d decided ideas", len(ideas)), Role: RoleMuted})
	}
	items := []ListItem{{Key: releaseNext, Line: FitLine(next, width), Selectable: true}}
	for i, it := range ideas {
		if i == releaseIdeas {
			items = append(items, ListItem{Line: Line{{Text: fmt.Sprintf("  +%d more", len(ideas)-i), Role: RoleMuted}}})
			break
		}
		items = append(items, ListItem{Line: FitLine(Line{{Text: "  " + GlyphIdea + " " + Preview(it.Title), Role: RoleMuted}}, width)})
	}
	if sum, ok := s.planState.summary(now); ok {
		cur := Line{{Text: GlyphDotFull + " " + Preview(sum.name), Role: RoleAccent, Bold: true}, sep,
			{Text: fmt.Sprintf("%d of %d %s", sum.done, sum.total, planDoneWord(s.planState)), Role: RoleText}, sep, {Text: "now", Role: RoleAccent}} // the summary's own words (board-v3-plan §2.5)
		items = append(items, ListItem{Key: releaseCurrent, Line: FitLine(cur, width), Selectable: true})
	}
	d := s.releases
	switch {
	case !d.read && d.err:
		items = append(items, ListItem{Line: Line{{Text: "past releases unreadable", Role: RoleMuted}}})
	case !d.read:
		items = append(items, ListItem{Line: Line{{Text: "no checkout here", Role: RoleMuted}}})
	}
	release := func(t releaseTag, indent string) ListItem {
		l := Line{{Text: indent + Preview(t.Name), Role: RoleText}, sep, {Text: Preview(t.Date), Role: RoleMuted}, sep}
		count := Seg{Text: GlyphEnDash, Role: RoleDim} // no plan file: never 0 (§B5)
		if name, ok := planOfTag(t.Name); ok {
			if f, ok := d.plans[name]; ok {
				count = Seg{Text: planTasks(len(f.Tasks)), Role: RoleMuted} // planned: a plan file holds no completion (reviewer-codex)
			}
		}
		return ListItem{Key: releaseTagKey + t.Name, Line: FitLine(append(l, count), width), Selectable: true}
	}
	for i, t := range d.tags {
		if i == releaseLatest {
			break
		}
		items = append(items, release(t, ""))
	}
	var months []string
	byMonth := map[string][]releaseTag{}
	for _, t := range d.tags[min(releaseLatest, len(d.tags)):] {
		mo := releaseMonth(t.Date)
		if _, ok := byMonth[mo]; !ok {
			months = append(months, mo) // newest first, as the tags
		}
		byMonth[mo] = append(byMonth[mo], t)
	}
	for _, mo := range months {
		var names []string
		for _, t := range byMonth[mo] {
			names = append(names, Preview(t.Name))
		}
		l := Line{{Text: releaseMonthLabel(mo) + ": ", Role: RoleText}, {Text: strings.Join(names, ", "), Role: RoleMuted}}
		items = append(items, ListItem{Key: releaseMonthKey + mo, Line: FitLine(l, width), Selectable: true})
		if mo == open {
			for _, t := range byMonth[mo] {
				items = append(items, release(t, "  "))
			}
		}
	}
	return items
}

// releaseMonth is a tag date's month, YYYY-MM; "" when the date is not one.
func releaseMonth(date string) string {
	t, err := time.Parse("2006-01-02", date)
	if err != nil {
		return ""
	}
	return t.Format("2006-01")
}

// releaseMonthLabel is a month as its line names it: "Oct 2026", or
// "undated".
func releaseMonthLabel(mo string) string {
	t, err := time.Parse("2006-01", mo)
	if err != nil {
		return "undated"
	}
	return t.Format("Jan 2006")
}

// releasesKey takes a key on the release list (§B5): esc closes the open
// month, its line selected, else the list (r7 §B10.6); done false otherwise.
func (m *Model) releasesKey(act Action) bool {
	if act != ActEscape {
		return false
	}
	if m.ui.releaseMonth == "" {
		m.toggleReleases()
		return true
	}
	mo := m.ui.releaseMonth
	m.ui.releaseMonth = ""
	m.refresh()
	m.lists.releases.Select(releaseMonthKey + mo)
	return true
}

// fillReleases fills V's release list; a no-op while it is closed.
func (m *Model) fillReleases() {
	l := &m.lists.releases
	if m.layout.Side.W == 0 {
		l.SetItems(nil)
		return
	}
	l.SetItems(releaseItemsOf(m.snap, m.now, max(0, m.layout.Side.W-2-listGutter), m.ui.releaseMonth))
	if l.Selected() == "" {
		l.First()
	}
	title := Line{{Text: "Releases", Role: RoleText}}
	var label Line
	if m.snap.releases.err {
		label = Line{{Text: "read failed", Role: RoleAttention}}
	}
	l.SetFrame(title, label)
	foot := "enter plan " + GlyphNone + " esc to the Plan"
	if m.ui.releaseMonth != "" { // a month open in place (§B5)
		foot = "enter open " + GlyphNone + " esc close"
	}
	l.SetFooter(Line{{Text: foot, Role: RoleMuted}})
}

// releasesShown says whether V's release list is open over the Plan
// (plan-lifecycle r7 §B10.6), while it holds the focus: a digit, Tab or a
// click elsewhere closes it.
func (m *Model) releasesShown() bool { return m.ui.releases && m.ui.focus == PanelReleases }

// toggleReleases is V: the release list opened over the Plan, its focus;
// again, closed, the focus back on the Plan.
func (m *Model) toggleReleases() {
	m.ui.releases = !m.releasesShown()
	if m.ui.releases {
		m.focusTab(PanelPlan)
		m.ui.focus = PanelReleases
	} else {
		m.ui.releaseMonth = ""
		m.ui.focus = PanelPlan
	}
	m.refresh()
}

// openRelease is Enter on the column: a release's plan, read only; on a
// month, that month opened or closed in place.
func (m *Model) openRelease(key string) tea.Cmd {
	if mo, ok := strings.CutPrefix(key, releaseMonthKey); ok {
		if m.ui.releaseMonth == mo {
			mo = ""
		}
		m.ui.releaseMonth = mo
		m.refresh()
		m.lists.releases.Select(key)
		return nil
	}
	width := m.readerWidth()
	s := m.snap
	switch {
	case key == releaseNext:
		body := []Line{{{Text: "The ideas decided for the next release, not started yet (F6 changes them).", Role: RoleMuted}}, nil}
		ideas := decidedIdeas(s.ideas)
		if len(ideas) == 0 {
			body = append(body, Line{{Text: "no decided idea", Role: RoleMuted}})
		}
		for _, it := range ideas {
			body = append(body, FitLine(Line{{Text: GlyphIdea + " " + Preview(it.ID), Role: RoleText, Bold: true}, {Text: "  " + Preview(it.Title), Role: RoleText}}, width))
		}
		return m.push(page{kind: ovRelease, key: key, title: "Next release " + GlyphNone + " read only", body: body, fixed: true})
	case key == releaseCurrent:
		if !s.planState.loaded {
			return nil
		}
		state := map[string]plan.Row{}
		for _, r := range s.planState.rows {
			state[r.Task.ID] = r
		}
		f := s.planState.file
		return m.push(page{kind: ovRelease, key: key, title: "Release " + Preview(f.Plan) + " " + GlyphNone + " current " + GlyphNone + " read only",
			body: releaseBody(f, func(t plan.Task) Seg {
				word, role := planStateWord(state[t.ID])
				return Seg{Text: word, Role: role}
			}, width), fixed: true})
	}
	tag, ok := strings.CutPrefix(key, releaseTagKey)
	if !ok {
		return nil
	}
	title := "Release " + Preview(tag) + " " + GlyphNone + " read only"
	name, ok := planOfTag(tag)
	f, has := s.releases.plans[name]
	if !ok || !has {
		what := "a patch release: its plan is its minor's"
		if ok {
			what = "no plan file for " + Preview(name) + " in docs/plans"
		}
		return m.push(page{kind: ovRelease, key: key, title: title, body: []Line{{{Text: what, Role: RoleMuted}}}, fixed: true})
	}
	return m.push(page{kind: ovRelease, key: key, title: title, body: releaseBody(f, nil, width), fixed: true})
}

// releaseBody is a plan file as a page: its goal, then each group's tasks
// (id, title, owner, and the state word when state is given), the tasks of
// no listed group last, under Other.
func releaseBody(f plan.File, state func(plan.Task) Seg, width int) []Line {
	body := []Line{{{Text: Preview(f.Goal), Role: RoleMuted}}, nil}
	groups := append([]plan.Group(nil), f.Groups...)
	listed := map[string]bool{}
	for _, g := range groups {
		listed[g.ID] = true
	}
	groups = append(groups, plan.Group{Title: "Other"})
	for _, g := range groups {
		var rows []Line
		for _, t := range f.Tasks {
			if t.Group != g.ID && (g.ID != "" || listed[t.Group]) {
				continue
			}
			l := Line{{Text: "  " + Preview(t.ID), Role: RoleText, Bold: true}, {Text: "  " + Preview(t.Title), Role: RoleText}, {Text: "  " + Preview(t.Owner), Role: RoleMuted}}
			if state != nil {
				l = append(l, Seg{Text: "  ", Role: RoleMuted}, state(t))
			}
			rows = append(rows, FitLine(l, width))
		}
		if len(rows) == 0 {
			continue
		}
		body = append(body, Line{{Text: Preview(g.Title), Role: RoleAccent, Bold: true}, {Text: "  " + planTasks(len(rows)), Role: RoleMuted}})
		body = append(body, rows...)
	}
	return body
}
