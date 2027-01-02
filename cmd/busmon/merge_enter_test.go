package main

import (
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/netbja/agent-bus-monitor/bus"
)

// merge-enter (the person, 1798724142551-0): Enter presses the button selected
// in m's box, Merge when it opens; Left and Right move between the two. Every
// guard of y holds for Enter (merge_y_test.go runs both).

var (
	kY       = tea.Key{Code: 'y', Text: "y"}
	kAltEntr = tea.Key{Code: tea.KeyEnter, Mod: tea.ModAlt} // esc and Enter in one write
	heldEntr = tea.Key{Code: tea.KeyEnter, IsRepeat: true}
)

// yesKeys are the keys that say yes in m's box as it opens.
var yesKeys = map[string]tea.Key{"y": kY, "enter": kEnter}

// pressYes presses k and lets its short wait end; what it does then is the
// command returned, not run yet.
func pressYes(t *testing.T, m Model, k tea.Key) (Model, tea.Cmd) {
	t.Helper()
	next, tick := m.Update(tea.KeyPressMsg(k))
	return endTick(next.(Model), tick)
}

// sayKey presses k and lets its short wait and the write run.
func sayKey(t *testing.T, m Model, k tea.Key) Model {
	t.Helper()
	m, cmd := pressYes(t, m, k)
	return run(t, m, cmd)
}

// wantSelected: button word is the one drawn selected, the other not.
func wantSelected(t *testing.T, m Model, word string) {
	t.Helper()
	for _, b := range []string{mergeButton, cancelButton} {
		x, y := onScreen(t, m, "[ "+b+" ]")
		if got := m.grid().at(x+2, y).st.Pill; got != (b == word) {
			t.Fatalf("%s drawn selected %v, want %s selected", b, got, word)
		}
	}
}

func TestMergeEnterSends(t *testing.T) {
	m, f, wait := mergeBox(t)
	wantSelected(t, m, mergeButton)
	m = sayKey(t, m, kEnter)
	wantYes(t, m, f)
	flash, pages := m.ui.flash, len(m.rd.pages)
	wait(600 * time.Millisecond) // a keyboard's first repeat, not said to be one
	for range 5 {
		m = pressRun(t, m, kEnter)
		wait(100 * time.Millisecond)
	}
	if len(f.calls) != 1 || m.ui.flash != flash || len(m.rd.pages) != pages || m.inWindow() {
		t.Fatalf("a held Enter went on: calls %v, flash %q, %d pages", f.calls, m.ui.flash, len(m.rd.pages))
	}
}

// Left is Merge's side and Right Cancel's, and each stops there. Enter on Cancel
// closes the box, and the rest of a held one does not reach the page.
func TestMergeArrowsMoveTheSelection(t *testing.T) {
	for name, c := range map[string]struct {
		moves []tea.Key
		word  string
	}{
		"right":             {[]tea.Key{kRight}, cancelButton},
		"right twice":       {[]tea.Key{kRight, kRight}, cancelButton},
		"right, left":       {[]tea.Key{kRight, kLeft}, mergeButton},
		"left":              {[]tea.Key{kLeft}, mergeButton},
		"right, left twice": {[]tea.Key{kRight, kLeft, kLeft}, mergeButton},
	} {
		t.Run(name, func(t *testing.T) {
			m, f, wait := mergeBox(t)
			for _, k := range c.moves {
				m = sayKey(t, m, k)
				wait(time.Second)
			}
			wantNoYes(t, m, f, true, "")
			wantSelected(t, m, c.word)
			m = sayKey(t, m, kEnter)
			if c.word == mergeButton {
				wantYes(t, m, f)
				return
			}
			wantNoYes(t, m, f, false, "")
			wait(600 * time.Millisecond)
			const said = "a line the page's next key clears"
			m.ui.flash = said
			if m = pressRun(t, m, kEnter, kEnter); m.ui.flash != said {
				t.Error("a held Enter on Cancel reached the page")
			}
			if m = pressRun(t, m, kTab); m.ui.flash == said {
				t.Error("fixture: no key clears the line")
			}
		})
	}
}

// y, n, esc and the clicks do what they did, whatever is selected.
func TestMergeLettersAndClicksIgnoreTheSelection(t *testing.T) {
	onCancel := func(t *testing.T) (Model, *mergeFake) {
		m, f, wait := mergeBox(t)
		m = sayKey(t, m, kRight)
		wait(time.Second)
		wantSelected(t, m, cancelButton)
		return m, f
	}
	m, f := onCancel(t)
	wantYes(t, sayKey(t, m, kY), f)
	m, f = onCancel(t)
	x, y := onScreen(t, m, "[ Merge ]")
	wantYes(t, clickRun(t, m, x+3, y), f)
	for _, k := range []tea.Key{{Code: 'n', Text: "n"}, kEsc} {
		m, f, _ := mergeBox(t) // Merge selected
		wantNoYes(t, sayKey(t, m, k), f, false, "")
	}
}

// An Enter that is not a press of its own answers nothing: right after the m
// that opened the box, within a paste the terminal does not mark, held, or
// joined to an esc, which is the no.
func TestMergeEnterOnlyAsAPress(t *testing.T) {
	wait := handClock(t)
	m, f := yesShell(t)
	wait(time.Second)
	m = sayKey(t, keys(t, onMergePage(t, m, mrGreen), 'm'), kEnter) // no time between them
	wantNoYes(t, m, f, true, "")
	if g := m.grid().plain(); !strings.Contains(g, "keys came as a paste") {
		t.Errorf("it is not explained:\n%s", g)
	}
	wait(time.Second)
	if g := sayKey(t, m, kLeft).grid().plain(); strings.Contains(g, "keys came as a paste") {
		t.Errorf("an arrow leaves the old note:\n%s", g)
	}
	wait(time.Second)
	wantYes(t, sayKey(t, m, kEnter), f) // the person's own press still answers

	for _, onNo := range []bool{false, true} { // a paste neither merges nor closes
		for _, text := range []string{"\nok", "ok\n", "\n\n", "yes\n", "\ny"} {
			m, f, wait := mergeBox(t)
			if onNo {
				m = sayKey(t, m, kRight)
				wait(time.Second)
			}
			var ticks []tea.Cmd
			for _, r := range text {
				k := tea.Key{Code: r, Text: string(r)}
				if r == '\n' {
					k = kEnter
				}
				next, cmd := m.Update(tea.KeyPressMsg(k))
				m, ticks = next.(Model), append(ticks, cmd)
			}
			for _, c := range ticks {
				next, cmd := endTick(m, c)
				m = run(t, next, cmd)
			}
			if len(f.calls) != 0 || m.ui.merge == nil {
				t.Errorf("%q pasted as keys, Cancel selected %v: sent %v, box open %v", text, onNo, f.calls, m.ui.merge != nil)
			}
		}
	}

	m, f, wait = mergeBox(t)
	for range 3 {
		m = sayKey(t, m, heldEntr)
		wait(time.Second)
	}
	wantNoYes(t, m, f, true, "")
	wantNoYes(t, sayKey(t, m, kAltEntr), f, false, "")
}

// An Enter whose short wait is cut by an arrow answers nothing: not the button
// it was on, nor the one the arrow went to.
func TestMergeArrowDuringTheWait(t *testing.T) {
	m, f, _ := mergeBox(t)
	next, tick := m.Update(tea.KeyPressMsg(kEnter))
	next, _ = next.(Model).Update(tea.KeyPressMsg(kRight))
	m, cmd := endTick(next.(Model), tick)
	m = run(t, m, cmd)
	wantNoYes(t, m, f, true, "")
	if g := m.grid().plain(); !strings.Contains(g, mergePasteNote) {
		t.Errorf("it is not explained:\n%s", g)
	}
}

// On a guardrail row Enter on the empty field sends nothing, and the arrows choose
// another button, which Enter presses.
func TestMergeGuardrailArrows(t *testing.T) {
	wait := handClock(t)
	m, f := yesShell(t)
	m.cfg.st.mergeQ.Items[0].Guardrail = []string{"roles.toml"}
	m = keys(t, onMergePage(t, yesPoll(t, m, shellNow), mrGreen), 'm')
	for _, k := range []tea.Key{kEnter, kLeft, kEnter, kRight, kLeft, kEnter, kRight} {
		wait(time.Second)
		m = sayKey(t, m, k)
		wantNoYes(t, m, f, true, "")
	}
	wait(time.Second)
	wantNoYes(t, sayKey(t, m, kEnter), f, false, "")
}

// The last row says the keys, where it has the room.
func TestMergeBoxHint(t *testing.T) {
	m, _, _ := mergeBox(t)
	if g := m.grid().plain(); !strings.Contains(g, " Enter merge   ← → choose   Esc cancel") {
		t.Errorf("the keys:\n%s", g)
	}
	m = step(t, m, tea.WindowSizeMsg{Width: 36, Height: 40})
	if g := m.grid().plain(); !strings.Contains(g, " Enter merge   Esc cancel") {
		t.Errorf("the short keys:\n%s", g)
	}
}

// slowKey is a key on a busmon that needs a while to draw: the key after it, if
// it was already there, is read as soon as the drawing ends.
func slowKey(t *testing.T, m Model, k tea.Key, wait func(time.Duration)) (Model, tea.Cmd) {
	t.Helper()
	next, cmd := m.Update(tea.KeyPressMsg(k))
	old := inputClock
	inputClock = func() time.Time { return old().Add(80 * time.Millisecond) } // the drawing's end
	_ = next.(Model).View()
	inputClock = old
	wait(80 * time.Millisecond)
	return next.(Model), cmd
}

// Keys written together stay together however long busmon takes to draw between
// them: Enter behind the m that opened the box, or at the end of a paste the
// terminal does not mark, is no press (found on a loaded machine). One pressed
// 50 ms after the drawing is.
func TestMergeKeysQueuedBehindADrawing(t *testing.T) {
	for name, k := range yesKeys {
		wait := handClock(t)
		m, f := yesShell(t)
		m = onMergePage(t, m, mrGreen)
		m, _ = slowKey(t, m, tea.Key{Code: 'm', Text: "m"}, wait)
		m = sayKey(t, m, k)
		wantNoYes(t, m, f, true, "")
		wait(time.Second)
		for _, r := range "ok" {
			m, _ = slowKey(t, m, tea.Key{Code: r, Text: string(r)}, wait)
		}
		m = sayKey(t, m, k)
		wantNoYes(t, m, f, true, "")
		wait(time.Second)
		m, mark := slowKey(t, m, kTab, wait)
		wait(50 * time.Millisecond)
		m, _ = endTick(m, mark)              // nothing waited behind it
		if _ = m.View(); len(f.calls) != 0 { // a redraw no key asked for starts no wait
			t.Fatalf("%s: %v", name, f.calls)
		}
		wantYes(t, sayKey(t, m, k), f)
	}
}

// An arrow is a key as any other: an Enter that was waiting behind it is no press,
// whatever the button it left selected, and the time between the two does not change that.
// A fresh Enter after it is one.
func TestMergeEnterBehindAnArrow(t *testing.T) {
	for name, arrows := range map[string][]tea.Key{"left": {kLeft}, "right": {kRight}, "right, left": {kRight, kLeft}} {
		wait := handClock(t)
		m, f := yesShell(t)
		m = keys(t, onMergePage(t, m, mrGreen), 'm')
		wait(time.Second)
		var marks []tea.Cmd
		for _, k := range append(slices.Clone(arrows), kEnter) {
			var cmd tea.Cmd
			m, cmd = slowKey(t, m, k, wait)
			marks = append(marks, cmd)
		}
		for _, c := range marks {
			m = run(t, m, c)
		}
		wantNoYes(t, m, f, true, "")
		if lastRow(m) != mergePasteNote {
			t.Errorf("%s: it is not explained: %q", name, lastRow(m))
		}
		wait(50 * time.Millisecond)
		if m.ui.merge.sel == btnMerge {
			wantYes(t, sayKey(t, m, kEnter), f)
		} else {
			wantNoYes(t, sayKey(t, m, kEnter), f, false, "")
		}
	}
	m, f, wait := mergeBox(t)
	m = sayKey(t, sayKey(t, m, kRight), kLeft)
	wait(50 * time.Millisecond)
	wantYes(t, sayKey(t, m, kEnter), f)
}

// pillCells are the cells drawn as a pill in the rows of r.
func pillCells(g *grid, r Rect) (out []string) {
	for y := r.Y; y < r.Y+r.H; y++ {
		run := ""
		for x := r.X; x < r.X+r.W; x++ {
			if c := g.at(x, y); c.st.Pill {
				run += c.text
			}
		}
		if run != "" {
			out = append(out, run)
		}
	}
	return out
}

// A selected button lights its own cells and no more (cancel-highlight): the
// merge box's last one lit the rest of its row. The box just wide enough for
// both draws them whole.
func TestASelectedButtonLightsItselfAlone(t *testing.T) {
	inside := func(r Rect) Rect { return Rect{r.X + 1, r.Y + 1, r.W - 2, r.H - 2} }
	for _, w := range []int{150, 80, 27} {
		m, _, wait := mergeBox(t)
		m = step(t, m, tea.WindowSizeMsg{Width: w, Height: 45})
		for _, c := range []struct {
			key  tea.KeyPressMsg
			word string
		}{{tea.KeyPressMsg{Code: tea.KeyRight}, cancelButton}, {tea.KeyPressMsg{Code: tea.KeyLeft}, mergeButton}} {
			m = step(t, m, c.key)
			wait(time.Second)
			g := m.grid()
			if w < 40 { // under busmon's smallest screen: the box alone
				g = newGrid(w, 45)
				m.drawMergeDialog(g)
			}
			if got := pillCells(g, inside(m.mergeLayoutOf().box)); !slices.Equal(got, []string{buttonText(c.word)}) {
				t.Errorf("merge, %d columns: lit %q, want %s alone", w, got, c.word)
			}
		}
	}
	for _, yes := range []bool{true, false} {
		d := &confirmDialog{Title: "Drain?", Yes: "Drain", No: "Cancel", focusYes: yes}
		g := newGrid(100, 30)
		drawConfirmDialog(g, d, 100, 30)
		box, _, _, _ := d.layout(100, 30)
		if got, want := pillCells(g, inside(box)), map[bool]string{true: "[ Drain ]", false: "[ Cancel ]"}[yes]; !slices.Equal(got, []string{want}) {
			t.Errorf("confirm: lit %q, want %s alone", got, want)
		}
	}
	for sel, label := range pauseButtons {
		g, r := newGrid(100, 30), Rect{5, 5, 80, 6}
		drawPausePopup(g, r, bus.PauseRecord{}, sel, shellNow)
		if got := pillCells(g, inside(r)); !slices.Equal(got, []string{" " + label + " "}) {
			t.Errorf("pause: lit %q, want %s alone", got, label)
		}
	}
}
