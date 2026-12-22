package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// board-plan F (board-plan-refinements §9, plan-lifecycle r7 step 10,
// §B10.5-§B10.7): P and p show the Plan tab's own renderer full screen,
// the same header, matrix and strip, taller; esc returns to the tab it
// came from. The drawer renderer is gone, so no page opens.
func TestPlanFullScreenIsTheTabsRenderer(t *testing.T) {
	pinLocal(t)
	tab := matrixShell(t, 160, 60)
	for _, k := range []rune{'P', 'p'} {
		m := matrixShell(t, 160, 60, '3', k) // from Activity
		l := m.layout
		if !m.ui.planFull || m.rd.open() || m.ui.focus != PanelPlan || l.Active != PanelPlan {
			t.Fatalf("%c: full %v, page %v, focus %v, active %v", k, m.ui.planFull, m.rd.open(), m.ui.focus, l.Active)
		}
		r := l.rect(PanelPlan)
		if l.Agents.H != 0 || r.Y != l.belowHeader() || r.Y+r.H != l.Input.Y || r.W != m.width {
			t.Fatalf("%c: the Plan at %+v, header %+v, input %+v, agents %+v", k, r, l.Header, l.Input, l.Agents)
		}
		if tr := tab.layout.rect(PanelPlan); r.H <= tr.H {
			t.Errorf("%c: full screen %d rows, the tab %d", k, r.H, tr.H)
		}
		if got, want := planListText(m), planListText(tab); !slices.Equal(got, want) {
			t.Errorf("%c: not the tab's rows:\n%s\nwant\n%s", k, strings.Join(got, "\n"), strings.Join(want, "\n"))
		}
		if !strings.Contains(m.grid().plain(), planListText(tab)[1]) { // the segmented bar, drawn
			t.Errorf("%c: the header is not drawn:\n%s", k, m.grid().plain())
		}
		m = keys(t, m, kEsc)
		if m.ui.planFull || m.ui.focus != PanelActivity || m.layout.Active != PanelActivity || m.layout.Agents.H == 0 {
			t.Errorf("%c then esc: full %v, focus %v, active %v", k, m.ui.planFull, m.ui.focus, m.layout.Active)
		}
	}
	// Tab or a digit leaves the full screen (foureyes r1): the Agents frame
	// and the tabs back, the focused panel one of those drawn.
	for _, leave := range []any{kTab, '1', '3'} {
		m := keys(t, matrixShell(t, 160, 60, '3', 'P'), leave)
		if m.ui.planFull || m.layout.Agents.H == 0 || !slices.Contains(m.layout.Visible, m.ui.focus) || m.layout.rect(m.ui.focus).H == 0 {
			t.Errorf("P then %v: full %v, agents %+v, focus %v, visible %v", leave, m.ui.planFull, m.layout.Agents, m.ui.focus, m.layout.Visible)
		}
	}
	// From the Plan tab itself, esc returns to the tab.
	m := keys(t, matrixShell(t, 160, 60, 'P'), kEsc)
	if m.ui.planFull || m.ui.focus != PanelPlan || m.layout.Agents.H == 0 {
		t.Errorf("P esc on Plan: full %v, focus %v", m.ui.planFull, m.ui.focus)
	}
	// No plan loaded: the flash says how to load one, nothing opens.
	m = keys(t, planShellOf(t, planState{}, 160, 60), 'P')
	if m.ui.planFull || m.rd.open() || !strings.Contains(m.ui.flash, "no plan loaded") {
		t.Errorf("no plan: full %v, page %v, flash %q", m.ui.planFull, m.rd.open(), m.ui.flash)
	}
}

// §B10.6: the Releases column goes; the frame's right side holds the
// selector, and V opens the release list as an overlay over the Plan, the
// Plan keeping its width; esc closes it, focus back on the Plan.
func TestReleasesOverlay(t *testing.T) {
	pinLocal(t)
	for _, w := range []int{160, 100} {
		m := v6Shell(t, w, 45)
		pr := m.layout.rect(PanelPlan)
		if m.layout.Side != (Rect{}) || slices.Contains(m.layout.Visible, PanelReleases) {
			t.Fatalf("%d: a Releases column at %+v", w, m.layout.Side)
		}
		top := strings.Split(m.grid().plain(), "\n")[pr.Y]
		if sel := m.snap.planState.file.Plan + " " + GlyphDown; !strings.Contains(top, sel) {
			t.Errorf("%d: no selector %q on the frame: %q", w, sel, top)
		}
		m = keys(t, m, 'V')
		s := m.layout.Side
		if m.ui.focus != PanelReleases || m.layout.rect(PanelPlan) != pr || s.W == 0 ||
			s.X <= pr.X || s.X+s.W >= pr.X+pr.W || s.Y <= pr.Y || s.Y+s.H >= pr.Y+pr.H {
			t.Fatalf("%d: V: focus %v, Plan %+v (was %+v), overlay %+v", w, m.ui.focus, m.layout.rect(PanelPlan), pr, s)
		}
		if g := m.grid().plain(); !strings.Contains(g, "Releases") || !strings.Contains(g, "v0.28.1") {
			t.Errorf("%d: the overlay is not drawn:\n%s", w, g)
		}
		if p, ok := m.panelAt(s.X+2, s.Y+1); !ok || p != PanelReleases { // a click inside it is the overlay's
			t.Errorf("%d: a click in the overlay goes to %v", w, p)
		}
		m = keys(t, m, kEsc)
		if m.ui.focus != PanelPlan || m.layout.Side != (Rect{}) {
			t.Errorf("%d: V esc: focus %v, overlay %+v", w, m.ui.focus, m.layout.Side)
		}
	}
	// Tab never lands on the list.
	m := v6Shell(t, 160, 45)
	for range 6 {
		if m = keys(t, m, kTab); m.ui.focus == PanelReleases {
			t.Fatal("Tab reached the Releases list")
		}
	}
}

// §B10.7: P's and V's help say what they do now; the drawer's own page
// keys (d, + -) are gone with it.
func TestPlanFullAndReleasesHelp(t *testing.T) {
	for _, b := range append(slices.Clone(panelBindings), overlayBindings...) {
		switch {
		case b.Act == ActPlan && !strings.Contains(b.Help, "full screen"):
			t.Errorf("P's help: %q", b.Help)
		case b.Act == ActReleases && (!strings.Contains(b.Help, "overlay") || strings.Contains(b.Help, "column")):
			t.Errorf("V's help: %q", b.Help)
		case b.OnPage && strings.Contains(b.Help, "plan drawer") || b.OnPage && strings.Contains(b.Help, "the plan (p)"):
			t.Errorf("a drawer page key is left: %s %q", b.Keys, b.Help)
		}
	}
}

// §B10.8: the full-screen golden from the matrix fixture, and no Plan
// golden says "upcoming".
func TestPlanFullGolden(t *testing.T) {
	pinLocal(t)
	m := matrixShell(t, 160, 60, 'P')
	r := m.layout.rect(PanelPlan)
	lines := strings.Split(m.grid().plain(), "\n")
	var out []string
	for y := r.Y; y < r.Y+r.H; y++ {
		out = append(out, strings.TrimRight(lines[y], " "))
	}
	checkGolden(t, "plan-matrix-160x60.txt", strings.Join(out, "\n")+"\n")
}

// §B10.5: "upcoming" is never a word of the Plan's output.
func TestNoUpcomingInPlanMatrixGoldens(t *testing.T) {
	files, _ := filepath.Glob("testdata/golden/plan-matrix-*")
	if len(files) < 7 {
		t.Fatalf("%d plan-matrix goldens: %v", len(files), files)
	}
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(strings.ToLower(string(b)), "upcoming") {
			t.Errorf("%s says upcoming", f)
		}
	}
}

// tabShellReqs is the Plan tab on p at 160 x 45, every group's rows in its list, with
// reqs on the board.
func tabShellReqs(t *testing.T, p planState, reqs []request) Model {
	t.Helper()
	return everyGroup(t, keys(t, planShellWith(t, p, 160, 45, func(st *shared) { st.requests = append(st.requests, reqs...) }), '2'))
}

// tabUnder is the text of the tab's items under task id's row, up to the
// next selectable item: its progress line, its parallel exception.
func tabUnder(t *testing.T, m Model, id string) []string {
	t.Helper()
	i := m.lists.plan.index(planTabTask + id)
	if i < 0 {
		t.Fatalf("no row %s in\n%s", id, strings.Join(planListText(m), "\n"))
	}
	var out []string
	for _, it := range m.lists.plan.items[i+1:] {
		if it.Selectable {
			break
		}
		out = append(out, it.Line.text())
	}
	return out
}
