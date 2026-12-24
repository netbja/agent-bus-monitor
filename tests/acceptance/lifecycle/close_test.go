package lifecycle

import (
	"bytes"
	"context"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/netbja/agent-bus-monitor/rolecfg"
)

const change = "chg" // a mission's

// Belongings gives the life of s's project what §5 says a machine keeps for it,
// each with a text of its own: a mission's worktree with work that is committed
// nowhere, run files, logs, the caches, Codex's rules.
func (s Shell) Belongings() {
	m, p := s.m, s.p
	m.w.t.Helper()
	m.git(p, "branch", "mission/"+change)
	m.git(p, "worktree", "add", "-q", m.state(p, change, "integration"), "mission/"+change)
	st := "state/agentbus/" + p + "/"
	m.write(st+change+"/integration/README.md", "UNCOMMITTED-WORK\n", 0o600)
	m.write(st+change+"/logs/t1.log", "TEST-LOG\n", 0o600)
	m.write(st+"offers.json", `{"note":"RUN-FILE"}`, 0o600)
	m.write("state/agentbus/logs/"+p+"-dispatch.log", "SERVICE-LOG\n", 0o600)
	m.write("state/agentbus/logs/"+p+"-2-dispatch.log", "LOG-OF-ANOTHER\n", 0o600)
	m.write("cache/agentbus/onboarding-"+p+".key", "ONBOARDING-KEY-0123456789-abcdef", 0o600)
	m.write("codex/rules/agentbus-"+p+".rules", "# OLD-RULES\n", 0o600)
	m.write("codex/rules/agentbus-"+p+"-2.rules", "# RULES-OF-ANOTHER\n", 0o600)
}

// pastDir is the folder of the life id in past/, the test's failure if none.
func (m *Machine) pastDir(p, id string) string {
	m.w.t.Helper()
	d := m.state(p, "past", id)
	if fi, err := os.Stat(d); err != nil || !fi.IsDir() {
		m.w.t.Fatalf("%s: no %s (%v)", m.name, d, err)
	} else if fi.Mode().Perm() != 0o700 {
		m.w.t.Errorf("%s is %04o, want 0700", d, fi.Mode().Perm())
	}
	return d
}

// Only fails the test unless text is in one file of m, below dir.
func (m *Machine) Only(text, dir string) {
	m.w.t.Helper()
	rel, _ := filepath.Rel(m.root, dir)
	at := m.Where(text)
	if len(at) == 0 {
		m.w.t.Errorf("%s: %s is nowhere", m.name, text)
	}
	for _, f := range at {
		if !strings.HasPrefix(f, rel+"/") {
			m.w.t.Errorf("%s: %s is in %s, want it below %s alone", m.name, text, f, rel)
		}
	}
}

// trapGit makes any git that runs in p's repository say so, by the programs its
// config names; ran tells.
func (m *Machine) trapGit(p string) (ran func() bool) {
	m.w.t.Helper()
	said := m.path("git-ran-a-program")
	m.write("bin/trap", "#!/bin/sh\ntouch "+said+"\ncat\n", 0o700)
	m.git(p, "config", "core.fsmonitor", m.path("bin/trap"))
	m.git(p, "config", "filter.trap.clean", m.path("bin/trap"))
	m.git(p, "config", "filter.trap.smudge", m.path("bin/trap"))
	m.write("work/"+p+"/.git/info/attributes", "* filter=trap\n", 0o600)
	_ = os.Remove(said)
	return func() bool { _, err := os.Stat(said); return err == nil }
}

// SEC-T01: a project deleted and made again under its name starts empty. All of
// the old life is in past/<id>/, its worktree with the uncommitted work
// included; nothing that git may run was run; what belongs to another project
// stays where it is.
func TestL1TheNextLifeStartsEmpty(t *testing.T) {
	w := NewWorld(t, l1)
	m := w.Machine("m")
	s := m.At(w.A)
	id := s.Live("OLD-WORDS")
	s.Belongings()
	w.Must(s.Down())
	ran := m.trapGit(demo)
	w.Must(s.Delete())
	if ran() {
		t.Error("the delete ran a program that the repository's config names")
	}
	past := m.pastDir(demo, id)
	for _, text := range []string{"OLD-WORDS", "UNCOMMITTED-WORK", "TEST-LOG", "RUN-FILE", "SERVICE-LOG"} {
		m.Only(text, past)
	}
	for _, text := range []string{"OLD-RULES", "ONBOARDING-KEY"} {
		if at := m.Where(text); len(at) != 0 {
			t.Errorf("%s is still in %q", text, at)
		}
	}
	for _, text := range []string{"LOG-OF-ANOTHER", "RULES-OF-ANOTHER"} {
		if at := m.Where(text); len(at) != 1 || strings.Contains(at[0], "/past/") {
			t.Errorf("%s is in %q: it belongs to demo-2", text, at)
		}
	}
	if m.Mark(demo) != "" {
		t.Errorf("the mark stays: %s", m.Mark(demo))
	}
	if _, err := os.Stat(filepath.Join(past, "life.json")); err != nil {
		t.Error(err)
	}

	next := s.Live("NEW-WORDS")
	if next == id {
		t.Fatalf("the next life has the id of the one before, %s", id)
	}
	m.Marked(demo, w.A)
	m.Only("OLD-WORDS", past)
	if h := w.Must(s.Run("history", "--json")); strings.Contains(h.Out, "OLD-WORDS") || !strings.Contains(h.Out, "NEW-WORDS") {
		t.Errorf("the next life's history: %s", h.Out)
	}
	// A mission on a change of the same name finds its folder free, and git too.
	for _, k := range []string{"core.fsmonitor", "filter.trap.clean", "filter.trap.smudge"} {
		m.git(demo, "config", "--unset", k)
	}
	m.git(demo, "worktree", "add", "-q", m.state(demo, change, "integration"), "mission/"+change)

	list := w.Must(s.Run("past"))
	w.says(list.Out, id[:8])
	if strings.Contains(list.Out, "OLD-WORDS") {
		t.Error("past prints a message")
	}
}

// The same name twice: the second life deleted does not touch the first's past.
func TestL1TwoPastLives(t *testing.T) {
	w := NewWorld(t, l1)
	m := w.Machine("m")
	s := m.At(w.A)
	ids := []string{s.Live("WORDS-ONE"), ""}
	w.Must(s.Down())
	w.Must(s.Delete())
	ids[1] = s.Live("WORDS-TWO")
	w.Must(s.Down())
	w.Must(s.Delete())
	m.Only("WORDS-ONE", m.pastDir(demo, ids[0]))
	m.Only("WORDS-TWO", m.pastDir(demo, ids[1]))
}

// A delete whose keys stay, since a lease came back between its check and its
// script, puts the services' settings back, and closes nothing (§6.3).
func TestL1ARefusedDeleteKeepsTheSettings(t *testing.T) {
	w := NewWorld(t, l1)
	m := w.Machine("m")
	s := m.At(w.A)
	id := s.Live("words")
	w.Must(s.Down())
	env := m.path("config/agentbus/services/demo.env")
	was := m.read(env)
	if was == "" {
		t.Fatalf("setup: no %s", env)
	}
	var came atomic.Bool
	w.A.Before(func(sent []byte) {
		if came.Load() || !bytes.Contains(bytes.ToLower(sent), []byte("\r\neval")) {
			return
		}
		if _, err := os.Stat(env); os.IsNotExist(err) && came.CompareAndSwap(false, true) {
			_ = w.A.R.Set(context.Background(), demo+":dispatch", "someone-else", 0).Err()
		}
	})
	r := s.Delete()
	w.A.Before(nil)
	if !came.Load() {
		t.Fatalf("setup: no script was sent after the settings were removed: %s", r)
	}
	w.Refused(r, "nothing deleted")
	if m.read(env) != was {
		t.Errorf("%s is %q, was %q", env, m.read(env), was)
	}
	if fi, err := os.Stat(env); err == nil && fi.Mode().Perm() != 0o600 {
		t.Errorf("%s is %04o", env, fi.Mode().Perm())
	}
	if w.A.ID(demo) != id {
		t.Errorf("the life is %q, was %s", w.A.ID(demo), id)
	}
	m.Marked(demo, w.A)
	if left, _ := filepath.Glob(m.state(demo, "past", "*", "life.json")); len(left) != 0 {
		t.Errorf("%q says that a close began", left)
	}
	if err := w.A.R.Del(context.Background(), demo+":dispatch").Err(); err != nil {
		t.Fatal(err)
	}
	w.Must(s.Up())
}

// past close ends here a life that was deleted elsewhere, once the person typed
// the name; then up takes the name.
func TestL1PastClose(t *testing.T) {
	w := NewWorld(t, l1)
	m, m2 := w.Machine("m"), w.Machine("m2")
	s := m.At(w.A)
	id := s.Live("OLD-WORDS")
	s.Belongings()

	refused := func(what string, r Result, want ...string) {
		t.Helper()
		w.Refused(r, want...)
		if m.Mark(demo) == "" || len(m.Where("OLD-WORDS")) == 0 {
			t.Fatalf("%s: it closed: %s", what, r)
		}
		if at := m.Where("UNCOMMITTED-WORK"); len(at) != 1 || strings.Contains(at[0], "/past/") {
			t.Fatalf("%s: the worktree is in %q", what, at)
		}
	}
	refused("the broker's life, served here", s.Type(demo+"\n", "past", "close", id))
	w.Must(s.Down())
	refused("the broker's life", s.Type(demo+"\n", "past", "close", id), "delete")

	w.Must(m2.At(w.A).Up())
	w.Must(m2.At(w.A).Down())
	del := w.Must(m2.At(w.A).Delete())
	w.says(del.Out, "past close "+id[:8])
	refused("another name typed", s.Type("demo-2\n", "past", "close", id))
	refused("nothing typed", s.Type("", "past", "close", id))
	refused("a life that is not here", s.Type(demo+"\n", "past", "close", strings.Repeat("0", len(id))))
	list := w.Must(s.Run("past"))
	w.says(list.Out, id[:8], "unknown")

	w.Must(s.Type(demo+"\n", "past", "close", id[:8]))
	past := m.pastDir(demo, id)
	for _, text := range []string{"OLD-WORDS", "UNCOMMITTED-WORK", "RUN-FILE"} {
		m.Only(text, past)
	}
	if next := s.Live("NEW-WORDS"); next == id {
		t.Errorf("the next life has the id %s", id)
	}
}

// §2.2: a life that another broker may still have. The question names the mark's
// broker, which this command did not ask, and the one of each earlier copy, no
// password in it; the person decides.
func TestL1PastCloseNamesTheOtherBrokers(t *testing.T) {
	w := NewWorld(t, l1)
	c := w.broker("c")
	m := w.Machine("m")
	id := m.At(w.A).Live("OLD-WORDS")
	archive := m.At(w.A).Backup()
	w.Must(m.At(w.A).Down())
	w.Must(m.At(w.B).Restore(archive))
	r := m.At(c).Type("\n", "past", "close", id)
	w.Refused(r, `a\.sock`, `b\.sock`)
	for _, b := range []*Broker{w.A, w.B} {
		if strings.Contains(r.String(), b.password()) {
			t.Errorf("the question holds %s's password", b.Name)
		}
	}
	m.Marked(demo, w.B)
	w.Must(m.At(c).Type(demo+"\n", "past", "close", id))
	m.Only("OLD-WORDS", m.pastDir(demo, id))
	if next := m.At(c).Live("NEW-WORDS"); next == id {
		t.Errorf("the next life has the id %s", id)
	}
	if w.A.ID(demo) != id || w.B.ID(demo) != id {
		t.Error("past close changed a broker")
	}
}

// past close is the person's: from an agent it is refused before any read, in
// each way to write it, and the denies of every role name it.
func TestL1PastCloseIsThePersons(t *testing.T) {
	w := NewWorld(t, l1)
	m := w.Machine("m")
	s := m.At(w.A)
	id := s.Live("words")
	w.Must(s.Down())
	before := w.See(demo)
	w.A.Cut()
	for _, argv := range [][]string{
		s.agentbus("--project", demo, "past", "close", id),
		s.agentbus("--project="+demo, "past", "close", id),
		s.agentbus("-p", demo, "past", "close", id),
		s.agentbus("past", "close", id, "--project", demo),
	} {
		w.Refused(s.exec("AGENT_BUS_AGENT=zoe", demo+"\n", argv...), "person", "zoe")
	}
	w.A.Back()
	w.Unchanged(before, demo, "past close by an agent")

	man, err := rolecfg.Load(filepath.Join(repoRoot(t), "roles.toml"))
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range []string{
		"agentbus past close 0123abcd",
		"agentbus --project demo past close 0123abcd",
		"agentbus --project=demo past close 0123abcd",
		"agentbus -p demo past close 0123abcd",
		"agentbus past close 0123abcd --project demo",
	} {
		if !slices.ContainsFunc(man.SharedToolRules.Deny, func(rule string) bool {
			glob, ok := strings.CutPrefix(strings.TrimSuffix(rule, ")"), "Bash(")
			hit, _ := path.Match(glob, line) // no line has a slash
			return ok && hit
		}) {
			t.Errorf("no shared deny of roles.toml covers %q", line)
		}
	}
}

// §2.3's row "delete", free and not served: the keys alone.
func TestL1ADeleteFromAFreeMachineTakesTheKeysAlone(t *testing.T) {
	w := NewWorld(t, l1)
	m, m2 := w.Machine("m"), w.Machine("m2")
	m.At(w.A).Live("words")
	w.Must(m.At(w.A).Down())
	m2.settings(deleteAll)
	m2.write("state/agentbus/demo/chg/integration/work.txt", "WORK-OF-NOBODY", 0o600)
	files := m2.Files()
	w.Must(m2.At(w.A).Delete())
	if left := w.A.Keys(demo); len(left) != 0 {
		t.Errorf("%d keys left", len(left))
	}
	w.same("a delete from a free machine that never served it", files, m2.Files())
}

// The same row, free and served: taken first, then as "ours".
func TestL1ADeleteFromAFreeMachineThatServed(t *testing.T) {
	w := NewWorld(t, l1)
	m := w.Machine("m")
	s := m.At(w.A)
	id := s.Live("OLD-WORDS")
	s.Belongings()
	w.Must(s.Down())
	m.Unmark(demo)
	w.Must(s.Delete())
	m.Only("OLD-WORDS", m.pastDir(demo, id))
	m.Only("UNCOMMITTED-WORK", m.pastDir(demo, id))
	w.Must(s.Up())
}
