package lifecycle

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// settings adds lines to the machine's config.toml.
func (m *Machine) settings(more string) {
	f := "config/agentbus/config.toml"
	m.write(f, m.read(m.path(f))+more, 0o600)
}

const deleteAll = "\n[projects]\ndelete_files = true\ndelete_backups = true\n"

// restore --files-only brings files and no life: no copy, no mark, no key.
func TestL1ARestoreOfFilesAloneBringsNoLife(t *testing.T) {
	w := NewWorld(t, l1)
	m, m2 := w.Machine("m"), w.Machine("m2")
	s := m.At(w.A)
	s.Live("OLD-WORDS")
	archive := s.Backup()
	w.Must(s.Down())
	mark, keys := m.Mark(demo), w.A.Keys(demo)
	for _, x := range []*Machine{m, m2} {
		w.Must(x.At(w.A).Restore(archive, "--files-only", "--force", "--yes"))
		w.same(x.name+": restore --files-only", keys, w.A.Keys(demo))
	}
	if now := m.Mark(demo); now != mark {
		t.Errorf("the mark is %s, was %s", now, mark)
	}
	if now := m2.Mark(demo); now != "" {
		t.Errorf("a machine that never served the project has the mark %s", now)
	}
}

// SEC-T04, one life on two brokers: X, restored on B from this machine, is moved
// there. A delete on A takes A's keys and nothing here; then A's copy is no
// longer one of the mark's.
func TestL1ARestoreElsewhereMovesTheLife(t *testing.T) {
	w := NewWorld(t, l1)
	m := w.Machine("m")
	a, b := m.At(w.A), m.At(w.B)
	id := a.Live("OLD-WORDS")
	_, copyA := w.A.Life(demo)
	a.Belongings()
	archive := a.Backup()
	w.Must(a.Down())
	w.Must(b.Restore(archive))
	idB, copyB := w.B.Life(demo)
	if idB != id || copyB == copyA {
		t.Fatalf("restored as %s, copy %s: want the id %s in a copy other than %s", idB, copyB, id, copyA)
	}
	m.Marked(demo, w.B)
	if !strings.Contains(m.Mark(demo), copyA) {
		t.Errorf("the mark does not keep A's copy: %s", m.Mark(demo))
	}
	w.Must(b.Up())
	w.Must(b.Down())

	files, keysB := m.Files(), w.B.Keys(demo)
	del := w.Must(a.Delete())
	if left := w.A.Keys(demo); len(left) != 0 {
		t.Errorf("A keeps %d keys", len(left))
	}
	w.says(del.Out, "stay")
	w.same("a delete on A: B", keysB, w.B.Keys(demo))
	now := m.Files()
	for _, f := range []map[string]string{files, now} { // the mark changes, a backup is one more
		delete(f, "state/agentbus/demo/life")
	}
	w.same("a delete on A: here", files, now)
	m.Marked(demo, w.B)
	if strings.Contains(m.Mark(demo), copyA) {
		t.Errorf("the mark still names the copy that was deleted: %s", m.Mark(demo))
	}
	w.Must(b.Up())
}

// One life on A, then B, then C: the mark keeps both earlier copies, and a delete
// on one ends that one alone.
func TestL1TheMarkKeepsEveryEarlierCopy(t *testing.T) {
	w := NewWorld(t, l1)
	c := w.broker("c")
	m := w.Machine("m")
	m.At(w.A).Live("words")
	archive := m.At(w.A).Backup()
	w.Must(m.At(w.A).Down())
	w.Must(m.At(w.B).Restore(archive))
	w.Must(m.At(c).Restore(archive))
	_, ca := w.A.Life(demo)
	_, cb := w.B.Life(demo)
	m.Marked(demo, c)
	for _, x := range []string{ca, cb} {
		if !strings.Contains(m.Mark(demo), x) {
			t.Errorf("the mark lost the copy %s: %s", x, m.Mark(demo))
		}
	}
	w.Must(m.At(w.A).Delete())
	if mark := m.Mark(demo); strings.Contains(mark, ca) || !strings.Contains(mark, cb) {
		t.Errorf("after a delete on A the mark is %s: want %s gone and %s kept", mark, ca, cb)
	}
	m.Marked(demo, c)
}

// §2.4, V1 and W1: while the mark holds an earlier copy, a delete erases nothing
// that cannot be made again, whatever the two settings say, and names the other
// broker.
func TestL1ADeleteBesideAnEarlierCopyErasesNothing(t *testing.T) {
	w := NewWorld(t, l1)
	m := w.Machine("m")
	m.settings(deleteAll)
	a, b := m.At(w.A), m.At(w.B)
	id := a.Live("OLD-WORDS")
	a.Belongings()
	repo := m.path("work", demo)
	m.write("config/agentbus/projects/demo.toml", m.read(m.path("config/agentbus/projects/demo.toml"))+"# THE-TEMPLATE\n", 0o600)
	m.settings("\n[project.demo.quota]\nwarn = 71\n")
	m.git(demo, "worktree", "add", "-q", "-b", "side", filepath.Join(repo, ".worktrees", "side"))
	m.write("work/demo/.worktrees/side/README.md", "WORK-OF-THE-CHECKOUT\n", 0o600)
	archive := a.Backup()
	w.Must(a.Down())
	w.Must(b.Restore(archive))
	w.Must(b.Up())
	w.Must(b.Down())
	settings := m.read(m.path("config/agentbus/services/demo.env"))

	del := w.Must(b.Delete())
	w.says(del.String(), `a\.sock`)
	if strings.Contains(del.String(), w.A.password()) {
		t.Error("the delete prints A's password")
	}
	for f, want := range map[string]string{
		"config/agentbus/projects/demo.toml":    "THE-TEMPLATE",
		"config/agentbus/config.toml":           "warn = 71",
		"work/demo/.worktrees/side/README.md":   "WORK-OF-THE-CHECKOUT",
		"checkout/roles/master.md":              "You are master",
		strings.TrimPrefix(archive, m.root+"/"): "",
	} {
		if got, err := os.ReadFile(m.path(f)); err != nil || !strings.Contains(string(got), want) {
			t.Errorf("%s: %q (%v), want it as it was", f, got, err)
		}
	}
	past := m.pastDir(demo, id)
	for _, text := range []string{"OLD-WORDS", "UNCOMMITTED-WORK", "RUN-FILE", "ONBOARDING-KEY"} {
		m.Only(text, past)
	}
	found := false
	_ = filepath.WalkDir(past, func(p string, e os.DirEntry, err error) error {
		if err == nil && e.Type().IsRegular() && m.read(p) == settings {
			fi, _ := e.Info()
			if found = true; fi.Mode().Perm() != 0o600 {
				t.Errorf("%s is %04o: it holds a password", p, fi.Mode().Perm())
			}
		}
		return nil
	})
	if !found {
		t.Errorf("services/demo.env is not below %s", past)
	}
	if left := w.B.Keys(demo); len(left) != 0 {
		t.Errorf("B keeps %d keys", len(left))
	}
	if w.A.ID(demo) != id {
		t.Errorf("A's life is %q", w.A.ID(demo))
	}
	// Without an earlier copy no password stays behind.
	w2 := w.Machine("m2")
	x := w2.At(w.B)
	other := x.Live("words of another")
	w.Must(x.Down())
	w.Must(x.Delete())
	if holds(w2.pastDir(demo, other), w.B.password()) {
		t.Error("with no earlier copy, past/ keeps the broker's password")
	}
}

// §2.3 and §2.4, K2 and foureyes's T1: X alive on A, with no earlier copy in its
// mark, and an older backup of it restored on B with --force. That restore makes
// the earlier copy: the template, the manifest and the prompts that it replaces
// can still be read.
func TestL1AForcedRestoreKeepsWhatItReplaces(t *testing.T) {
	w := NewWorld(t, l1)
	m := w.Machine("m")
	a, b := m.At(w.A), m.At(w.B)
	id := a.Live("words")
	archive := a.Backup()
	template := m.path("config/agentbus/projects/demo.toml")
	m.write("config/agentbus/projects/demo.toml", m.read(template)+"# TEMPLATE-OF-NOW\n", 0o600)
	m.write("checkout/roles.toml", manifest+"# MANIFEST-OF-NOW\n", 0o600)
	m.write("checkout/roles/master.md", "PROMPT-OF-NOW\n", 0o600)
	m.settings("# SETTINGS-OF-NOW\n")
	w.Must(a.Down())
	r := w.Must(b.Restore(archive, "--force", "--yes"))
	past := m.pastDir(demo, id)
	for f, text := range map[string]string{
		"config/agentbus/projects/demo.toml": "TEMPLATE-OF-NOW", "checkout/roles.toml": "MANIFEST-OF-NOW",
		"checkout/roles/master.md": "PROMPT-OF-NOW", "config/agentbus/config.toml": "SETTINGS-OF-NOW",
	} {
		if !strings.Contains(m.read(m.path(f)), text) && !holds(past, text) {
			t.Errorf("%s was replaced and %s is nowhere: %s", f, text, r)
		}
	}
}

// A restore with --force over another life ends that one here, as a delete does;
// what it writes is then taken. The archive of each stays its own.
func TestL1ARestoreReplacesAnotherLife(t *testing.T) {
	w := NewWorld(t, l1)
	m := w.Machine("m")
	s := m.At(w.A)
	first := s.Live("WORDS-ONE")
	archive := s.Backup()
	w.Must(s.Down())
	w.Must(s.Delete())
	second := s.Live("WORDS-TWO")
	s.Belongings()
	w.Must(s.Down())
	before := w.See(demo)
	w.Refused(s.Restore(archive))
	w.Unchanged(before, demo, "a restore with no --force")
	w.Must(s.Restore(archive, "--force", "--yes"))
	if w.A.ID(demo) != first {
		t.Fatalf("restored as %s, want %s", w.A.ID(demo), first)
	}
	m.Marked(demo, w.A)
	past := m.pastDir(demo, second)
	m.Only("WORDS-TWO", past)
	m.Only("UNCOMMITTED-WORK", past)
	if !holds(m.state(demo, "history", first), "WORDS-ONE") {
		t.Error("the restored life has not its words")
	}
	w.Must(s.Up())
}

// H3: the broker lost its data while agents still wrote. The restore replaces
// those keys and ends nothing: the run files stay, and the archive keeps what
// came after the backup.
func TestL1ARestoreAfterADataLoss(t *testing.T) {
	w := NewWorld(t, l1)
	m := w.Machine("m")
	s := m.At(w.A)
	id := s.Live("WORDS-BEFORE")
	_, lost := w.A.Life(demo)
	s.Belongings()
	archive := s.Backup()
	s.Say("WORDS-AFTER")
	w.Must(s.Down())
	w.A.Lose()
	w.Must(s.Run("cmd", "master", "still writing"))
	w.Must(s.Restore(archive, "--force", "--yes"))
	i, c := w.A.Life(demo)
	if i != id || c == lost {
		t.Errorf("the life is %s in the copy %s, want %s in a new one", i, c, id)
	}
	m.Marked(demo, w.A)
	if !strings.Contains(m.Mark(demo), lost) {
		t.Errorf("the mark does not keep the lost copy: %s", m.Mark(demo))
	}
	for _, text := range []string{"WORDS-BEFORE", "WORDS-AFTER"} {
		if !holds(m.state(demo, "history", id), text) {
			t.Errorf("%s is not in the archive", text)
		}
	}
	for _, text := range []string{"UNCOMMITTED-WORK", "RUN-FILE"} {
		if at := m.Where(text); len(at) != 1 || strings.Contains(at[0], "/past/") {
			t.Errorf("%s is in %q: want it where it was", text, at)
		}
	}
	w.Must(s.Up())
}

// A restore draws a copy of its own, also with --with-runtime and when the
// archive holds one: two brokers never show the same.
func TestL1ARestoreNeverBringsACopyBack(t *testing.T) {
	w := NewWorld(t, l1)
	m := w.Machine("m")
	m.At(w.A).Live("words")
	archive := m.At(w.A).Backup()
	w.Must(m.At(w.A).Down())
	w.Must(m.At(w.B).Restore(archive, "--with-runtime"))
	_, a := w.A.Life(demo)
	if _, b := w.B.Life(demo); a == b {
		t.Errorf("A and B both have the copy %s", a)
	}
}

// An older build's restore writes every key an archive holds: a backup holds no
// copy, or two brokers would show one.
func TestL1AnOlderRestoreBringsNoCopy(t *testing.T) {
	w := NewWorld(t, l1)
	m := w.Machine("m")
	id := m.At(w.A).Live("words")
	archive := m.At(w.A).Backup()
	w.Must(m.At(w.A).Down())
	m.Older(t)
	w.Must(m.At(w.B).Restore(archive, "--with-runtime"))
	if got := w.B.ID(demo); got != id {
		t.Fatalf("setup: restored as %q, want %s", got, id)
	}
	if c := w.B.Copy(demo); c != "" {
		t.Errorf("the backup brought the copy %s to B", c)
	}
}

// Killed at any moment, each act can be run again, or finished by past close when
// a delete had taken the keys, and ends as if it had run once: no word is lost, and none is in the next life. The moments are spread
// over the time that the act takes, so a step between two of them may be missed.
func TestL1AStopAtAnyMoment(t *testing.T) {
	const moments = 6
	acts := map[string]func(s Shell, archive string) []string{
		"up":      func(s Shell, _ string) []string { return s.upArgv() },
		"delete":  func(s Shell, _ string) []string { return s.deleteArgv() },
		"restore": func(s Shell, archive string) []string { return s.restoreArgv(archive, "--force", "--yes") },
	}
	for name, argv := range acts {
		for i := range moments {
			t.Run(name+" "+string(rune('1'+i)), func(t *testing.T) {
				w := NewWorld(t, l1)
				m := w.Machine("m")
				s := m.At(w.A)
				var archive, id string
				if name == "up" {
					m.write("state/agentbus/demo/offers.json", `{"note":"RUN-OF-NOBODY"}`, 0o600)
				} else {
					id = s.Live("OLD-WORDS")
					s.Belongings()
					archive = s.Backup()
					w.Must(s.Down())
				}
				ctx, cancel := context.WithTimeout(context.Background(), time.Duration(i+1)*150*time.Millisecond)
				out, err := s.command(ctx, asPerson, demo+"\n", argv(s, archive)...).CombinedOutput()
				cancel()
				t.Logf("stopped: %v\n%s", err, tail(string(out), 4))
				time.Sleep(time.Second) // a backup is named by its second
				if name != "delete" || len(w.A.Keys(demo)) > 0 {
					w.Must(s.exec(asPerson, demo+"\n", argv(s, archive)...))
				}
				if name == "delete" && m.Mark(demo) != "" { // the keys are gone, the files not yet: §2.3 names this
					w.Refused(s.Up(), "past close")
					w.Must(s.Type(demo+"\n", "past", "close", id))
				}
				switch name {
				case "up":
					m.Marked(demo, w.A)
					m.Only("RUN-OF-NOBODY", m.state(demo, "past"))
				case "delete":
					if left := w.A.Keys(demo); len(left) != 0 {
						t.Errorf("%d keys are left", len(left))
					}
					m.Only("OLD-WORDS", m.state(demo, "past"))
					m.Only("UNCOMMITTED-WORK", m.state(demo, "past"))
					if m.Mark(demo) != "" {
						t.Errorf("the mark stays: %s", m.Mark(demo))
					}
					for _, f := range glob(m.state(demo, "past", "*", "life.json")) {
						var v map[string]any
						if err := json.Unmarshal([]byte(m.read(f)), &v); err != nil {
							t.Errorf("%s: %v", f, err)
						}
					}
					if next := s.Live("NEW-WORDS"); next == id {
						t.Errorf("the next life is %s again", id)
					}
				case "restore":
					if got := w.A.ID(demo); got != id {
						t.Errorf("the life is %q, want %s", got, id)
					}
					m.Marked(demo, w.A)
					if !holds(m.state(demo, "history", id), "OLD-WORDS") {
						t.Error("the archive has lost its words")
					}
					if at := m.Where("UNCOMMITTED-WORK"); len(at) != 1 || strings.Contains(at[0], "/past/") {
						t.Errorf("the worktree is in %q", at)
					}
				}
			})
		}
	}
}

func glob(pattern string) []string { fs, _ := filepath.Glob(pattern); return fs }

// §10 L1: X on A, restored on B, then another life restored on B with --force:
// X's template, roles.toml and prompts can still be read.
func TestL1AnotherLifeForcedOverAnEarlierCopy(t *testing.T) {
	w := NewWorld(t, l1)
	m := w.Machine("m")
	a, b := m.At(w.A), m.At(w.B)
	a.Live("words of Y")
	archiveY := a.Backup()
	w.Must(a.Down())
	w.Must(a.Delete())
	idX := a.Live("words of X")
	template := m.path("config/agentbus/projects/demo.toml")
	m.write("config/agentbus/projects/demo.toml", m.read(template)+"# TEMPLATE-OF-X\n", 0o600)
	m.write("checkout/roles.toml", manifest+"# MANIFEST-OF-X\n", 0o600)
	m.write("checkout/roles/master.md", "PROMPT-OF-X\n", 0o600)
	archiveX := a.Backup()
	w.Must(a.Down())
	w.Must(b.Restore(archiveX))
	_, ca := w.A.Life(demo)
	if !strings.Contains(m.Mark(demo), ca) {
		t.Fatalf("setup: the mark has no earlier copy: %s", m.Mark(demo))
	}
	r := w.Must(b.Restore(archiveY, "--force", "--yes"))
	if w.A.ID(demo) != idX {
		t.Fatalf("setup: X is not alive on A")
	}
	for f, text := range map[string]string{
		"config/agentbus/projects/demo.toml": "TEMPLATE-OF-X", "checkout/roles.toml": "MANIFEST-OF-X", "checkout/roles/master.md": "PROMPT-OF-X",
	} {
		if !strings.Contains(m.read(m.path(f)), text) && !holds(m.state(demo, "past"), text) {
			t.Errorf("%s was replaced and %s is nowhere: %s", f, text, r)
		}
	}
}
