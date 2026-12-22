package busmon

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/codeintel"
)

// Step E2 (2026-12-22-dev-review-design.md §E): the header's lsp badge. The
// records are written here as a relay writes them, raw, since phase is a field
// of E1's.

type fields = map[string]any

// lspBackend is one backend of a relay's record, in phase ("" is an older
// relay's, which has none).
func lspBackend(phase, worktree string) fields {
	b := fields{"worktree": worktree, "branch": "main", "head": strings.Repeat("ab", 20), "server": "gopls",
		"pid": 4242, "started": time.Now().Add(-time.Minute).UnixMilli()}
	if phase != "" {
		b["phase"] = phase
	}
	return b
}

// relayRecord is a live relay's record, more overriding its fields.
func relayRecord(backends []fields, more fields) fields {
	if backends == nil {
		backends = []fields{}
	}
	r := fields{"state": "on", "backends": backends, "memory": "hard", "at": time.Now().UnixMilli()}
	for k, v := range more {
		r[k] = v
	}
	return r
}

// lspWorld is a project whose agents coder, foureyes and docs are idle, with
// code-intel on and its server installed. docs runs no relay: its role is not
// in code_intel.roles.
func lspWorld(t *testing.T) *World {
	t.Helper()
	w := NewWorld(t, forPR(t, "drE2"))
	w.Set("code_intel.enabled", "true")
	for _, a := range []string{"coder", "foureyes", "docs"} {
		w.Status(a, "idle", "")
	}
	w.installLSP(true)
	return w
}

// lspVersion is the pins' version, which names the servers' folder.
func lspVersion(t testing.TB) string {
	t.Helper()
	pins, err := codeintel.LoadPins()
	if err != nil {
		t.Fatal(err)
	}
	return pins.Version
}

func (w *World) installLSP(on bool) {
	w.t.Helper()
	bin := w.path(".local/share/agentbus/code-intel/" + lspVersion(w.t) + "/bin/gopls")
	if !on {
		if err := os.Remove(bin); err != nil {
			w.t.Fatal(err)
		}
		return
	}
	w.write(strings.TrimPrefix(bin, w.Home+"/"), "#!/bin/sh\n")
	if err := os.Chmod(bin, 0o755); err != nil {
		w.t.Fatal(err)
	}
}

// Relays replaces every relay's record of the project.
func (w *World) Relays(recs map[string]fields) {
	w.t.Helper()
	ctx, key := context.Background(), bus.HelpersKey(w.Project)
	p := w.R.TxPipeline()
	p.Del(ctx, key)
	for agent, r := range recs {
		b, err := json.Marshal(r)
		if err != nil {
			w.t.Fatal(err)
		}
		p.HSet(ctx, key, agent, b)
	}
	if _, err := p.Exec(ctx); err != nil {
		w.t.Fatal(err)
	}
}

// lspRE is the badge: lsp, then its languages or off.
var lspRE = regexp.MustCompile(`\blsp( [a-z]+(:[a-z]+)?)+`)

// lspBadge is the badge on the header's two lines, and where it is.
func lspBadge(s *Screen) (text string, x, y int) {
	for y := range 2 {
		l := s.Line(y)
		if at := lspRE.FindStringIndex(l); at != nil {
			return l[at[0]:at[1]], len([]rune(l[:at[0]])), y
		}
	}
	return "", 0, 0
}

// lspLook is the badge as it is seen: its text, and in colour the hue of its
// last word.
func lspLook(s *Screen, colour bool) string {
	text, x, y := lspBadge(s)
	if !colour || text == "" {
		return text
	}
	return text + " " + Hue(s.Fg(x+len(text)-1, y))
}

// Every row of the badge's table, one busmon following the records as they
// change, with colours and without.
func TestDrE2TheBadgeFollowsTheRelays(t *testing.T) {
	old := time.Now().Add(-11 * time.Minute).UnixMilli()
	one := func(phases ...string) fields {
		var bs []fields
		for i, p := range phases {
			bs = append(bs, lspBackend(p, fmt.Sprintf("/srv/tree%d", i)))
		}
		return relayRecord(bs, nil)
	}
	failed := fields{"reason": "start", "error": "gopls did not start"}
	const (
		red, yellow, green = "lsp go red", "lsp go amber", "lsp go green"
		idle, off          = "lsp go grey", "lsp off grey"
	)
	cases := []struct {
		name  string
		look  string // in colour
		plain string // without
		recs  map[string]fields
	}{
		{"nothing runs, no relay", off, "lsp off", nil},
		{"a relay that has started no server", idle, "lsp go:idle", map[string]fields{"coder": one()}},
		{"a server that starts", yellow, "lsp go:idx", map[string]fields{"coder": one("starting")}},
		{"a server that indexes", yellow, "lsp go:idx", map[string]fields{"coder": one("indexing")}},
		{"a server that is ready", green, "lsp go:ok", map[string]fields{"coder": one("ready")}},
		{"one of two servers of a relay indexes", yellow, "lsp go:idx", map[string]fields{"coder": one("ready", "indexing")}},
		{"a server of an older relay, which says no phase", green, "lsp go:ok", map[string]fields{"coder": one("")}},
		{"another agent's server indexes", yellow, "lsp go:idx", map[string]fields{"coder": one("ready"), "foureyes": one("indexing")}},
		{"one is ready, another relay has none", green, "lsp go:ok", map[string]fields{"coder": one("ready"), "foureyes": one()}},
		{"another agent's server did not start", red, "lsp go:err", map[string]fields{"coder": one("indexing"), "foureyes": relayRecord(nil, failed)}},
		{"a relay refused", red, "lsp go:err", map[string]fields{"coder": relayRecord(nil, fields{"state": "refused", "reason": "identity", "error": "not its launch"})}},
		{"a relay that no longer says anything", red, "lsp go:err", map[string]fields{"coder": relayRecord([]fields{lspBackend("ready", "/srv/tree")}, fields{"at": old})}},
		{"a phase no relay writes", red, "lsp go:err", map[string]fields{"coder": one("sleeping")}},
		{"the relays have ended", off, "lsp off", map[string]fields{"coder": relayRecord(nil, fields{"state": "off"})}},
		{"one has ended, another is ready", green, "lsp go:ok", map[string]fields{"coder": relayRecord(nil, fields{"state": "off"}), "foureyes": one("ready")}},
		{"the record of a role that runs no relay", off, "lsp off", map[string]fields{"docs": relayRecord(nil, failed)}},
	}
	w := lspWorld(t)
	inColour := w.Launch(refCols, refRows)
	w.Extra = append(w.Extra, "NO_COLOR=1")
	without := w.Launch(refCols, refRows)
	follow := func(name, look, plain string) {
		t.Helper()
		for _, c := range []struct {
			s      *Screen
			colour bool
			want   string
		}{{inColour, true, look}, {without, false, plain}} {
			if !c.s.WaitFor(15*time.Second, func(string) bool { return lspLook(c.s, c.colour) == c.want }) {
				t.Errorf("%s: the badge is %q, want %q\n%s\n%s", name, lspLook(c.s, c.colour), c.want, c.s.Line(0), c.s.Line(1))
			}
		}
	}
	for i, c := range cases {
		// A badge that looks like the one before would pass on the old frame, so
		// it is seen to change to something else first.
		if i > 0 && (cases[i-1].look == c.look || cases[i-1].plain == c.plain) {
			w.Relays(map[string]fields{"coder": one()})
			follow("setup: before "+c.name, idle, "lsp go:idle")
		}
		w.Relays(c.recs)
		follow(c.name, c.look, c.plain)
	}
	w.Relays(map[string]fields{"coder": one()})
	follow("setup", idle, "lsp go:idle")
	w.installLSP(false)
	follow("the server is not installed", off, "lsp off")
	w.installLSP(true)
	w.Relays(map[string]fields{"coder": one("ready")})
	follow("setup", green, "lsp go:ok")
	w.Set("code_intel.enabled", "false")
	w.writeConfig()
	follow("code-intel is off", "", "")
}

// Every server the relay can launch has its word in the badge.
func TestDrE2EveryServerHasAWord(t *testing.T) {
	w := lspWorld(t)
	w.Extra = append(w.Extra, "NO_COLOR=1")
	s := w.Launch(refCols, refRows)
	for _, srv := range codeintel.DefaultServers {
		b := lspBackend("ready", "/srv/tree")
		b["server"] = srv.Name
		w.Relays(map[string]fields{"coder": relayRecord([]fields{b}, nil)})
		if !s.WaitFor(15*time.Second, func(string) bool {
			text, _, _ := lspBadge(s)
			return regexp.MustCompile(`^lsp ([a-z]+:[a-z]+ )*[a-z]{2,4}:ok\b`).MatchString(text)
		}) {
			text, _, _ := lspBadge(s)
			t.Errorf("%s is ready, and the badge is %q", srv.Name, text)
		}
		w.Relays(nil)
		s.Until(15*time.Second, "the badge without a relay", func() bool { text, _, _ := lspBadge(s); return text == "lsp off" })
	}
}

// The pointer on the badge, or a click, says what each server is and does. A
// record is an agent's text: what is not its own words draws nothing.
func TestDrE2ThePointerSaysWhichServer(t *testing.T) {
	w := lspWorld(t)
	w.Relays(map[string]fields{
		"coder":    relayRecord([]fields{lspBackend("ready", "/srv/trees/alpha"), lspBackend("indexing", "/srv/trees/beta")}, nil),
		"foureyes": relayRecord([]fields{lspBackend("starting", "/srv/trees/gamma")}, nil),
	})
	s := w.Launch(refCols, refRows)
	s.Until(15*time.Second, "the badge", func() bool { return lspLook(s, true) == "lsp go amber" })
	version := lspVersion(t)
	want := map[string]string{"alpha": "ready", "beta": "indexing", "gamma": "starting"}
	said := func() string {
		var miss []string
		for tree, state := range want {
			x, y, ok := s.Find("/srv/trees/" + tree)
			if !ok {
				miss = append(miss, tree+": not said")
				continue
			}
			_ = x
			l := s.Line(y)
			for _, word := range []string{"gopls", version, state} {
				if !regexp.MustCompile(`(^|[^\w])` + regexp.QuoteMeta(word) + `($|[^\w])`).MatchString(l) {
					miss = append(miss, fmt.Sprintf("%s: no %q in %q", tree, word, strings.TrimSpace(l)))
				}
			}
		}
		return strings.Join(miss, "\n")
	}
	_, x, y := lspBadge(s)
	s.Hover(x, y)
	if !s.WaitFor(5*time.Second, func(string) bool { return said() == "" }) {
		t.Fatalf("the pointer rests on the badge:\n%s\n%s", said(), s.Text())
	}
	s.Hover(0, refRows-1)
	s.Until(10*time.Second, "the label leaves", func() bool { _, _, ok := s.Find("/srv/trees/alpha"); return !ok })
	s.Click(x+len("lsp go")-1, y)
	if !s.WaitFor(5*time.Second, func(string) bool { return said() == "" }) {
		t.Fatalf("a click on the badge:\n%s\n%s", said(), s.Text())
	}

	w.Relays(map[string]fields{"coder": relayRecord(nil, fields{"reason": "start", "error": "gopls is not the pinned binary"})})
	s.Until(15*time.Second, "the red badge", func() bool { return lspLook(s, true) == "lsp go red" })
	_, x, y = lspBadge(s)
	s.Hover(0, refRows-1)
	s.Hover(x, y)
	s.WaitText(5*time.Second, "gopls is not the pinned binary")
}

// clockRE is what a header says of the time, which two launches do not share.
var clockRE = regexp.MustCompile(`\b\d+:\d\d(:\d\d)?\b|\b\d+(ms|s|m|h)\b`)

// The badge takes only free room: at every width the header is the one without
// it, and where that leaves no room, there is no badge.
func TestDrE2TheBadgeTakesOnlyFreeRoom(t *testing.T) {
	header := func(on bool, cols int) (line, badge string) {
		w := lspWorld(t)
		w.Set("code_intel.enabled", fmt.Sprint(on))
		w.Relays(map[string]fields{"coder": relayRecord([]fields{lspBackend("ready", "/srv/tree")}, nil)})
		w.Card("a-card", "coder", "working", time.Hour)
		for i, p := range []string{"anthropic", "google", "openai"} { // gauges, so that room runs out
			now := time.Now()
			if err := w.Bus.SetBudget(context.Background(), p, bus.BudgetSnapshot{TS: now.UnixMilli(), ObservedAt: now.UnixMilli(), CollectedAt: now.UnixMilli(),
				Windows: []bus.BudgetWindow{{Name: "5h", UsedPct: float64(20 + i), ResetsAt: now.Add(3 * time.Hour).UnixMilli(), Minutes: 300},
					{Name: "7d", UsedPct: float64(40 + i), ResetsAt: now.Add(72 * time.Hour).UnixMilli(), Minutes: 10080}}}); err != nil {
				t.Fatal(err)
			}
		}
		w.Extra = append(w.Extra, "NO_COLOR=1")
		s := w.Launch(cols, 40)
		if !s.WaitFor(15*time.Second, func(text string) bool { return strings.Contains(text, "a-card") }) {
			t.Fatalf("setup: %d columns:\n%s", cols, s.Text())
		}
		if on { // it may come with a later read than the card
			s.WaitFor(3*time.Second, func(string) bool { b, _, _ := lspBadge(s); return b != "" })
		}
		s.Settle(300*time.Millisecond, 3*time.Second)
		b, _, _ := lspBadge(s)
		l := strings.ReplaceAll(s.Line(0)+" / "+s.Line(1), w.Project, "PROJECT")
		if cut := []rune(w.Project); !strings.Contains(l, "PROJECT") { // a name the header cuts
			for n := len(cut) - 1; n > 3; n-- {
				if part := string(cut[:n]); strings.Contains(l, part) {
					l = strings.ReplaceAll(l, part, fmt.Sprintf("PROJECT-%d", n))
					break
				}
			}
		}
		l = strings.Replace(l, b, "", 1)
		return strings.Join(strings.Fields(clockRE.ReplaceAllString(l, "T")), " "), b
	}
	shown, hidden := 0, 0
	for cols := 200; cols >= 40; cols -= 10 {
		with, badge := header(true, cols)
		without, none := header(false, cols)
		if none != "" {
			t.Fatalf("code-intel is off, and the header says %q", none)
		}
		if with != without {
			t.Errorf("%d columns: the badge changes the header:\nwith    %q (and %q)\nwithout %q", cols, with, badge, without)
		}
		if badge != "" {
			shown++
		} else {
			hidden++
		}
	}
	if shown == 0 || hidden == 0 {
		t.Errorf("the badge shows at %d widths and not at %d, want both", shown, hidden)
	}
}
