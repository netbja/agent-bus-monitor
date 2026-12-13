package main

import (
	"strings"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
	guardian "github.com/netbja/agent-bus-monitor/health"
	"github.com/netbja/agent-bus-monitor/internal/textfmt"
)

type recapRow struct {
	Key, Section, Title, Detail string
	Kind, Agent, Ref, Task      string
	Event                       bus.Event
	Verdict                     *bus.Verdict
	Swap                        *bus.SwapEvent
	Selectable                  bool
	// A For you item in the list format (recap-foryou): its sender in the
	// sender's colour, its text, its age at the right edge; Count identical
	// items merged; Older (past a day) folded behind '+ N older'.
	Name         string
	NameRole     Role
	Text         string
	Age          string
	At           time.Time
	Count        int
	Older        bool
	ReportID     string    // a report notice's report
	Report       bus.Event // that report, when retained: Enter opens it, Y copies it
	Unread       bool      // not opened yet: marked on its own line, never a second row
	IDs          []string  // every entry the row stands for (a merged item's members): opening it reads them all
	ReportUnread bool      // the report stream could not be read: its report is unknown, not gone
}

type recapModel struct {
	Rows            []recapRow
	Now             time.Time
	Since           time.Time
	Target          string
	SummaryDisabled string
	SummarySentAt   time.Time
	SummaryReplied  bool
	SummaryStatus   string
	Warnings        []string
}

type recapInput struct {
	Now         time.Time
	Since       time.Time
	Agents      map[string]*agentState
	Asks        []bus.Ask
	Board       map[string]bus.BoardEntry
	Commands    []bus.Event
	Reports     []bus.Event
	Verdicts    []bus.Verdict
	Swaps       []bus.SwapEvent
	Health      []guardian.Transition
	HealthFloor string
	Services    map[string]bus.ServiceRecord
	Pause       *bus.PauseRecord
	Holds       map[string]int64
	Human       string
	Unread      []bus.Event // entries for the person not opened yet (unread.go), oldest first
	Plan        *planState  // the loaded plan (nil: none); its rows were derived in pollOnce
	Errors      map[string]error
}

// reportText is what a For you line says for msg: a report notice's own
// preview and its report id, never the notice's envelope; else msg, on one line.
func reportText(msg string) (text, reportID string) {
	if s, id, ok := reportSubject(msg); ok {
		if h := bus.ReportHeadline(s); h != "" { // report-one-row §4: an old "## Done" reads "Done"
			s = h
		}
		return textfmt.OneLine(s), id
	}
	return textfmt.OneLine(msg), ""
}

func recapTarget(cmds []bus.Event) string {
	var target string
	var latest time.Time
	for _, e := range cmds {
		if e.From == "dispatch" && e.Type == bus.CmdEscalation && bus.ValidName(e.Target) {
			at := bus.IDTime(e.ID)
			if at.After(latest) {
				latest, target = at, e.Target
			}
		}
	}
	return target
}

func recapSummaryStatus(m recapModel) string {
	if m.SummaryDisabled != "" {
		status := "disabled: " + m.SummaryDisabled
		if m.SummaryStatus != "" {
			status += " " + GlyphNone + " " + m.SummaryStatus
		}
		if !m.SummarySentAt.IsZero() {
			status += " " + GlyphNone + " last requested " + humanAge(max(0, m.Now.Sub(m.SummarySentAt))) + " ago"
			if m.SummaryReplied {
				status += " " + GlyphNone + " reply received"
			}
		}
		return status
	}
	if m.SummaryStatus != "" {
		return m.SummaryStatus
	}
	if m.SummarySentAt.IsZero() {
		return "not requested"
	}
	if m.SummaryReplied {
		return "last requested " + humanAge(max(0, m.Now.Sub(m.SummarySentAt))) + " ago " + GlyphNone + " reply received"
	}
	return "last requested " + humanAge(max(0, m.Now.Sub(m.SummarySentAt))) + " ago " + GlyphNone + " awaiting reply"
}

func eventFloor(events []bus.Event) time.Time {
	var floor time.Time
	for _, e := range events {
		if at := bus.IDTime(e.ID); !at.IsZero() && (floor.IsZero() || at.Before(floor)) {
			floor = at
		}
	}
	return floor
}

func swapFloor(events []bus.SwapEvent) time.Time {
	var floor time.Time
	for _, e := range events {
		if at := bus.IDTime(e.ID); !at.IsZero() && (floor.IsZero() || at.Before(floor)) {
			floor = at
		}
	}
	return floor
}

func verdictFloor(events []bus.Verdict) time.Time {
	var floor time.Time
	for _, e := range events {
		if e.TS > 0 {
			at := time.UnixMilli(e.TS)
			if floor.IsZero() || at.Before(floor) {
				floor = at
			}
		}
	}
	return floor
}

func swapDescription(s bus.SwapEvent) string {
	parts := []string{s.Event}
	if s.FromProfile != "" || s.ToProfile != "" {
		parts = append(parts, s.FromProfile+" "+GlyphArrowR+" "+s.ToProfile)
	}
	if s.Reason != "" {
		parts = append(parts, s.Reason)
	}
	if s.Error != "" {
		parts = append(parts, s.Error)
	}
	return strings.Join(parts, " "+GlyphNone+" ")
}

func firstNonempty(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}
