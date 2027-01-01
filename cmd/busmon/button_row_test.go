package main

import (
	"slices"
	"strings"
	"testing"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/filepick"
)

// buttonRuns are l's runs of cells with a button's background, selected or not,
// as drawLine draws it in w cells.
func buttonRuns(l Line, w int) (out []string) {
	g := newGrid(w, 1)
	drawLine(g, 0, 0, w, l, false)
	var was cellStyle
	for x := range w {
		c := g.at(x, 0)
		switch lit := c.st.Pill || c.st.Off; {
		case lit && len(out) > 0 && x > 0 && (was.Pill || was.Off):
			out[len(out)-1] += c.text
		case lit:
			out = append(out, c.text)
		}
		was = c.st
	}
	return out
}

// A row that ends in a button, selected or not, ends its background with it
// (button-row-highlight): FitLine's padding is the row's, whoever draws it.
func TestAButtonAtARowsEndLightsItselfAlone(t *testing.T) {
	for name, b := range map[string]Seg{"selected": {Text: "[ Go ]", Role: RoleAccent, Pill: true}, "not selected": {Text: "[ Go ]", Role: RoleText, Off: true}} {
		l := Line{S(RoleText, "say  "), b}
		for how, row := range map[string]Line{"drawn": l, "fitted, then drawn": FitLine(l, 30)} {
			if got := buttonRuns(row, 30); !slices.Equal(got, []string{"[ Go ]"}) {
				t.Errorf("%s, %s: lit %q", name, how, got)
			}
		}
	}
}

// The person's two rows: an opened agent's buttons, and the Agents title's views
// with the last one shown.
func TestTheAgentsButtonsLightThemselvesAlone(t *testing.T) {
	a := &agentState{state: "idle", stateAt: shellNow, lastSeen: shellNow, registered: true}
	for _, w := range []int{236, 150, 80} {
		rows, spans := agentOpened(a, iconsOff, w, shellNow)
		if len(spans) < 2 {
			t.Fatalf("setup: %d buttons", len(spans))
		}
		got := buttonRuns(rows[1], w)
		if want := []string{" w  Write to it ", " v  Its whole page "}; len(got) < 2 || !slices.Equal(got[len(got)-2:], want) {
			t.Errorf("%d columns: lit %q, want it to end with %q", w, got, want)
		}
	}
	m := fixtureShell(t, 200, 45)
	m.ui.agentsView = agentsAll
	l, _ := m.agentsHead(m.agentRoster(agentsAll), 190)
	if got := buttonRuns(l, 190); !slices.Equal(got, []string{" all "}) {
		t.Errorf("the views: lit %q, want all alone", got)
	}
}

// What is a band and no button keeps its background to the edge: the pause's
// alert, alone and with more behind it, and the @ list's selected file.
func TestABandIsFilledToTheEdge(t *testing.T) {
	m := fixtureShell(t, 150, 45)
	m.snap.pause = &bus.PauseRecord{By: "dana", At: shellNow.UnixMilli()}
	if got := buttonRuns(m.alertLine(150), 150); len(got) != 1 || Width(got[0]) != 150 || !strings.Contains(got[0], "PAUSED") {
		t.Errorf("the pause's alert: lit %q, want the whole row", got)
	}
	p := atShell(t, 140, 40, &atFake{res: filepick.Result{Entries: atFixtureFiles}})
	p = typeAt(t, p, "@")
	_, rr := p.atRects()
	g := p.grid()
	n := 0
	for x := rr.X; x < rr.X+rr.W; x++ {
		if g.at(x, rr.Y).st.Pill {
			n++
		}
	}
	if n != rr.W {
		t.Errorf("the @ list's selected row: %d of %d cells lit\n%s", n, rr.W, g.plain())
	}
}
