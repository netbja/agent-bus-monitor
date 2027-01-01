package holderdrain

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
	"github.com/netbja/agent-bus-monitor/health"
)

// Step D3 (spec §D.9): busmon's /drain. The person sees what will move, says
// yes once, and watches; the yes covers exactly what the dialog listed.

// The dialog names what moves, and nothing runs without the yes. Closing
// busmon does not stop the drain it started.
func TestD3TheActionMovesTheTeam(t *testing.T) {
	w := NewWorld(t, "drD3")
	w.Team()
	sessions := w.Sessions(team...)
	w.Declare("coder", "working")
	still := w.Still(team...)
	p := w.Busmon()
	p.Palette("drain")
	d := p.Asks()
	for _, want := range append([]string{newBuild, "agentbus holder drain " + w.Project}, team...) {
		if !strings.Contains(d, want) {
			t.Errorf("%q is not in the dialog:\n%s", want, d)
		}
	}
	p.Type("n")
	w.Never(2*time.Second, "a drain ran on a no", func() bool { return len(w.Drains()) > 0 })
	w.Untouched(still)

	p.Palette("drain")
	p.Asks()
	p.Type("y")
	if inForce(t, "dl2") { // one row (2027-01-01-drain-line-design.md §4)
		p.Until("coder is waited for, the others moved", `Update .*2 of 3 moved.*waiting for coder`)
	} else {
		p.Until("coder is waited for", `coder: waiting: .*working`)
		p.Until("docs is moved", `docs: moved`)
	}
	p.Close()
	w.Never(2*time.Second, "the drain ended with busmon", func() bool { return len(w.Drains()) == 0 })
	w.Untouched(Still{"coder": still["coder"]})
	w.Declare("coder", "idle")
	w.Drained()
	w.Moved(sessions)
}

// The notice that a holder is draining says /drain, and a click on it is the
// same action.
func TestD3TheNoticeOpensIt(t *testing.T) {
	w := NewWorld(t, "drD3")
	w.Team()
	ctx := context.Background()
	if ok, err := w.Bus.AcquireDispatch(ctx, "test", time.Hour); err != nil || !ok {
		t.Fatalf("setup: the lease: %v %v", ok, err)
	}
	now := time.Now()
	w.Health(health.Record{ID: "holder-draining", Status: health.Warn, Detail: "build " + oldBuild + ": 3 terminal(s)",
		ObservedAt: now.UnixMilli(), Since: now.Add(-time.Hour).UnixMilli()})
	p := w.Busmon()
	p.Until("the notice", regexp.QuoteMeta(oldBuild)+`: 3 terminal.*/drain`)
	p.Click(`/drain`)
	if d := p.Asks(); !strings.Contains(d, "coder") || !strings.Contains(d, newBuild) {
		t.Errorf("the notice opened another dialog:\n%s", d)
	}
}

// Nothing is on an older build: busmon says so and asks nothing.
func TestD3WithNothingToMove(t *testing.T) {
	w := NewWorld(t, "drD3")
	w.Install(newBuild)
	w.Must(w.Up(noDispatch))
	w.Online("master", "coder")
	p := w.Busmon()
	p.Palette("drain")
	p.Until("busmon says that nothing is to move", `older build`)
	p.AsksNothing(2 * time.Second)
}

// It is the person's: a busmon that an agent runs starts no drain.
func TestD3AnAgentsBusmonStartsNone(t *testing.T) {
	w := NewWorld(t, "drD3")
	w.Team()
	still := w.Still(team...)
	p := w.Busmon("AGENT_BUS_AGENT=docs")
	p.Palette("drain")
	p.Until("busmon refuses", `person's`)
	p.AsksNothing(2 * time.Second)
	p.Type("y")
	w.Never(2*time.Second, "an agent's busmon started a drain", func() bool { return len(w.Drains()) > 0 })
	w.Untouched(still)
}

// On another machine no holder of the project answers: the command is shown,
// to run where the agents are.
func TestD3OnAnotherMachine(t *testing.T) {
	w := NewWorld(t, "drD3")
	w.Team()
	still := w.Still(team...)
	for _, d := range []string{"away/run", "away/state", "away/home"} {
		if err := os.MkdirAll(w.path(d), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	p := w.Busmon("XDG_RUNTIME_DIR="+w.path("away/run"), "XDG_STATE_HOME="+w.path("away/state"), "HOME="+w.path("away/home"))
	p.Palette("drain")
	p.Until("busmon shows the command", `agentbus holder drain `+w.Project)
	p.AsksNothing(2 * time.Second)
	w.Untouched(still)
}

// A drain started in a shell is drawn too, and its question is that shell's.
func TestD3DrawsADrainStartedInAShell(t *testing.T) {
	w := NewWorld(t, "drD3")
	w.Updated(team, noDispatch)
	w.Free("master", "coder") // docs reports nothing
	sessions := w.Sessions(team...)
	w.Declare("coder", "working")
	p := w.Busmon()
	d := w.DrainTTY()
	if inForce(t, "dl2") {
		p.Until("coder is waited for", `Update .*1 of 3 moved.*waiting for .*coder`)
		w.Declare("coder", "idle")
		p.Until("the question is said to wait in its shell", `Update .*2 of 3 moved.*docs: needs your yes, in the shell where the update runs`)
	} else {
		p.Until("coder is waited for", `coder: waiting: .*working`)
		w.Declare("coder", "idle")
		p.Until("coder is moved", `coder: moved`)
		p.Until("the question is said to wait in its shell", `waits for your answer in the shell where it runs`)
	}
	p.AsksNothing(2 * time.Second)
	d.Says(`y/N`)
	d.Type("y\r")
	d.Ends(0)
	w.Moved(sessions)
}

// left is a team whose drain leaves two agents, each for one reason of its own:
// docs' background work cannot be read, coder has no conversation to resume.
func left(t *testing.T) (w *World, docs, coder string) {
	w = NewWorld(t, "drD3")
	w.Updated(team, noDispatch)
	w.Free("master", "coder")
	w.LoseSession("coder")
	return w, w.Term("docs"), w.Term("coder")
}

// The last question of a drain busmon started: a line per agent, the reason and
// the terminal; the yes passes those pairs and no other.
func TestD3TheLastQuestion(t *testing.T) {
	w, docs, coder := left(t)
	sessions, still := w.Sessions("docs", "master"), w.Still("docs", "coder")
	p := w.Busmon()
	ask := func() {
		t.Helper()
		p.Palette("drain")
		p.Asks()
		p.Type("y")
		w.Until(20*time.Second, "the drain starts", func() bool { return len(w.Drains()) > 0 })
		w.Drained()
		d := p.Asks()
		for _, re := range []string{
			`docs.*` + regexp.QuoteMeta(docs) + `.*background work cannot be read`,
			`coder.*` + regexp.QuoteMeta(coder) + `.*conversation cannot be resumed`,
		} {
			if !regexp.MustCompile(re).MatchString(d) {
				t.Errorf("%q is not in the dialog:\n%s", re, d)
			}
		}
		if strings.Contains(d, "master") {
			t.Errorf("master is moved already, and the dialog lists it:\n%s", d)
		}
	}
	ask()
	p.Type("n")
	w.Never(3*time.Second, "a drain ran on a no", func() bool { return len(w.Drains()) > 0 })
	w.Untouched(still)

	ask()
	p.Type("y")
	var ran string
	w.Until(20*time.Second, "the drain runs on the yes", func() bool {
		if ds := w.Drains(); len(ds) > 0 {
			ran = ds[0]
		}
		return ran != ""
	})
	for flag, want := range map[string]string{"--unknown-background": "docs=" + docs, "--new-conversation": "coder=" + coder} {
		if m := regexp.MustCompile(flag + `[ =](\S+)`).FindStringSubmatch(ran); m == nil || m[1] != want {
			t.Errorf("the yes passed %s %q, want %s: %s", flag, m, want, ran)
		}
	}
	w.Drained()
	sessions["coder"] = ""
	w.Moved(sessions)
}

// Security's N2: every agent can write drain.ndjson. Whatever it says, the yes
// covers what the dialog lists, a pair that is not one is neither listed nor
// passed, and none of its text reaches the terminal unfiltered.
func TestD3AForgedListMovesNobody(t *testing.T) {
	const mark = "PWNED"
	for _, c := range []struct {
		name  string
		forge func(file, docs, coder string) string
		lists bool // the dialog still opens
	}{
		{"as it is", func(f, _, _ string) string { return f }, true}, // the list is read from the file: the cases below test something
		{"a second pair inside the id", func(f, docs, coder string) string {
			return strings.ReplaceAll(without(f, "coder"), quote(docs), quote(docs+",coder="+coder))
		}, false},
		{"a second pair inside the name", func(f, docs, coder string) string {
			return strings.ReplaceAll(without(f, "coder"), `"docs"`, quote("coder="+coder+",docs"))
		}, false},
		{"another agent's terminal", func(f, docs, coder string) string {
			return strings.ReplaceAll(without(f, "coder"), quote(docs), quote(coder))
		}, true},
		{"escapes in every text", func(f, docs, coder string) string {
			out := f
			for _, l := range strings.Split(strings.TrimSpace(f), "\n") {
				for _, at := range regexp.MustCompile(`:\s*"[^"]*"`).FindAllStringIndex(l, -1) {
					out += l[:at[1]-1] + `\u001b]0;` + mark + `\u0007` + l[at[1]-1:] + "\n"
				}
			}
			return out
		}, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			w, docs, coder := left(t)
			r := w.Drain().Ends(3)
			w.has(r, `--unknown-background \S*docs=`+regexp.QuoteMeta(docs), `--new-conversation \S*coder=`+regexp.QuoteMeta(coder))
			still := w.Still("docs", "coder")
			b, err := os.ReadFile(w.ndjson())
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(string(b), quote(docs)) || !strings.Contains(string(b), quote(coder)) {
				t.Fatalf("the ids of the terminals left are not in drain.ndjson, each a text of its own:\n%s", b)
			}
			// The drain that busmon starts is this one: it leaves the forged file,
			// as an agent that writes it at that moment does. Any other runs.
			w.write("forged", c.forge(string(b), docs, coder), 0o600)
			w.write("panel/agentbus", fmt.Sprintf(`#!/bin/sh
case " $* " in
*" holder drain "*)
  echo "$*" >> %[1]s/drains
  case " $* " in *" --unknown-background "*|*" --new-conversation "*) ;; *) cp %[1]s/forged %[2]s; exit 3 ;; esac ;;
esac
exec %[1]s/checkout/agentbus "$@"
`, w.Root, w.ndjson()), 0o700)
			p := w.Busmon()
			p.Palette("drain")
			p.Asks()
			p.Type("y")
			drains := func() []string {
				b, _ := os.ReadFile(w.path("drains"))
				return strings.Split(strings.TrimSuffix(string(b), "\n"), "\n")[0:strings.Count(string(b), "\n")]
			}
			w.Until(20*time.Second, "the drain ran", func() bool { return len(drains()) == 1 })
			if !c.lists {
				p.AsksNothing(5 * time.Second)
				p.Type("y")
			} else {
				d := p.Asks()
				p.Type("y")
				w.Until(20*time.Second, "the drain runs on the yes", func() bool { return len(drains()) == 2 })
				listed := regexp.MustCompile(regexp.QuoteMeta(coder)+`|`+regexp.QuoteMeta(docs)).FindAllString(d, -1)
				passed := regexp.MustCompile(`[a-z]+=`).FindAllString(drains()[1], -1)
				if len(listed) != len(passed) {
					t.Errorf("the dialog lists %d terminals and the yes passes %d: %s\n%s", len(listed), len(passed), drains()[1], d)
				}
			}
			time.Sleep(time.Second)
			w.Drained()
			switch c.name {
			case "as it is":
				w.Moved(map[string]string{"docs": w.Session("docs"), "coder": ""})
			case "escapes in every text":
			default:
				w.Untouched(still)
			}
			if raw := p.Raw(); strings.Contains(raw, "\x1b]0;"+mark) {
				t.Error("an escape of drain.ndjson reached the terminal")
			}
		})
	}
}

// quote is s as a JSON text.
func quote(s string) string { b, _ := json.Marshal(s); return string(b) }

// without is the lines of f that do not name role.
func without(f, role string) string {
	var out []string
	for _, l := range strings.Split(f, "\n") {
		if !strings.Contains(l, role) {
			out = append(out, l)
		}
	}
	return strings.Join(out, "\n")
}

// Health is what the dispatcher's own check would record.
func (w *World) Health(r health.Record) {
	w.t.Helper()
	b, err := json.Marshal(r)
	if err != nil {
		w.t.Fatal(err)
	}
	if err := w.R.HSet(context.Background(), bus.HealthKey(w.Project), r.ID, string(b)).Err(); err != nil {
		w.t.Fatal(err)
	}
}
