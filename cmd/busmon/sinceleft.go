package main

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
	guardian "github.com/netbja/agent-bus-monitor/health"
)

// sinceLine is one event of the since-left filter (busmon-kanban §6): its
// time, who, its text, and the recap row Enter opens (activateRecapRow).
type sinceLine struct {
	At   time.Time
	Who  string
	Text string
	Dim  bool // a health line that is no transition to warn or fail
	Row  recapRow
}

// sinceLeft is what happened since the person's last visit, from the
// recap's sources: what is owed to the person is For you cards, the agents
// and the board are the Board, so neither is repeated here.
type sinceLeft struct {
	Since, Now time.Time
	Lines      []sinceLine // newest first
	Notes      []string    // what the history cannot show (F1's help, once)
	Empty      string      // why there is nothing to list
}

// buildSinceLeft builds the since-left lines from the recap's input.
func buildSinceLeft(in recapInput) sinceLeft {
	if in.Now.IsZero() {
		in.Now = time.Now()
	}
	s := sinceLeft{Since: in.Since, Now: in.Now}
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
