package main

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
)

// boxCells are cells of the input's box as drawn: in its text, on each of its
// four edges and at its corners.
func boxCells(t *testing.T, m Model) map[string][2]int {
	t.Helper()
	f, _, ruleY, in := m.chatZones(m.chatState())
	l, r := f.X+2, f.X+f.W-3
	cells := map[string][2]int{
		"its text": {in.X + 2, in.Y}, "its last row": {in.X + 1, in.Y + in.H - 1}, "its prompt": {in.X - 2, in.Y},
		"its left edge": {l, in.Y}, "its right edge": {r, in.Y},
	}
	if ruleY >= 0 {
		cells["its top edge"], cells["its bottom edge"] = [2]int{in.X + 9, in.Y - 1}, [2]int{in.X + 9, in.Y + in.H}
		cells["a top corner"], cells["a bottom corner"] = [2]int{l, in.Y - 1}, [2]int{r, in.Y + in.H}
		for name, want := range map[string]string{"a top corner": "╭", "a bottom corner": "╯"} {
			if got := m.grid().at(cells[name][0], cells[name][1]).text; got != want {
				t.Fatalf("fixture: %s is %q, want %q\n%s", name, got, want, screen(m))
			}
		}
	}
	return cells
}

// A click anywhere in the input's box takes the keyboard from the card: Enter
// then sends the text written, never the yes to the merge nor the option selected.
func TestChatClickInTheInputLeavesTheCard(t *testing.T) {
	for _, w := range []int{236, 150, 80} {
		for _, key := range []any{kCtrlR, kCtrlT} {
			fix, _, _ := mergeCard(t, nil)
			for where := range boxCells(t, resized(t, fix, w, 45)) {
				if where != "its text" && (w != 150 || key != any(kCtrlR)) {
					continue // each cell once, each width and key by the text
				}
				t.Run(fmt.Sprintf("a merge, %d columns, %v, %s", w, key, where), func(t *testing.T) {
					m, f, _ := mergeCard(t, nil)
					m.snap.agents["master"] = &agentState{state: "idle", stateAt: shellNow, lastSeen: shellNow, registered: true} // a message can reach it
					m = tap(t, typeText(t, resized(t, m, w, 45), "not yet"), key)
					if m.ui.compose.focus != chatDecision {
						t.Fatalf("fixture: the card has not the keyboard:\n%s", screen(m))
					}
					at := boxCells(t, m)[where]
					m = clickAt(t, m, at[0], at[1])
					if c := m.ui.compose; c == nil || c.focus != chatCompose || c.area.value() != "not yet" || chatCardText(m) == nil {
						t.Errorf("after the click:\n%s", screen(m))
					}
					wantMarks(t, m, "the click", marksInput)
					passes(t, time.Second) // the same card, long enough there for its own Enter
					m = enter(t, m, "")
					if got := sentOf(f.fakeWriter); len(f.calls) != 0 || len(got) != 1 || !strings.HasPrefix(got[0], "reply master not yet ") || m.ui.compose.area.value() != "" {
						t.Fatalf("Enter: merge calls %v, sent %q, input %q", f.calls, got, m.ui.compose.area.value())
					}
				})
			}
		}
		t.Run(fmt.Sprintf("a question, %d columns", w), func(t *testing.T) {
			fw := &fakeWriter{}
			m := tap(t, resized(t, decisionChat(t, fw, "not yet"), w, 45), kCtrlR)
			if m.ui.compose.focus != chatDecision {
				t.Fatalf("fixture: the card has not the keyboard:\n%s", screen(m))
			}
			at := boxCells(t, m)["its text"]
			m = enter(t, clickAt(t, m, at[0], at[1]), "")
			if got := sentOf(fw); !slices.Equal(got, []string{"cmd coder not yet"}) {
				t.Fatalf("sent %q, want the message alone", got)
			}
		})
	}
}

// The same click takes the keyboard from a selected message: c, y and R are typed
// where the click put the cursor, and do not close, copy or reply.
func TestChatClickInTheInputLeavesTheMessages(t *testing.T) {
	for _, size := range [][2]int{{236, 45}, {150, 45}, {80, 45}, {80, 12}} { // the last has no room for the box's borders
		for where := range boxCells(t, resized(t, focusChatShell(t, size[0]), size[0], size[1])) {
			if where != "its text" && size[0] != 150 && size[1] != 12 {
				continue
			}
			t.Run(fmt.Sprintf("%dx%d, %s", size[0], size[1], where), func(t *testing.T) {
				m := resized(t, tap(t, focusChatShell(t, size[0]), kTab), size[0], size[1])
				if m.ui.compose.focus != chatHistory {
					t.Fatal("fixture: no message selected")
				}
				at := boxCells(t, m)[where]
				m = clickAt(t, m, at[0], at[1])
				if c := m.ui.compose; c == nil || c.focus != chatCompose || c.chat.sel != "" || c.area.value() != "my draft" {
					t.Fatalf("after the click:\n%s", screen(m))
				}
				m = tap(t, m, 'c', 'y', 'R')
				if m.ui.compose == nil || len(m.ui.compose.area.value()) != len("my draftcyR") || !strings.Contains(m.ui.compose.area.value(), "cyR") {
					t.Fatalf("c, y and R are not typed:\n%s", screen(m))
				}
				if where == "its text" && m.ui.compose.area.value() != "mycyR draft" {
					t.Errorf("not typed where the click was: %q", m.ui.compose.area.value())
				}
			})
		}
	}
}

// Around the box nothing changes: a click on the row above or under it leaves the
// message selected.
func TestChatClickAroundTheInputKeepsTheMessage(t *testing.T) {
	m := tap(t, focusChatShell(t, 150), kTab)
	f, _, _, in := m.chatZones(m.ui.compose)
	for name, at := range map[string][2]int{
		"the row above": {in.X + 30, in.Y - 2}, "the pane's left border": {f.X, in.Y}, "the pane's right border": {f.X + f.W - 1, in.Y},
	} {
		if got := clickAt(t, m, at[0], at[1]); got.ui.compose == nil || got.ui.compose.focus != chatHistory {
			t.Errorf("%s:\n%s", name, screen(got))
		}
	}
}
