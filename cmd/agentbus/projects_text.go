package main

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/charmbracelet/x/ansi"
	"golang.org/x/term"

	"github.com/netbja/agent-bus-monitor/health"
	"github.com/netbja/agent-bus-monitor/internal/textfmt"
	"github.com/netbja/agent-bus-monitor/projlist"
	"github.com/netbja/agent-bus-monitor/rolecfg"
)

// The text of `agentbus projects`: a summary, what could not be read, then
// one group per state, what needs a person first.

// projectsView is how the text is drawn.
type projectsView struct {
	now   time.Time
	env   func(string) string
	width int // 0: nothing is shortened
	color bool
}

// projectsScreen is the width and the use of colour for a listing written to
// f: neither when f is no terminal, no colour under NO_COLOR.
func projectsScreen(f *os.File, getenv func(string) string) (width int, color bool) {
	fd := int(f.Fd())
	if !term.IsTerminal(fd) {
		return 0, false
	}
	width, _, _ = term.GetSize(fd)
	return width, getenv("NO_COLOR") == ""
}

// projectGroup is one state's group. The title says what the mark and its
// colour do.
type projectGroup struct {
	state, title string
	one, many    string // in the summary
	mark, sgr    string
}

var projectGroups = []projectGroup{
	{projectAttention, "NEEDS ATTENTION", "needs attention", "need attention", "◐", "33"},
	{projectRunning, "RUNNING", "running", "running", "●", "32"},
	{projectUnknown, "UNKNOWN", "unknown", "unknown", "?", "35"},
	{projectStopped, "STOPPED", "stopped", "stopped", "○", "2"},
	{projectNotStarted, "NOT STARTED", "not started", "not started", "·", "2"},
	{projectLeftover, "LEFTOVERS", "leftover", "leftovers", "-", "2"},
}

// The table's columns, and their widths where there is room.
const (
	colName = iota
	colLast
	colAgents
	colDir
	projectCols
)

var (
	projectHeads  = [projectCols]string{"", "LAST ACTIVE", "AGENTS", "DIRECTORY"}
	projectWidths = [projectCols]int{26, 18, 7, 0}
)

// projectColGap separates two columns; a directory shorter than
// projectDirMin says too little to keep its column, and no name is cut below
// projectNameMin.
const projectColGap, projectDirMin, projectNameMin = 2, 13, 10

// projectsLines is the whole text.
func projectsLines(lines []projectLine, unread projectUnread, v projectsView) []string {
	var out []string
	notices := unreadNotices(unread, v.width)
	if len(lines) == 0 {
		out = append(notices, wrapWords(noProject(unread, v.env), v.width, 0)...)
		return append(out, "Create one with: agentbus up <project> <path>")
	}
	groups := make([][]projectLine, len(projectGroups))
	cells := make([][][projectCols]string, len(projectGroups))
	titles := make([]string, len(projectGroups))
	var counts []string
	for i, g := range projectGroups {
		for _, l := range lines {
			if l.State == g.state {
				groups[i] = append(groups[i], l)
			}
		}
		// Newest first; lines come by name, which ties keep.
		slices.SortStableFunc(groups[i], func(a, b projectLine) int { return b.last.Compare(a.last) })
		n := len(groups[i])
		if n == 0 {
			continue
		}
		titles[i] = fmt.Sprintf("%s (%d)", g.title, n)
		word := g.many
		if n == 1 {
			word = g.one
		}
		counts = append(counts, fmt.Sprintf("%d %s", n, word))
		for _, l := range groups[i] {
			cells[i] = append(cells[i], projectCells(l, g, v))
		}
	}
	out = wrapWords(textfmt.Count(len(lines), "project")+": "+strings.Join(counts, ", "), v.width, 0)
	if len(notices) > 0 {
		out = append(out, notices...)
		out = append(out, wrapWords("  A project this leaves in doubt is under UNKNOWN, not STOPPED.", v.width, 2)...)
	}
	widths := fitProjectCols(titles, cells, v.width)
	for i, g := range projectGroups {
		if len(groups[i]) == 0 {
			continue
		}
		out = append(out, "", v.head(titles[i], cells[i], widths))
		for j, l := range groups[i] {
			out = append(out, v.row(g, cells[i][j], widths))
			if l.State == projectAttention {
				out = append(out, attentionLines(l, v.width)...)
			}
			out = append(out, whereLines(l, v.width)...)
		}
	}
	if hints := startHints(lines); len(hints) > 0 {
		out = append(append(out, ""), hints...) // never wrapped: a command is copied whole
	}
	return out
}

// projectCells is l's row, before it is fitted.
func projectCells(l projectLine, g projectGroup, v projectsView) [projectCols]string {
	c := [projectCols]string{colName: g.mark + " " + l.Name, colLast: lastActive(l.last, v.now), colAgents: agentsCell(l)}
	switch {
	case l.Template:
		c[colDir] = homeTilde(plainLine(l.Dir), v.env("HOME"))
	case l.badTpl:
		c[colDir] = "(template not readable)"
	case l.State != projectLeftover: // that group's meaning already
		c[colDir] = "(no template)"
	}
	return c
}

// agentsCell is alive/total, plus "n?" for the ones nothing is known of. The
// total is the template's; without one it is unknown.
func agentsCell(l projectLine) string {
	if !l.Template {
		var parts []string
		if n := len(l.strays); n > 0 {
			parts = append(parts, fmt.Sprintf("%d/?", n))
		}
		if l.unknowns > 0 {
			parts = append(parts, fmt.Sprintf("%d?", l.unknowns))
		}
		return strings.Join(parts, "  ")
	}
	unknown := l.Unknown + l.unsure
	if !l.Agents && l.Broker != projlist.Absent.String() {
		unknown = l.total
	}
	s := fmt.Sprintf("%d/%d", l.Alive, l.total)
	if unknown > 0 {
		s += fmt.Sprintf("  %d?", unknown)
	}
	return s
}

// attentionLines say what is down in a project partly up, and the command
// that brings that project back.
func attentionLines(l projectLine, width int) []string {
	down := "    down: " + strings.Join(l.down, ", ")
	if len(l.svcUp) == 0 && l.Alive == 0 { // the row alone reads as all down
		down += "; still up: " + strings.Join(l.strays, ", ")
	}
	run := "agentbus up " + l.Name
	switch {
	case l.suspended:
		run = "agentbus -p " + l.Name + " resume"
	case !l.Template: // up needs one; only its services can be down
		run = "agentbus -p " + l.Name + " service start"
	}
	return append(wrapWords(down, width, 10), "    run:  "+run)
}

// startHints is the one hint that ends the list: how to start a project,
// named by the reader; the suspended ones come back with another command.
func startHints(lines []projectLine) []string {
	start, suspended := false, []string(nil)
	for _, l := range lines {
		switch {
		case l.State != projectStopped && l.State != projectNotStarted:
		case l.suspended:
			suspended = append(suspended, l.Name)
		default:
			start = true
		}
	}
	var out []string
	if start {
		out = append(out, "Start one with: agentbus up <project>")
	}
	if len(suspended) > 0 {
		out = append(out, "Suspended ("+strings.Join(suspended, ", ")+"): agentbus -p <project> resume")
	}
	return out
}

// noProject says where nothing was found, among the sources that were read.
func noProject(unread projectUnread, env func(string) string) string {
	var none []string
	if unread.templates == nil {
		none = append(none, "no template in "+homeTilde(plainLine(rolecfg.ProjectsDir(env)), env("HOME")))
	}
	if unread.services == nil {
		none = append(none, "no service installed")
	}
	if unread.broker == nil {
		none = append(none, "nothing on the broker")
	}
	if len(none) == 0 {
		return "No project found."
	}
	return "No project: " + strings.Join(none, ", ") + "."
}

// unreadNotices say once what could not be read, and why.
func unreadNotices(unread projectUnread, width int) []string {
	var out []string
	for _, s := range []struct {
		name string
		err  error
	}{{"Broker", unread.broker}, {"Service manager", unread.services}} {
		if s.err != nil {
			why := strings.TrimRight(plainLine(textfmt.OneLine(health.Redact(s.err.Error()))), ". ")
			out = append(out, wrapWords("! "+s.name+" not readable: "+why+".", width, 2)...)
		}
	}
	return out
}

// fitProjectCols is each column's width, 0 for one that is not drawn: empty
// everywhere, or the first to go on a terminal too narrow for it. The
// directory is shortened, then dropped, before anything else goes.
func fitProjectCols(titles []string, cells [][][projectCols]string, width int) [projectCols]int {
	var tight [projectCols]int
	for i := range cells {
		tight[colName] = max(tight[colName], ansi.StringWidth(titles[i]))
		for _, row := range cells[i] {
			for c, s := range row {
				if s != "" {
					tight[c] = max(tight[c], ansi.StringWidth(s), len(projectHeads[c]))
				}
			}
		}
	}
	wide := tight
	for c := range wide {
		if wide[c] > 0 {
			wide[c] = max(wide[c], projectWidths[c])
		}
	}
	total := func(w [projectCols]int) int {
		n := -projectColGap
		for _, c := range w {
			if c > 0 {
				n += c + projectColGap
			}
		}
		return n
	}
	if width <= 0 || total(wide) <= width {
		return wide
	}
	if over := total(tight) - width; over > 0 {
		if tight[colDir] -= over; tight[colDir] < projectDirMin {
			tight[colDir] = 0
		}
	}
	if total(tight) > width {
		tight[colLast] = 0
	}
	if over := total(tight) - width; over > 0 { // a cut name still reads, a cut count is wrong
		tight[colName] = max(tight[colName]-over, projectNameMin)
	}
	return tight
}

// head is a group's title and the heads of the columns it fills.
func (v projectsView) head(title string, rows [][projectCols]string, widths [projectCols]int) string {
	heads := [projectCols]string{colName: title}
	for c := colLast; c < projectCols; c++ {
		if slices.ContainsFunc(rows, func(r [projectCols]string) bool { return r[c] != "" }) {
			heads[c] = projectHeads[c]
		}
	}
	return v.join(heads, widths, func(c int, s string) string {
		if c == colName {
			return v.paint("1", s)
		}
		return v.paint("2", s)
	})
}

// row is one project's line, its mark in the group's colour.
func (v projectsView) row(g projectGroup, cells [projectCols]string, widths [projectCols]int) string {
	return v.join(cells, widths, func(c int, s string) string {
		if name, ok := strings.CutPrefix(s, g.mark); ok && c == colName {
			return v.paint(g.sgr, g.mark) + name
		}
		return s
	})
}

// join lays cells out at widths, painted once measured, with no trailing
// blanks.
func (v projectsView) join(cells [projectCols]string, widths [projectCols]int, paint func(c int, s string) string) string {
	var b strings.Builder
	blank := 0
	for c, s := range cells {
		if widths[c] == 0 {
			continue
		}
		n := ansi.StringWidth(s)
		if c == colDir && n > widths[c] { // a path's end tells more than its start
			s, n = ansi.TruncateLeft(s, n-widths[c]+1, "…"), widths[c]
		}
		if c == colName && n > widths[c] {
			s, n = ansi.Truncate(s, widths[c], "…"), widths[c]
		}
		if s != "" {
			b.WriteString(strings.Repeat(" ", blank) + paint(c, s))
			blank = 0
		}
		blank += widths[c] - n + projectColGap
	}
	return b.String()
}

// paint sets s in the SGR code when colour is on.
func (v projectsView) paint(sgr, s string) string {
	if !v.color || s == "" {
		return s
	}
	return "\x1b[" + sgr + "m" + s + "\x1b[0m"
}

// wrapWords breaks s at its blanks to fit width (0: never), the lines after
// the first set in by indent. A word longer than a line stays whole.
func wrapWords(s string, width, indent int) []string {
	if width <= 0 || ansi.StringWidth(s) <= width {
		return []string{s}
	}
	words := strings.Split(strings.TrimLeft(s, " "), " ")
	line := s[:len(s)-len(strings.TrimLeft(s, " "))] + words[0]
	var out []string
	for _, w := range words[1:] {
		if ansi.StringWidth(line)+1+ansi.StringWidth(w) > width {
			out = append(out, line)
			line = strings.Repeat(" ", indent) + w
			continue
		}
		line += " " + w
	}
	return append(out, line)
}

// lastActive is when last was, for a person at now: minutes and hours today,
// yesterday's hour, then the day and how many days ago. "" when unknown.
func lastActive(last, now time.Time) string {
	if last.IsZero() {
		return ""
	}
	last = last.In(now.Location())
	midnight := func(t time.Time) time.Time { return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC) }
	days := int(midnight(now).Sub(midnight(last)) / (24 * time.Hour)) // in UTC every day has 24 hours
	switch ago := now.Sub(last); {
	case ago < time.Minute:
		return "just now"
	case ago < time.Hour:
		return fmt.Sprintf("%d min ago", int(ago.Minutes()))
	case days == 0:
		return fmt.Sprintf("%d h ago", int(ago.Hours()))
	case days == 1:
		return "yesterday " + last.Format("15:04")
	case last.Year() != now.Year():
		return fmt.Sprintf("%s (%d d)", last.Format("2 Jan 2006"), days)
	}
	return fmt.Sprintf("%s (%d d)", last.Format("2 Jan"), days)
}

// homeTilde is dir with the home directory written ~.
func homeTilde(dir, home string) string {
	home = filepath.Clean(home)
	if rest, ok := strings.CutPrefix(dir, home); ok && home != "." && (rest == "" || rest[0] == '/') {
		return "~" + rest
	}
	return dir
}
