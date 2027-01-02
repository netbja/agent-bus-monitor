package main

import "slices"

// The shell's screen (busmon Charm spec, "The screen"): a two-line header,
// For you and Agents on top, Activity/Board/Work/Plan as one tabbed panel,
// the input line and the footer. Pure geometry, like computeLayout.

// lowerTabs are the tabbed panel's tabs, in key order (1, 2, 3): Now, Plan
// and Activity (busmon-three-tabs §3).
var lowerTabs = []PanelID{PanelNow, PanelPlan, PanelActivity}

// narrowPanels are the narrow tier's views, in Tab and digit order: the
// three tabs keep their numbers, Agents follows as 4 (the person, Q5; For
// you is gone, busmon-future §4.3).
var narrowPanels = []PanelID{PanelNow, PanelPlan, PanelActivity, PanelAgents}

// tabbedPanels are the lower panel's lists: its tabs.
var tabbedPanels = slices.Clone(lowerTabs)

// shellPanels are every list the shell fills: the views and V's release
// list over the Plan tab.
var shellPanels = append(slices.Clone(narrowPanels), PanelReleases)

// shellCounts is what the shell's layout needs to know about the content.
type shellCounts struct {
	Agents    int        // the strip's rows, an opened agent's lines counted
	View      agentsView // the strip's view (agents_view.go)
	More      bool       // its columns are named (X): one row more
	Composing bool       // narrow shows the input row only while composing
}

// shellLayout is every zone of one screen size. Lower is the tabbed panel's
// frame (wide, medium) or the one view (narrow); Active is the panel in it.
type shellLayout struct {
	Tier          Tier
	Header, Tabs  Rect // Tabs: narrow only
	Agents, Lower Rect
	Input, Footer Rect
	AgentRows     int
	Active        PanelID
	Visible       []PanelID // focus order
	// Side is V's release list over the Plan tab (plan-lifecycle r7
	// §B10.6), zero when closed.
	Side Rect
	// Chat is the chat's place beside the page (chat_beside.go), zero when it
	// is closed or over the page: every other zone but the header is left of it.
	Chat Rect
	// Banner is the row under the header for a stopped project reached by a
	// switch (project-switch-ux item 1); zero otherwise.
	Banner Rect
	// Drain is the row of the agents' update under it, when an alert more urgent
	// has the Banner (drain_row.go); zero otherwise.
	Drain Rect
}

// withBanner is l, laid out one row shorter, with the row under the header
// given to the banner: every frame below the header moves down one row.
func withBanner(l shellLayout) shellLayout {
	if l.Tier == TierTooSmall {
		return l
	}
	top := l.Header.Y + l.Header.H
	for _, r := range []*Rect{&l.Tabs, &l.Agents, &l.Lower, &l.Input, &l.Footer, &l.Side} {
		if r.H > 0 && r.Y >= top {
			r.Y++
		}
	}
	l.Banner = Rect{0, top, l.Header.W, 1}
	return l
}

// belowHeader is the first row under the header and the alert line: where
// the Plan full screen starts (P, plan-lifecycle r7 §B10.5).
func (l shellLayout) belowHeader() int {
	if l.Drain.H > 0 {
		return l.Drain.Y + l.Drain.H
	}
	if l.Banner.H > 0 {
		return l.Banner.Y + l.Banner.H
	}
	return l.Header.Y + l.Header.H
}

// releasesWidth is the release list's width over a zone w cells wide:
// half of it, between 32 and 56 cells, inside its border.
func releasesWidth(w int) int { return min(clamp(w/2, 32, 56), w-4) }

// withReleases lays V's release list over the Plan tab's zone, centred, one
// row and two cells inside its frame, after the Plan in the focus order so
// it draws over it and takes its clicks (plan-lifecycle r7 §B10.6); the
// Plan keeps its whole zone. Too small a zone (under 36 x 7) shows none.
func withReleases(l shellLayout) shellLayout {
	r := l.Lower
	if l.Active != PanelPlan || r.W < 36 || r.H < 7 {
		return l
	}
	w, h := releasesWidth(r.W), min(r.H-2, 20)
	l.Side = Rect{r.X + (r.W-w)/2, r.Y + 1 + (r.H-2-h)/2, w, h}
	l.Visible = append(slices.Clone(l.Visible), PanelReleases)
	return l
}

const (
	minShellLower     = 8 // the tabbed panel at the wide tier
	minShellLowerMed  = 6
	shellHeaderHeight = 2
)

// shellLayoutFor decides the shell's geometry. view is the narrow tier's
// panel; tab is the tabbed panel's active tab.
func shellLayoutFor(w, h int, c shellCounts, view, tab PanelID) shellLayout {
	if w < minWidth || h < minHeight {
		return shellLayout{Tier: TierTooSmall}
	}
	if !isLowerTab(tab) {
		tab = PanelActivity
	}
	if w >= wideMinWidth {
		if l, ok := shellWide(w, h, c, tab); ok {
			return l
		}
	}
	if w >= mediumMinWidth {
		if l, ok := shellMedium(w, h, c, tab); ok {
			return l
		}
	}
	return shellNarrow(w, h, c, view)
}

func isLowerTab(p PanelID) bool {
	return p == PanelNow || p == PanelActivity || p == PanelPlan
}

// agentsStrip is the agents' strip in avail rows of which the page keeps
// least: its rows, its height, and what it takes with the empty line under it.
// Its line alone when the view is one line, or when no row fits: the view
// never changes the tier.
func agentsStrip(c shellCounts, avail, least int) (rows, h, top int) {
	over := 2 // the line, the empty one
	if c.More {
		over++
	}
	rows = min(agentRowsFor(c.Agents, avail, over), avail-least-over)
	if c.View == agentsLine || rows < 1 {
		return 0, 1, 1
	}
	return rows, rows + over - 1, rows + over
}

func shellWide(w, h int, c shellCounts, tab PanelID) (shellLayout, bool) {
	const fixed = shellHeaderHeight + 2 // header + input + footer
	avail := h - fixed
	rows, agentsH, topH := agentsStrip(c, avail, minShellLower)
	if avail-topH < minShellLower {
		return shellLayout{}, false
	}
	y := shellHeaderHeight
	return shellLayout{ // Agents the whole width: For you is gone (busmon-future §4.3)
		Tier:      TierWide,
		Header:    Rect{0, 0, w, shellHeaderHeight},
		Agents:    Rect{0, y, w, agentsH},
		Lower:     Rect{0, y + topH, w, avail - topH},
		Input:     Rect{0, h - 2, w, 1},
		Footer:    Rect{0, h - 1, w, 1},
		AgentRows: rows,
		Active:    tab,
		Visible:   []PanelID{PanelAgents, tab},
	}, true
}

func shellMedium(w, h int, c shellCounts, tab PanelID) (shellLayout, bool) {
	const fixed = shellHeaderHeight + 2 // header + input + footer
	avail := h - fixed
	rows, agentsH, topH := agentsStrip(c, avail, minShellLowerMed)
	lowerH := avail - topH
	if lowerH < minShellLowerMed {
		return shellLayout{}, false
	}
	y := shellHeaderHeight
	return shellLayout{ // For you's rows go to the lower tab (busmon-future §4.3)
		Tier:      TierMedium,
		Header:    Rect{0, 0, w, shellHeaderHeight},
		Agents:    Rect{0, y, w, agentsH},
		Lower:     Rect{0, y + topH, w, lowerH},
		Input:     Rect{0, h - 2, w, 1},
		Footer:    Rect{0, h - 1, w, 1},
		AgentRows: rows,
		Active:    tab,
		Visible:   []PanelID{PanelAgents, tab},
	}, true
}

// shellNarrow keeps today's narrow tier: one view at a time under a tab bar,
// the input only while composing; For you is the first view.
func shellNarrow(w, h int, c shellCounts, view PanelID) shellLayout {
	headerH := 1
	if h >= 12 {
		headerH = shellHeaderHeight
	}
	known := false
	for _, p := range shellPanels { // Requests too: Work's sub-view
		known = known || p == view
	}
	if !known {
		view = PanelNow
	}
	l := shellLayout{Tier: TierNarrow, Header: Rect{0, 0, w, headerH}, Footer: Rect{0, h - 1, w, 1}, Active: view}
	bottom := h - 1
	if c.Composing {
		l.Input = Rect{0, h - 2, w, 1}
		bottom = h - 2
	}
	top := headerH + 1
	if bottom-top < 3 { // composing on a tiny screen: the tab bar gives way first
		top = headerH
	} else {
		l.Tabs = Rect{0, headerH, w, 1}
	}
	r := Rect{0, top, w, bottom - top}
	switch view {
	case PanelAgents:
		l.Agents, l.AgentRows = r, r.H-2
	default:
		l.Lower = r
	}
	l.Visible = []PanelID{view}
	return l
}

// agentsFolded: the agents' strip is its line alone.
func (l shellLayout) agentsFolded() bool { return l.Agents.H == 1 && l.Tier != TierNarrow }

// rect is the frame of a panel on this layout (zero when hidden).
func (l shellLayout) rect(p PanelID) Rect {
	switch {
	case p == PanelAgents:
		return l.Agents
	case p == l.Active:
		return l.Lower
	case p == PanelReleases:
		return l.Side
	}
	return Rect{}
}
