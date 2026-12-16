package main

import (
	"fmt"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/history"
)

// chat-ui-v2 S3 (plan §7, T§6, T§12 "no unbounded rendering cache"): the
// Markdown cache keeps, per kind of id, the entries of its last two passes at
// its last two widths; what it drops is rendered again when asked.

// bigThreadShell is the chat on coder with n messages, at w×h.
func bigThreadShell(t *testing.T, n, w, h int) Model {
	t.Helper()
	dir := t.TempDir()
	now := time.Now()
	var es []history.Entry
	for i := range n {
		es = append(es, history.Entry{Stream: "cmd", ID: histID(now.Add(time.Duration(i-n-10) * time.Second)),
			F: map[string]string{"from": "coder", "target": "charlie", "type": "reply", "command": fmt.Sprintf("message %d with **bold** text", i)}})
	}
	writeArchive(t, dir, es...)
	return openChat(t, chatShell(t, w, h, &fakeWriter{}, dir), "coder")
}

// A 500-message thread re-read at three widths holds at most two widths'
// worth, the last two; the first is rendered again when it comes back.
func TestMarkdownCacheHoldsTwoWidthsOfAThread(t *testing.T) {
	m := bigThreadShell(t, 500, 160, 45)
	one := m.cache.mdLen()
	if one < 500 {
		t.Fatalf("%d entries after the thread at one width, want its 500", one)
	}
	for _, w := range []int{190, 220} {
		m = step(t, m, tea.WindowSizeMsg{Width: w, Height: 45})
	}
	if n := m.cache.mdLen(); n > 2*one || n < 2*500 {
		t.Fatalf("%d entries after three widths, want the last two widths' %d", n, 2*one)
	}
	before := m.cache.mdRenders
	for _, w := range []int{190, 220} { // the last two widths, each rebuilt from the cache
		m = step(t, m, tea.WindowSizeMsg{Width: w, Height: 45})
		if d := m.cache.mdRenders - before; d != 0 {
			t.Fatalf("width %d, held, rendered %d, want 0", w, d)
		}
	}
	m = step(t, m, tea.WindowSizeMsg{Width: 160, Height: 45}) // dropped: rendered again
	if d := m.cache.mdRenders - before; d < 500 {
		t.Fatalf("the dropped width rendered %d, want the thread's 500", d)
	}
	if n := m.cache.mdLen(); n > 2*one {
		t.Fatalf("%d entries, want at most %d", n, 2*one)
	}
}

// A shown thread is never dropped by passes that do not rebuild it: refreshes
// with other lines, an expanded line rendered each refresh at the chat's own
// width. A new message then renders itself alone.
func TestMarkdownCacheKeepsTheShownThread(t *testing.T) {
	m := bigThreadShell(t, 200, 160, 45)
	ch := m.ui.compose.chat
	w := max(1, ch.rowsW-2)
	now := time.Now()
	for i := range 20 {
		m = step(t, m, tailMsg{events: []bus.Event{{ID: histID(now.Add(time.Duration(-200+i) * time.Millisecond)), Kind: "report",
			Agent: "foureyes", Message: "elsewhere"}}})
		m.cache.markdown(fmt.Sprintf("%d-0", i), "an expanded line", w) // another kind of id, the same width
		m.cache.markdown("1-0", "the expanded line", w)
	}
	before := m.cache.mdRenders
	m = step(t, m, tailMsg{events: []bus.Event{{ID: histID(now), Kind: "cmd", Type: bus.CmdReply, From: "coder", Target: "charlie", Message: "new one"}}})
	if !strings.Contains(strings.Join(paneText(m), "\n"), "new one") {
		t.Fatal("the new message is not shown")
	}
	if d := m.cache.mdRenders - before; d != 1 {
		t.Fatalf("a new message rendered %d, want itself alone", d)
	}
}

// pass is one update pass: the refresh count moves on.
func pass(c *viewCache) { c.refreshes++ }

// A closed thread is dropped once the open one is rebuilt again: the entries
// of the last two passes stay, at one width.
func TestMarkdownCacheDropsAClosedThread(t *testing.T) {
	c := newViewCache()
	thread := func(name string) {
		for i := range 50 {
			c.markdown(fmt.Sprintf("chat:cmd:%s-%d", name, i), "text "+name, 80)
		}
	}
	pass(c)
	thread("a")
	pass(c)
	thread("b") // another thread opened
	if n := c.mdLen(); n != 100 {
		t.Fatalf("%d entries, want both threads' 100 (the last two passes)", n)
	}
	pass(c)
	thread("b") // b rebuilt: a is not shown any more
	if n := c.mdLen(); n != 50 {
		t.Fatalf("%d entries, want b's 50", n)
	}
	before := c.mdRenders
	thread("b")
	if c.mdRenders != before {
		t.Fatal("b rendered again")
	}
	thread("a")
	if d := c.mdRenders - before; d != 50 {
		t.Fatalf("a rendered %d, want 50 (dropped)", d)
	}
}

// Kept: the same id, width and palette render once, however many passes ask
// (a fade frame, a key that only moves a selection, busmon Charm "Caching");
// a new palette or width renders again.
func TestMarkdownCacheServesTheSameKeyOnce(t *testing.T) {
	c := newViewCache()
	for range 30 {
		pass(c)
		c.markdown("1-0", "**hello**", 60)
	}
	if c.mdRenders != 1 {
		t.Fatalf("rendered %d, want 1", c.mdRenders)
	}
	c.markdown("1-0", "**hello**", 61)
	if c.mdRenders != 2 {
		t.Fatalf("a new width rendered %d in all, want 2", c.mdRenders)
	}
	if got := strings.Join(lineTexts(c.markdown("1-0", "**hello**", 60)), "\n"); got != strings.Join(lineTexts(renderMarkdown("**hello**", 60)), "\n") {
		t.Fatalf("served %q", got)
	}
}

// The width dropped is the least recently asked, not the first made: a width
// asked again after a newer one outlives it.
func TestMarkdownCacheDropsTheLeastRecentWidth(t *testing.T) {
	c := newViewCache()
	pass(c)
	c.markdown("chat:cmd:1-0", "text", 80)
	pass(c)
	c.markdown("chat:cmd:1-0", "text", 81)
	pass(c)
	c.markdown("chat:cmd:1-0", "text", 80) // back to 80: held
	pass(c)
	c.markdown("chat:cmd:1-0", "text", 82) // a third: 81 goes
	before := c.mdRenders
	c.markdown("chat:cmd:1-0", "text", 80)
	if c.mdRenders != before {
		t.Fatal("80, asked after 81, was dropped")
	}
	c.markdown("chat:cmd:1-0", "text", 81)
	if c.mdRenders != before+1 {
		t.Fatal("81, the least recent, was kept")
	}
}

// Another palette renders again: its colours are in the lines.
func TestMarkdownCacheFollowsThePalette(t *testing.T) {
	saved := th
	t.Cleanup(func() { th = saved })
	c := newViewCache()
	th, _ = ResolveTheme("dark", "", "", false, 1<<24)
	c.markdown("1-0", "**hello**", 60)
	colour := th.Palette()
	th, _ = ResolveTheme("dark", "", "", true, 1<<24) // no colour
	if th.Palette() == colour {
		t.Fatalf("the same palette %v: the test proves nothing", colour)
	}
	before := c.mdRenders
	c.markdown("1-0", "**hello**", 60)
	if c.mdRenders != before+1 {
		t.Fatalf("a new palette rendered %d, want 1", c.mdRenders-before)
	}
}
