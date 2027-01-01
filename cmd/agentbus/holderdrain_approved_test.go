package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/holderdrain"
	"github.com/netbja/agent-bus-monitor/internal/testredis"
	"github.com/netbja/agent-bus-monitor/termhost/fake"
)

// drainCmdWorld is holder drain's command with a test bus and no holder: the
// drain it would run is recorded, never run.
type drainCmdWorld struct {
	b       *bus.Bus
	env     map[string]string
	version string
	build   string
	ran     []*holderdrain.Action
	agents  []bus.DrainAgent
	opened  int // the holder looked at
	dir     string
	caller  string             // why the caller is refused
	asked   int                // times the caller was checked
	ready   []bool             // each preparation, with or without its remedies
	notOK   error              // what the preparation answers
	rep     holderdrain.Report // what a drain reports
	in      io.Reader
	tty     bool
}

func newDrainCmdWorld(t *testing.T) *drainCmdWorld {
	t.Helper()
	testredis.Configure(t)
	r, err := bus.Connect("")
	if err != nil {
		t.Fatal(err)
	}
	b, err := bus.Open(r, "qud"+strconv.FormatInt(time.Now().UnixNano(), 10))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = bus.DeleteProject(context.Background(), r, b.Project()); _ = r.Close() })
	// The test broker's default user is on: the ACL is taken as enforced
	// here; TestUpdateDrainNeedsTypedYes turns it off.
	b.SetMergeACLCheck(func(context.Context) error { return nil })
	return &drainCmdWorld{b: b, dir: t.TempDir(), env: map[string]string{}, version: "v0.36.0", build: "v0.36.0+abc",
		agents: []bus.DrainAgent{{Name: "master", Build: "v0.35.2+old"}, {Name: "reviewer-codex", Build: "v0.35.2+old", Unknown: true}}}
}

func (w *drainCmdWorld) deps() holderDrainDeps {
	return holderDrainDeps{
		Getenv:  func(k string) string { return w.env[k] },
		Version: w.version,
		Build:   w.build,
		Bus:     func(string) (*bus.Bus, func(), error) { return w.b, func() {}, nil },
		Caller:  func(context.Context, string) string { w.asked++; return w.caller },
		Drain: func(_ context.Context, b *bus.Bus, p string, _ io.Writer) (holderdrain.Deps, error) {
			w.opened++
			return holderdrain.Deps{Project: p, Build: w.build, Host: fake.New(), Bus: b, Now: time.Now}, nil
		},
		StateDir: func(string) string { return w.dir },
		Ready: func(_ context.Context, _ holderdrain.Deps, _ *bus.Bus, remedy bool, _ func() bool, _ io.Writer) error {
			w.ready = append(w.ready, remedy)
			return w.notOK
		},
		Run: func(_ context.Context, a *holderdrain.Action) holderdrain.Report {
			w.ran = append(w.ran, a)
			return w.rep
		},
		In:     w.in,
		Flush:  func() {},
		TTY:    w.tty,
		Survey: func(context.Context, holderdrain.Deps) ([]bus.DrainAgent, error) { return w.agents, nil },
	}
}

func (w *drainCmdWorld) run(args ...string) (int, string, string) {
	var out, errw bytes.Buffer
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	code := holderDrain(ctx, w.deps(), w.b.Project(), args, &out, &errw)
	return code, out.String(), errw.String()
}

// open is the drain ask for the world's build and tag, as --ask opens it.
func (w *drainCmdWorld) open(t *testing.T) (string, string) {
	t.Helper()
	id, err := w.b.OpenDrainAsk(context.Background(), bus.DrainAskDef(w.b.Project(), w.build, w.version, w.agents))
	if err != nil {
		t.Fatal(err)
	}
	return id, bus.DrainQID(w.b.Project(), w.build, w.version)
}

// yes is the person's typed yes in busmon: its proof, then the answer.
func (w *drainCmdWorld) yes(t *testing.T, id, qid, choice string) {
	t.Helper()
	if _, _, err := w.b.TypedDrainApproval(context.Background(), "charlie", id, qid, choice); err != nil {
		t.Fatal(err)
	}
}

// quiet-update-drain §5.2: holder drain --approved runs the drain only on the
// person's typed yes to updater's ask for this project, this build and this
// tag; anything else is refused, exit 2, nothing looked at or moved. The
// first yes sets no switch; the second sets IgnoreUnknownBackground, never
// IgnoreBackground.
func TestDrainApproved(t *testing.T) {
	ctx := context.Background()
	refused := func(t *testing.T, w *drainCmdWorld, why string, args ...string) string {
		t.Helper()
		code, out, errw := w.run(args...)
		if code != 2 || len(w.ran) != 0 || w.opened != 0 {
			t.Fatalf("%s: exit %d, ran %d, holder looked at %d: %q %q", why, code, len(w.ran), w.opened, out, errw)
		}
		return errw
	}
	t.Run("no answer", func(t *testing.T) {
		w := newDrainCmdWorld(t)
		id, _ := w.open(t)
		if e := refused(t, w, "no answer", "--approved", id); !strings.Contains(e, "no typed yes for this drain") {
			t.Fatalf("message %q", e)
		}
	})
	t.Run("No", func(t *testing.T) {
		w := newDrainCmdWorld(t)
		id, qid := w.open(t)
		if _, _, err := w.b.Answer(ctx, id, qid, "charlie", bus.DrainNo, ""); err != nil {
			t.Fatal(err)
		}
		refused(t, w, "No", "--approved", id)
	})
	t.Run("answered by updater", func(t *testing.T) {
		w := newDrainCmdWorld(t)
		id, qid := w.open(t)
		if _, _, err := w.b.Answer(ctx, id, qid, bus.UpdaterSender, bus.DrainYes, ""); err != nil {
			t.Fatal(err)
		}
		refused(t, w, "answered by updater", "--approved", id)
	})
	t.Run("untyped", func(t *testing.T) {
		w := newDrainCmdWorld(t)
		id, qid := w.open(t)
		// A reply that says Yes on the stream, not the person's typed answer.
		_ = qid
		if _, err := w.b.Cmd(ctx, "charlie", bus.UpdaterSender, bus.CmdReply, id, bus.DrainYes); err != nil {
			t.Fatal(err)
		}
		refused(t, w, "untyped", "--approved", id)
	})
	t.Run("another build", func(t *testing.T) {
		w := newDrainCmdWorld(t)
		id, qid := w.open(t)
		w.yes(t, id, qid, bus.DrainYes)
		w.build = "v0.36.0+other" // the binary that runs it is another build
		refused(t, w, "another build", "--approved", id)
	})
	t.Run("a dev build", func(t *testing.T) {
		w := newDrainCmdWorld(t)
		w.version = "dev"
		id, qid := w.open(t)
		w.yes(t, id, qid, bus.DrainYes)
		if e := refused(t, w, "dev", "--approved", id); !strings.Contains(e, "a release build only") {
			t.Fatalf("message %q", e)
		}
	})
	t.Run("with --ignore-background", func(t *testing.T) {
		w := newDrainCmdWorld(t)
		id, qid := w.open(t)
		w.yes(t, id, qid, bus.DrainYesUnknown)
		for _, args := range [][]string{{"--approved", id, "--ignore-background"}, {"--ignore-background", "--approved", id}} {
			if e := refused(t, w, "--ignore-background", args...); !strings.Contains(e, "--ignore-background") {
				t.Fatalf("message %q", e)
			}
		}
	})
	t.Run("an agent's shell", func(t *testing.T) {
		w := newDrainCmdWorld(t)
		id, qid := w.open(t)
		w.yes(t, id, qid, bus.DrainYes)
		for _, k := range []string{"AGENT_BUS_AGENT", "AGENTBUS_TERM_ID"} {
			w.env = map[string]string{k: "coder"}
			if e := refused(t, w, k, "--approved", id); !strings.Contains(e, "the person's command") {
				t.Fatalf("%s: %q", k, e)
			}
		}
	})
	t.Run("an edited text still approves", func(t *testing.T) {
		// Nothing is parsed from the ask's title or context (TestDrainApprovedTag).
		w := newDrainCmdWorld(t)
		def := bus.DrainAskDef(w.b.Project(), w.build, w.version, w.agents)
		def.Title = "Move them to v9.9.9"
		def.Questions[0].Context = "edited: tag v9.9.9"
		id, err := w.b.OpenDrainAsk(ctx, def)
		if err != nil {
			t.Fatal(err)
		}
		w.yes(t, id, def.Questions[0].ID, bus.DrainYes)
		if code, out, errw := w.run("--approved", id); code != 0 || len(w.ran) != 1 {
			t.Fatalf("exit %d ran %d %q %q", code, len(w.ran), out, errw)
		}
	})
	for _, c := range []struct {
		choice  string
		unknown bool
	}{{bus.DrainYes, false}, {bus.DrainYesUnknown, true}} {
		t.Run("typed "+c.choice, func(t *testing.T) {
			w := newDrainCmdWorld(t)
			id, qid := w.open(t)
			w.yes(t, id, qid, c.choice)
			code, out, errw := w.run("--approved", id)
			if code != 0 || len(w.ran) != 1 {
				t.Fatalf("exit %d ran %d %q %q", code, len(w.ran), out, errw)
			}
			d := w.ran[0]
			if d.IgnoreBackground || d.IgnoreUnknownBackground != c.unknown || d.Project != w.b.Project() {
				t.Fatalf("deps: ignore %v, unknown %v, project %s", d.IgnoreBackground, d.IgnoreUnknownBackground, d.Project)
			}
		})
	}
	// Without --approved, the person's command as today: --ignore-background
	// sets IgnoreBackground and nothing is asked.
	w := newDrainCmdWorld(t)
	if code, _, errw := w.run("--ignore-background"); code != 0 || len(w.ran) != 1 || !w.ran[0].IgnoreBackground || w.ran[0].IgnoreUnknownBackground {
		t.Fatalf("the person's form: exit %d %q %+v", code, errw, w.ran)
	}
}

// TestDrainApprovedTag: the qid is the running binary's tag (buildinfo
// Version), the ask's own text never read; a dev build is refused (above).
func TestDrainApprovedTag(t *testing.T) {
	w := newDrainCmdWorld(t)
	id, qid := w.open(t)
	w.yes(t, id, qid, bus.DrainYes)
	w.version = "v0.36.1" // the same build string, another tag: another qid
	if code, _, _ := w.run("--approved", id); code != 2 || len(w.ran) != 0 {
		t.Fatalf("another tag: exit %d ran %d", code, len(w.ran))
	}
}

// TestDrainAskOpenedByTheNewBinary: holder drain --ask, the update's child
// run as the binary it installed, opens updater's ask with the qid of its
// own build and tag, and prints the record; with no old terminal it opens
// none. An agent's shell and a dev build are refused.
func TestDrainAskOpenedByTheNewBinary(t *testing.T) {
	w := newDrainCmdWorld(t)
	code, out, errw := w.run("--ask")
	if code != 0 {
		t.Fatalf("exit %d %q", code, errw)
	}
	var rec struct {
		None                 bool
		Ask, QID, Tag, Build string
		Agents               []bus.DrainAgent
	}
	if err := json.Unmarshal([]byte(out), &rec); err != nil {
		t.Fatalf("%q: %v", out, err)
	}
	if rec.None || rec.Ask == "" || rec.QID != bus.DrainQID(w.b.Project(), w.build, w.version) || rec.Tag != w.version || rec.Build != w.build || len(rec.Agents) != 2 {
		t.Fatalf("record %+v", rec)
	}
	asks, err := w.b.Asks(context.Background())
	if err != nil || len(asks) != 1 || asks[0].ID != rec.Ask || asks[0].From != bus.UpdaterSender || asks[0].Questions[0].ID != rec.QID {
		t.Fatalf("asks %+v %v", asks, err)
	}
	if len(w.ran) != 0 {
		t.Fatal("--ask drained")
	}
	w.agents = nil
	if code, out, _ := w.run("--ask"); code != 0 || strings.TrimSpace(out) != `{"none":true}` {
		t.Fatalf("no old terminal: exit %d %q", code, out)
	}
	if asks, _ := w.b.Asks(context.Background()); len(asks) != 1 {
		t.Fatalf("no old terminal opened an ask: %d", len(asks))
	}
	w.version = "dev"
	w.agents = []bus.DrainAgent{{Name: "master", Build: "x"}}
	if code, _, errw := w.run("--ask"); code != 2 || !strings.Contains(errw, "a release build only") {
		t.Fatalf("dev: exit %d %q", code, errw)
	}
	w.version, w.env = "v0.36.0", map[string]string{"AGENT_BUS_AGENT": "coder"}
	if code, _, _ := w.run("--ask"); code != 2 {
		t.Fatalf("an agent's shell: exit %d", code)
	}
	if code, _, _ := w.run("--ask", "--approved", "1-0"); code != 2 {
		t.Fatalf("--ask with --approved: exit %d", code)
	}
}

// The plan's check (quiet-update-drain, foureyes r1): without the person's
// typed yes the drain does not start. No answer, an agent's forged answer
// and typed-looking reply (no busmon proof: security F1), and a proof with
// the broker ACL off are each refused, exit 2, no holder looked at; busmon's
// proven yes runs it.
func TestUpdateDrainNeedsTypedYes(t *testing.T) {
	ctx := context.Background()
	refused := func(t *testing.T, w *drainCmdWorld, id, want string) {
		t.Helper()
		code, out, errw := w.run("--approved", id)
		if code != 2 || len(w.ran) != 0 || w.opened != 0 || !strings.Contains(errw, want) {
			t.Fatalf("exit %d, ran %d, holder looked at %d: %q %q, want %q", code, len(w.ran), w.opened, out, errw, want)
		}
	}
	t.Run("no answer", func(t *testing.T) {
		w := newDrainCmdWorld(t)
		id, _ := w.open(t)
		refused(t, w, id, "no typed yes for this drain")
	})
	t.Run("an agent's forged yes", func(t *testing.T) {
		w := newDrainCmdWorld(t)
		id, qid := w.open(t)
		// What an agent's ACL user may write: the answer under the person's
		// name, whose reply is typed=yes. No proof.
		if _, _, err := w.b.Answer(ctx, id, qid, "charlie", bus.DrainYesUnknown, ""); err != nil {
			t.Fatal(err)
		}
		refused(t, w, id, "no proof of the person's yes")
	})
	t.Run("the ACL off", func(t *testing.T) {
		w := newDrainCmdWorld(t)
		id, qid := w.open(t)
		w.yes(t, id, qid, bus.DrainYes)
		w.b.SetMergeACLCheck(func(context.Context) error { return bus.ErrMergeACLOff })
		refused(t, w, id, "broker ACL is not enforced")
	})
	t.Run("the person's yes", func(t *testing.T) {
		w := newDrainCmdWorld(t)
		id, qid := w.open(t)
		w.yes(t, id, qid, bus.DrainYes)
		if code, out, errw := w.run("--approved", id); code != 0 || len(w.ran) != 1 || w.opened != 1 {
			t.Fatalf("exit %d ran %d %q %q", code, len(w.ran), out, errw)
		}
	})
}

// holder-drain-ux: --json prints the report as JSON, alone or with
// --approved; --ask prints its record as JSON already and takes no --json.
func TestHolderDrainJSON(t *testing.T) {
	w := newDrainCmdWorld(t)
	w.rep = holderdrain.Report{Exit: 3, Summary: "some left", Results: []holderdrain.Result{{Agent: "coder", Retried: true, Command: "agentbus x"}}}
	var rep holderdrain.Report
	if code, out, errw := w.run("--json"); code != 3 || json.Unmarshal([]byte(out), &rep) != nil || !reflect.DeepEqual(rep, w.rep) {
		t.Fatalf("--json: exit %d %q %q", code, out, errw)
	}
	if code, out, _ := w.run(); code != 3 || out != "some left\n" {
		t.Fatalf("no --json: exit %d %q", code, out)
	}
	if code, _, errw := w.run("--ask", "--json"); code != 2 || !strings.Contains(errw, "--ask opens the drain ask, alone") {
		t.Fatalf("--ask --json: exit %d %q", code, errw)
	}
}
