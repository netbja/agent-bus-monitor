package termhost

import (
	"errors"
	"fmt"
	"regexp"

	"github.com/netbja/agent-bus-monitor/bus"
)

// LineKind is what a Line types: the wake line, /clear or /compact (spec
// 2026-11-10-herdr-exit-design.md, 4.2; auto-compact). The holder's submit frame carries
// the kind, never text.
type LineKind int

const (
	KindNone    LineKind = iota // the zero Line: never submitted
	KindWake                    // the wake line
	KindClear                   // /clear, after a declared hand-off
	KindCompact                 // /compact, at the urgent fill with no hand-off (auto-compact)
)

// MaxCount is the highest count a wake line shows; a larger backlog reads
// "999+" (capped, never refused: the agent that needs it most still wakes).
const MaxCount = 999

// clearText and compactText are the only things a clear line and a compact
// line type.
const (
	clearText   = "/clear"
	compactText = "/compact"
)

// wakeFormat is the wake line, the one the dispatcher has always typed:
// nonce, project, count, agent, project, agent. It carries no message body:
// peer content is never typed into a terminal (event-driven dispatch §3.3).
// The drain it names is the brief one (context-economy §8.1): one clipped
// line per entry, not JSON.
const wakeFormat = "[agentbus#%s] %s: %s message(s) waiting for %s. Run: agentbus --project %s subscribe --drain --brief %s"

var nonceRE = regexp.MustCompile(`^[0-9a-f]{6,16}$`)

// Line is one of the three lines a host may type into a terminal. Its fields
// are unexported and its only constructors are WakeLine, ClearLine and
// CompactLine, so no
// caller can make it carry other text (TestLineIsAClosedSet).
type Line struct {
	kind           LineKind
	project, agent string
	nonce          string
	count          int64
}

// WakeLine is the wake line for agent of project: count messages waiting,
// marked with nonce. It refuses a project or agent outside bus.ValidName, a
// count below 1 and a nonce outside ^[0-9a-f]{6,16}$, so nothing outside
// those alphabets reaches the typed line; a count above MaxCount is capped.
func WakeLine(project, agent string, count int64, nonce string) (Line, error) {
	switch {
	case !bus.ValidName(project):
		return Line{}, errors.New("wake line: invalid project name")
	case !bus.ValidName(agent):
		return Line{}, errors.New("wake line: invalid agent name")
	case count < 1:
		return Line{}, fmt.Errorf("wake line: count %d below 1", count)
	case !nonceRE.MatchString(nonce):
		return Line{}, errors.New("wake line: the nonce must match ^[0-9a-f]{6,16}$")
	}
	return Line{kind: KindWake, project: project, agent: agent, nonce: nonce, count: min(count, MaxCount+1)}, nil
}

// ClearLine is /clear.
func ClearLine() Line { return Line{kind: KindClear} }

// CompactLine is /compact.
func CompactLine() Line { return Line{kind: KindCompact} }

// Kind is the line's kind; KindNone for the zero Line.
func (l Line) Kind() LineKind { return l.kind }

// Valid reports whether l was made by WakeLine, ClearLine or CompactLine.
func (l Line) Valid() bool { return l.kind == KindWake || l.kind == KindClear || l.kind == KindCompact }

// Nonce is a wake line's nonce ("" for /clear and /compact).
func (l Line) Nonce() string { return l.nonce }

// Count is the count a wake line shows, at most MaxCount.
func (l Line) Count() int64 { return min(l.count, MaxCount) }

// Text is the line as typed; "" for the zero Line.
func (l Line) Text() string {
	switch l.kind {
	case KindWake:
		n := fmt.Sprint(l.count)
		if l.count > MaxCount {
			n = fmt.Sprintf("%d+", MaxCount)
		}
		return fmt.Sprintf(wakeFormat, l.nonce, l.project, n, l.agent, l.project, l.agent)
	case KindClear:
		return clearText
	case KindCompact:
		return compactText
	}
	return ""
}

// Marker is what shows the line landed: a wake line's "[agentbus#<nonce>]",
// or /clear and /compact themselves.
func (l Line) Marker() string {
	switch l.kind {
	case KindWake:
		return "[agentbus#" + l.nonce + "]"
	case KindClear:
		return clearText
	case KindCompact:
		return compactText
	}
	return ""
}
