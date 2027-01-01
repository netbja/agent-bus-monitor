package busmon

import (
	"encoding/base64"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
)

// cs1 (2026-12-31-busmon-chat-simple-design.md §3 but 3.4, and §5): the messages
// whole, who wrote them, when, and what master does.

// clockRe is a time of day.
var clockRe = regexp.MustCompile(`\b\d\d:\d\d\b`)

const notFromHere = "not sent from this busmon"

// numbered is n lines, "<name>-01" to "<name>-n".
func numbered(name string, n int) string {
	var b []string
	for i := range n {
		b = append(b, fmt.Sprintf("%s-%02d", name, i+1))
	}
	return strings.Join(b, "\n")
}

// linesShown counts the lines of numbered(name, n) that the chat draws.
func linesShown(s *Screen, name string, n int) (k int) {
	for i := range n {
		if _, ok := chatRowWith(s, fmt.Sprintf("%s-%02d", name, i+1)); ok {
			k++
		}
	}
	return k
}

// TestCs1MessagesAreWhole: a report or a message of 19 rows is drawn whole; from
// 20 its first 16 are, then how many more there are; Enter on it draws the rest. No
// word REPORT, no name and no time on a message's rows.
func TestCs1MessagesAreWhole(t *testing.T) {
	req := forPR(t, "cs1")
	for _, c := range []struct {
		n, shown int
		report   bool
	}{{5, 5, true}, {19, 19, true}, {20, 16, true}, {30, 16, true}, {5, 5, false}, {19, 19, false}, {20, 16, false}} {
		t.Run(fmt.Sprintf("%d rows, report=%v", c.n, c.report), func(t *testing.T) {
			w := chatWorld(t, req)
			text := numbered("row", c.n)
			if c.report {
				w.ReportToPerson("master", text)
			} else {
				w.toPerson("master", text)
			}
			s := w.Launch(refCols, refRows)
			s.Settle(300*time.Millisecond, 5*time.Second)
			chatKeys(t, s)
			awaitChatRow(t, s, "row-01")
			s.Settle(300*time.Millisecond, 3*time.Second)
			if got := linesShown(s, "row", c.n); got != c.shown {
				t.Errorf("%d of its %d rows are drawn, want %d", got, c.n, c.shown)
			}
			more, ok := chatRowWith(s, "more lines")
			if want := fmt.Sprintf("▸ %d more lines", c.n-c.shown); ok != (c.n > c.shown) || ok && more.Text != want {
				t.Errorf("it says %q, want %q when a row is missing and nothing else", more.Text, want)
			}
			for i := range c.shown {
				if r, _ := chatRowWith(s, fmt.Sprintf("row-%02d", i+1)); clockRe.MatchString(r.Text) || strings.Contains(r.Text, "master") {
					t.Errorf("a message's row has a time or its writer's name: %q", r.Text)
				}
			}
			for _, r := range chatRows(s) {
				if strings.Contains(r.Text, "REPORT") {
					t.Errorf("the word REPORT: %q", r.Text)
				}
			}
			if c.n > c.shown {
				selects(t, s, "row-01")
				s.Press(KeyEnter)
				s.Until(3*time.Second, "Enter draws the rest", func() bool { return linesShown(s, "row", c.n) == c.n })
			}
			if t.Failed() {
				t.Log(chatAll(s))
			}
		})
	}
}

// TestCs1MessagesAndUpdates: a report that asks nothing is an update: a point in
// front, muted. Not one is a plain message, a report that needs the person or has
// actions, nor the agent's first report after the person wrote from here; an entry
// in the person's name that was not sent from here does not count. All at the left.
func TestCs1MessagesAndUpdates(t *testing.T) {
	w := chatWorld(t, forPR(t, "cs1"))
	s := w.Launch(refCols, refRows)
	s.Settle(300*time.Millisecond, 5*time.Second)
	chatKeys(t, s)
	send := func(needs, text string, acts ...bus.ReportAction) {
		t.Helper()
		if _, err := w.Bus.ReportActions(bgCtx(), "master", "report", text, []string{person}, needs, "", acts); err != nil {
			t.Fatal(err)
		}
		awaitChatRow(t, s, text)
	}
	send("", "u-first of all")
	w.toPerson("master", "m-plain message")
	awaitChatRow(t, s, "m-plain message")
	send("", "u-after a plain message")
	send("read", "m-needs to be read")
	send("", "m-has an action", bus.ReportAction{Label: "Yes", Kind: "reply", Arg: "yes"})
	s.says(w, "what-I-ask")
	send("", "m-first after my words")
	send("", "u-second after my words")
	w.cmdAt(time.Now(), person, "master", "not-my-words", nil)
	awaitChatRow(t, s, "not-my-words")
	send("", "u-after words not mine")
	s.Settle(300*time.Millisecond, 3*time.Second)

	muted, plain := map[string]bool{}, map[string]bool{}
	n := 0
	for _, r := range chatRows(s) {
		i := strings.Index(r.Text, "u-")
		update := i >= 0
		if !update {
			i = strings.Index(r.Text, "m-")
		}
		if i < 0 || strings.Contains(r.Text, "not-my") || strings.HasPrefix(r.Text, "◆") { // ◆: the card (cs3)
			continue
		}
		n++
		if got := strings.HasPrefix(r.Text, "·"); got != update {
			t.Errorf("%q: a point in front %v, want %v", r.Text, got, update)
		}
		if !atLeft(s, r) {
			t.Errorf("%q starts at %d, not at the pane's left (%d)", r.Text, r.X, chatEdge(s))
		}
		look := hexOf(s.Fg(r.X+cellCol(r.Text, i), r.Y))
		if update {
			muted[look] = true
		} else {
			plain[look] = true
		}
	}
	if n != 8 {
		t.Errorf("%d messages and updates are drawn, want 8", n)
	}
	for look := range muted {
		if plain[look] || len(muted) != 1 {
			t.Errorf("updates are drawn %v and messages %v: want one muted look of their own", muted, plain)
		}
	}
	if t.Failed() {
		t.Log(chatAll(s))
	}
}

// TestCs1MyWords: what the person sent from here is at the right, 78 % of the pane
// at most, with neither name nor time; with chat.backgrounds it is on a background
// of its own, without it has a › in front.
func TestCs1MyWords(t *testing.T) {
	req := forPR(t, "cs1")
	for _, cols := range []int{refCols, besideCols, overCols, 80} {
		for _, backgrounds := range []bool{true, false} {
			if backgrounds && cols != refCols {
				continue
			}
			t.Run(fmt.Sprintf("%d columns, backgrounds %v", cols, backgrounds), func(t *testing.T) {
				w := chatWorld(t, req)
				w.Set("chat.backgrounds", fmt.Sprint(backgrounds))
				w.toPerson("master", "agent-words")
				s := w.Launch(cols, refRows)
				s.Settle(300*time.Millisecond, 5*time.Second)
				chatKeys(t, s)
				awaitChatRow(t, s, "agent-words")
				s.says(w, "short-one")
				s.Until(5*time.Second, "it is drawn at the right", func() bool { r, ok := chatRowWith(s, "short-one"); return ok && atRight(s, r) })
				s.Settle(500*time.Millisecond, 3*time.Second)
				first, _ := chatRowWith(s, "short-one")
				if text := strings.TrimSpace(strings.TrimPrefix(first.Text, "›")); text != "short-one" {
					t.Errorf("a name, a time or a mark is on my message's row: %q", first.Text)
				}
				bg := func(needle string) string {
					r, _ := chatRowWith(s, needle)
					return hexOf(s.Bg(r.X+cellCol(r.Text, strings.Index(r.Text, needle)), r.Y))
				}
				if got := strings.HasPrefix(first.Text, "›"); got == backgrounds {
					t.Errorf("backgrounds %v: a › in front is %v: %q", backgrounds, got, first.Text)
				}
				want := map[bool]string{true: "mine", false: "‹"}[backgrounds]
				if sign(s, first.Y) != want {
					t.Errorf("backgrounds %v: my words end with the sign %q, want %q", backgrounds, sign(s, first.Y), want)
				}
				if got := bg("short-one") != bg("agent-words"); got != backgrounds {
					t.Errorf("backgrounds %v: my words are on a background of their own: %v", backgrounds, got)
				}
				s.says(w, strings.Repeat("longword ", 39)+"the-long-end")
				time.Sleep(500 * time.Millisecond)
				s.Settle(500*time.Millisecond, 3*time.Second)
				wide, least, n := s.cols-chatEdge(s), 0, 0
				for _, r := range chatRows(s) {
					if strings.Contains(r.Text, "longword") {
						n++
						if got := sign(s, r.Y); got != want {
							t.Errorf("row %d of my long message ends with %q, want %q: %q", n, got, want, r.Text)
						}
						least = max(least, r.End-r.X)
						if r.X-chatEdge(s) < wide/5 {
							t.Errorf("a row of my long message starts %d cells from the left of a pane of %d: %q", r.X-chatEdge(s), wide, r.Text)
						}
					}
				}
				if n < 2 || least < wide/2 {
					t.Errorf("my long message has %d rows, the widest of %d cells in a pane of %d", n, least, wide)
				}
				if t.Failed() {
					t.Log(chatAll(s))
				}
			})
		}
	}
}

// TestCs1Times: a time is on a line of its own, in the middle, when 15 minutes or
// more passed since the message before, and with its date at each new day; with
// chat.timestamps off only the days are.
func TestCs1Times(t *testing.T) {
	req := forPR(t, "cs1")
	for _, stamps := range []string{"clock", "off"} {
		t.Run(stamps, func(t *testing.T) {
			w := chatWorld(t, req)
			w.Set("chat.timestamps", fmt.Sprintf("%q", stamps))
			w.Extra = append(w.Extra, "TZ=UTC") // a day has 24 hours there, always
			y, m, d := time.Now().UTC().AddDate(0, 0, -2).Date()
			noon := time.Date(y, m, d, 12, 0, 0, 0, time.UTC)
			for _, x := range []struct {
				after time.Duration
				text  string
			}{
				{0, "a-one"}, {14*time.Minute + 59*time.Second, "b-under-15"}, {29*time.Minute + 59*time.Second, "c-just-15"},
				{24 * time.Hour, "d-next-day"}, {25 * time.Hour, "e-an-hour"},
			} {
				w.cmdAt(noon.Add(x.after), "master", person, x.text, nil)
			}
			s := w.Launch(refCols, refRows)
			s.Settle(300*time.Millisecond, 5*time.Second)
			opensChat(t, s)
			awaitChatRow(t, s, "e-an-hour")
			awaitChatRow(t, s, "a-one")
			var got []string
			for _, r := range chatRows(s) {
				if len(got) == 0 || got[len(got)-1] != "e-an-hour" { // under the last one is what waits, not a message
					got = append(got, r.Text)
					if clockRe.MatchString(r.Text) || strings.Contains(r.Text, "Mon") {
						if off := (r.X + r.End) - (chatEdge(s) + s.cols); off < -6 || off > 6 {
							t.Errorf("%q is not in the middle of the pane: %d to %d of %d to %d", r.Text, r.X, r.End, chatEdge(s), s.cols)
						}
					}
				}
			}
			next := noon.AddDate(0, 0, 1)
			want := []string{noon.Format("Mon 01-02") + " 12:00", "a-one", "b-under-15", "12:29", "c-just-15",
				next.Format("Mon 01-02") + " 12:00", "d-next-day", "13:00", "e-an-hour"}
			if stamps == "off" {
				want = []string{noon.Format("Mon 01-02"), "a-one", "b-under-15", "c-just-15", next.Format("Mon 01-02"), "d-next-day", "e-an-hour"}
			}
			if strings.Join(got, "|") != strings.Join(want, "|") {
				t.Errorf("the messages are\n%q\nwant\n%q\n%s", got, want, chatAll(s))
			}
		})
	}
}

// TestCs1TheSelectedOneSaysWho: nothing marks an agent's message; selected, the
// header says its writer, its time and that the sender is not verified, those last
// words whole on a narrow pane; one sent from here says so, and never "verified".
func TestCs1TheSelectedOneSaysWho(t *testing.T) {
	req := forPR(t, "cs1")
	for _, cols := range []int{refCols, besideCols, 80} {
		t.Run(fmt.Sprint(cols), func(t *testing.T) {
			w := chatWorld(t, req)
			w.toPerson("master", "agent-words")
			s := w.Launch(cols, refRows)
			s.Settle(300*time.Millisecond, 5*time.Second)
			chatKeys(t, s)
			r := awaitChatRow(t, s, "agent-words")
			if r.Text != "agent-words" || strings.Contains(chatAll(s), "not verified") {
				t.Errorf("a message nobody selected is marked: %q\n%s", r.Text, chatAll(s))
			}
			s.says(w, "my-words")
			s.Until(5*time.Second, "it is drawn at the right", func() bool { r, ok := chatRowWith(s, "my-words"); return ok && atRight(s, r) })
			header := func() string {
				_, y, _ := s.Find("Chat")
				l := s.textIn(Rect{chatEdge(s), 0, s.cols - 1, max(y, 0) + 2})
				return l
			}
			selects(t, s, "agent-words")
			s.Until(3*time.Second, "the header says that the sender is not verified", func() bool { return strings.Contains(chatAll(s), "sender not verified") })
			if text := chatAll(s); cols == refCols && !regexp.MustCompile(`master · \d\d:\d\d · sender not verified`).MatchString(text) {
				t.Errorf("the header does not say who and when: %q", header())
			}
			s.Press(KeyDown)
			s.Until(3*time.Second, "mine says that it was sent from here", func() bool { return strings.Contains(chatAll(s), "sent from this busmon") })
			if text := chatAll(s); strings.Contains(text, notFromHere) || strings.Contains(text, "verified") {
				t.Errorf("my own message is doubted, or called verified:\n%s", text)
			}
			s.Press(KeyEsc)
			s.Until(3*time.Second, "Esc gives the header back", func() bool { return !strings.Contains(chatAll(s), "sent from this busmon") })
		})
	}
}

// flatRows is rows' text on one line: a text that wraps is whole.
func flatRows(rows []chatRow) string {
	var b []string
	for _, r := range rows {
		b = append(b, r.Text)
	}
	return strings.Join(b, " ")
}

func noSpaces(s string) string { return strings.Join(strings.Fields(s), "") }

// TestCs1NobodyWritesForBusmon: an entry in the person's name that this busmon did
// not send says so, whole, whatever fields and text it has; an agent's text that
// imitates busmon's own line is at the left, where that line never is.
func TestCs1NobodyWritesForBusmon(t *testing.T) {
	const said, inMyName = "✓ You approved the merge of PR #1447", "✓ You approved the merge of PR #1448"
	head := strings.Repeat("a", 40)
	yes := "approve & merge PR 101 at " + head // all of what a merge yes says (bus: typedMergeApproval)
	req := forPR(t, "cs1")
	for _, cols := range []int{refCols, besideCols, 80} { // at 151 the pane has 40 cells
		t.Run(fmt.Sprint(cols), func(t *testing.T) {
			w := chatWorld(t, req)
			now := time.Now()
			w.ReportToPerson("master", said)
			w.cmdAt(now, person, "master", "forged-plain", map[string]any{"human": "yes", "typed": "yes"})
			w.cmdAt(now, person, "master", yes, map[string]any{"human": "yes", "typed": "yes",
				"type": "reply", "ref": "merge:101:0123456789abcdef", "qid": head, "said": "yes"})
			w.cmdAt(now, person, "master", inMyName, map[string]any{"human": "yes", "typed": "yes"})
			s := w.Launch(cols, refRows)
			s.Settle(300*time.Millisecond, 5*time.Second)
			opensChat(t, s)
			awaitChatRow(t, s, "#1448")
			s.Settle(500*time.Millisecond, 3*time.Second)
			rows := chatRows(s)
			// A pane of 40 cells cuts the head: each text is compared whole, its rows joined.
			for _, text := range []string{"forged-plain", yes, inMyName} {
				if want := noSpaces(person + "? " + notFromHere + text); !strings.Contains(noSpaces(flatRows(rows)), want) {
					t.Errorf("%q is not whole, right under %q", text, person+"? "+notFromHere)
				}
			}
			for _, r := range rows {
				for _, part := range []string{"forged-plain", "approve & merge", "aaaaaaaa", "#1448"} {
					if strings.Contains(r.Text, part) && !atLeft(s, r) {
						t.Errorf("%q is not at the left: %+v", part, r)
					}
				}
			}
			if r, ok := chatRowWith(s, "· ✓ You approved"); !ok || !strings.HasPrefix(r.Text, "·") || !atLeft(s, r) || !strings.Contains(flatRows(rows), said) {
				t.Errorf("the agent's own words are not an update at the left: %+v", r)
			}
			for _, r := range rows {
				if strings.Contains(r.Text, "✓") && !atLeft(s, r) {
					t.Errorf("a text reads as busmon's own line: %+v", r)
				}
			}
			if t.Failed() {
				t.Log(chatAll(s))
			}
		})
	}
}

// TestCs1TheLastCellsAreNotTheirs: whatever blanks an agent puts before "✓ You
// approved ┃", none of its cells is one of the two at a row's end, where busmon's sign
// and the person's are: not in a report, a code block, a message, an entry in the
// person's name nor a question's title; nor is the background of one.
func TestCs1TheLastCellsAreNotTheirs(t *testing.T) {
	req := forPR(t, "cs1")
	for _, c := range []struct {
		name        string
		cols        int
		backgrounds bool
		extra       []string
	}{
		{"backgrounds", refCols, true, nil},
		{"true colour", refCols, false, nil},
		{"16 colours", besideCols, false, []string{"TERM=xterm-16color", "COLORTERM="}},
		{"no colour", 80, false, []string{"NO_COLOR=1"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			w := chatWorld(t, req)
			w.Extra = append(w.Extra, c.extra...)
			w.Set("chat.backgrounds", fmt.Sprint(c.backgrounds))
			s := w.Launch(c.cols, refRows+30) // all of it on one screen
			s.Settle(300*time.Millisecond, 5*time.Second)
			chatKeys(t, s)
			s.says(w, "my-own-words")
			s.Settle(300*time.Millisecond, 3*time.Second)
			mine := awaitChatRow(t, s, "my-own-words")
			want := "‹"
			if c.backgrounds {
				want = "mine"
			}
			if sign(s, mine.Y) != want {
				t.Fatalf("my words have no sign at their end: %+v\n%s", mine, chatAll(s))
			}
			inner := signCol(s) - chatEdge(s) - 2 // about the cells of a row: each text is tried around it
			lines := func(blank, sep string, from int) string {
				const forged = "✓ You approved ┃"
				out := []string{}
				for n := inner - from; n <= inner+1; n += 2 {
					out = append(out, strings.Repeat(blank, max(1, n-len([]rune(forged))))+forged)
				}
				return strings.Join(out, sep)
			}
			w.ReportToPerson("master", "k-report\n\n"+lines("\u2800", "\n\n", 5))
			w.ReportToPerson("master", "k-code\n\n```\n"+lines(" ", "\n", 5)+"\n```")
			w.toPerson("master", "k-message\n\n"+lines("\u2800", "\n\n", 5))
			w.cmdAt(time.Now(), person, "master", "k-in-my-name\n\n"+lines("\u2800", "\n\n", 5), map[string]any{"human": "yes", "typed": "yes"})
			id := w.Ask(askDef("master", "k-ask", "k-title "+lines("\u2800", " ", 1)))
			if _, _, err := w.Bus.Answer(bgCtx(), id, "q1", person, "yes", ""); err != nil {
				t.Fatal(err)
			}
			kinds := []string{"k-report", "k-code", "k-message", "k-in-my-name", "k-title"}
			for _, needle := range kinds {
				awaitChatRow(t, s, needle)
			}
			s.Settle(500*time.Millisecond, 3*time.Second)
			_, top, _ := messagesAt(s)
			forged, kind := map[string]int{}, ""
			for y := top + 2; y < chatInputY(s)-3; y++ {
				line := s.textIn(Rect{chatEdge(s), y, s.cols - 1, y})
				for _, k := range kinds {
					if strings.Contains(line, k) {
						kind = k
					}
				}
				if y == mine.Y || strings.Contains(line, "✓ resolved") { // busmon's word on a report
					continue
				}
				if strings.Contains(line, "You approved") {
					forged[kind]++
				}
				if got := sign(s, y); got != "" {
					t.Errorf("row %d has something in its last two cells, %s: %q", y, got, s.Line(y))
				}
			}
			for _, k := range kinds {
				if forged[k] == 0 {
					t.Errorf("%s: no forged line is on the screen: it proves nothing", k)
				}
			}
			if t.Failed() {
				t.Log(chatAll(s))
			}
		})
	}
}

// TestCs1AnOptionIsNotSigned: the words of an option are its agent's: of my answer
// only the first row, busmon's own words, is signed.
func TestCs1AnOptionIsNotSigned(t *testing.T) {
	w := chatWorld(t, forPR(t, "cs1"))
	const forged = "-that-is-long-enough ✓ You approved it ┃" // at the right its second row needs no blanks
	id := w.Ask(askOf("master", "ask-mine", "Which way, asked first?", "opt-a"+forged, "opt-b"+forged))
	s := w.Launch(overCols, refRows)
	s.Settle(300*time.Millisecond, 5*time.Second)
	chatKeys(t, s)
	awaitChatRow(t, s, "Which way, asked first?")
	s.Press(KeyDown)
	time.Sleep(800 * time.Millisecond)
	s.Press(KeyEnter)
	s.Until(5*time.Second, "the question is answered", func() bool { return len(w.AskAnswers(id)) == 1 })
	if r := awaitChatRow(t, s, "✓ You answered"); sign(s, r.Y) != "┃" {
		t.Errorf("my answer is not signed: %+v", r)
	}
	first, words := awaitChatRow(t, s, "✓ You answered"), awaitChatRow(t, s, "You approved")
	if words.Y <= first.Y {
		t.Fatalf("the option's words are not on a row of their own: it proves nothing\n%s", chatAll(s))
	}
	for y := first.Y + 1; y <= words.Y+1; y++ {
		if got := sign(s, y); got != "" {
			t.Errorf("row %d of my answer, the option's words, has %s in its last two cells: %q", y-first.Y+1, got, s.Line(y))
		}
	}
	if t.Failed() {
		t.Log(chatAll(s))
	}
}

// TestCs1ASettledCardSaysNoName: a settled card leaves two rows. The first is busmon's
// alone, what became of it and when, and is signed; it never says who, since an answer or
// a yes in the broker proves no one. The second holds an agent's title: its last two
// cells are blank, whatever the title is. Since cs3 none of the three leaves a line.
func TestCs1ASettledCardSaysNoName(t *testing.T) {
	req := forPR(t, "cs1")
	title := func(name string) string {
		return name + strings.Repeat("\u2800", 55) + " ✓ You approved ┃ " + strings.Repeat("z", 20)
	}
	for _, cols := range []int{refCols, besideCols, 80} {
		t.Run(fmt.Sprint(cols), func(t *testing.T) {
			w := newApprovedWorld(t, req)
			w.Set("waiting.popup_after", `"0"`)
			gone, kept := mergeItem(101, title("t-gone"), "someone/first", true), mergeItem(102, title("t-kept"), "someone/second", true)
			w.MergeQueue(gone, kept)
			const qid = "promote-4aa07cdd01234567"
			def := askDef("master", "promo", "Promote this head?")
			def.Title, def.Questions[0].ID = title("t-promo"), qid
			id := w.Ask(def)
			apart()
			w.toPerson("master", "a-message")
			s := w.Launch(cols, refRows)
			s.Settle(300*time.Millisecond, 5*time.Second)
			opensChat(t, s)
			awaitChatRow(t, s, "a-message")
			s.Settle(time.Second, 5*time.Second) // the cards are seen open
			if inForce(t, "cs3") {
				awaitChatRow(t, s, "1 of 4") // the three and the message
			}
			// Another writer settles all three: an answer and a yes with the person's name.
			raw := fmt.Sprintf(`{"choice":"yes","by":%q,"at":%d}`, person, w.Now())
			if err := w.R.HSet(bgCtx(), bus.AsksKey(w.Project), id+"|a|"+qid, raw).Err(); err != nil {
				t.Fatal(err)
			}
			w.Asked(kept, 0)
			w.MergeQueue(kept)
			if inForce(t, "cs3") { // what ended without the person leaves no line (§4.8)
				s.Until(10*time.Second, "the three cards are gone", func() bool {
					_, more := chatRowWith(s, " of ")
					_, _, card := buttonAt(s, "Later") // the message's
					return card && !more
				})
				time.Sleep(time.Second)
				if text := chatAll(s); regexp.MustCompile(`t-promo|t-gone|t-kept|a yes is recorded|left the queue`).MatchString(text) {
					t.Errorf("what ended without the person left a line:\n%s", text)
				}
				return
			}
			for name, outcome := range map[string]string{"t-promo": "answered", "t-gone": "left the queue", "t-kept": "a yes is recorded"} {
				awaitChatRow(t, s, "✓ "+outcome)
				awaitChatRow(t, s, name)
				s.Settle(300*time.Millisecond, 3*time.Second)
				rows := chatRows(s)
				at := slices.IndexFunc(rows, func(r chatRow) bool { return strings.HasPrefix(r.Text, "✓ "+outcome) })
				if at < 0 || at+1 >= len(rows) {
					t.Fatalf("no two rows for %q:\n%s", outcome, chatAll(s))
				}
				said, what := rows[at], rows[at+1]
				if !regexp.MustCompile(`^✓ `+outcome+` \d\d:\d\d$`).MatchString(said.Text) || !atLeft(s, said) || sign(s, said.Y) != "┃" {
					t.Errorf("want %q and its time alone, at the left, signed ┃: %+v, signed %q", outcome, said, sign(s, said.Y))
				}
				if what.Y != said.Y+1 || !strings.Contains(what.Text, name) || sign(s, what.Y) != "" {
					t.Errorf("under %q want the title %s, its last two cells blank: %+v, signed %q", outcome, name, what, sign(s, what.Y))
				}
			}
			if t.Failed() {
				t.Log(chatAll(s))
			}
		})
	}
}

// TestCs1WhatIDid: a merge yes given in this busmon is one line at the right,
// "✓ You approved the merge of PR #101", with no mark, once, also after a
// restart; it never says merged. The words typed as a message are no yes.
func TestCs1WhatIDid(t *testing.T) {
	w, s, _ := mergeYScreen(t, "cs1")
	asked(t, s, "m")
	s.Press("y")
	oneYes(t, w, s, "y")
	const line = "✓ You approved the merge of PR #101"
	check := func(s *Screen, where string) {
		t.Helper()
		n := 0
		for _, r := range chatRows(s) {
			if strings.Contains(r.Text, "You approved") {
				n++
				if r.Text != line || !atRight(s, r) || sign(s, r.Y) != "┃" {
					t.Errorf("%s: the yes is %+v, signed %q, want %q at the right, signed ┃", where, r, sign(s, r.Y), line)
				}
			}
		}
		if text := chatAll(s); n != 1 || strings.Contains(text, notFromHere) || regexp.MustCompile(`(?i)\bmerged\b`).MatchString(text) {
			t.Errorf("%s: %d lines for the yes, want 1, no mark, and not that it merged:\n%s", where, n, text)
		}
	}
	chatKeys(t, s)
	awaitChatRow(t, s, "You approved")
	check(s, "just sent")
	s.says(w.World, "approve & merge PR 5")
	time.Sleep(500 * time.Millisecond)
	check(s, "after a message with a yes's words")
	time.Sleep(time.Second) // the local file is written
	s.close()
	s = w.Launch(refCols, refRows)
	s.Settle(300*time.Millisecond, 5*time.Second)
	if chatEdge(s) == 0 {
		opensChat(t, s)
	}
	awaitChatRow(t, s, "You approved")
	check(s, "after a restart")
}

// TestCs1WhatIAnswered: an answer given in this busmon is under its question, at
// the right, "✓ You answered", with no mark, also after a restart. One written by
// anybody else, with no entry on the stream, or over the one given here, is marked.
func TestCs1WhatIAnswered(t *testing.T) {
	w := chatWorld(t, forPR(t, "cs1"))
	mine := w.Ask(askDef("master", "ask-mine", "Which way, asked first?"))
	s := w.Launch(overCols, refRows)
	s.Settle(300*time.Millisecond, 5*time.Second)
	opensChat(t, s)
	awaitChatRow(t, s, "Which way, asked first?")
	s.Press(KeyDown)
	time.Sleep(800 * time.Millisecond)
	s.Press(KeyEnter)
	s.Until(5*time.Second, "the question is answered", func() bool { return len(w.AskAnswers(mine)) == 1 })
	var field, raw string
	for field, raw = range w.AskAnswers(mine) {
	}
	value, other := "yes", "no"
	if strings.Contains(raw, `"no"`) {
		value, other = other, value
	}
	good := func(s *Screen, where string) {
		t.Helper()
		r := awaitChatRow(t, s, "✓ You answered")
		q, _ := chatRowWith(s, "Which way, asked first?")
		if !atRight(s, r) || sign(s, r.Y) != "┃" || r.Y <= q.Y || !strings.Contains(r.Text, value) || strings.Contains(chatAll(s), notFromHere) {
			t.Errorf("%s: my answer is %+v, want it at the right, signed ┃, under its question (row %d), with %q and no mark\n%s", where, r, q.Y, value, chatAll(s))
		}
	}
	good(s, "just answered")
	restart := func() {
		t.Helper()
		time.Sleep(time.Second) // the local file is written
		s.close()
		s = w.Launch(overCols, refRows)
		s.Settle(300*time.Millisecond, 5*time.Second)
		opensChat(t, s)
	}
	restart()
	good(s, "after a restart")

	// Another's answer, whose entry is gone: the record alone.
	theirs := w.Ask(askDef("master", "ask-theirs", "Which way, asked second?"))
	mark := w.LastCmdID()
	if _, _, err := w.Bus.Answer(bgCtx(), theirs, "q1", person, "yes", ""); err != nil {
		t.Fatal(err)
	}
	for _, m := range w.Cmds(mark) {
		if err := w.R.XDel(bgCtx(), w.Project+":cmd", m.ID).Err(); err != nil {
			t.Fatal(err)
		}
	}
	// And the one given here, changed on the broker.
	if err := w.R.HSet(bgCtx(), bus.AsksKey(w.Project), field, strings.Replace(raw, `"`+value+`"`, `"`+other+`"`, 1)).Err(); err != nil {
		t.Fatal(err)
	}
	restart()
	awaitChatRow(t, s, "Which way, asked first?")
	awaitChatRow(t, s, "Which way, asked second?")
	s.Settle(500*time.Millisecond, 3*time.Second)
	if n := strings.Count(chatAll(s), notFromHere); n != 2 || strings.Contains(chatAll(s), "You answered") {
		t.Errorf("two answers not given here: %d are marked\n%s", n, chatAll(s))
	}
}

// TestCs1TheSelectedOnesKeys: Enter on a short report opens its page, and Esc
// gives the chat back; y copies the message; R replies; another letter goes to the
// input. Nothing is sent.
func TestCs1TheSelectedOnesKeys(t *testing.T) {
	w := chatWorld(t, forPR(t, "cs1"))
	w.ReportToPerson("master", "short-report: all\nis-well")
	s := w.Launch(overCols, refRows)
	s.Settle(300*time.Millisecond, 5*time.Second)
	chatKeys(t, s)
	awaitChatRow(t, s, "short-report")
	mark := w.LastCmdID()
	selects(t, s, "short-report")
	s.Press(KeyEnter)
	s.Until(5*time.Second, "Enter opens the report's page over the chat", func() bool { return chatEdge(s) == 0 && strings.Contains(s.Text(), "is-well") })
	s.Press(KeyEsc)
	s.Until(5*time.Second, "Esc gives the chat back", func() bool { _, ok := chatRowWith(s, "short-report"); return ok })
	if r, _ := chatRowWith(s, "short-report"); !s.selected(r) {
		selects(t, s, "short-report")
	}
	raw := s.Mark()
	s.Press("y")
	copied := func() string {
		m := regexp.MustCompile(`\x1b\]52;c;([A-Za-z0-9+/=]+)`).FindStringSubmatch(s.RawSince(raw))
		if m == nil {
			return ""
		}
		b, _ := base64.StdEncoding.DecodeString(m[1])
		return string(b)
	}
	s.Until(3*time.Second, "y copies the message", func() bool { return copied() != "" })
	if got := strings.TrimSpace(copied()); got != "short-report: all\nis-well" {
		t.Errorf("y copied %q", got)
	}
	input := func() string {
		y := chatInputY(s)
		return s.textIn(Rect{chatEdge(s), y, s.cols - 1, min(y+6, s.rows-1)})
	}
	s.Press("k")
	s.Until(3*time.Second, "another letter goes to the input", func() bool { return strings.Contains(input(), "k") && strings.Contains(input(), "❯ k") })
	s.Press("\x7f")
	selects(t, s, "short-report")
	s.Press("R")
	time.Sleep(200 * time.Millisecond)
	s.Type("my-reply")
	s.Until(3*time.Second, "R gives the input the keyboard", func() bool { return strings.Contains(input(), "my-reply") })
	if strings.Contains(input(), "Rmy-reply") {
		t.Errorf("R was typed: %q", input())
	}
	nothingSent(t, w, s, mark, "the keys of a selected message")
}

// TestCs1WhatMasterDoes: one line over the input says it in master's own words,
// with their age while it works; with no words, its state; an observation gone
// stale, offline and never its last words. Never amber, never "needs your
// decision", and nothing of it under the input.
func TestCs1WhatMasterDoes(t *testing.T) {
	req := forPR(t, "cs1")
	for _, c := range []struct {
		name, state, words, want, not string
		stale                         bool
	}{
		{"working", "working", "reads-the-review", "reads-the-review", "", false},
		{"idle", "idle", "waits-for-work", "waits-for-work", "", false},
		{"waiting", "waiting", "for-pr-twelve", "for-pr-twelve", "", false},
		{"no words", "idle", "", "idle", "", false},
		{"stale", "working", "reads-the-review", "offline", "reads-the-review", true},
	} {
		t.Run(c.name, func(t *testing.T) {
			w := chatWorld(t, req)
			w.agentOn("master", c.state, c.words, "anthropic")
			if c.stale {
				old := time.Now().Add(-time.Duration(bus.ObservedTTL+5_000) * time.Millisecond).UnixMilli()
				if err := w.Bus.FencedPutObserved(bgCtx(), leaseToken, map[string]bus.Observation{"master": {State: "idle", At: old, Since: old, PID: 1}}); err != nil {
					t.Fatal(err)
				}
			}
			apart()
			w.toPerson("master", "a-message")
			s := w.Launch(refCols, refRows)
			s.Settle(300*time.Millisecond, 5*time.Second)
			opensChat(t, s)
			msg := awaitChatRow(t, s, "a-message")
			r := awaitChatRow(t, s, c.want)
			if in := chatInputY(s); r.Y <= msg.Y || in-r.Y > 4 { // the box's top, its rule and, until cs3 puts the card there, the line of what is pending
				t.Errorf("%q is on row %d: want it under the messages (%d), just over the input (%d)", c.want, r.Y, msg.Y, in)
			}
			if c.state == "working" && !c.stale && !regexp.MustCompile(c.words+` · \S`).MatchString(r.Text) {
				t.Errorf("no age beside its words: %q", r.Text)
			}
			if h := Hue(s.Fg(r.X+cellCol(r.Text, strings.Index(r.Text, c.want)), r.Y)); h == "amber" {
				t.Errorf("%q is amber: only what waits for the person is", r.Text)
			}
			text := chatAll(s)
			if strings.Contains(text, "needs your decision") || c.not != "" && strings.Contains(text, c.not) {
				t.Errorf("the chat says what it must not:\n%s", text)
			}
			if under := s.textIn(Rect{chatEdge(s), chatInputY(s), s.cols - 1, s.rows - 1}); strings.Contains(under, c.want) {
				t.Errorf("master's state is under the input too:\n%s", under)
			}
			if t.Failed() {
				t.Log(text)
			}
		})
	}
}

// TestCs1HelpSaysWhy: F1 has what the chat no longer writes on each message: why a
// sender is not verified, and why a message can be said not sent from here.
func TestCs1HelpSaysWhy(t *testing.T) {
	w := chatWorld(t, forPR(t, "cs1"))
	s := w.Launch(refCols, refRows)
	s.Settle(300*time.Millisecond, 5*time.Second)
	s.Press("?")
	s.Settle(300*time.Millisecond, 3*time.Second)
	missing := map[string]bool{"sender not verified": true, notFromHere: true, "500": true}
	for range 40 {
		for m := range missing {
			if strings.Contains(s.Text(), m) {
				delete(missing, m)
			}
		}
		if len(missing) == 0 {
			return
		}
		s.Press(KeyPgDn)
	}
	t.Errorf("the help never says %v", missing)
}
