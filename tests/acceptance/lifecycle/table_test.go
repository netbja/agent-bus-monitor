package lifecycle

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

const l1 = "lcL1"

// SEC-T05 and §2.1: up claims a name that has no key, draws the copy and writes
// the mark; again, it keeps all three. A project whose name begins with another's
// shares nothing with it.
func TestL1UpClaimsAFreshName(t *testing.T) {
	w := NewWorld(t, l1)
	m := w.Machine("m")
	m.Project(demo + "-2")
	s := m.At(w.A)
	id := s.Live("words of the first")
	_, copy := w.A.Life(demo)
	m.Marked(demo, w.A)
	other := s.For(demo + "-2").Live("words of the second")
	if other == id {
		t.Fatalf("two projects have the id %s", id)
	}
	w.Must(s.Up())
	if i, c := w.A.Life(demo); i != id || c != copy {
		t.Errorf("a second up changed the life: %s %s, was %s %s", i, c, id, copy)
	}
	m.Marked(demo, w.A)
	if mark := m.Mark(demo); strings.Contains(mark, w.A.password()) {
		t.Errorf("the mark holds the broker's password: %s", mark)
	}
	if holds(m.state(demo), "words of the second") || holds(m.state(demo+"-2"), "words of the first") {
		t.Error("a project's words are in the other's folder")
	}
}

// SEC-T11: two machines create one name at the same time: one id, one copy, and
// both serve it.
func TestL1TwoCreationsAreOneLife(t *testing.T) {
	w := NewWorld(t, l1)
	ms := []*Machine{w.Machine("m1"), w.Machine("m2")}
	rs := make([]Result, len(ms))
	var wg sync.WaitGroup
	for i, m := range ms {
		wg.Go(func() { rs[i] = m.At(w.A).Up() })
	}
	wg.Wait()
	for i, m := range ms {
		w.Must(rs[i])
		m.Marked(demo, w.A)
	}
}

// A new project may not take a folder that Agent Bus keeps beside the projects'.
func TestL1AKeptFolderIsNoName(t *testing.T) {
	w := NewWorld(t, l1)
	m := w.Machine("m")
	for _, p := range []string{"logs", "updates", "codex-rules", "reviewer-auth"} {
		m.Project(p)
		before := w.See(p)
		w.Refused(m.At(w.A).For(p).Up(), p)
		w.Unchanged(before, p, "up "+p)
	}
}

// starts are the person's commands that would serve the name (§2.3's rows).
func starts(s Shell) map[string][]string {
	return map[string][]string{
		"up":     s.upArgv(),
		"resume": s.agentbus("--project", s.p, "resume"),
		"pop":    s.agentbus("--project", s.p, "pop", "master"),
		"reload": s.agentbus("--project", s.p, "reload", "master"),
		"swap":   s.agentbus("--project", s.p, "swap", "helper", "--back"),
		"init":   s.agentbus("--project", s.p, "init"),
	}
}

// A machine that has not started the project starts none of its agents, before
// up; the one that serves it does, also once the life has moved to a new copy.
func TestL1AnAgentStartsWhereTheProjectIsServed(t *testing.T) {
	w := NewWorld(t, l1)
	m, m2 := w.Machine("m"), w.Machine("m2")
	s := m.At(w.A)
	s.Live("words")
	for _, verb := range []string{"pop", "reload"} {
		files := m2.Files()
		w.Refused(m2.At(w.A).Run(verb, "helper"), "agentbus up "+demo)
		w.same(verb+" where the project was never started", files, m2.Files())
	}
	w.Must(s.Run("pop", "helper"))
	// It exits 1 all the same: this client never read the bus, so its registration is kept.
	w.Until(waitLong, "the agent is there, and its terminal closed", func() bool {
		return strings.Contains(s.Run("retire", "helper", "--now").Out, "retire helper: closed (")
	})
	if err := w.A.R.Set(context.Background(), demo+":project-copy", strings.Repeat("1", 32), 0).Err(); err != nil {
		t.Fatal(err)
	}
	w.Must(s.Run("pop", "helper"))
	// Until the new process is the recorded one.
	w.Until(waitLong, "the agent is reloaded", func() bool {
		r := s.Run("reload", "helper", "--as", person, "--fresh")
		if r.Code != 0 {
			t.Log(r)
		}
		return r.Code == 0
	})
}

// SEC-T04: the machine serves demo of broker A. The demo of broker B, whether it
// is alive there or not yet made, is another's: every command refuses it, says
// which life is here, and changes nothing on either side.
func TestL1AnotherBrokersProjectIsRefused(t *testing.T) {
	for _, alive := range []bool{false, true} {
		t.Run(map[bool]string{false: "no key there", true: "alive there"}[alive], func(t *testing.T) {
			w := NewWorld(t, l1)
			m := w.Machine("m")
			id := m.At(w.A).Live("words of A")
			w.Must(m.At(w.A).Down())
			if alive {
				m2 := w.Machine("m2")
				m2.At(w.B).Live("words of B")
				w.Must(m2.At(w.B).Down())
			}
			before := w.See(demo)
			for name, argv := range starts(m.At(w.B)) {
				r := m.At(w.B).exec(asPerson, "", argv...)
				w.Refused(r, id[:8])
				w.Unchanged(before, demo, name+" on B")
			}
			// start, which writes a template when there is none, writes none.
			template := m.path("config/agentbus/projects/demo.toml")
			was := m.read(template)
			if err := os.Remove(template); err != nil {
				t.Fatal(err)
			}
			bare := w.See(demo)
			w.Refused(m.At(w.B).exec(asPerson, "", m.At(w.B).agentbus("start", m.path("work", demo), "--name", demo, "--as", person, "--yes")...), id[:8])
			w.Unchanged(bare, demo, "start on B")
			m.write("config/agentbus/projects/demo.toml", was, 0o600)
			if !alive {
				w.Must(m.At(w.B).Delete()) // nothing to delete
				w.Unchanged(before, demo, "a delete on B, where the name has no key")
			}
			// Back on A, all is as it was.
			w.Must(m.At(w.A).Up())
			m.Marked(demo, w.A)
			if w.A.ID(demo) != id {
				t.Errorf("A's life is %s, was %s", w.A.ID(demo), id)
			}
		})
	}
}

// SEC-T08: a unit left with the settings of a life that is not the broker's
// stops for good, writes nothing there, and says what to do. The missions
// service alone does too, and so does a service of a machine that has no mark.
func TestL1AServiceOfAnotherLifeStops(t *testing.T) {
	for _, kind := range []string{"dispatch", "missions"} {
		for _, marked := range []bool{true, false} {
			t.Run(kind+map[bool]string{true: ", marked", false: ", no mark"}[marked], func(t *testing.T) {
				w := NewWorld(t, l1)
				m, m2 := w.Machine("m"), w.Machine("m2")
				m.At(w.A).Live("words of the first")
				w.Must(m.At(w.A).Down())
				// The name is deleted and made again from the other machine.
				w.Must(m2.At(w.A).Up())
				w.Must(m2.At(w.A).Down())
				w.Must(m2.At(w.A).Delete())
				m2.At(w.A).Live("words of the next")
				w.Must(m2.At(w.A).Down())
				if !marked {
					m.Unmark(demo)
				}
				before := w.See(demo)
				m.Login(demo, kind).Stopped("agentbus up " + demo)
				w.Unchanged(before, demo, kind+" started at login")
				if holds(m.state(demo), "words of the next") {
					t.Error("the old unit has words of the next life")
				}
			})
		}
	}
}

// While they run, the services stop when the broker shows another id.
func TestL1ARunningServiceStopsWhenTheLifeChanges(t *testing.T) {
	w := NewWorld(t, l1)
	m := w.Machine("m")
	m.At(w.A).Live("words of the first")
	w.Must(m.At(w.A).Down())
	for _, kind := range []string{"dispatch", "missions"} {
		id := w.A.ID(demo)
		s := m.Login(demo, kind)
		w.Until(waitLong, kind+" serves", func() bool { return s.serving(w.A) })
		if err := w.A.R.Set(context.Background(), demo+":project-id", strings.Repeat("0", len(id)), 0).Err(); err != nil {
			t.Fatal(err)
		}
		s.Stopped()
		if err := w.A.R.Set(context.Background(), demo+":project-id", id, 0).Err(); err != nil {
			t.Fatal(err)
		}
	}
}

// A project older than the id: its dispatcher claims, and marks. With an archive
// of another life in history/, the machine is another's.
func TestL1AProjectWithNoID(t *testing.T) {
	w := NewWorld(t, l1)
	m := w.Machine("m")
	m.At(w.A).Live("words")
	w.Must(m.At(w.A).Down())
	old := w.A.ID(demo)
	forget := func() {
		if err := w.A.R.Del(context.Background(), demo+":project-id", demo+":project-copy").Err(); err != nil {
			t.Fatal(err)
		}
		m.Unmark(demo)
	}
	forget()
	before := w.See(demo)
	m.Login(demo, "dispatch").Stopped("agentbus up " + demo)
	w.Unchanged(before, demo, "a dispatcher beside an unknown archive")
	if err := os.RemoveAll(m.state(demo, "history", old)); err != nil {
		t.Fatal(err)
	}
	m.Login(demo, "dispatch").Marks(w.A)
	m.Marked(demo, w.A)
}

// The same on two machines at once: one dispatcher claims. The other stands by,
// or, when it looked after that claim, stops until up is run there (§9). One
// life, whoever was first.
func TestL1AProjectWithNoIDOnTwoMachines(t *testing.T) {
	w := NewWorld(t, l1)
	m, m2 := w.Machine("m"), w.Machine("m2")
	for _, x := range []*Machine{m, m2} {
		w.Must(x.At(w.A).Up())
		w.Must(x.At(w.A).Down())
		x.Unmark(demo)
		if err := os.RemoveAll(x.state(demo, "history")); err != nil {
			t.Fatal(err)
		}
	}
	w.Must(m.At(w.A).Run("cmd", "master", "words")) // keys, as an older project has
	if err := w.A.R.Del(context.Background(), demo+":project-id", demo+":project-copy").Err(); err != nil {
		t.Fatal(err)
	}
	ss := []*Service{m.Login(demo, "dispatch"), m2.Login(demo, "dispatch")}
	w.Until(waitLong, "a machine is marked", func() bool { return w.A.Copy(demo) != "" && m.Mark(demo)+m2.Mark(demo) != "" })
	id, _ := w.A.Life(demo)
	for _, s := range ss {
		s.Stop()
	}
	for _, x := range []*Machine{m, m2} {
		w.Must(x.At(w.A).Up())
		x.Marked(demo, w.A)
	}
	if w.A.ID(demo) != id {
		t.Errorf("the life is %s, was %s", w.A.ID(demo), id)
	}
}

// The machine is free, but files of the name are here whose life nobody knows:
// up sets them apart and the new life does not read them. The reviewers'
// passwords stay: they are this name's, not a life's.
func TestL1UpSetsUnknownFilesApart(t *testing.T) {
	w := NewWorld(t, l1)
	m := w.Machine("m")
	m.write("state/agentbus/demo/run.json", `{"note":"RUN-OF-NOBODY"}`, 0o600)
	m.write("state/agentbus/demo/chg/integration/work.txt", "WORK-OF-NOBODY", 0o600)
	m.write("state/agentbus/logs/demo-dispatch.log", "LOG-OF-NOBODY\n", 0o600)
	m.write("state/agentbus/logs/demo-2-dispatch.log", "LOG-OF-ANOTHER\n", 0o600)
	m.write("codex/rules/agentbus-demo.rules", "# RULES-OF-NOBODY\n", 0o600)
	m.write("codex/rules/agentbus-demo-2.rules", "# RULES-OF-ANOTHER\n", 0o600)
	m.write("cache/agentbus/onboarding-demo.key", strings.Repeat("k", 32), 0o600)
	auth := m.path("state/agentbus/reviewer-auth/demo/foureyes")
	m.write("state/agentbus/reviewer-auth/demo/foureyes", "secret", 0o600)
	w.Must(m.At(w.A).Up())
	m.Marked(demo, w.A)
	for _, text := range []string{"RUN-OF-NOBODY", "WORK-OF-NOBODY", "LOG-OF-NOBODY"} {
		at := m.Where(text)
		if len(at) != 1 || !strings.HasPrefix(at[0], "state/agentbus/demo/past/unknown-") {
			t.Errorf("%s is in %q: want past/unknown-<time>/ alone", text, at)
		}
	}
	for _, gone := range []string{"codex/rules/agentbus-demo.rules", "cache/agentbus/onboarding-demo.key"} {
		if _, err := os.Lstat(m.path(gone)); !os.IsNotExist(err) {
			t.Errorf("%s stays (%v)", gone, err)
		}
	}
	for text, want := range map[string]string{"LOG-OF-ANOTHER": "state/agentbus/logs/demo-2-dispatch.log", "RULES-OF-ANOTHER": "codex/rules/agentbus-demo-2.rules"} {
		if at := m.Where(text); len(at) != 1 || at[0] != want {
			t.Errorf("%s is in %q, want %s", text, at, want)
		}
	}
	if m.read(auth) != "secret" {
		t.Errorf("%s is gone", auth)
	}
}

// §2.1: an id with no copy is what a stop between the two writes leaves, and what
// a project of before this step has. Whoever comes next draws one, and a mark of
// an earlier copy then reads "moved": the earlier one stays in the mark.
func TestL1AnIDWithNoCopyGetsOne(t *testing.T) {
	for _, by := range []string{"up", "dispatch"} {
		t.Run(by, func(t *testing.T) {
			w := NewWorld(t, l1)
			m := w.Machine("m")
			id := m.At(w.A).Live("words")
			_, first := w.A.Life(demo)
			w.Must(m.At(w.A).Down())
			if err := w.A.R.Del(context.Background(), demo+":project-copy").Err(); err != nil {
				t.Fatal(err)
			}
			if by == "up" {
				w.Must(m.At(w.A).Up())
			} else {
				m.Login(demo, "dispatch").Serves(w.A)
			}
			if i, c := w.A.Life(demo); i != id || c == first {
				t.Errorf("the life is %s in the copy %s, want %s in a new one (was %s)", i, c, id, first)
			}
			m.Marked(demo, w.A)
			if !strings.Contains(m.Mark(demo), first) {
				t.Errorf("the mark does not keep the earlier copy %s: %s", first, m.Mark(demo))
			}
		})
	}
}

// A broker that cannot be read is an error, never "no id": a command changes
// nothing, a dispatcher comes back when the broker does, and meanwhile does not
// read as a build that keeps no mark.
func TestL1ABrokerThatIsLate(t *testing.T) {
	w := NewWorld(t, l1)
	m := w.Machine("m")
	id := m.At(w.A).Live("words")
	w.Must(m.At(w.A).Down())
	files := m.Files()
	w.A.Cut()
	w.Refused(m.At(w.A).Up())
	w.same("up with no broker", files, m.Files())
	marks := m.state(demo, "marks-dispatch")
	if err := os.Remove(marks); err != nil {
		t.Fatalf("a dispatcher of this build left no %s: %v", filepath.Base(marks), err)
	}
	s := m.Login(demo, "dispatch")
	w.Until(waitLong, "the service has written marks-dispatch with no broker", func() bool {
		return strings.Contains(m.read(marks), s.pid())
	})
	s.Stop()
	w.A.Back()
	m.Login(demo, "dispatch").Serves(w.A)
	if w.A.ID(demo) != id {
		t.Errorf("the life is %s, was %s", w.A.ID(demo), id)
	}
	m.Marked(demo, w.A)
}

// §2.3 "Take it": refused while a service or a terminal of that name runs here,
// with down named; nothing is set apart.
func TestL1UpIsRefusedWhileAServiceRuns(t *testing.T) {
	w := NewWorld(t, l1)
	m, m2 := w.Machine("m"), w.Machine("m2")
	m.At(w.A).Live("words")
	m2.At(w.B).Live("words of B")
	w.Must(m2.At(w.B).Down())
	// m has no mark and no archive, and its dispatcher still runs: free, not served.
	m.Unmark(demo)
	if err := os.RemoveAll(m.state(demo, "history")); err != nil {
		t.Fatal(err)
	}
	m.write("state/agentbus/demo/chg/integration/work.txt", "WORK-OF-NOBODY", 0o600)
	if len(m.services(demo, "dispatch")) == 0 {
		t.Fatal("setup: no service runs")
	}
	r := m.At(w.B).Up()
	w.Refused(r, "agentbus down "+demo)
	if at := m.Where("WORK-OF-NOBODY"); len(at) != 1 || strings.Contains(at[0], "/past/") {
		t.Errorf("the files were set apart under a running service: %q", at)
	}
}

// §2.3: a service whose broker cannot be read fails, so that its manager starts it
// again, or waits for it; it never ends well.
func TestL1ALateBrokerIsAFailure(t *testing.T) {
	w := NewWorld(t, l1)
	m := w.Machine("m")
	m.At(w.A).Live("words")
	w.Must(m.At(w.A).Down())
	w.A.Cut()
	s := m.Login(demo, "dispatch")
	select {
	case <-s.done:
		if c := s.cmd.ProcessState.ExitCode(); c == 0 {
			t.Errorf("ended with 0: no manager starts it again")
		}
	case <-time.After(20 * time.Second):
		s.Stop()
	}
	w.A.Back()
}
