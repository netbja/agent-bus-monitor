package main

// Tier is the screen composition busmon picks from the terminal size (spec §3.1).
type Tier int

const (
	TierTooSmall Tier = iota
	TierNarrow
	TierMedium
	TierWide
)

// PanelID names a panel independently of the widget drawing it, so focus and
// selection survive a tier change: Plan focused in wide is a tab in narrow.
type PanelID int

const (
	PanelAgents PanelID = iota
	PanelActivity
	PanelForYou   // the step-b shell's attention list (busmon Charm spec, decision 2)
	PanelPlan     // the roadmap, the lower panel's second tab (views-redesign §4, busmon-three-tabs §3)
	PanelReleases // the Plan tab's right column (plan-tab-r3 item 5): shown, never a tab
	PanelNow      // what is open, one row per task: the first tab (busmon-three-tabs §3, §4)
)

// Rect is a screen rectangle in cells. The zero Rect means "not shown".
type Rect struct{ X, Y, W, H int }

const (
	minWidth       = 30
	minHeight      = 6
	wideMinWidth   = 120
	mediumMinWidth = 80
	minAgentRows   = 3
)

func clamp(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

// agentRowsFor applies spec §3.1: min(agentCount, max(3, avail/3 − borders)),
// with an empty roster still owning one row for its "no agent" line.
func agentRowsFor(agents, avail, borders int) int {
	return min(max(agents, 1), max(minAgentRows, avail/3-borders))
}

// panelHue is each panel's colour, btop-like: its frame and its title say
// which panel it is before a word is read.
var panelHue = map[PanelID]Role{
	PanelAgents:   RoleAccent,
	PanelActivity: RoleOK,
	PanelForYou:   RoleAttention,
	PanelPlan:     RolePlan,   // its own rose, not Agents' blue (busmon-agy-p2-7)
	PanelNow:      RoleAccent, // Agents' blue, one colour for the two (the person, 2026-12-16; violet before)
}
