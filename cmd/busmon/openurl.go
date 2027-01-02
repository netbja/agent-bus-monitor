package main

import (
	"cmp"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"syscall"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/forge"
)

// Details on a merge's card (busmon-chat-simple-design §4.7): the PR's page in the
// person's browser, and its link on the card. It approves nothing and sends nothing.

// openWait is how long the opener has to fail. Still running after it, it is left
// running: xdg-open can stay as long as the browser it started.
const openWait = 5 * time.Second

// linkMax bounds what the card wraps at each drawing: a longer link is the merge page's.
const linkMax = 2000

// What the card says beside the link.
const (
	linkSent     = "sent to your browser"
	linkNone     = "no browser here"
	linkFailed   = "the browser did not open"
	linkNotTheir = "not this PR's page"
)

// urlOpener starts the person's browser. The zero value has none: a test gives its own.
type urlOpener struct {
	env  func(string) string
	goos string
	look func(name string) (string, error)
	// start runs bin with link as its one argument; its end comes on the channel.
	start func(bin, link string) (<-chan error, error)
	wait  time.Duration
}

func realURLOpener() urlOpener {
	return urlOpener{env: os.Getenv, goos: runtime.GOOS, look: exec.LookPath, wait: openWait, start: func(bin, link string) (<-chan error, error) {
		cmd := exec.Command(bin, link)
		cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true} // apart from the screen, and it outlives busmon
		if err := cmd.Start(); err != nil {
			return nil, err
		}
		done := make(chan error, 1)
		go func() { done <- cmd.Wait() }()
		return done, nil
	}}
}

// browser is the program that opens a link in this session, "" none: over SSH, or with
// no display, it would open where the person is not.
func (o urlOpener) browser() string {
	if o.env == nil || o.env("SSH_CONNECTION") != "" || o.env("SSH_TTY") != "" {
		return ""
	}
	name := ""
	switch {
	case o.goos == "darwin":
		name = "open"
	case o.goos == "linux" && (o.env("DISPLAY") != "" || o.env("WAYLAND_DISPLAY") != ""):
		name = "xdg-open"
	default:
		return ""
	}
	bin, err := o.look(name)
	if err != nil {
		return ""
	}
	return bin
}

// open starts bin on link and says how it went, after wait at most.
func (o urlOpener) open(bin, link string) string {
	done, err := o.start(bin, link)
	if err != nil {
		return linkFailed
	}
	select {
	case err := <-done:
		if err != nil {
			return linkFailed
		}
	case <-time.After(o.wait):
	}
	return linkSent
}

// mergeLink is the page of it a person reads: its changed files, else the PR, "" neither.
func mergeLink(it bus.MergeItem) string { return cmp.Or(it.FilesURL, it.URL) }

// isPRPage: link is, whole, PR number's page in the repository f, or its changed files.
// The row comes from the broker, where agents write: any other page would be read in place
// of the one merged. GitHub's shape, the one forge with a reader.
func isPRPage(f forge.Forge, number int, link string) bool {
	if f.Kind != forge.GitHub || !urlName(f.Host) || !urlName(f.Owner) || !urlName(f.Repo) || number <= 0 {
		return false
	}
	if strings.ContainsFunc(link, func(r rune) bool { return r <= ' ' || r >= 0x7f }) { // EqualFold takes ſ for s
		return false
	}
	page := fmt.Sprintf("https://%s/%s/%s/pull/%d", f.Host, f.Owner, f.Repo, number)
	return strings.EqualFold(link, page) || strings.EqualFold(link, page+"/files")
}

// urlName: s is one host, owner or repository as GitHub names them. An origin may hold
// more, a path with .. in it, which a link must not match.
func urlName(s string) bool {
	return s != "" && s != "." && s != ".." && !strings.ContainsFunc(s, func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_' || r == '.')
	})
}

// cardLink is the link Details showed last: on which card (chatCard.id), and how its
// opening went.
type cardLink struct {
	card, url, said string
	seq             int
}

// cardLinkMsg is the end of opening link seq, or of the wait for it.
type cardLinkMsg struct {
	seq  int
	said string
}

// cardOpenLink is Details, button i of d: the PR's page in the browser, its link on the
// card, which stays. A row with no link opens the merge's page, and so does a card with no
// room for the whole link.
func (m *Model) cardOpenLink(c *composeState, d chatCard, i int) tea.Cmd {
	page := func() tea.Cmd {
		m.ui.cardDone = inputClock()
		m.chatCardLeave(c)
		m.chatSuspend(awayPage)
		return m.nowPage(d.item.row)
	}
	link := mergeLink(d.pr)
	if link == "" {
		return page()
	}
	m.cardStay(c, i)
	l := cardLink{card: d.id, url: link, seq: m.ui.cardLink.seq + 1}
	var open tea.Cmd
	if o := m.cfg.opener; !isPRPage(m.snap.planState.forge, d.pr.Number, link) {
		l.said = linkNotTheir
	} else if bin := o.browser(); bin == "" {
		l.said = linkNone
	} else {
		open = func() tea.Msg { return cardLinkMsg{l.seq, o.open(bin, link)} }
	}
	m.ui.cardLink = l
	m.layoutCompose()
	if m.cardLinkDrawn(c) {
		return open
	}
	if l.said != "" {
		m.ui.flash, m.ui.flashErr = l.said, false
	}
	return tea.Batch(open, page())
}

// gotCardLink says how the opening went: on the card, or in the footer when the link is
// not on it.
func (m *Model) gotCardLink(msg cardLinkMsg) {
	if msg.seq != m.ui.cardLink.seq {
		return
	}
	m.ui.cardLink.said = msg.said
	if c := m.chatState(); c == nil || !m.cardLinkDrawn(c) {
		m.ui.flash, m.ui.flashErr = msg.said, false
	}
}

// cardStay is a press of button i after which the card keeps the keyboard, if it has
// it: on that button, never on the Merge it may have been on before a click.
func (m *Model) cardStay(c *composeState, i int) {
	if c.focus == chatDecision {
		c.chat.pick = i
	}
}

// cardLinkDrawn: c's card has the whole link.
func (m *Model) cardLinkDrawn(c *composeState) bool {
	r, ok := m.chatCardRect(c)
	if !ok {
		return false
	}
	for _, row := range m.chatCardRows(c, r.W, r.H) {
		if row.link {
			return true
		}
	}
	return false
}

// cardLinkRows is d's link in w cells, cut nowhere, and what is said of it beside it or
// under it. The place of those words is kept before they are known: the card does not
// grow when they come.
func cardLinkRows(d chatCard, w int) []Line {
	rest := Preview(d.link)
	if rest == "" || len(d.link) > linkMax { // nothing to draw of it, or too much
		return nil
	}
	var out []Line
	for rest != "" {
		n := 0
		for i, r := range rest {
			if end := i + len(string(r)); Width(rest[:end]) <= w || n == 0 {
				n = end
				continue
			}
			break
		}
		out, rest = append(out, Line{{Text: rest[:n], Role: RoleAccent}}), rest[n:]
	}
	last := len(out) - 1
	said := Seg{Text: d.said, Role: RoleMuted}
	if out[last].Width()+2+Width(linkFailed) <= w { // the longest words
		out[last] = append(out[last], Seg{Text: "  "}, said)
		return out
	}
	return append(out, Line{said})
}

// countOf is how many of xs are v.
func countOf(xs []int, v int) (n int) {
	for _, x := range xs {
		if x == v {
			n++
		}
	}
	return n
}
