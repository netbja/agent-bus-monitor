package busmon

import (
	"context"
	"fmt"
	"image/color"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	uv "github.com/charmbracelet/ultraviolet"

	"github.com/netbja/agent-bus-monitor/bus"
)

// The rest of the redesign (docs/superpowers/specs/2026-12-28-busmon-redesign-build-plan.md
// §6): what its tests read on the screen.

// The agents' three views, in E's order.
const (
	viewLine = "one line"
	viewWork = "at work"
	viewAll  = "all"
)

var agentViews = []string{viewLine, viewWork, viewAll}

// agentRow is one agent's row under the Agents line.
type agentRow struct {
	Y          int
	Name, Text string // Text: what follows the name
}

// agentsArea is the Agents line, on every tab, and the rows under it.
type agentsArea struct {
	Y                         int
	View                      string // the view picked: the word whose background, or reverse, differs from the two others'
	X                         map[string]int
	Working, Free, Held, None int    // None: "? 2 not measured"
	Said                      string // what follows the counts: who is held and why
	Rows                      []agentRow
}

var (
	agentsLineRe = regexp.MustCompile(`^[\s│]*[▸▾] Agents\b(.*?)\bE\s+one line\s+at work\s+all\b`)
	agentCountRe = regexp.MustCompile(`(\d+) (working|free|held|not measured)\b`)
)

// readAgents reads the area; names are the world's agents: a row is one that
// starts with a sign and one of them. ok false when the line is not drawn.
func readAgents(s *Screen, names ...string) (a agentsArea, ok bool) {
	for y := 1; y < s.rows && !ok; y++ {
		l := s.Line(y)
		m := agentsLineRe.FindStringSubmatchIndex(l)
		if m == nil {
			continue
		}
		ok, a.Y, a.X = true, y, map[string]int{}
		at := m[3]
		for _, v := range agentViews {
			i := at + strings.Index(l[at:], v)
			a.X[v] = cellCol(l, i)
			at = i + len(v)
		}
		bg := func(v string) string { // with no colour the pick is in reverse
			look := hexOf(s.Bg(a.X[v], y))
			if c := s.Cell(a.X[v], y); c != nil && c.Style.Attrs&uv.AttrReverse != 0 {
				look += " reverse"
			}
			return look
		}
		for i, v := range agentViews {
			if o, p := agentViews[(i+1)%3], agentViews[(i+2)%3]; bg(o) == bg(p) && bg(v) != bg(o) {
				a.View = v
			}
		}
		a.Said = l[m[2]:m[3]]
		for _, c := range agentCountRe.FindAllStringSubmatch(a.Said, -1) {
			n, _ := strconv.Atoi(c[1])
			switch c[2] {
			case "working":
				a.Working = n
			case "free":
				a.Free = n
			case "held":
				a.Held = n
			default:
				a.None = n
			}
		}
		if cs := agentCountRe.FindAllStringIndex(a.Said, -1); len(cs) > 0 {
			a.Said = strings.TrimSpace(a.Said[cs[len(cs)-1][1]:])
		}
	}
	for y := a.Y + 1; ok && y < s.rows; y++ {
		f := strings.Fields(strings.Trim(s.Line(y), "│▶ "))
		if len(f) < 2 {
			break // the area ends at its first empty line
		}
		if slices.Contains([]string{"●", "○", "!", "?", "–"}, f[0]) && slices.Contains(names, f[1]) {
			a.Rows = append(a.Rows, agentRow{y, f[1], strings.Join(append([]string{f[0]}, f[2:]...), " ")})
		}
	}
	return a, ok
}

// row is agent's row.
func (a agentsArea) row(agent string) (agentRow, bool) {
	for _, r := range a.Rows {
		if r.Name == agent {
			return r, true
		}
	}
	return agentRow{}, false
}

func (a agentsArea) names() (out []string) {
	for _, r := range a.Rows {
		out = append(out, r.Name)
	}
	return out
}

// untilView waits until the agents are in view v.
func untilView(t *testing.T, s *Screen, what, v string, names ...string) agentsArea {
	t.Helper()
	var a agentsArea
	s.Until(5*time.Second, what+": the agents' view is "+v, func() bool {
		var ok bool
		a, ok = readAgents(s, names...)
		return ok && a.View == v
	})
	return a
}

// agentOn is an agent with its own process and provider: what an observation,
// a quota hold and a context fill are matched to.
func (w *World) agentOn(name, state, msg, provider string) {
	w.t.Helper()
	if _, err := w.Bus.Status(context.Background(), name, state, msg, bus.AgentIdent{PID: os.Getpid(), PIDStart: 1, Provider: provider, Client: "claude-code", Session: "s-" + name}); err != nil {
		w.t.Fatal(err)
	}
}

// contexts publishes fills, in percent, by agent, as the dispatcher does.
func (w *World) contexts(alert float64, fills map[string]float64) {
	w.t.Helper()
	now := time.Now().UnixMilli()
	out := map[string]bus.ContextFill{}
	for n, p := range fills {
		out[n] = bus.ContextFill{Pct: p, ObservedAt: now, Session: "s-" + n, At: now, Alert: &alert}
	}
	if err := w.Bus.FencedPutContext(context.Background(), leaseToken, out); err != nil {
		w.t.Fatal(err)
	}
}

// hexOf is a colour as "rrggbb", "" for the terminal's own.
func hexOf(c color.Color) string {
	if c == nil {
		return ""
	}
	r, g, b, _ := c.RGBA()
	return fmt.Sprintf("%02x%02x%02x", r>>8, g>>8, b>>8)
}

// greenish is whether c is a green, the low shades of a dot included, too dull
// for Hue to name.
func greenish(c color.Color) bool {
	if c == nil {
		return false
	}
	r, g, b, _ := c.RGBA()
	return g>>8 > r>>8+10 && g>>8 > b>>8+10
}

// TestHarnessAreaLeft: an area without a frame starts where its background does.
func TestHarnessAreaLeft(t *testing.T) {
	const page, chat, end = "\x1b[48;2;33;37;46m", "\x1b[48;2;48;54;66m", "\x1b[0m"
	s := drawn(t, 40, "", page+strings.Repeat(" ", 20)+chat+"  Chat with master  "+end)
	x, y, _ := s.Find("Chat")
	if got := areaLeft(s, x, y); got != 20 {
		t.Errorf("the chat starts at %d, want 20", got)
	}
}
