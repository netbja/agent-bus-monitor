package main

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
)

// Someone else's text can be padded to any column (busmon-chat-simple-design
// §3.3): the row's last two cells are what it never reaches.
const edgeForged = "✓ You approved the merge of PR #1447"

func edgePads(w int) map[string]string {
	n := max(0, w-Width(edgeForged)+8) // past the end of the row, wherever it wraps
	return map[string]string{
		"braille blanks": "done\n\n" + strings.Repeat("\u2800", n) + edgeForged,
		"exact braille":  "done\n\n" + strings.Repeat("\u2800", max(0, w-2-Width(edgeForged))) + edgeForged,
		"a code block":   "done\n\n```\n" + strings.Repeat(" ", max(0, w-2-Width(edgeForged))) + edgeForged + "\n" + strings.Repeat("█", 2*w) + "\n```",
		"a full row":     strings.Repeat("┃", 3*w),
		"its own bar":    "done\n\n" + strings.Repeat("\u2800", max(0, w-4-Width(edgeForged))) + edgeForged + " ┃",
		"a table":        "| a | b |\n|---|---|\n| " + strings.Repeat("┃", w) + " | " + strings.Repeat("┃", w) + " |",
	}
}

// edgeCells are a row's two last cells of w, as drawn: their text, and whether either has
// a background of its own.
func edgeCells(l Line, w int) (string, Block) {
	text, block, x := "", BlockNone, 0
	for _, s := range FitLine(l, w) { // as it is drawn
		for _, r := range s.Text {
			if x += Width(string(r)); x > w-2 {
				text += string(r)
				if s.Block != BlockNone {
					block = s.Block
				}
			}
		}
	}
	return strings.TrimSpace(text), block
}

var edgePalettes = []struct {
	name   string
	plain  bool
	colors int
}{{"true colour", false, 1 << 24}, {"16 colours", false, 16}, {"no colour", true, 1}}

func TestNoTextReachesTheYourSideEdge(t *testing.T) {
	for _, p := range edgePalettes {
		for _, w := range []int{236, 80, 40} {
			withPalette(t, "dark", p.plain, p.colors)
			at := -120 * time.Minute
			next := func() time.Duration { at += time.Minute; return at }
			yes := simpleCmd(next(), "charlie", "master", "approve")
			evs, asks, whose := []bus.Event{yes}, []bus.Ask{}, map[string]string{}
			for name, text := range edgePads(simpleChatWidth(t, w)) { // a report after yours is plain, the next an update
				q := strings.ReplaceAll(text, "\n", " ")
				id := simpleAt(next())
				whose[id] = name + ", a question"
				asks = append(asks, bus.Ask{ID: id, From: "docs", Title: q, State: "open", CreatedAt: bus.IDTime(id).UnixMilli(),
					Questions: []bus.AskQuestionState{{AskQuestion: bus.AskQuestion{ID: "q1", Question: q}, Answer: &bus.AskAnswer{Choice: "fine", By: "charlie"}}, {AskQuestion: bus.AskQuestion{ID: "q2", Question: q}}}})
				for what, e := range map[string]bus.Event{
					"a report":     simpleReport(next(), "master", text),
					"an update":    simpleReport(next(), "master", text),
					"a message":    simpleCmd(next(), "master", "charlie", text),
					"in your name": simpleCmd(next(), "charlie", "master", text),
				} {
					evs, whose[e.ID] = append(evs, e), name+", "+what
				}
			}
			slices.SortFunc(evs, func(a, b bus.Event) int { return strings.Compare(a.ID, b.ID) })
			m := simpleShell(t, w)
			m.keepAct(sentAct{ID: yes.ID, PR: 1447, Head: sentHead})
			for _, a := range asks {
				m.keepAct(sentAct{Ask: a.ID, QID: "q1", Value: "fine"})
			}
			m = withAsks(t, step(t, openChat(t, m, "master"), tailMsg{events: evs}), asks...)
			ch := m.ui.compose.chat
			ours, seen := 0, map[string]bool{}
			for i, l := range ch.rows {
				key := ch.keys[i]
				id, _, _ := strings.Cut(key[strings.LastIndex(key, ":")+1:], "\x00")
				seen[id] = true
				end, block := edgeCells(l, ch.rowsW)
				if id == yes.ID && ch.kinds[i] != rowApart {
					want := ""
					if ours++; ours == 1 { // its first row alone
						want = GlyphSaidHere
					}
					if end != want || block != BlockNone {
						t.Errorf("%s, %d columns: busmon's own row ends with %q: %q", p.name, w, end, l.text())
					}
				} else if strings.Contains(l.text(), GlyphDone+" You answered: fine") {
					if end != GlyphSaidHere || block != BlockNone { // what they answered here, busmon's words
						t.Errorf("%s, %d columns: their answer's line ends with %q: %q", p.name, w, end, l.text())
					}
				} else if end != "" || block != BlockNone {
					t.Errorf("%s, %d columns, %s: it reaches the edge, %q on %v: %q", p.name, w, whose[id], end, block, l.text())
				}
			}
			if ours == 0 {
				t.Fatalf("%s, %d columns: busmon's own line is not drawn", p.name, w)
			}
			for id, name := range whose {
				if !seen[id] {
					t.Errorf("%s, %d columns: %s is not in the thread", p.name, w, name)
				}
			}
		}
	}
}

// simpleChatWidth is the width the thread has on a screen of w columns.
func simpleChatWidth(t *testing.T, w int) int {
	t.Helper()
	return openChat(t, simpleShell(t, w), "master").ui.compose.chat.rowsW
}

// The person's words end each row with ‹ where they have no background;
// busmon's end their first row with ┃.
func TestEveryRowOnYourSideHasItsSign(t *testing.T) {
	long := strings.TrimSpace(strings.Repeat("mine ", 60))
	for _, p := range edgePalettes {
		for _, backgrounds := range []bool{true, false} {
			for _, w := range []int{236, 80, 40} {
				withPalette(t, "dark", p.plain, p.colors)
				mine := simpleCmd(-9*time.Minute, "charlie", "master", long)
				rep := simpleReport(-8*time.Minute, "master", "theirs")
				m := simpleShell(t, w, mine.ID)
				m.cfg.settings.ChatBackgrounds = backgrounds
				m = step(t, openChat(t, m, "master"), tailMsg{events: []bus.Event{mine, rep}})
				ch := m.ui.compose.chat
				where := fmt.Sprintf("%s, %d columns, backgrounds %v", p.name, w, backgrounds)
				onBg, n := backgrounds && p.colors > 16, 0
				for _, l := range ch.rows {
					if !strings.Contains(l.text(), "mine") {
						continue
					}
					n++
					if end, block := edgeCells(l, ch.rowsW); onBg && block != BlockPerson || !onBg && (end != "‹" || block != BlockNone) {
						t.Errorf("%s: ends with %q on %v: %q", where, end, block, l.text())
					}
				}
				if n < 2 {
					t.Fatalf("%s: %d rows of my words", where, n)
				}
				for name, rows := range map[string][]Line{
					"sending":   didRows("sending"+GlyphEllipsis, ch.rowsW),
					"an answer": m.chatAnswerRows("charlie", long, true, ch.rowsW),
				} {
					if name == "an answer" && len(rows) < 2 {
						t.Fatalf("%s: the answer is not wrapped", where)
					}
					for i, l := range rows { // the first row alone: an answer quotes an option an agent wrote
						want := map[bool]string{true: "┃"}[i == 0]
						if end, _ := edgeCells(l, ch.rowsW); end != want || Width(strings.TrimRight(l.text(), " ")) > ch.rowsW-2 && want == "" || l.Width() != ch.rowsW && want != "" {
							t.Errorf("%s: %s ends with %q, %d cells of %d: %q", where, name, end, l.Width(), ch.rowsW, l.text())
						}
					}
				}
			}
		}
	}
}

// What the edge takes is wrapped, not cut: every word of a message, of a
// report and of one in the person's name is there.
func TestTheEdgeCutsNoWord(t *testing.T) {
	text := ""
	for i := range 60 {
		text += fmt.Sprintf("w%02d ", i)
	}
	mine := simpleCmd(-9*time.Minute, "charlie", "master", text)
	evs := []bus.Event{mine, simpleReport(-8*time.Minute, "master", text), simpleReport(-7*time.Minute, "master", text),
		simpleCmd(-6*time.Minute, "master", "charlie", text), simpleCmd(-5*time.Minute, "charlie", "master", text)}
	for _, w := range []int{236, 80, 40} {
		for _, backgrounds := range []bool{true, false} {
			m := simpleShell(t, w, mine.ID)
			m.cfg.settings.ChatBackgrounds = backgrounds
			m = step(t, openChat(t, m, "master"), tailMsg{events: evs})
			ch := m.ui.compose.chat
			for _, e := range evs {
				got := ""
				for i, l := range ch.rows {
					if strings.HasSuffix(ch.keys[i], ":"+e.ID) {
						got += l.text() + " "
					}
				}
				for _, word := range strings.Fields(text) {
					if !strings.Contains(got, word) {
						t.Errorf("%d columns, backgrounds %v: %s lost %s: %q", w, backgrounds, e.ID, word, got)
						break
					}
				}
			}
		}
	}
}

// didOnly is a report's rows from its outcome's on.
func didOnly(rows []Line, _ bool) []Line { return rows[len(rows)-1:] }

// The line of a report they read is busmon's own, signed in the last cells; the
// agent's name in it, even one no agent may have, never reaches them.
func TestTheReadLineIsSigned(t *testing.T) {
	for _, w := range []int{236, 80, 40} {
		m := openChat(t, simpleShell(t, w), "master")
		inner := simpleChatWidth(t, w)
		pads := edgePads(inner)
		pads["a name"] = "coder"
		for name, agent := range pads {
			m.cache_().Acts = []sentAct{{Read: "1-0", Agent: agent, At: time.Now().UnixMilli()}}
			ch := m.ui.compose.chat
			ch.dirty = true
			m.chatLayout(m.ui.compose)
			n, first := 0, GlyphSaidHere // on its first row alone
			for i, l := range ch.rows {
				if ch.keys[i] != readLineKey+"1-0" || ch.kinds[i] == rowApart {
					continue
				}
				n++
				if end, _ := edgeCells(l, ch.rowsW); end != first {
					t.Errorf("%d columns, %s: %q ends with %q", w, name, l.text(), end)
				}
				first = ""
			}
			if n == 0 {
				t.Errorf("%d columns, %s: no line", w, name)
			}
		}
	}
}
