package main

import (
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/netbja/agent-bus-monitor/bus"
)

// ui-merge-y (the person's ask 1798374075081-0, mergey: "Yes, y or click"): an
// ordinary PR is confirmed with y or a click on the button, and since
// merge-enter with Enter on the button selected, only on what the screen draws
// now.

// handClock is inputClock moved by hand: the presses of a test are a second
// apart unless it says otherwise.
func handClock(t *testing.T) func(time.Duration) {
	t.Helper()
	old, at := inputClock, time.Unix(1_700_000_000, 0)
	inputClock = func() time.Time { return at }
	t.Cleanup(func() { inputClock = old })
	return func(d time.Duration) { at = at.Add(d) }
}

// mergeBox is the shell with m's box open on the green row.
func mergeBox(t *testing.T) (Model, *mergeFake, func(time.Duration)) {
	t.Helper()
	wait := handClock(t)
	m, f := yesShell(t)
	m = keys(t, onMergePage(t, m, mrGreen), 'm')
	if m.ui.merge == nil {
		t.Fatalf("no box: flash %q", m.ui.flash)
	}
	wait(time.Second)
	return m, f, wait
}

// endTick is a y's short wait ending.
func endTick(m Model, tick tea.Cmd) (Model, tea.Cmd) {
	if tick == nil {
		return m, nil
	}
	next, cmd := m.Update(tick())
	return next.(Model), cmd
}

// say presses y and lets its short wait and the write run.
func say(t *testing.T, m Model) Model {
	t.Helper()
	return sayKey(t, m, kY)
}

// onScreen is where text is drawn: its first cell.
func onScreen(t *testing.T, m Model, text string) (x, y int) {
	t.Helper()
	for y, row := range strings.Split(m.grid().plain(), "\n") {
		if i := strings.Index(row, text); i >= 0 {
			return Width(row[:i]), y
		}
	}
	t.Fatalf("no %q on\n%s", text, m.grid().plain())
	return 0, 0
}

// clickRun is a left click and what it returned, run: a write is its command.
func clickRun(t *testing.T, m Model, x, y int) Model {
	t.Helper()
	next, cmd := m.Update(tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft})
	return run(t, next.(Model), cmd)
}

func wantNoYes(t *testing.T, m Model, f *mergeFake, open bool, flash string) {
	t.Helper()
	if len(f.calls) != 0 || (m.ui.merge != nil) != open || !strings.Contains(m.ui.flash, flash) {
		t.Fatalf("calls %v, box open %v (want %v), flash %q (want %q)\n%s", f.calls, m.ui.merge != nil, open, m.ui.flash, flash, m.grid().plain())
	}
}

func wantYes(t *testing.T, m Model, f *mergeFake) {
	t.Helper()
	if len(f.calls) != 1 || f.calls[0] != "charlie "+mrGreen || m.ui.merge != nil || !strings.Contains(m.ui.flash, "PR 309 went to master") && !strings.Contains(m.ui.flash, "PR #309 is with master") {
		t.Fatalf("calls %v, box open %v, flash %q", f.calls, m.ui.merge != nil, m.ui.flash)
	}
}

func TestMergeYSends(t *testing.T) {
	m, f, _ := mergeBox(t)
	g := m.grid().plain()
	for _, want := range []string{"Merge PR #309 into dev?", "commit " + mrGreen[:12] + " ", "[ Merge ]", "[ Cancel ]", "Enter merge"} {
		if !strings.Contains(g, want) {
			t.Errorf("the box lacks %q:\n%s", want, g)
		}
	}
	if strings.Contains(g, "Type yes") {
		t.Errorf("the box still asks for a word:\n%s", g)
	}
	wantYes(t, say(t, m), f)
}

func TestMergeClickSends(t *testing.T) {
	m, f, _ := mergeBox(t)
	x, y := onScreen(t, m, "[ Merge ]")
	next, cmd := m.Update(tea.MouseClickMsg{X: x + 3, Y: y, Button: tea.MouseLeft})
	wantYes(t, run(t, next.(Model), cmd), f)
}

// m, which opened the box, is no answer, held or not; nor is Tab.
func TestMergeMNeverAnswers(t *testing.T) {
	m, f, wait := mergeBox(t)
	for _, k := range []tea.Key{{Code: 'm', Text: "m"}, {Code: 'm', Text: "m", IsRepeat: true}, kTab, {Code: 'm', Text: "m"}} {
		m = sayKey(t, m, k)
		wait(time.Second)
	}
	wantNoYes(t, m, f, true, "")
}

// n, esc, Cancel and a click outside close the box; a click in it but off its
// buttons does nothing. None sends.
func TestMergeNoCloses(t *testing.T) {
	for name, act := range map[string]func(Model) Model{
		"n":       func(m Model) Model { return keys(t, m, 'n') },
		"esc":     func(m Model) Model { return keys(t, m, kEsc) },
		"Cancel":  func(m Model) Model { x, y := onScreen(t, m, "[ Cancel ]"); return clickRun(t, m, x+1, y) },
		"outside": func(m Model) Model { r := m.mergeLayoutOf().box; return clickRun(t, m, r.X-1, r.Y+1) },
	} {
		t.Run(name, func(t *testing.T) {
			m, f, _ := mergeBox(t)
			wantNoYes(t, act(m), f, false, "")
		})
	}
	m, f, _ := mergeBox(t)
	x, y := onScreen(t, m, "approved by")
	wantNoYes(t, clickRun(t, m, x, y), f, true, "")
}

// A right or a middle click on the button is no answer.
func TestMergeOnlyALeftClickAnswers(t *testing.T) {
	m, f, _ := mergeBox(t)
	x, y := onScreen(t, m, "[ Merge ]")
	for _, b := range []tea.MouseButton{tea.MouseRight, tea.MouseMiddle} {
		wantNoYes(t, step(t, m, tea.MouseClickMsg{X: x + 3, Y: y, Button: b}), f, true, "")
	}
}

// A paste that holds y sends nothing: as one message, or as keys where the
// terminal does not mark a paste, y first, last or alone after the m that
// opened the box.
func TestMergePasteNeverAnswers(t *testing.T) {
	m, f, _ := mergeBox(t)
	next, _ := m.Update(tea.PasteStartMsg{})
	next, cmd := next.(Model).Update(tea.PasteMsg{Content: "y"})
	wantNoYes(t, run(t, next.(Model), cmd), f, true, "")

	for _, text := range []string{"yes it is", "why", "yy", "ok y"} {
		m, f, _ := mergeBox(t)
		var ticks []tea.Cmd
		for _, r := range text {
			next, cmd := m.Update(tea.KeyPressMsg(tea.Key{Code: r, Text: string(r)}))
			m, ticks = next.(Model), append(ticks, cmd)
		}
		for _, c := range ticks {
			next, cmd := endTick(m, c)
			m = run(t, next, cmd)
		}
		if len(f.calls) != 0 {
			t.Errorf("%q pasted as keys sent %v", text, f.calls)
		}
		if g := m.grid().plain(); !strings.Contains(g, "press y or enter alone to merge") { // a yes typed fast is told why
			t.Errorf("%q pasted as keys is not explained:\n%s", text, g)
		}
	}

	wait := handClock(t)
	m, f = yesShell(t)
	wait(time.Second)
	m = say(t, keys(t, onMergePage(t, m, mrGreen), 'm')) // no time between them
	wantNoYes(t, m, f, true, "")
	wait(time.Second)
	wantYes(t, say(t, m), f) // the person's own press still answers
}

// A y still waiting when its paste's start arrives is that paste's.
func TestMergePasteStartTakesAPendingY(t *testing.T) {
	for _, k := range yesKeys {
		m, f, _ := mergeBox(t)
		next, tick := m.Update(tea.KeyPressMsg(k))
		next, _ = next.(Model).Update(tea.PasteStartMsg{})
		m, cmd := endTick(next.(Model), tick)
		wantNoYes(t, run(t, m, cmd), f, true, "")
	}
}

// A y already held when the terminal says so is no answer; a held y sends one
// yes, and neither its repeats nor the end of a habitual yes+Enter reaches the
// page or the next card behind the box.
func TestMergeHeldY(t *testing.T) {
	m, f, wait := mergeBox(t)
	next, tick := m.Update(tea.KeyPressMsg(tea.Key{Code: 'y', Text: "y", IsRepeat: true}))
	m, cmd := endTick(next.(Model), tick)
	m = run(t, m, cmd)
	wantNoYes(t, m, f, true, "")
	wait(time.Second)
	m = say(t, m)
	wantYes(t, m, f)
	flash, pages := m.ui.flash, len(m.rd.pages)
	wait(600 * time.Millisecond) // a keyboard's first repeat
	for _, k := range []tea.Key{{Code: 'y', Text: "y"}, {Code: 'y', Text: "y"}, {Code: 'e', Text: "e"}, {Code: 's', Text: "s"}, kEnter} {
		m = pressRun(t, m, k)
		wait(100 * time.Millisecond)
	}
	if len(f.calls) != 1 || m.ui.flash != flash || len(m.rd.pages) != pages || m.ui.merge != nil {
		t.Fatalf("the keys after y acted: calls %v, flash %q, %d pages", f.calls, m.ui.flash, len(m.rd.pages))
	}
	// Another key acts at once, and ends the wait: m says who has the yes.
	m = keys(t, m, 'm')
	if !strings.Contains(m.ui.flash, "your yes is with master") {
		t.Fatalf("m after the yes: flash %q", m.ui.flash)
	}
	before := m.ui.flash
	if m = keys(t, m, 'y'); m.ui.flash == before {
		t.Error("y does not act once another key was pressed")
	}
}

func TestMergeKeysActAgainAfterAPause(t *testing.T) {
	m, f, wait := mergeBox(t)
	m = say(t, m)
	wantYes(t, m, f)
	wait(701 * time.Millisecond)
	flash := m.ui.flash
	if m = keys(t, m, 'y'); m.ui.flash == flash {
		t.Error("y on the page still does nothing after the pause")
	}
}

// What the screen does not draw is not answered: a resize that clips the
// question or the buttons, and a terminal too small for busmon. Bigger again,
// y answers.
func TestMergeYOnlyWhatIsDrawn(t *testing.T) {
	seen := map[bool]int{}
	swept := 0
	for _, h := range []int{40, 24, 14, 12, 10, 9, 8, 7, 6, 5, 4, 3, 2, 1} {
		for i, w := range []int{120, 50, 40, 30, 120, 50, 40, 30} {
			key := kY
			if i > 3 {
				key = kEnter
			}
			m, f, _ := mergeBox(t)
			m = step(t, m, tea.WindowSizeMsg{Width: w, Height: h})
			g := m.grid().plain()
			drawn := strings.Contains(g, "Merge PR #309") && strings.Contains(g, "commit "+mrGreen[:12]) && strings.Contains(g, "approved by") && strings.Contains(g, "[ Merge ]") && strings.Contains(g, "[ Cancel ]")
			seen[drawn]++
			m = sayKey(t, m, key)
			if drawn != (len(f.calls) == 1) {
				t.Fatalf("%dx%d: drawn %v, calls %v\n%s", w, h, drawn, f.calls, g)
			}
			if !drawn && swept < 6 && h < 12 { // nor by a click anywhere on it
				swept++
				for y := 0; y < h; y++ {
					for x := 0; x < w; x += 6 { // a button is wider
						if n := clickRun(t, m, x, y); len(f.calls) != 0 {
							t.Fatalf("%dx%d: a click at %d,%d sent, box %v", w, h, x, y, n.ui.merge != nil)
						}
					}
				}
			}
		}
	}
	if seen[true] == 0 || seen[false] == 0 {
		t.Fatalf("sizes drawn and not: %v", seen)
	}
	for _, k := range yesKeys {
		m, f, wait := mergeBox(t)
		m = sayKey(t, step(t, m, tea.WindowSizeMsg{Width: 120, Height: 3}), k)
		wantNoYes(t, m, f, true, "")
		wait(time.Second)
		wantYes(t, sayKey(t, step(t, m, tea.WindowSizeMsg{Width: 120, Height: 40}), k), f)
	}
}

// The screen shrinks while y waits its 50 ms: judged when it acts.
func TestMergeYJudgedWhenItActs(t *testing.T) {
	for _, k := range yesKeys {
		m, f, _ := mergeBox(t)
		next, tick := m.Update(tea.KeyPressMsg(k))
		m = step(t, next.(Model), tea.WindowSizeMsg{Width: 120, Height: 3})
		m, cmd := endTick(m, tick)
		wantNoYes(t, run(t, m, cmd), f, true, "")
	}
}

// y pressed while the box is not drawn, the screen big again before its 50 ms
// end: nobody saw what it answered (reviewer-codex on 2821f2bde).
func TestMergeYPressedUndrawnIsNoAnswer(t *testing.T) {
	for _, k := range yesKeys {
		m, f, _ := mergeBox(t)
		m = step(t, m, tea.WindowSizeMsg{Width: 120, Height: 3})
		next, tick := m.Update(tea.KeyPressMsg(k))
		m = step(t, next.(Model), tea.WindowSizeMsg{Width: 120, Height: 40})
		m, cmd := endTick(m, tick)
		wantNoYes(t, run(t, m, cmd), f, true, "")
	}
}

// A question over the box is the one y answers.
func TestMergeYUnderAnotherQuestion(t *testing.T) {
	m, f, _ := mergeBox(t)
	m.openConfirm(&confirmDialog{Title: "Another question?", Yes: "Yes", No: "No"})
	m = say(t, m)
	wantNoYes(t, m, f, true, "")
	if m.ui.dialog != nil {
		t.Error("the question on top was not answered")
	}
}

// The PR moved while the box was open: another head, no longer in the queue,
// no longer ready. y and a click send nothing and say so.
func TestMergeStaleBoxSendsNothing(t *testing.T) {
	moved := strings.Repeat("d", 40)
	for name, change := range map[string]func(m *Model){
		"a new head":             func(m *Model) { m.cfg.st.mergeQ.Items[0].Head = moved },
		"left the queue":         func(m *Model) { m.cfg.st.mergeQ.Items = m.cfg.st.mergeQ.Items[1:] },
		"another PR at its head": func(m *Model) { m.cfg.st.mergeQ.Items[0].Number = 310 },
		"another PR at its head, a guardrail change": func(m *Model) {
			m.cfg.st.mergeQ.Items[0].Number, m.cfg.st.mergeQ.Items[0].Guardrail = 310, []string{"roles.toml"}
		},
		"no longer ready": func(m *Model) {
			it := &m.cfg.st.mergeQ.Items[0]
			it.Ready, it.Mergeable, it.Reasons = false, false, []string{"CI red: unit"}
		},
	} {
		for _, how := range []string{"y", "enter", "click"} {
			t.Run(name+", "+how, func(t *testing.T) {
				m, f, _ := mergeBox(t)
				if m.cfg.st.mergeQ.Items[0].Head != mrGreen {
					t.Fatal("setup: the green row is not first")
				}
				change(&m)
				m = yesPoll(t, m, shellNow.Add(time.Second))
				if k, ok := yesKeys[how]; ok {
					m = sayKey(t, m, k)
				} else {
					x, y := onScreen(t, m, "[ Merge ]")
					m = clickRun(t, m, x+3, y)
				}
				wantNoYes(t, m, f, false, "PR 309 changed while its question was open: nothing sent")
			})
		}
	}
}

// The row became a guardrail change while the box was open: the box asks the
// word, and y sends nothing.
func TestMergeBoxBecomesAGuardrail(t *testing.T) {
	for _, how := range []string{"y", "enter", "click"} {
		m, f, wait := mergeBox(t)
		x, y := onScreen(t, m, "[ Merge ]")
		m.cfg.st.mergeQ.Items[0].Guardrail = []string{"roles.toml"}
		m = yesPoll(t, m, shellNow.Add(time.Second))
		if k, ok := yesKeys[how]; ok {
			m = sayKey(t, m, k)
		} else {
			m = clickRun(t, m, x+3, y)
		}
		wantNoYes(t, m, f, true, "")
		if g := m.grid().plain(); !strings.Contains(g, "Type the word guardrail to merge.") || !strings.Contains(g, "own checks, in the top folder") || strings.Contains(g, "[ Merge ]") {
			t.Fatalf("%s: the box does not ask the word:\n%s", how, g)
		}
		wait(time.Second)
		for m.ui.merge.typed != "" {
			m = keys(t, m, kBackspce)
		}
		m = keys(t, m, wordKeys("guardrail")...)
		wait(time.Second)
		m = sayKey(t, m, kEnter)
		if len(f.calls) != 1 || f.calls[0] != "guardrail charlie "+mrGreen {
			t.Fatalf("%s: the word then: calls %v", how, f.calls)
		}
	}
}

// A guardrail row's window takes no y, and a click in it sends nothing: on the field it
// selects it, on Cancel and outside it is the no.
func TestMergeGuardrailTakesNoYNorClick(t *testing.T) {
	wait := handClock(t)
	m, f := yesShell(t)
	m.cfg.st.mergeQ.Items[0].Guardrail = []string{"tests/acceptance/x_test.go"}
	m = keys(t, onMergePage(t, yesPoll(t, m, shellNow), mrGreen), 'm')
	wait(time.Second)
	m = say(t, m)
	wait(time.Second)
	m = sayKey(t, m, kRight)
	fx, fy := onScreen(t, m, "> y")
	r := m.mergeLayoutOf().box
	cx, cy := onScreen(t, m, "[ Cancel ]")
	for y := r.Y; y < r.Y+r.H; y++ {
		for x := r.X; x < r.X+r.W; x++ {
			if y == cy && x >= cx && x < cx+len("[ Cancel ]") {
				continue
			}
			m.ui.merge.sel = btnCancel
			m = clickRun(t, m, x, y)
			wantNoYes(t, m, f, true, "")
			if on := y == fy && x >= fx && x < fx+fieldW; (m.ui.merge.sel == btnMerge) != on {
				t.Fatalf("a click at %d,%d: the field selected %v, want %v", x, y, !on, on)
			}
		}
	}
	for name, at := range map[string][2]int{"Cancel": {cx + 1, cy}, "outside": {0, 0}} {
		saved := *m.ui.merge
		n := clickRun(t, m, at[0], at[1])
		if n.ui.merge != nil || len(f.calls) != 0 {
			t.Errorf("a click on %s: open %v, calls %v", name, n.ui.merge != nil, f.calls)
		}
		m.ui.merge = &saved
	}
}

// The refusals are checked again when y acts: an agent's busmon, and a yes
// another busmon sent meanwhile.
func TestMergeYChecksAgain(t *testing.T) {
	for _, k := range yesKeys {
		m, f, _ := mergeBox(t)
		m.cfg.getenv = func(k string) string { return map[string]string{"AGENT_BUS_AGENT": "coder"}[k] }
		wantNoYes(t, sayKey(t, m, k), f, false, "not coder's")
	}
}

// Two PRs at one head: the box answers for the one it names.
func TestMergeTwoPRsAtOneHead(t *testing.T) {
	m, f, _ := mergeBox(t)
	q := &m.cfg.st.mergeQ
	other := q.Items[0]
	other.Number, other.Guardrail = 310, []string{"roles.toml"}
	q.Items = append([]bus.MergeItem{other}, q.Items...)
	m = yesPoll(t, m, shellNow.Add(time.Second))
	if g := m.grid().plain(); !strings.Contains(g, "Merge PR #309 ") || !strings.Contains(g, "[ Merge ]") {
		t.Fatalf("the box took the other PR:\n%s", g)
	}
	wantYes(t, say(t, m), f)
}
