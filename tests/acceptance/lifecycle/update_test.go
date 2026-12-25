package lifecycle

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

// olderCommit is the last build of dev before L1: it keeps no mark.
const olderCommit = "b33f77add9fed7fe094c4f1e716d0f8c52a825b9"

var older struct {
	once sync.Once
	dir  string
	err  error
}

// olderBuild is the folder of the two binaries of olderCommit.
func olderBuild(t *testing.T) string {
	t.Helper()
	older.once.Do(func() {
		older.dir = filepath.Join(built.dir, "older")
		src := filepath.Join(built.dir, "older-src")
		older.err = func() error {
			if err := os.MkdirAll(src, 0o700); err != nil {
				return err
			}
			tar, err := exec.Command("git", "-C", repoRoot(t), "archive", olderCommit).Output()
			if err != nil {
				return fmt.Errorf("git archive %s (this checkout needs that commit): %v", olderCommit, err)
			}
			x := exec.Command("tar", "-x", "-C", src)
			x.Stdin = bytes.NewReader(tar)
			if out, err := x.CombinedOutput(); err != nil {
				return fmt.Errorf("tar: %v\n%s", err, out)
			}
			c := exec.Command("go", "build", "-buildvcs=false", "-o", older.dir+string(filepath.Separator), "./cmd/agentbus", "./cmd/busmon")
			c.Dir = src
			if out, err := c.CombinedOutput(); err != nil {
				return fmt.Errorf("go build of %s: %v\n%s", olderCommit, err, out)
			}
			return nil
		}()
	})
	if older.err != nil {
		t.Fatal(older.err)
	}
	return older.dir
}

// install puts the binaries of dir in the machine's checkout, as an update does:
// a program that runs keeps its own.
func (m *Machine) install(dir string) {
	m.w.t.Helper()
	for _, n := range []string{"agentbus", "busmon"} {
		dst := m.path("checkout", n)
		m.sh("cp", filepath.Join(dir, n), dst+".new")
		if err := os.Rename(dst+".new", dst); err != nil {
			m.w.t.Fatal(err)
		}
	}
}

func (m *Machine) Older(t *testing.T) { t.Helper(); m.install(olderBuild(t)) }
func (m *Machine) Newer()             { m.w.t.Helper(); m.install(built.dir) }

// services are the processes of m that run p's service kind, the supervisor's
// child alone.
func (m *Machine) services(p, kind string) (pids []string) {
	for _, pid := range m.w.procs() {
		d := fmt.Sprintf("/proc/%d/", pid)
		env, _ := os.ReadFile(d + "environ")
		cmd, _ := os.ReadFile(d + "cmdline")
		if bytes.Contains(env, []byte("XDG_RUNTIME_DIR="+m.path("run")+"\x00")) &&
			bytes.Contains(cmd, []byte("\x00--project\x00"+p+"\x00service\x00run\x00"+kind+"\x00")) {
			pids = append(pids, fmt.Sprint(pid))
		}
	}
	return pids
}

// Updated is what `agentbus update` does once it has the new binaries here: each
// service that runs is restarted by them, and must then run, by its own mark of
// this build, or the update rolls back.
func (m *Machine) Updated(b *Broker, kinds ...string) {
	m.w.t.Helper()
	m.Newer()
	for _, k := range kinds {
		m.w.Must(m.At(b).Run("service", "restart", k))
	}
	for _, k := range kinds {
		m.Runs(k)
	}
}

// Runs fails the test unless the service runs here and goes on, and is of a
// build that keeps a mark.
func (m *Machine) Runs(kind string) {
	m.w.t.Helper()
	marks := m.state(demo, "marks-"+kind)
	ours := func() string {
		for _, pid := range m.services(demo, kind) {
			if strings.Contains(m.read(marks), pid) {
				return pid
			}
		}
		return ""
	}
	var pid string
	m.w.Until(waitLong, m.name+": "+kind+" runs and "+filepath.Base(marks)+" has its pid", func() bool { pid = ours(); return pid != "" })
	time.Sleep(2 * time.Second) // one that is to stop does it at its start
	if now := ours(); now != pid {
		m.w.t.Errorf("%s: %s ended after its start (%s, now %q): %s", m.name, kind, pid, now, tail(m.read(m.state(demo, kind+".log")), 8))
	}
}

// oldLive is a life that the older build started and serves, words in its archive.
func (m *Machine) oldLive(t *testing.T, b *Broker, words string) (id string) {
	t.Helper()
	s := m.At(b)
	m.w.Must(s.exec(asPerson, "", s.agentbus("up", demo, m.path("work", demo), "--yes")...))
	m.w.Until(waitLong, "the older dispatcher has claimed", func() bool { return b.ID(demo) != "" })
	s.Say(words)
	return b.ID(demo)
}

var both = []string{"dispatch", "missions"}

// The update that brings the mark, with an id on the broker and without: it ends,
// both services run, the machine is marked, and the words are still there.
func TestL1TheUpdateBringsTheMark(t *testing.T) {
	for _, noID := range []bool{false, true} {
		t.Run(map[bool]string{false: "an id", true: "no id"}[noID], func(t *testing.T) {
			w := NewWorld(t, l1)
			m := w.Machine("m")
			m.Older(t)
			id := m.oldLive(t, w.A, "OLD-WORDS")
			if noID {
				if err := w.A.R.Del(context.Background(), demo+":project-id").Err(); err != nil {
					t.Fatal(err)
				}
			}
			m.Updated(w.A, both...)
			w.Until(waitLong, "the machine is marked", func() bool {
				i, c := w.A.ID(demo), w.A.Copy(demo)
				return i != "" && c != "" && strings.Contains(m.Mark(demo), i) && strings.Contains(m.Mark(demo), c)
			})
			if !noID && w.A.ID(demo) != id {
				t.Errorf("the life is %s, was %s", w.A.ID(demo), id)
			}
			if !holds(m.state(demo), "OLD-WORDS") {
				t.Error("the words are gone")
			}
			// The dispatcher installs this build's holder at the same moment as
			// up does, and one of the two may find its program still written.
			w.Until(waitLong, "up goes on", func() bool { return m.At(w.A).Up().Code == 0 })
			m.Marked(demo, w.A)
		})
	}
}

// A machine that was off at the update: its services start at login with the new
// build and no mark. It served the life, by its archive, so each goes on, the
// missions service alone too, and marks.
func TestL1AMachineAsleepAtTheUpdate(t *testing.T) {
	for _, kind := range both {
		t.Run(kind, func(t *testing.T) {
			w := NewWorld(t, l1)
			m := w.Machine("m")
			m.Older(t)
			id := m.oldLive(t, w.A, "OLD-WORDS")
			w.Must(m.At(w.A).Down())
			m.Newer()
			m.Login(demo, kind).Serves(w.A)
			m.Marked(demo, w.A)
			if w.A.ID(demo) != id {
				t.Errorf("the life is %s, was %s", w.A.ID(demo), id)
			}
		})
	}
}

// foureyes's K1: two machines serve one project; the one that stands by is
// updated while the other's record is the one on the broker. Both ways round.
func TestL1TheUpdateOfOneThatStandsBy(t *testing.T) {
	for _, noID := range []bool{false, true} {
		t.Run(map[bool]string{false: "an id", true: "no id"}[noID], func(t *testing.T) {
			w := NewWorld(t, l1)
			m, m2 := w.Machine("m"), w.Machine("m2")
			m.Older(t)
			m2.Older(t)
			m.oldLive(t, w.A, "OLD-WORDS")
			w.Must(m2.At(w.A).exec(asPerson, "", m2.At(w.A).agentbus("up", demo, m2.path("work", demo), "--yes")...))
			w.Until(waitLong, "m2's services run", func() bool { return len(m2.services(demo, "dispatch")) > 0 && len(m2.services(demo, "missions")) > 0 })
			if noID {
				if err := w.A.R.Del(context.Background(), demo+":project-id").Err(); err != nil {
					t.Fatal(err)
				}
			}
			m2.Updated(w.A, both...)
			if m2.Mark(demo) == "" {
				t.Error("m2 has no mark after its update")
			}
			m.Updated(w.A, both...)
			w.Until(waitLong, "the life has an id again", func() bool { return w.A.ID(demo) != "" })
			m2.Runs("dispatch")
			if noID { // one that stands by may keep a mark that waits: the broker's copy makes it ours
				for _, x := range []*Machine{m, m2} {
					if c := w.A.Copy(demo); c == "" || !strings.Contains(x.Mark(demo), c) {
						t.Errorf("%s: the mark is %q, the broker's copy %q", x.name, x.Mark(demo), c)
					}
					w.Must(x.At(w.A).Up())
				}
			}
			m2.Marked(demo, w.A)
			m.Marked(demo, w.A)
		})
	}
}

// foureyes's J1: updated, rolled back, the project deleted and made again by the
// older build, then updated again. It ends, the new life runs, and the first
// one's archive is still there, its copy among the mark's earlier ones.
func TestL1TheUpdateAfterARollback(t *testing.T) {
	for _, name := range []string{"alone", "standing by", "alone, no id", "alone, no id, the dispatcher first"} {
		t.Run(name, func(t *testing.T) {
			twoMachines, noID := name == "standing by", strings.Contains(name, "no id")
			w := NewWorld(t, l1)
			m := w.Machine("m")
			s := m.At(w.A)
			first := s.Live("WORDS-ONE")
			_, copy1 := w.A.Life(demo)
			w.Must(s.Down())
			m.Older(t)
			w.Must(s.Delete())
			if twoMachines { // the other one makes it again, and is the one that serves
				m2 := w.Machine("m2")
				m2.Older(t)
				m2.oldLive(t, w.A, "WORDS-TWO")
				w.Must(s.exec(asPerson, "", s.agentbus("up", demo, m.path("work", demo), "--yes")...))
				w.Until(waitLong, "m stands by", func() bool { return len(m.services(demo, "dispatch")) > 0 && len(m.services(demo, "missions")) > 0 })
			} else {
				m.oldLive(t, w.A, "WORDS-TWO")
			}
			if w.A.ID(demo) == first {
				t.Fatal("setup: the older build kept the id")
			}
			if noID {
				if err := w.A.R.Del(context.Background(), demo+":project-id").Err(); err != nil {
					t.Fatal(err)
				}
			}
			if strings.HasSuffix(name, "first") { // it claims, and fills the mark while it runs
				m.Updated(w.A, "dispatch")
				w.Until(waitLong, "the dispatcher has filled the mark", func() bool {
					return w.A.ID(demo) != "" && strings.Contains(m.Mark(demo), w.A.ID(demo))
				})
			}
			m.Updated(w.A, both...)
			w.Until(waitLong, "the mark is the new life's", func() bool {
				return w.A.ID(demo) != "" && strings.Contains(m.Mark(demo), w.A.ID(demo))
			})
			m.Marked(demo, w.A)
			if !strings.Contains(m.Mark(demo), copy1) {
				t.Errorf("the first life's copy %s is not among the mark's: %s", copy1, m.Mark(demo))
			}
			if !holds(m.state(demo), "WORDS-ONE") {
				t.Error("the first life's words are gone")
			}
		})
	}
}

// A service of this build that finds another's life still stops after a service
// restart: that restart marks only over a build that keeps no mark.
func TestL1ARestartDoesNotTakeAnotherLife(t *testing.T) {
	w := NewWorld(t, l1)
	m, m2 := w.Machine("m"), w.Machine("m2")
	m.At(w.A).Live("WORDS-ONE")
	mark := m.Mark(demo)
	if err := w.A.R.FlushDB(context.Background()).Err(); err != nil { // the name is made again elsewhere
		t.Fatal(err)
	}
	w.Until(waitLong, "m's dispatcher ends", func() bool { return len(m.services(demo, "dispatch")) == 0 })
	m2.At(w.A).Live("WORDS-TWO")
	m.At(w.A).Run("service", "restart", "dispatch")
	time.Sleep(2 * time.Second)
	w.Until(waitLong, "m's dispatcher ends again", func() bool { return len(m.services(demo, "dispatch")) == 0 })
	if now := m.Mark(demo); now != mark {
		t.Errorf("the mark is %s, was %s", now, mark)
	}
	if holds(m.state(demo), "WORDS-TWO") {
		t.Error("m has words of the next life")
	}
	w.says(m.At(w.A).Run("health").Out, "agentbus up "+demo)
}

// The same when the restart comes before the service has seen the change: it
// runs still, and marks-<kind> says that its build keeps marks.
func TestL1ARestartOfARunningServiceDoesNotTakeAnotherLife(t *testing.T) {
	for _, kind := range []string{"dispatch", "missions"} {
		t.Run(kind, func(t *testing.T) {
			w := NewWorld(t, l1)
			m := w.Machine("m")
			s := m.At(w.A)
			s.Live("WORDS-ONE")
			w.Must(s.exec(asPerson, "", s.agentbus("up", demo, m.path("work", demo), "--yes")...)) // with the missions
			m.Runs(kind)
			mark := m.Mark(demo)
			// Held still, so that the restart is the first to see the change.
			held := m.services(demo, kind)
			signal := func(sig syscall.Signal) {
				for _, p := range held {
					if pid, err := strconv.Atoi(p); err == nil {
						_ = syscall.Kill(pid, sig)
					}
				}
			}
			signal(syscall.SIGSTOP)
			defer signal(syscall.SIGCONT)
			if err := w.A.R.MSet(context.Background(), demo+":project-id", strings.Repeat("e", 32),
				demo+":project-copy", strings.Repeat("f", 32)).Err(); err != nil {
				t.Fatal(err)
			}
			wake := time.AfterFunc(3*time.Second, func() { signal(syscall.SIGCONT) })
			defer wake.Stop()
			s.Run("service", "restart", kind)
			w.Until(waitLong, kind+" ends", func() bool { return len(m.services(demo, kind)) == 0 })
			if now := m.Mark(demo); now != mark {
				t.Errorf("the mark is %s, was %s", now, mark)
			}
		})
	}
}

// waiting is a machine whose mark waits (§2.3): the older build's services, no
// id on the broker, updated, and asleep before the dispatcher claimed. With
// noCopy its copy could not be written either.
func (w *World) waiting(m *Machine, noCopy bool) {
	w.t.Helper()
	m.Older(w.t)
	m.oldLive(w.t, w.A, "OLD-WORDS")
	m.At(w.A).Belongings()
	// Stopped first: its history pass, each minute, claims an id for a name that
	// has none, and the mark would have that one.
	w.Must(m.At(w.A).Run("service", "stop", "dispatch"))
	w.Until(waitLong, "the older dispatcher ends", func() bool { return len(m.services(demo, "dispatch")) == 0 })
	if err := w.A.R.Del(context.Background(), demo+":project-id").Err(); err != nil {
		w.t.Fatal(err)
	}
	m.Newer()
	if noCopy { // read, and not written, until every service has stopped
		w.A.Refuse("project-copy")
	}
	// The missions service writes no id: the mark waits.
	r := m.At(w.A).Run("service", "restart", "missions")
	if !noCopy {
		w.Must(r)
	}
	w.Must(m.At(w.A).Down())
	w.Until(waitLong, "no service holds a lease", func() bool { return w.A.Get(demo, "dispatch")+w.A.Get(demo, "conductor") == "" })
	w.A.Refuse("")
	if id := w.A.ID(demo); id != "" {
		w.t.Fatalf("setup: the id %s was claimed", id)
	}
	if mark := m.Mark(demo); mark == "" || strings.Contains(mark, `"id"`) {
		w.t.Fatalf("setup: the mark %q does not wait after: %s", mark, r)
	}
	if noCopy != (w.A.Copy(demo) == "") {
		w.t.Fatalf("setup: the copy is %q", w.A.Copy(demo))
	}
}

// security's W2: a mark that waits is of its own unit's broker alone. Beside it a
// project of the name on B, with an id or without: a delete or an up there
// changes nothing of the one here, which then starts on A.
func TestL1AWaitingMarkIsOfItsOwnBroker(t *testing.T) {
	for _, noCopy := range []bool{false, true} {
		for _, noID := range []bool{false, true} {
			t.Run(fmt.Sprintf("copy unwritten %v, no id on B %v", noCopy, noID), func(t *testing.T) {
				w := NewWorld(t, l1)
				m, m2 := w.Machine("m"), w.Machine("m2")
				m.settings(deleteAll)
				w.waiting(m, noCopy)
				m2.At(w.B).Live("words of B")
				w.Must(m2.At(w.B).Down())
				if noID {
					if err := w.B.R.Del(context.Background(), demo+":project-id", demo+":project-copy").Err(); err != nil {
						t.Fatal(err)
					}
				}
				files := m.Files()
				w.Refused(m.At(w.B).Up())
				w.same("up on B", files, m.Files())
				w.Must(m.At(w.B).Delete())
				w.same("a delete on B", files, m.Files())
				m.Login(demo, "dispatch").Marks(w.A)
				m.Marked(demo, w.A)
			})
		}
	}
}

// security's S1: the mark waits with no copy; another machine deletes the project
// and makes the name again on the same broker; this one's unit starts and fills
// its mark. The first life is an unknown earlier copy in it, so a delete here
// erases none of its work. An older build makes the name again with an id and no
// copy: this service then draws the copy itself, and knows no more for that.
func TestL1AFilledMarkKeepsAnUnknownEarlierCopy(t *testing.T) {
	for _, byOlder := range []bool{false, true} {
		t.Run(map[bool]string{false: "made again by this build", true: "made again by an older build"}[byOlder], func(t *testing.T) {
			w := NewWorld(t, l1)
			m, m2 := w.Machine("m"), w.Machine("m2")
			m.settings(deleteAll)
			w.waiting(m, true)
			template := m.path("config/agentbus/projects/demo.toml")
			var next string
			if byOlder {
				m2.Older(t)
				w.Must(m2.At(w.A).Delete())
				next = m2.oldLive(t, w.A, "WORDS-TWO")
			} else {
				w.Must(m2.At(w.A).Up())
				w.Must(m2.At(w.A).Down())
				w.Must(m2.At(w.A).Delete())
				next = m2.At(w.A).Live("WORDS-TWO")
			}
			w.Must(m2.At(w.A).Down())
			if byOlder && w.A.Copy(demo) != "" {
				t.Fatal("setup: the older build drew a copy")
			}
			m.Login(demo, "dispatch").Serves(w.A)
			m.Marked(demo, w.A)
			w.Must(m.At(w.A).Delete())
			past := m.pastDir(demo, next)
			m.Only("UNCOMMITTED-WORK", past)
			if _, err := os.Stat(template); err != nil {
				t.Errorf("the template went, though the first life may still need it: %v", err)
			}
			w.says(m.read(filepath.Join(past, "life.json")), "unknown")
		})
	}
}

// The holder reads no broker: it starts and keeps its terminals with none.
func TestL1TheHolderNeedsNoBroker(t *testing.T) {
	w := NewWorld(t, l1)
	m := w.Machine("m")
	m.At(w.A).Live("words")
	w.Must(m.At(w.A).Down())
	w.A.Cut()
	w.Must(m.At(w.A).Run("service", "start", "holder"))
	w.says(w.Must(m.At(w.A).Run("service", "list")).Out, `demo\s+holder\s+active`)
}
