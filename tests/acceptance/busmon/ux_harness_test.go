package busmon

import (
	"reflect"
	"strings"
	"testing"

	"github.com/charmbracelet/x/vt"
)

// drawn is a screen that holds rows, no busmon behind it.
func drawn(t *testing.T, cols int, rows ...string) *Screen {
	s := &Screen{t: t, emu: vt.NewSafeEmulator(cols, len(rows)+2), cols: cols, rows: len(rows) + 2}
	_, _ = s.emu.Write([]byte(strings.Join(rows, "\r\n")))
	return s
}

// TestHarnessReadYou holds readYou on the For you line as §4.1 draws it, and on
// what it must not take for it.
func TestHarnessReadYou(t *testing.T) {
	for _, c := range []struct {
		name, row string
		want      youLine
		ok        bool
	}{
		{"three entries, one cut", "For you 5  T  ◆ merge abc  ◆ answer long ti…  ◆ read r: x  +2 more", youLine{Y: 2, N: 5, More: 2, Entries: []youEntry{
			{Word: "merge", Title: "abc", X: 14}, {Word: "answer", Title: "long ti", Cut: true, X: 27}, {Word: "read", Title: "r: x", X: 46}}}, true},
		{"in a frame", "│ For you 1  T  ◆ yours abc       │", youLine{Y: 2, N: 1, Entries: []youEntry{{Word: "yours", Title: "abc", X: 16}}}, true},
		{"counted, none named", "For you 2  T  +2 more", youLine{Y: 2, N: 2, More: 2}, true},
		{"nothing waits", nothingWaits, youLine{}, false},
		{"another sentence", "master: For you 3 things wait", youLine{}, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got, ok := readYou(drawn(t, 80, "header", "tabs", c.row)); ok != c.ok || !reflect.DeepEqual(got, c.want) {
				t.Errorf("readYou = %+v %v, want %+v %v", got, ok, c.want, c.ok)
			}
		})
	}
}

// TestHarnessWindow: a frame over several columns is a window; a selected
// card's, the inspector's and the Board's own are none.
func TestHarnessWindow(t *testing.T) {
	const heads = " In progress      Review           "
	for _, c := range []struct {
		name string
		rows []string
		want string // a word of the window's text, "" for no window
	}{
		{"a window under the headers", []string{"", "", "", heads, "", "    ╭─ q-card ─────────────╮", "    │ Which way now?       │", "    ╰──────────────────────╯"}, "Which way"},
		{"a window over the headers", []string{"", "", "    ╭──────────────────────╮", "    │ Which way now?       │", "    ╰──────────────────────╯"}, "Which way"},
		{"a card's frame", []string{"", "", "", heads, " ╭─────────────╮", " │  q-card   1h│", " │  working    │", " ╰─────────────╯"}, ""},
		{"the inspector's frame", []string{"", "", "", heads, strings.Repeat(" ", 36) + "╭──────────────────╮", strings.Repeat(" ", 36) + "│ Task inspector   │", strings.Repeat(" ", 36) + "╰──────────────────╯"}, ""},
		{"a frame round the page", []string{"", "", "╭" + strings.Repeat("─", 58) + "╮", "│" + strings.Repeat(" ", 58) + "│", "╰" + strings.Repeat("─", 58) + "╯"}, ""},
		{"a window half drawn", []string{"", "", "", heads, "    ╭──────────────────────╮", "    │ Which way now?       │"}, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			area := areaOf(t, drawn(t, 60, "", "", "", heads))
			s := drawn(t, 60, c.rows...)
			if got := area.windowText(s); (got == "") != (c.want == "") || !strings.Contains(got, c.want) {
				t.Errorf("the window's text is %q, want it to hold %q:\n%s", got, c.want, s.Text())
			}
		})
	}
}

// TestHarnessEntryIs: a cut title may stop before the wanted word or after it.
func TestHarnessEntryIs(t *testing.T) {
	for _, c := range []struct {
		e    youEntry
		want bool
	}{
		{youEntry{Title: "abc-report"}, true},
		{youEntry{Title: "abc-report: read this"}, true},
		{youEntry{Title: "abc-report: rea", Cut: true}, true},
		{youEntry{Title: "abc", Cut: true}, true},
		{youEntry{Title: "ab", Cut: true}, false},
		{youEntry{Title: "abc"}, false},
		{youEntry{Title: "xbc-report"}, false},
	} {
		if got := c.e.is("abc-report"); got != c.want {
			t.Errorf("%+v is abc-report: %v, want %v", c.e, got, c.want)
		}
	}
}
