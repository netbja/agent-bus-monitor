package undelivered

import (
	"context"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
)

// Rule R2: work that waits 10 minutes for a role with no live terminal warns in
// health and wakes master; at 30 minutes the person is told. Judged by the wait
// alone, whatever the cause.

const master, theperson = "master", bus.ForPerson

// The incident of 2026-12-30: the broker refuses every start. Master is told
// what waits, since when, why, and the command; the person is not, yet.
func TestR2MasterAtTenMinutes(t *testing.T) {
	w := NewWorld(t, "urR2")
	w.Team("docs")
	id := w.Request("write-notes", "docs", 11*time.Minute)
	w.Request("more-notes", "docs", 2*time.Minute)
	w.Refuse("swaps")
	w.Dispatch()
	m := w.OnlyTold("docs", master)[0]
	w.has(m.Text, `^docs is not running, 2 requests wait since `+w.clock(id)+` \(write-notes\)`, `the start was refused: .*NOPERM`,
		`agentbus pop docs`)
	w.Warns("pop-waiting", `\bdocs\b`, `\b2\b`, `11m|12m|13m|14m`, `the start was refused`)
	if strings.Contains(w.Health("pop-waiting").Detail, secret) {
		t.Error("the check quotes the entry")
	}

	// Another dispatcher does not tell it again.
	w.Must(w.Run("service", "restart", "dispatch"))
	w.Passes("pop-waiting", 1)
	w.OnlyTold("docs", master)
}

// after is how long after ms, a broker time, m was written.
func (m Told) after(ms int64) time.Duration {
	return time.Duration(idTime(m.ID)-ms) * time.Millisecond
}

// Before 10 minutes nobody is told; before 30, not the person. Judged by the
// notices' own times, so it does not matter when the check runs.
func TestR2NobodyTooEarly(t *testing.T) {
	w := NewWorld(t, "urR2")
	w.Team()
	ten := idTime(w.Request("plan-check", "sentinel", 8*time.Minute+50*time.Second))
	thirty := idTime(w.Request("old-check", "ghost", 28*time.Minute+50*time.Second))
	w.Dispatch()
	w.Until(4*time.Minute, "both are told", func() bool { return len(w.Told("sentinel")) > 0 && len(w.Told("ghost")) > 1 })
	if age := w.OnlyTold("sentinel", master)[0].after(ten); age < 10*time.Minute {
		t.Errorf("master is told after %v, want 10 minutes", age)
	}
	if age := w.OnlyTold("ghost", master, theperson)[1].after(thirty); age < 30*time.Minute {
		t.Errorf("the person is told after %v, want 30 minutes", age)
	}
}

// A role whose start began less than 2 minutes ago is not one nobody starts.
func TestR2ARoleBeingStarted(t *testing.T) {
	w := NewWorld(t, "urR2")
	w.Team()
	w.Request("plan-check", "sentinel", 11*time.Minute) // auto_pop off: nothing replaces the record
	at := w.ago(20 * time.Second)
	w.R.HSet(context.Background(), w.Project+":autopop", "rec:sentinel", `{"state":"started","at":"`+at+`","waiting":1}`)
	w.Dispatch()
	w.Until(4*time.Minute, "master is told", func() bool { return len(w.Told("sentinel")) > 0 })
	began, _ := strconv.ParseInt(at, 10, 64)
	if age := w.Told("sentinel")[0].after(began); age < 2*time.Minute {
		t.Errorf("master is told %v after the start began, want 2 minutes", age)
	}
}

// At 30 minutes: the person, once, with a notice that rings, and what master
// knows. Each cause has its words; one nobody recorded is said to be so.
func TestR2ThePersonAtThirty(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name, role, why string
		set             func(w *World)
	}{
		{"auto_pop off", "sentinel", `auto_pop is off`, nil},
		{"no role of the team", "ghost", `not a role of this team`, nil},
		{"two failed starts", "docs", `did not start twice in a row`, func(w *World) {
			w.R.HSet(context.Background(), w.Project+":autopop", "fails:docs", "2")
		}},
		{"the live limit", "docs", `1 pops live, the limit is 1`, func(w *World) {
			w.Must(w.Run("pop", "security"))
			w.Online("security")
			w.Settings("auto_pop_live_max = 1")
		}},
		{"a cause nobody recorded", "docs", `no reason recorded: see the dispatcher log`, func(w *World) { w.RefuseBoth() }},
	} {
		t.Run(c.name, func(t *testing.T) {
			w := NewWorld(t, "urR2")
			if c.role == "docs" {
				w.Team("docs")
			} else {
				w.Team()
			}
			id := w.Request("write-notes", c.role, 31*time.Minute)
			if c.set != nil {
				c.set(w)
			}
			w.Dispatch()
			told := w.OnlyTold(c.role, master, theperson)
			for _, m := range told {
				w.has(m.Text, `^`+c.role+` is not running, 1 request waits since `+w.clock(id)+` \(write-notes\)`, c.why)
			}
			w.has(told[1].Text, `master was told at `+w.clock(told[0].ID))
			if c.name == "a cause nobody recorded" && !w.logged(`^the start of docs was refused: NOPERM No permissions to access a key; its record was refused too: .*ACL failure in script`) { // R1: RefuseBoth's two errors
				t.Error("the dispatcher's log does not say that the record was refused too, and why")
			}
		})
	}
}

// The person's own hold is no news to them; a provider's limit is.
func TestR2Holds(t *testing.T) {
	t.Parallel()
	t.Run("the person's", func(t *testing.T) {
		w := NewWorld(t, "urR2")
		w.Team("docs")
		w.Request("write-notes", "docs", 31*time.Minute)
		w.R.HSet(context.Background(), bus.PopHoldKey(w.Project), "docs", `{"at":"1","note":""}`)
		w.Dispatch()
		w.has(w.OnlyTold("docs", master)[0].Text, `held by the person`)
	})
	t.Run("a quota's", func(t *testing.T) {
		w := NewWorld(t, "urR2")
		w.Team("docs")
		w.Request("write-notes", "docs", 31*time.Minute)
		w.R.HSet(context.Background(), w.Project+":autopop", "rec:docs",
			`{"state":"declined","reason":"quota hold: anthropic","at":"`+w.ago(time.Minute)+`","trigger":"","waiting":1}`)
		w.Settings("auto_pop_live_max = 0") // the record stands: nothing of the loop's replaces it
		w.Dispatch()
		for _, m := range w.OnlyTold("docs", master, theperson) {
			w.has(m.Text, `quota hold: anthropic`)
		}
	})
}

// Nobody would read master's message: the person is told at 10 minutes.
func TestR2MasterNotRunning(t *testing.T) {
	w := NewWorld(t, "urR2")
	w.Settings(`self_repair = "off"`)
	w.Team()
	w.Request("plan-check", "sentinel", 11*time.Minute)
	w.Must(w.Run("retire", "master", "--now"))
	w.Until(20*time.Second, "master is stopped", func() bool { return len(w.Live("master")) == 0 })
	w.Dispatch()
	w.Until(pass, "the person is told", func() bool {
		for _, m := range w.Told("sentinel") {
			if m.To == theperson {
				return true
			}
		}
		return false
	})
}

// What no board tracks counts too, for a pop role of the team: a directive, a reply,
// a reject.
func TestR2AnUntrackedEntry(t *testing.T) {
	w := NewWorld(t, "urR2")
	w.Team("docs", "security", "sentinel")
	sent := map[string]string{"docs": bus.CmdDirective, "security": bus.CmdReply, "sentinel": bus.CmdVerdict}
	ids := map[string]string{}
	for role, typ := range sent {
		ids[role] = w.Send(typ, role, 11*time.Minute)
	}
	w.Refuse("swaps")
	w.Dispatch()
	for role, typ := range sent {
		w.Until(pass, "master is told of "+role, func() bool { return len(w.Told(role)) > 0 })
		w.has(w.Told(role)[0].Text, `^`+role+` is not running, 1 `+typ+` waits since `+w.clock(ids[role])+` \(`+ids[role]+`\)`)
	}
}

// For a role that is not a pop role only a tracked request counts.
func TestR2ABootRole(t *testing.T) {
	w := NewWorld(t, "urR2")
	w.Settings(`self_repair = "off"`)
	w.Team()
	w.Must(w.Run("retire", "coder", "--now"))
	w.Until(20*time.Second, "coder is stopped", func() bool { return len(w.Live("coder")) == 0 })
	w.Send(bus.CmdDirective, "coder", 32*time.Minute)
	id := w.Request("write-code", "coder", 11*time.Minute)
	w.Dispatch()
	w.has(w.OnlyTold("coder", master)[0].Text, `^coder is not running, 1 request waits since `+w.clock(id)+` \(write-code\)`)
}

// Once what waited is taken, new work for the same role is a new episode: both are
// told again.
func TestR2TheNextEpisode(t *testing.T) {
	w := NewWorld(t, "urR2")
	w.Team()
	w.Request("first-check", "sentinel", 31*time.Minute)
	w.Dispatch()
	w.OnlyTold("sentinel", master, theperson)
	w.Must(w.Run("service", "stop", "dispatch"))
	if err := w.Bus.AcceptRequest(context.Background(), "first-check", "sentinel"); err != nil {
		t.Fatal(err)
	}
	w.Request("second-check", "sentinel", 31*time.Minute)
	w.Dispatch()
	w.Until(pass, "master and the person are told of the second request", func() bool {
		n := 0
		for _, m := range w.Told("sentinel") {
			if strings.Contains(m.Text, "second-check") {
				n++
			}
		}
		return n == 2
	})
}

// A reason recorded before the entry came says nothing of why it waits.
func TestR2AnOldReason(t *testing.T) {
	w := NewWorld(t, "urR2")
	w.Team()
	w.Request("plan-check", "sentinel", 11*time.Minute)
	w.R.HSet(context.Background(), w.Project+":autopop", "rec:sentinel",
		`{"state":"declined","reason":"quota hold: anthropic","at":"`+w.ago(40*time.Minute)+`","waiting":1}`)
	w.Dispatch()
	w.has(w.OnlyTold("sentinel", master)[0].Text, `auto_pop is off`)
}

// What is no such wait tells nobody: a start in progress, a role that runs, a
// request accepted or dropped, an open challenge (gate-owed's).
func TestR2TellsNobody(t *testing.T) {
	w := NewWorld(t, "urR2")
	w.Team("docs", "sentinel")
	ctx := context.Background()
	for task, role := range map[string]string{"write-notes": "docs", "write-code": "coder", "taken": "security", "dropped": "ghost"} {
		w.Request(task, role, 31*time.Minute)
	}
	w.Send(bus.CmdChallenge, "sentinel", 31*time.Minute)
	if err := w.Bus.AcceptRequest(ctx, "taken", "security"); err != nil {
		t.Fatal(err)
	}
	if err := w.Bus.BoardDrop(ctx, "dropped"); err != nil {
		t.Fatal(err)
	}
	w.write("hold/docs", "", 0o600) // its client is slow to prove itself
	w.Dispatch()
	w.Until(30*time.Second, "docs is being started", func() bool { return len(w.Live("docs")) == 1 })
	w.Passes("pop-waiting", 1)
	w.remove("hold/docs")
	w.Passes("pop-waiting", 2)
	for _, role := range []string{"docs", "coder", "security", "ghost", "sentinel"} {
		if told := w.Told(role); len(told) > 0 {
			t.Errorf("told that %s is not running: %v", role, told)
		}
	}
	if c := w.Health("pop-waiting"); c.Status != "ok" {
		t.Errorf("pop-waiting is %+v, want ok", c)
	}
}

// A holder that gives no list says nothing of who runs: unknown, nobody told.
func TestR2TheHolderDoesNotAnswer(t *testing.T) {
	w := NewWorld(t, "urR2")
	w.Team()
	w.Request("plan-check", "sentinel", 31*time.Minute)
	for _, pid := range w.procs() {
		if strings.Contains(argvOf(pid), " holder --env ") {
			if err := syscall.Kill(pid, syscall.SIGSTOP); err != nil {
				t.Fatal(err)
			}
		}
	}
	w.Dispatch()
	w.Passes("pop-waiting", 2)
	if c := w.Health("pop-waiting"); c.Status != "unknown" {
		t.Errorf("pop-waiting is %+v, want unknown", c)
	}
	if told := w.Told("sentinel"); len(told) > 0 {
		t.Errorf("told on a list nobody read: %v", told)
	}
}
