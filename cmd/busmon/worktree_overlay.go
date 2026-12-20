package main

import (
	"context"
	"fmt"
	"os"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/netbja/agent-bus-monitor/forge"
)

// The worktree overlay (busmon-worktree-overlay, the person's directive
// 1796543708190-0): F on a Board card, or on a task's, a request's or a plan
// task's page, opens over the view the task's worktree: its path, branch,
// ahead and behind the delivery base, and the files changed since the fork
// point (git status and the diff's counts). Enter opens the selected file's
// diff, read-only; Esc goes back to the files, then closes. A modal like About:
// the view kept under it, nothing written anywhere, no file editing. Every
// path and diff line is drawn through Preview: untrusted terminal text.

// wtOverlay is the open overlay: id names its reads (an earlier open's are
// dropped).
type wtOverlay struct {
	id      int
	want    wtWant
	info    wtInfo
	loaded  bool
	sel     int
	diff    *wtDiff // the open diff, nil on the files
	diffTop int
	reading bool // a diff is being read
}

type wtInfoMsg struct {
	id   int
	info wtInfo
}

type wtDiffMsg struct {
	id int
	d  wtDiff
}

// realWorktreeSource is the project's checkout on this machine and its
// delivery base.
func realWorktreeSource(project string, getenv func(string) string) func() (string, string, error) {
	return func() (string, string, error) {
		repo := projectCheckout(project, getenv)
		if repo == "" {
			return "", "", fmt.Errorf("no checkout of %s on this machine (its template's working_dir)", project)
		}
		base, _, err := forge.ProjectDeliveryBase(getenv, project)
		return repo, base, err
	}
}

// worktreeTask is the task F is pressed on: the top page's (a task, a
// request, a plan task), else the selected Board card's; "" with why.
func (m *Model) worktreeTask() (string, string) {
	if p := m.rd.top(); p != nil {
		switch p.kind {
		case ovTask, ovPlanTask:
			return p.key, ""
		case ovRequest:
			return strings.TrimPrefix(p.key, "req:"), ""
		}
		return "", "F: a task's worktree, from a Board card or a task's page"
	}
	if m.ui.focus != PanelNow {
		return "", "F: select a task card on the Board"
	}
	switch kind, id, _ := strings.Cut(m.lists.now.Selected(), ":"); kind {
	case "task", "plan":
		return id, ""
	}
	return "", "F: this card is no task"
}

// worktreeWant is task's branch and owner as the board records them.
func (m *Model) worktreeWant(task string) wtWant {
	w := wtWant{Task: task}
	if e, ok := m.snap.board[task]; ok {
		w.Owner, w.Branch = e.Owner, e.Branch
		if r := e.Request; r != nil {
			if w.Branch == "" {
				w.Branch = r.Branch
			}
			if w.Owner == "" {
				w.Owner = r.Target
			}
		}
	}
	return w
}

// openWorktree is F: the overlay over the view, its facts read in a command.
func (m *Model) openWorktree() tea.Cmd {
	if m.ui.wt != nil {
		return nil
	}
	task, why := m.worktreeTask()
	if task == "" {
		m.ui.flash, m.ui.flashErr = why, true
		m.refresh()
		return nil
	}
	m.ui.wtSeq++
	o := &wtOverlay{id: m.ui.wtSeq, want: m.worktreeWant(task)}
	m.ui.wt = o
	m.refresh()
	src, ctx, want, id := m.cfg.worktrees, m.cfg.ctx, o.want, o.id
	if ctx == nil {
		ctx = context.Background()
	}
	return func() tea.Msg {
		if src == nil {
			return wtInfoMsg{id, wtInfo{Task: want.Task, Owner: want.Owner, Branch: want.Branch, Err: "no checkout of this project known here"}}
		}
		repo, base, err := src()
		if err != nil {
			return wtInfoMsg{id, wtInfo{Task: want.Task, Owner: want.Owner, Branch: want.Branch, Err: err.Error()}}
		}
		return wtInfoMsg{id, readWorktree(ctx, repo, base, want, wtGitEnv(os.Environ()))}
	}
}

func (m *Model) gotWorktree(msg wtInfoMsg) {
	if o := m.ui.wt; o != nil && o.id == msg.id {
		o.info, o.loaded = msg.info, true
		m.refresh()
	}
}

func (m *Model) gotWorktreeDiff(msg wtDiffMsg) {
	if o := m.ui.wt; o != nil && o.id == msg.id && o.reading {
		d := msg.d
		o.diff, o.diffTop, o.reading = &d, 0, false
		m.refresh()
	}
}

// worktreeKey is a key while the overlay is open: it owns them all.
func (m *Model) worktreeKey(k Key) tea.Cmd {
	o := m.ui.wt
	page := max(1, m.wtBodyRows()-1)
	if o.diff != nil {
		last := max(0, len(o.diff.Lines)-page)
		switch {
		case k.Code == keyEscape, k.Code == keyRune && k.Rune == 'q':
			o.diff = nil
		case k.Code == keyDown, k.Code == keyRune && k.Rune == 'j':
			o.diffTop = min(last, o.diffTop+1)
		case k.Code == keyUp, k.Code == keyRune && k.Rune == 'k':
			o.diffTop = max(0, o.diffTop-1)
		case k.Code == keyPgDn, k.Code == keyRune && k.Rune == ' ':
			o.diffTop = min(last, o.diffTop+page)
		case k.Code == keyPgUp:
			o.diffTop = max(0, o.diffTop-page)
		case k.Code == keyHome, k.Code == keyRune && k.Rune == 'g':
			o.diffTop = 0
		case k.Code == keyEnd, k.Code == keyRune && k.Rune == 'G':
			o.diffTop = last
		}
		m.refresh()
		return nil
	}
	n := len(o.info.Files)
	switch {
	case k.Code == keyEscape, k.Code == keyRune && k.Rune == 'q':
		m.ui.wt = nil
	case k.Code == keyDown, k.Code == keyRune && k.Rune == 'j':
		o.sel = min(max(0, n-1), o.sel+1)
	case k.Code == keyUp, k.Code == keyRune && k.Rune == 'k':
		o.sel = max(0, o.sel-1)
	case k.Code == keyPgDn:
		o.sel = min(max(0, n-1), o.sel+page)
	case k.Code == keyPgUp:
		o.sel = max(0, o.sel-page)
	case k.Code == keyHome, k.Code == keyRune && k.Rune == 'g':
		o.sel = 0
	case k.Code == keyEnd, k.Code == keyRune && k.Rune == 'G':
		o.sel = max(0, n-1)
	case k.Code == keyEnter:
		if !o.loaded || o.sel >= n || o.reading {
			break
		}
		o.reading = true
		info, path, id, ctx := o.info, o.info.Files[o.sel].Path, o.id, m.cfg.ctx
		if ctx == nil {
			ctx = context.Background()
		}
		m.refresh()
		return func() tea.Msg { return wtDiffMsg{id, readWorktreeDiff(ctx, info, path, wtGitEnv(os.Environ()))} }
	}
	m.refresh()
	return nil
}

// wtBox is the overlay's frame: most of the screen.
func (m *Model) wtBox() Rect {
	w := min(140, max(0, m.width-4))
	h := max(0, m.height-2)
	return Rect{(m.width - w) / 2, (m.height - h) / 2, w, h}
}

// wtBodyRows is how many rows the list or the diff gets.
func (m *Model) wtBodyRows() int {
	if o := m.ui.wt; o != nil && o.diff != nil {
		return max(0, m.wtBox().H-4) // the frame, the footer and its rule
	}
	return max(0, m.wtBox().H-2-2-len(wtHead(wtInfo{}, true))-1) // the frame, the footer, the facts, their rule
}

// wtHead is the facts above the files.
func wtHead(info wtInfo, loaded bool) []Line {
	row := func(label string, v ...Seg) Line {
		return append(Line{S(RoleMuted, Fit(label, 8))}, v...)
	}
	owner := ""
	if info.Owner != "" {
		owner = "  " + Preview(info.Owner)
	}
	out := []Line{row("task", S(RoleText, Preview(info.Task)), S(RoleMuted, owner))}
	switch {
	case !loaded:
		return append(out, row("", S(RoleMuted, "reading"+GlyphEllipsis)), nil, nil)
	case info.Err != "":
		branch := "?"
		if info.Branch != "" {
			branch = Preview(info.Branch)
		}
		return append(out, row("branch", S(RoleText, branch)), row("", S(RoleError, Preview(info.Err))), nil)
	}
	counts := fmt.Sprintf("%d ahead, %d behind %s", info.Ahead, info.Behind, Preview(info.BaseRef))
	files := fmt.Sprintf("%d files changed since the fork point", len(info.Files))
	if len(info.Files) == 1 {
		files = "1 file changed since the fork point"
	}
	if info.FilesCut {
		files += fmt.Sprintf(" (the first %d)", wtFilesMax)
	}
	return append(out,
		row("path", S(RoleText, Preview(info.Path))),
		row("branch", S(RoleText, Preview(info.Branch)), S(RoleMuted, "  "+counts)),
		row("files", S(RoleMuted, files)))
}

// wtFileLine is one changed file: its status, its counts, its path.
func wtFileLine(f wtFile) Line {
	st, role := "committed", RoleMuted
	switch {
	case f.Status == "??":
		st, role = "untracked", RoleAttention
	case f.Status != "":
		st, role = "uncommitted "+strings.TrimSpace(f.Status), RoleAttention
	}
	counts := "     "
	if f.Add >= 0 {
		counts = fmt.Sprintf("+%d -%d", f.Add, f.Del)
	}
	return Line{S(role, Fit(st, 14)), S(RoleMuted, Fit(counts, 12)), S(RoleText, Preview(f.Path))}
}

// wtDiffLine colours a diff line by its first character.
func wtDiffLine(s string) Line {
	role := RoleText
	switch {
	case strings.HasPrefix(s, "+++"), strings.HasPrefix(s, "---"), strings.HasPrefix(s, "diff "), strings.HasPrefix(s, "index "):
		role = RoleMuted
	case strings.HasPrefix(s, "@@"):
		role = RoleAccent
	case strings.HasPrefix(s, "+"):
		role = RoleOK
	case strings.HasPrefix(s, "-"):
		role = RoleError
	}
	return Line{S(role, DetailText(s))}
}

// drawWorktree draws the open overlay over g.
func (m *Model) drawWorktree(g *grid) {
	o := m.ui.wt
	box := m.wtBox()
	if !dialogDrawn(box) {
		return
	}
	title := "Worktree · " + Preview(o.want.Task)
	if o.diff != nil {
		title = "Diff · " + Preview(o.diff.Path)
	}
	drawModalBox(g, box, Frame{Title: Line{{Text: title, Role: RoleText}}, Focused: true, Hue: RoleAccent})
	iw, x0 := box.W-4, box.X+2
	y, bottom := box.Y+1, box.Y+box.H-3 // the footer's rule and line under it
	var footer Line
	key := func(k, what string) Line {
		return Line{{Text: k, Role: RoleAccent, Bold: true}, {Text: "  " + what + "    ", Role: RoleMuted}}
	}
	if d := o.diff; d != nil {
		if d.Err != "" {
			drawLine(g, x0, y, iw, Line{S(RoleMuted, Preview(d.Err))}, false)
		}
		for i := d.Lines[min(o.diffTop, len(d.Lines)):]; len(i) > 0 && y < bottom; i = i[1:] {
			drawLine(g, x0, y, iw, wtDiffLine(i[0]), false)
			y++
		}
		if d.Cut && y < bottom {
			drawLine(g, x0, y, iw, Line{S(RoleMuted, fmt.Sprintf("(cut at %d lines)", wtDiffMaxLines))}, false)
		}
		footer = append(key(arrows+" pgup pgdn", "Scroll"), key("Esc", "Back")...)
	} else {
		for _, l := range wtHead(o.info, o.loaded) {
			drawLine(g, x0, y, iw, l, false)
			y++
		}
		drawLine(g, x0, y, iw, Line{S(RoleLine, strings.Repeat(glyphHorizontal, max(0, iw)))}, false)
		y++
		rows := max(0, bottom-y)
		top := 0
		if o.sel >= rows {
			top = o.sel - rows + 1
		}
		for i := top; i < len(o.info.Files) && y < bottom; i++ {
			drawLine(g, x0, y, iw, wtFileLine(o.info.Files[i]), i == o.sel)
			y++
		}
		footer = append(append(key(arrows, "Select"), key("Enter", "Diff")...), key("Esc", "Close")...)
	}
	drawLine(g, x0, box.Y+box.H-3, iw, Line{S(RoleLine, strings.Repeat(glyphHorizontal, max(0, iw)))}, false)
	drawLine(g, x0, box.Y+box.H-2, iw, footer, false)
	keepSurface(g, box)
}
