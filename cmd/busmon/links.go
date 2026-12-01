package main

import (
	"regexp"
	"slices"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/netbja/agent-bus-monitor/bus"
)

// Ids as links (status-summary §5.2): busmon renders the ids in a text as
// links, a PR (#841), a board task, an ask id and a stream entry id. Master
// writes them plainly; one function finds them, linkIDs, which the concierge
// window reuses. Tab and shift-tab choose a link on the page, Enter or a click
// opens its page.

// linkTok is every word that can be an id: #<digits>, a stream id, or a
// name a board task can have (bus.ValidName's alphabet, dots too).
var linkTok = regexp.MustCompile(`#\d{1,6}|\d{13}-\d{1,6}|[a-z][a-z0-9._-]*[a-z0-9]`)

// linkWordByte is a byte that continues a word: an id glued to one is no id
// ("abc#841", "x1795815392807-0").
func linkWordByte(c byte) bool {
	return c == '_' || c == '-' || c == '#' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}

// linkIDs splits text into runs, each id a run of its own drawn in the
// accent with its Link set: "pr:<n>", "task:<name>" or "id:<stream id>". A
// name is a link only when isTask says it is a board task (nil: none is).
// The other runs are RoleText.
func linkIDs(text string, isTask func(string) bool) []Seg {
	var out []Seg
	last := 0
	for _, at := range linkTok.FindAllStringIndex(text, -1) {
		if at[0] > 0 && linkWordByte(text[at[0]-1]) || at[1] < len(text) && linkWordByte(text[at[1]]) {
			continue
		}
		tok, ref := text[at[0]:at[1]], ""
		switch {
		case tok[0] == '#':
			ref = "pr:" + tok[1:]
		case tok[0] >= '0' && tok[0] <= '9':
			ref = "id:" + tok
		case isTask != nil && isTask(tok):
			ref = "task:" + tok
		}
		if ref == "" {
			continue
		}
		if at[0] > last {
			out = append(out, S(RoleText, text[last:at[0]]))
		}
		out = append(out, Seg{Text: tok, Role: RoleAccent, Link: ref})
		last = at[1]
	}
	if last < len(text) {
		out = append(out, S(RoleText, text[last:]))
	}
	return out
}

// linkLines is lines with the ids of their text runs made links, each run's
// style kept. Muted runs (a list's marker, a code span) and runs already
// linked are left as they are; the lines given are not changed.
func linkLines(lines []Line, isTask func(string) bool) []Line {
	out := make([]Line, len(lines))
	for i, l := range lines {
		var nl Line
		for _, s := range l {
			if s.Role == RoleMuted || s.Link != "" {
				nl = append(nl, s)
				continue
			}
			for _, part := range linkIDs(s.Text, isTask) {
				run := s
				run.Text = part.Text
				if part.Link != "" {
					run.Role, run.Link = part.Role, part.Link
				}
				nl = append(nl, run)
			}
		}
		out[i] = nl
	}
	return out
}

// pageLink is one link on a page's body: its line, its first cell and width
// from the body's left edge, its run and what it opens.
type pageLink struct {
	line, x, w, seg int
	ref             string
}

// pageLinks lists the links of body, top to bottom, left to right.
func pageLinks(body []Line) []pageLink {
	var out []pageLink
	for i, l := range body {
		x := 0
		for j, s := range l {
			w := Width(s.Text)
			if s.Link != "" {
				out = append(out, pageLink{line: i, x: x, w: w, seg: j, ref: s.Link})
			}
			x += w
		}
	}
	return out
}

// markLink is body with the n-th link (1-based) drawn reversed; the lines
// given are not changed (a body can be a cache's).
func markLink(body []Line, links []pageLink, n int) []Line {
	if n < 1 || n > len(links) {
		return body
	}
	k := links[n-1]
	body = slices.Clone(body)
	l := slices.Clone(body[k.line])
	l[k.seg].Reverse = true
	body[k.line] = l
	return body
}

// boardTask is isTask over a board.
func boardTask(board map[string]bus.BoardEntry) func(string) bool {
	return func(s string) bool { _, ok := board[s]; return ok }
}

// The sources line (status-summary §5.3): a report that states what master
// read ends with one line starting "↳ ", "↳ status 22:31, board, #841".
// busmon draws it dim, folded to "↳ 3 sources"; s unfolds it, one source a
// line, its ids links (concierge §4.2).

const sourcesMark = GlyphSources + " "

// splitSources is text without its sources line, and the sources it names;
// text itself and nil when its last line is no sources line.
func splitSources(text string) (string, []string) {
	trimmed := strings.TrimRight(text, " \t\r\n")
	i := strings.LastIndexByte(trimmed, '\n')
	last := strings.TrimSpace(trimmed[i+1:])
	if !strings.HasPrefix(last, sourcesMark) {
		return text, nil
	}
	var src []string
	for _, s := range strings.Split(strings.TrimPrefix(last, sourcesMark), ",") {
		if s = strings.TrimSpace(s); s != "" {
			src = append(src, s)
		}
	}
	if len(src) == 0 {
		return text, nil
	}
	if i < 0 {
		return "", src
	}
	return trimmed[:i], src
}

// hasSources reports whether text ends with a sources line.
func hasSources(text string) bool { _, src := splitSources(text); return src != nil }

// sourcesLines is the sources line, dim: folded, "↳ N sources"; open, that
// line and one source a line under it, its ids links.
func sourcesLines(src []string, open bool, isTask func(string) bool) []Line {
	if len(src) == 0 {
		return nil
	}
	word := " sources"
	if len(src) == 1 {
		word = " source"
	}
	out := []Line{{S(RoleMuted, sourcesMark+strconv.Itoa(len(src))+word)}}
	if !open {
		return out
	}
	for _, s := range src {
		l := Line{S(RoleMuted, "  ")}
		for _, part := range linkIDs(Preview(s), isTask) {
			if part.Link == "" {
				part.Role = RoleMuted
			}
			l = append(l, part)
		}
		out = append(out, l)
	}
	return out
}

// linkStep moves the page's link selection: forward from none is the first,
// back from none the last; it wraps, and the link's line is brought into view.
func (m *Model) linkStep(p *page, next bool) {
	n := len(p.links)
	if n == 0 {
		return
	}
	switch {
	case next:
		p.link = p.link%n + 1
	case p.link <= 1:
		p.link = n
	default:
		p.link--
	}
	line, rows := p.links[p.link-1].line, m.pageRows(p)
	if line < p.top {
		p.top = line
	} else if rows > 0 && line >= p.top+rows {
		p.top = line - rows + 1
	}
	p.dirty = true
	m.refresh()
}

// openLink opens a link's page: a PR in the merge queue, a board task, an
// ask, an entry of the retained Activity window. A link with no page here
// says so on the flash line.
func (m *Model) openLink(ref string) tea.Cmd {
	kind, id, _ := strings.Cut(ref, ":")
	s := m.snap
	switch kind {
	case "pr":
		n, _ := strconv.Atoi(id)
		for _, it := range append(append([]bus.MergeItem{}, s.mergeQ.Items...), s.mergeQ.Blocked...) { // a blocked row has its page too (merge-ready §4)
			if it.Number == n && n > 0 {
				return m.push(page{kind: ovMerge, key: it.Head})
			}
		}
		m.ui.flash, m.ui.flashErr = "#"+id+" is not in the merge queue", false
		return nil
	case "task":
		if _, ok := s.board[id]; ok {
			return m.push(page{kind: ovTask, key: id})
		}
	case "id":
		if _, ok := findAsk(s.asks, id); ok {
			return m.pushAsk(id)
		}
		if fl, ok := m.feed.lineOf(id); ok {
			return m.pushMessage(fl.ev, fl.at)
		}
		m.ui.flash, m.ui.flashErr = id+" is not in the Activity window: agentbus thread "+id, false
		return nil
	}
	m.ui.flash, m.ui.flashErr = Preview(id)+" is not on the board", false
	return nil
}
