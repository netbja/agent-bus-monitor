package main

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/forge"
)

// busmon-chat-simple-design §4.7: Details on a merge's card opens the PR's page.

var ghOR = forge.Forge{Kind: forge.GitHub, Host: "github.com", Owner: "o", Repo: "r"}

const page309 = "https://github.com/o/r/pull/309"

// Only the page of the very PR, whole, on the one forge with a reader.
func TestIsPRPage(t *testing.T) {
	for _, ok := range []string{page309, page309 + "/files", "https://GitHub.com/O/R/pull/309"} {
		if !isPRPage(ghOR, 309, ok) {
			t.Errorf("%q is refused", ok)
		}
	}
	for _, no := range []string{"", page309 + "/", page309 + "/files/", page309 + "0", page309 + "?a", page309 + "#a", " " + page309, page309 + "\n",
		"http://github.com/o/r/pull/309", "https://github.com/o/r/pull/310", "https://u@github.com/o/r/pull/309", "https://github.com/o/r/pull/309/files/../../310"} {
		if isPRPage(ghOR, 309, no) {
			t.Errorf("%q is taken", no)
		}
	}
	ks := ghOR
	ks.Repo = "ks"
	if isPRPage(ks, 309, "https://github.com/o/k\u017f/pull/309") {
		t.Error("ſ is taken for s")
	}
	for name, f := range map[string]forge.Forge{"no checkout": {}, "gitlab": {Kind: forge.GitLab, Host: "github.com", Owner: "o", Repo: "r"},
		"no adapter": {Kind: forge.None, Host: "github.com", Owner: "o", Repo: "r"}, "no owner": {Kind: forge.GitHub, Host: "github.com", Repo: "r"}} {
		if isPRPage(f, 309, page309) {
			t.Errorf("%s: taken", name)
		}
	}
	// An origin that is not one owner and one repository matches nothing, its own text included.
	for _, f := range []forge.Forge{{Kind: forge.GitHub, Host: "github.com", Owner: "o/..", Repo: "r"}, {Kind: forge.GitHub, Host: "github.com", Owner: "o", Repo: ".."},
		{Kind: forge.GitHub, Host: "github.com", Owner: ".", Repo: "r"}, {Kind: forge.GitHub, Host: "github.com", Owner: "o", Repo: "r?a="},
		{Kind: forge.GitHub, Host: "github.com", Owner: "%2e%2e", Repo: "r"}, {Kind: forge.GitHub, Host: "u@github.com", Owner: "o", Repo: "r"}} {
		if l := "https://" + f.Host + "/" + f.Owner + "/" + f.Repo + "/pull/309"; isPRPage(f, 309, l) {
			t.Errorf("%q is taken", l)
		}
	}
	if isPRPage(ghOR, 0, "https://github.com/o/r/pull/0") {
		t.Error("a row with no PR number is taken")
	}
}

// A browser is tried in a session with a display and no SSH, where its program is.
func TestURLOpenerBrowser(t *testing.T) {
	for name, c := range map[string]struct {
		goos string
		env  map[string]string
		none bool // the program is not on the PATH
		want string
	}{
		"x11":            {"linux", map[string]string{"DISPLAY": ":0"}, false, "/bin/xdg-open"},
		"wayland":        {"linux", map[string]string{"WAYLAND_DISPLAY": "wayland-0"}, false, "/bin/xdg-open"},
		"no display":     {"linux", nil, false, ""},
		"no program":     {"linux", map[string]string{"DISPLAY": ":0"}, true, ""},
		"ssh connection": {"linux", map[string]string{"DISPLAY": ":0", "SSH_CONNECTION": "a"}, false, ""},
		"ssh tty":        {"linux", map[string]string{"DISPLAY": ":0", "SSH_TTY": "a"}, false, ""},
		"mac":            {"darwin", nil, false, "/bin/open"},
		"mac over ssh":   {"darwin", map[string]string{"SSH_TTY": "a"}, false, ""},
		"another system": {"freebsd", map[string]string{"DISPLAY": ":0"}, false, ""},
	} {
		o := urlOpener{goos: c.goos, env: func(k string) string { return c.env[k] }, look: func(n string) (string, error) {
			if c.none {
				return "", errors.New("none")
			}
			return "/bin/" + n, nil
		}}
		if got := o.browser(); got != c.want {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
	if got := (urlOpener{}).browser(); got != "" {
		t.Errorf("the zero opener has a browser: %q", got)
	}
}

// fakeBrowser is an opener that records its links and ends with end.
func fakeBrowser(got *[]string, end error) urlOpener {
	return urlOpener{goos: "darwin", env: func(string) string { return "" }, look: func(n string) (string, error) { return n, nil }, wait: time.Second,
		start: func(bin, link string) (<-chan error, error) {
			*got = append(*got, bin+" "+link)
			done := make(chan error, 1)
			done <- end
			return done, nil
		}}
}

func TestURLOpenerOpen(t *testing.T) {
	var got []string
	if said := fakeBrowser(&got, nil).open("open", "l"); said != linkSent {
		t.Errorf("ends well: %q", said)
	}
	if said := fakeBrowser(&got, errors.New("exit 3")).open("open", "l"); said != linkFailed {
		t.Errorf("fails: %q", said)
	}
	o := urlOpener{wait: time.Millisecond, start: func(string, string) (<-chan error, error) { return make(chan error), nil }}
	if said := o.open("open", "l"); said != linkSent {
		t.Errorf("still runs: %q", said)
	}
	o.start = func(string, string) (<-chan error, error) { return nil, errors.New("no such file") }
	if said := o.open("open", "l"); said != linkFailed {
		t.Errorf("does not start: %q", said)
	}
}

// linkCard is mergeCard in a checkout of o/r, with an opener that ends with end.
func linkCard(t *testing.T, end error, change func(*bus.MergeQueueRecord)) (Model, *mergeFake, *[]string) {
	t.Helper()
	m, f, _ := mergeCard(t, change)
	got := &[]string{}
	m.cfg.st.forge, m.snap.planState.forge = ghOR, ghOR
	m.cfg.opener = fakeBrowser(got, end)
	return m, f, got
}

// Details opens the page once, its link on the card, which stays with the keyboard; Enter
// again copies. No yes is sent.
func TestChatCardDetailsOpensThePR(t *testing.T) {
	m, f, got := linkCard(t, nil, func(q *bus.MergeQueueRecord) {
		for i := range q.Items {
			if q.Items[i].Number == 309 {
				q.Items[i].FilesURL = page309 + "/files"
			}
		}
	})
	n := len(m.chatItems(m.ui.compose.chat))
	m = tap(t, cardPick(t, m, "Details"), kEnter)
	card := strings.Join(chatCardText(m), "\n")
	if !slices.Equal(*got, []string{"open " + page309 + "/files"}) || !strings.Contains(card, page309+"/files") || !strings.Contains(card, linkSent) ||
		!strings.Contains(card, "Merge PR #309") || cardPicked(m) != "Copy the link" {
		t.Fatalf("opened %q, selected %q:\n%s", *got, cardPicked(m), screen(m))
	}
	m.View()
	passes(t, time.Second)
	m, cmd := pressCmd(t, m, kEnter)
	copied := ""
	for _, msg := range runAll(t, cmd, 200*time.Millisecond) {
		next, more := m.Update(msg)
		m = next.(Model)
		for _, x := range runAll(t, more, 200*time.Millisecond) {
			if s := tea.SetClipboard(page309 + "/files")(); x == s {
				copied = page309 + "/files"
			}
		}
	}
	if copied == "" || len(*got) != 1 || cardPicked(m) != "Copy the link" {
		t.Errorf("Enter again: copied %q, opened %q, selected %q, flash %q", copied, *got, cardPicked(m), m.ui.flash)
	}
	if len(f.calls) != 0 || len(m.chatItems(m.ui.compose.chat)) != n {
		t.Errorf("calls %v, %d items, want none and %d", f.calls, len(m.chatItems(m.ui.compose.chat)), n)
	}
}

// A click on Details while Merge has the keyboard moves it: the Enter after it is no yes.
func TestChatCardDetailsClickLeavesMerge(t *testing.T) {
	m, f, got := linkCard(t, nil, nil)
	m = tap(t, m, kDown)
	if cardPicked(m) != mergeButton {
		t.Fatalf("fixture: %q selected", cardPicked(m))
	}
	m = cardClick(t, m, "Details")
	if m = tap(t, m, kEnter); len(f.calls) != 0 || len(*got) != 1 || cardPicked(m) != "Copy the link" {
		t.Fatalf("calls %v, opened %q, selected %q", f.calls, *got, cardPicked(m))
	}
}

// What is said when it did not open; a link that is not this PR's is never opened.
func TestChatCardDetailsSaysHowItWent(t *testing.T) {
	m, _, _ := linkCard(t, errors.New("exit 3"), nil)
	m = tap(t, cardPick(t, m, "Details"), kEnter)
	if c := strings.Join(chatCardText(m), "\n"); !strings.Contains(c, linkFailed) || strings.Contains(c, linkSent) {
		t.Errorf("a failure:\n%s", c)
	}
	seq := m.ui.cardLink.seq
	if m = step(t, m, cardLinkMsg{seq - 1, linkSent}); m.ui.cardLink.said != linkFailed {
		t.Errorf("an older opening's end is said of this one: %q", m.ui.cardLink.said)
	}
	m, _, got := linkCard(t, nil, func(q *bus.MergeQueueRecord) {
		for i := range q.Items {
			q.Items[i].FilesURL = "https://github.com/o/r/pull/1/files"
		}
	})
	m = tap(t, cardPick(t, m, "Details"), kEnter)
	if c := strings.Join(chatCardText(m), "\n"); len(*got) != 0 || !strings.Contains(c, linkNotTheir) || !strings.Contains(c, "pull/1/files") {
		t.Errorf("another PR's page: opened %q:\n%s", *got, c)
	}
}

// With no room for the whole link the merge's page opens too, with the link, which y copies.
func TestChatCardDetailsNoRoom(t *testing.T) {
	long := page309 + "?" + strings.Repeat("x", linkMax)
	m, f, got := linkCard(t, nil, func(q *bus.MergeQueueRecord) {
		for i := range q.Items {
			q.Items[i].FilesURL = long
		}
	})
	m = tap(t, cardPick(t, m, "Details"), kEnter)
	p := m.rd.top()
	if p == nil || p.kind != ovMerge || p.plain != long || len(*got) != 0 || len(f.calls) != 0 || m.ui.flash != linkNotTheir {
		t.Fatalf("no merge page with the link: open %v, opened %q, calls %v, flash %q", m.rd.open(), *got, f.calls, m.ui.flash)
	}
}

// A link with nothing to draw opens the merge's page, and the card still works after it.
func TestChatCardDetailsInvisibleLink(t *testing.T) {
	m, f, got := linkCard(t, nil, func(q *bus.MergeQueueRecord) {
		for i := range q.Items {
			q.Items[i].FilesURL = "\u200e"
		}
	})
	m = tap(t, cardPick(t, m, "Details"), kEnter)
	if p := m.rd.top(); p == nil || p.kind != ovMerge || len(*got) != 0 || len(f.calls) != 0 {
		t.Fatalf("no merge page, opened %q, calls %v", *got, f.calls)
	}
	if m = keys(t, m, kEsc); !strings.Contains(strings.Join(chatCardText(m), "\n"), "Merge PR #309") {
		t.Fatalf("no card after the page:\n%s", screen(m))
	}
}

// A row with no link opens the merge's page, as before.
func TestChatCardDetailsNoLink(t *testing.T) {
	m, _, got := linkCard(t, nil, func(q *bus.MergeQueueRecord) {
		for i := range q.Items {
			q.Items[i].URL = ""
		}
	})
	m = tap(t, cardPick(t, m, "Details"), kEnter)
	if p := m.rd.top(); p == nil || p.kind != ovMerge || len(*got) != 0 {
		t.Fatalf("no merge page, or opened %q", *got)
	}
}

// The link is whole or not there, and takes the place of the title, never of the head or of
// what makes the yes less sure; its words, when they come, make the card no taller.
func TestChatCardLinkRoom(t *testing.T) {
	d := chatCard{question: "Merge PR #309?", facts: []string{"a title", "at abc1234", "CI not read"}, head: "abc1234", keep: []int{1, 2},
		buttons: []cardButton{{label: "Merge", act: cardYes}, {label: "Later", act: cardLater}}, link: page309 + "/files"}
	const w = 30 // 28 inside: the link on two rows, its words on a third
	text := func(room int) (string, int) {
		rows := cardRowsOf(d, w, room, -1)
		var sb strings.Builder
		for _, r := range rows {
			sb.WriteString(strings.TrimPrefix(strings.TrimRight(r.line.text(), " "), GlyphCardBar+" "))
		}
		return sb.String(), len(rows)
	}
	for room := 4; room <= 9; room++ {
		got, n := text(room)
		if !strings.Contains(got, "abc1234") || !strings.Contains(got, "CI not read") {
			t.Errorf("room %d: the head or the warning is gone: %q", room, got)
		}
		if has, part := strings.Contains(got, d.link), strings.Contains(got, "https"); has != part || has != (room >= 7) {
			t.Errorf("room %d: link whole %v, in part %v: %q", room, has, part, got)
		}
		d.said = linkFailed
		if _, m := text(room); m != n {
			t.Errorf("room %d: %d rows, %d once its end is said", room, n, m)
		}
		d.said = ""
	}
}
