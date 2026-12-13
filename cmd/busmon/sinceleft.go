package main

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/netbja/agent-bus-monitor/bus"
	guardian "github.com/netbja/agent-bus-monitor/health"
)

// sinceLine is one event of the since-left filter (busmon-kanban §6): its
// time, who, its text, and the recap row Enter opens (activateRecapRow).
type sinceLine struct {
	At   time.Time
	Who  string
	Text string
	Dim  bool // a health line that is no transition to warn or fail, an inconclusive verdict
	Row  recapRow
}

// sinceLeft is what happened since the person's last visit (uiState.since:
// R put Activity on this filter; nil, the normal one), from the
// recap's sources: what is owed to the person is For you cards, the agents
// and the board are the Board, so neither is repeated here.
type sinceLeft struct {
	Since, Now time.Time
	Lines      []sinceLine // newest first
	Notes      []string    // what the history cannot show (F1's help, once)
	Empty      string      // why there is nothing to list
	Summary    sinceLine   // the last line: ask the escalation target for a summary (the recap's, Q2)
}

// buildSinceLeft builds the since-left lines from the recap's input.
func buildSinceLeft(in recapInput) sinceLeft {
	if in.Now.IsZero() {
		in.Now = time.Now()
	}
	s := sinceLeft{Since: in.Since, Now: in.Now, Summary: summaryLine(in)}
	if in.Since.IsZero() {
		s.Empty = "no previous visit recorded: nothing to list since you left"
		return s
	}
	after := func(at time.Time) bool { return at.After(in.Since) }
	add := func(at time.Time, who, text string, row recapRow) {
		s.Lines = append(s.Lines, sinceLine{At: at, Who: who, Text: text, Row: row})
	}
	for _, source := range []string{"cmd", "report", "verdict", "swap", "Services", "Pause"} {
		if err := in.Errors[source]; err != nil {
			add(in.Now, "busmon", source+" history unavailable: "+Preview(err.Error()), recapRow{})
		}
	}
	for _, floor := range []struct {
		name string
		at   time.Time
	}{{"cmd", eventFloor(in.Commands)}, {"report", eventFloor(in.Reports)}, {"swap", swapFloor(in.Swaps)}, {"verdict", verdictFloor(in.Verdicts)}} {
		if in.Errors[floor.name] != nil {
			continue
		}
		if floor.at.IsZero() {
			s.Notes = append(s.Notes, floor.name+" has no retained entries; earlier history cannot be verified")
		} else if in.Since.Before(floor.at) {
			s.Notes = append(s.Notes, fmt.Sprintf("%s history before %s is not retained", floor.name, floor.at.Local().Format("2006-01-02 15:04")))
		}
	}
	s.Notes = append(s.Notes, "pause history is limited to the current record and retained resume directives",
		"service history is limited to each service's latest state")
	for _, e := range in.Commands {
		at := bus.IDTime(e.ID)
		if !after(at) {
			continue
		}
		row := recapRow{Key: "cmd:" + e.ID, Detail: e.Message, Kind: "thread", Agent: e.From, Ref: threadID(e), Event: e, Selectable: true}
		switch {
		case e.Type == bus.CmdComplete:
			add(at, e.From, "change completed "+GlyphNone+" "+e.Target+": "+firstLine(e.Message), row)
		case e.Type == bus.CmdDirective && strings.HasPrefix(e.Message, "Project resumed:"):
			add(at, e.From, "project resumed "+GlyphNone+" "+e.Target+": "+firstLine(e.Message), row)
		case e.From == "master" && !e.Human && (e.Target == bus.PeopleTarget || in.Human != "" && e.Target == in.Human):
			add(at, e.From, firstLine(e.Message), row)
		}
	}
	for _, r := range in.Reports {
		at := bus.IDTime(r.ID)
		if !after(at) {
			continue
		}
		text, _ := reportText(r.Message)
		add(at, r.Agent, firstLine(text), recapRow{Key: "report:" + r.ID, Kind: "thread", Agent: r.Agent, Event: r, Report: r, Selectable: true})
	}
	for i := range in.Verdicts {
		v := in.Verdicts[i]
		at := time.UnixMilli(v.TS)
		if !after(at) {
			continue
		}
		copy := v
		add(at, v.Reviewer, strings.ToUpper(v.Decision)+" "+GlyphNone+" "+v.Subject+" ("+v.Author+")",
			recapRow{Key: "verdict:" + v.ID, Kind: "verdict", Ref: v.Ref, Verdict: &copy, Selectable: true})
		s.Lines[len(s.Lines)-1].Dim = v.Decision == bus.Inconclusive // not the person's to act on (verdict-inconclusive §5)
	}
	for i := range in.Swaps {
		sw := in.Swaps[i]
		at := bus.IDTime(sw.ID)
		if !after(at) {
			continue
		}
		copy := sw
		add(at, sw.Role, bus.SwapKindWord(sw.Kind)+" "+sw.Event, // a self-repair never reads as a profile swap (reviewer-codex)
			recapRow{Key: "swap:" + sw.ID, Detail: swapDescription(sw), Kind: "swap", Agent: sw.Role, Swap: &copy, Selectable: true})
	}
	if p := in.Pause; p != nil && p.At > in.Since.UnixMilli() {
		add(time.UnixMilli(p.At), p.By, "project paused: "+p.Reason, recapRow{Key: "pause:" + fmt.Sprint(p.At), Detail: p.Reason, Kind: "pause", Selectable: true})
	}
	for name, sv := range in.Services {
		if sv.At > in.Since.UnixMilli() && (sv.Error != "" || sv.State == "failed") {
			add(time.UnixMilli(sv.At), name, "service failure: "+firstNonempty(sv.Error, sv.Detail), recapRow{Key: "service:" + name, Kind: "services", Selectable: true})
		}
	}
	for _, h := range in.Health {
		at := time.UnixMilli(h.At)
		if !after(at) {
			continue
		}
		add(at, "health", fmt.Sprintf("%s: %s → %s", h.ID, h.Previous, h.Status), recapRow{Key: "health:" + h.StreamID, Kind: "health"})
		s.Lines[len(s.Lines)-1].Dim = h.Status != guardian.Warn && h.Status != guardian.Fail
	}
	if in.HealthFloor != "" && bus.IDTime(in.HealthFloor).After(in.Since) {
		s.Notes = append(s.Notes, "health transition history before "+bus.IDTime(in.HealthFloor).Local().Format("2006-01-02 15:04")+" is not retained")
	}
	if in.Errors["Health"] != nil {
		add(in.Now, "busmon", "health transitions unavailable", recapRow{})
	}
	slices.SortStableFunc(s.Lines, func(a, b sinceLine) int {
		return cmp.Or(b.At.Compare(a.At), strings.Compare(a.Row.Key, b.Row.Key))
	})
	if len(s.Lines) == 0 {
		s.Empty = "nothing happened since you left"
	}
	return s
}

// firstLine is a text's first line.
func firstLine(s string) string {
	first, _, _ := strings.Cut(strings.TrimSpace(s), "\n")
	return first
}

// sinceSummaryKey is the summary line's list key.
const sinceSummaryKey = "since:summary"

// sinceKey is a since-left line's list key.
func sinceKey(i int) string { return fmt.Sprintf("since:%d", i) }

// sinceHeader is the since-left filter's first line: the interval, the
// events, and how many now wait for the person (the For you column's count,
// busmon-kanban §3.4).
func (m *Model) sinceHeader(s sinceLeft, width int) Line {
	text := s.Empty
	if !s.Since.IsZero() && (len(s.Lines) > 0 || s.Empty == "nothing happened since you left") {
		text = fmt.Sprintf("since you left %s → %s %s %d events", s.Since.Local().Format("15:04"), s.Now.Local().Format("15:04"), GlyphNone, len(s.Lines))
	} else if !s.Since.IsZero() {
		text = fmt.Sprintf("since you left %s %s %s", s.Since.Local().Format("15:04"), GlyphNone, s.Empty)
	}
	l := Line{{Text: text, Role: RoleText}}
	if n := m.board.forYouCount(); n > 0 {
		l = append(l, Seg{Text: fmt.Sprintf(" %s %d now wait for you → For you on tab 1", GlyphNone, n), Role: RoleAttention})
	}
	return l
}

// sinceItems are the since-left lines: time · who · text.
func (m *Model) sinceItems(s sinceLeft, width int) []ListItem {
	items := make([]ListItem, 0, len(s.Lines))
	for i, l := range s.Lines {
		role := RoleText
		if l.Dim {
			role = RoleMuted
		}
		who := RoleText
		if a := m.snap.agents[l.Who]; a != nil {
			who = providerRole(a.provider, RoleText)
		}
		line := Line{{Text: l.At.Local().Format("15:04") + " ", Role: RoleMuted}, {Text: l.Who, Role: who}, {Text: " " + GlyphNone + " ", Role: RoleMuted}, {Text: Preview(l.Text), Role: role}}
		items = append(items, ListItem{Key: sinceKey(i), Line: line, Selectable: true})
	}
	sum := s.Summary
	role := RoleText
	if !sum.Row.Selectable {
		role = RoleMuted
	}
	return append(items, ListItem{Key: sinceSummaryKey, Line: Line{{Text: "      " + Preview(sum.Text), Role: role}}, Selectable: true})
}

// sinceText is the since-left list as text (Y).
func sinceText(s sinceLeft) string {
	var b strings.Builder
	b.WriteString("since you left " + s.Since.Local().Format("2006-01-02 15:04") + " → " + s.Now.Local().Format("15:04") + "\n")
	for _, l := range s.Lines {
		b.WriteString(l.At.Local().Format("15:04") + " " + l.Who + " " + GlyphNone + " " + l.Text + "\n")
	}
	if s.Empty != "" {
		b.WriteString(s.Empty + "\n")
	}
	return b.String()
}

// copyActivity is Y on Activity: the since-left list, or the lines the
// filter shows, as text.
func (m *Model) copyActivity() tea.Cmd {
	if s := m.ui.since; s != nil {
		return m.copy(sinceText(*s), "since-left list")
	}
	var lines []Line
	for _, it := range m.lists.activity.items {
		lines = append(lines, it.Line)
	}
	return m.copy(linesPlain(lines), "Activity list")
}

// summaryLine is the request to the escalation target for a summary since
// the last visit (the recap's, moved): its status, and why it is disabled
// (a paused project, a target not registered or held).
func summaryLine(in recapInput) sinceLine {
	m := recapModel{Now: in.Now, Target: cmp.Or(recapTarget(in.Commands), "master")}
	if in.Errors["cmd"] != nil {
		m.SummaryStatus = "request status unavailable"
	} else {
		for _, e := range in.Commands {
			if e.Human && e.Type == bus.CmdDirective && strings.HasPrefix(e.Message, "Summarise where the project stands for me: ") {
				at := bus.IDTime(e.ID)
				if at.After(m.SummarySentAt) {
					m.SummarySentAt = at
					m.SummaryReplied = false
					for _, reply := range in.Commands {
						if reply.Type == bus.CmdReply && reply.Ref == e.ID {
							m.SummaryReplied = true
							break
						}
					}
				}
			}
		}
	}
	if in.Pause != nil {
		m.SummaryDisabled = "project is paused"
	}
	if a := in.Agents[m.Target]; a == nil || !a.registered {
		if m.SummaryDisabled == "" {
			m.SummaryDisabled = "escalation target is not a registered agent"
		}
	} else if _, heldNow := held(in.Holds, a.provider, in.Now); heldNow {
		if m.SummaryDisabled == "" {
			m.SummaryDisabled = "escalation target's provider is held"
		}
	}
	return sinceLine{Who: "busmon", Text: "ask " + m.Target + " for a summary since you left " + GlyphNone + " " + recapSummaryStatus(m),
		Row: recapRow{Key: "summary", Kind: "summary", Agent: m.Target, Selectable: m.SummaryDisabled == ""}}
}
