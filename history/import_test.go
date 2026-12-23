package history

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// project-lifecycle §2.5: what is copied from the archive a backup of before
// ids holds, against the streams that backup restored.

// leftover is a root another project of the name left on this host.
func leftover(t *testing.T) (root string, before map[string]string) {
	t.Helper()
	root = filepath.Join(t.TempDir(), "history")
	other := newSource()
	other.add("cmd", ms(4*time.Minute), map[string]string{"command": "another project's words"})
	oldBuild(t, root, other, ms(5*time.Minute))
	return root, tree(t, root, testID)
}

func TestImportCopiesTheBackupsArchiveAlone(t *testing.T) {
	root, before := leftover(t)
	from := filepath.Join(t.TempDir(), "unpacked")
	src := oneLife(t, from)
	backed := tree(t, from, "")
	got, err := Import(context.Background(), root, from, testID, liveOf(src))
	if err != nil || got.Left != 0 || got.Copied != 14 {
		t.Fatalf("import %+v %v", got, err)
	}
	sameTree(t, "the leftover", tree(t, root, testID), before)
	sameTree(t, "the backup's archive", tree(t, from, ""), backed)
	dir := filepath.Join(root, testID)
	for _, f := range []string{"2026-11-01.jsonl", "2026-11-02.jsonl", gapsFile} {
		if b, _ := os.ReadFile(filepath.Join(dir, f)); string(b) != backed[f] {
			t.Errorf("%s copied as\n%s\nnot\n%s", f, b, backed[f])
		}
	}
	if n := (Archive{root: root, dir: dir}).Note(); n != "" {
		t.Errorf("a note on what is not in %s: %q", root, n)
	}
	gaps := count(lines(t, dir), GapStream)
	if n := pass(t, &Writer{ID: testID, Dir: dir}, src, ms(32*time.Hour)); n != 0 || count(lines(t, dir), GapStream) != gaps {
		t.Errorf("a pass on the copy archived %d again, %d gap lines (were %d)", n, count(lines(t, dir), GapStream), gaps)
	}
}

// A backup reads the broker, then the files: what was archived in between is
// in no stream it restores. It is left out, and refuses nothing: the history
// is one project's. So is a stream made in between.
func TestImportLeavesOutWhatWasArchivedAfterTheKeysWereRead(t *testing.T) {
	root, _ := leftover(t)
	from := filepath.Join(t.TempDir(), "unpacked")
	src := oneLife(t, from)
	src.trim("status", 0) // it had given ids, and holds none
	then := *liveOf(src)
	live, _ := then.Live(context.Background())
	after := map[string][]Entry{}
	for s, es := range src.streams {
		after[s] = slices.Clone(es)
	}
	src.add("cmd", ms(40*time.Hour), map[string]string{"command": "after the keys were read"})
	src.add("status", ms(40*time.Hour), map[string]string{"state": "after"})
	src.add("swaps", ms(40*time.Hour), map[string]string{"role": "after"})
	src.trim("cmd", 1) // the older build then notes a gap up to the entry since
	oldBuild(t, from, src, ms(41*time.Hour))
	restored := newSource()
	restored.streams, restored.removed = after, src.removed
	for s, l := range live {
		restored.last[s] = l.Last
	}
	got, err := Import(context.Background(), root, from, testID, liveOf(restored))
	if err != nil || got.Copied != 14 || got.Left != 3 {
		t.Fatalf("import %+v %v", got, err)
	}
	for _, e := range lines(t, filepath.Join(root, testID)) {
		if strings.Contains(fmt.Sprint(e.F), "after") || e.F["to"] == fmt.Sprintf("%d-0", ms(40*time.Hour)) {
			t.Errorf("copied %+v", e)
		}
	}
	// The same archive under the project's name: the dispatcher's copy knows no
	// such moment, and refuses it.
	if es := lines(t, create(t, from, liveOf(restored))); len(es) != 0 {
		t.Errorf("Create copied %d lines", len(es))
	}
}

func TestImportCopiesTheLastLifeAlone(t *testing.T) {
	root, _ := leftover(t)
	from := filepath.Join(t.TempDir(), "unpacked")
	first := newSource()
	first.add("cmd", ms(0), map[string]string{"command": "the first life's words"})
	oldBuild(t, from, first, ms(time.Minute))
	second := newSource()
	second.add("cmd", ms(2*time.Hour), map[string]string{"command": "the second life's words"})
	oldBuild(t, from, second, ms(3*time.Hour))
	got, err := Import(context.Background(), root, from, testID, liveOf(second))
	if err != nil || got != (Imported{Copied: 1, Left: 1}) {
		t.Fatalf("import %+v %v", got, err)
	}
	if n := (Archive{root: root, dir: filepath.Join(root, testID)}).Note(); n != "" {
		t.Errorf("the entry in the backup is said to be in %s: %q", root, n)
	}
	for f, body := range tree(t, filepath.Join(root, testID), "") {
		if strings.Contains(body, "first life") || strings.Contains(body, fmt.Sprint(ms(0))) || strings.Contains(body, "another project") {
			t.Errorf("%s: %s", f, body)
		}
	}
}

// The checks of §2.3 refuse it whole, as they do the dispatcher's copy.
func TestImportRefusesAnotherBrokersLine(t *testing.T) {
	root, _ := leftover(t)
	from := filepath.Join(t.TempDir(), "unpacked")
	src := newSource()
	src.add("cmd", ms(0), map[string]string{"command": "its own words"})
	id := src.add("cmd", ms(time.Minute), map[string]string{"command": "its own words"})
	oldBuild(t, from, src, ms(time.Hour))
	src.streams["cmd"][1].F = map[string]string{"command": "what the broker holds"}
	got, err := Import(context.Background(), root, from, testID, liveOf(src))
	if err != nil || got != (Imported{Left: 2}) {
		t.Fatalf("import %+v %v (%s)", got, err, id)
	}
	if es := lines(t, filepath.Join(root, testID)); len(es) != 0 {
		t.Fatalf("copied %+v", es)
	}
}

// An archive already there is not touched, and an error leaves nothing.
func TestAFailedImportWritesNothing(t *testing.T) {
	boom := errors.New("boom")
	for name, arrange := range map[string]func(root string, b *fakeBroker){
		"the project has an archive": func(root string, b *fakeBroker) {
			os.Mkdir(filepath.Join(root, testID), 0o700)
			os.WriteFile(filepath.Join(root, testID, "2026-11-01.jsonl"), []byte("{}\n"), 0o600)
		},
		"the broker does not answer":   func(_ string, b *fakeBroker) { b.liveErr = boom },
		"the lease is lost at the end": func(_ string, b *fakeBroker) { b.still = boom },
	} {
		t.Run(name, func(t *testing.T) {
			root, _ := leftover(t)
			from := filepath.Join(t.TempDir(), "unpacked")
			b := liveOf(oneLife(t, from))
			arrange(root, b)
			before := tree(t, root, "")
			if got, err := Import(context.Background(), root, from, testID, b); err == nil || got != (Imported{}) {
				t.Fatalf("import %+v %v", got, err)
			}
			sameTree(t, "the root", tree(t, root, ""), before)
		})
	}
	if _, err := Import(context.Background(), t.TempDir(), t.TempDir(), "../x", liveOf(newSource())); err == nil {
		t.Fatal("a malformed id was accepted")
	}
}

// Of one broker, an entry added before the last of any stream was in its own
// stream when the keys were read: a line of an id its stream had not given
// then is another broker's, also where a count alone would let it pass.
func TestImportRefusesAnIDItsStreamNeverGave(t *testing.T) {
	root, _ := leftover(t)
	from := filepath.Join(t.TempDir(), "unpacked")
	src := newSource()
	src.add("cmd", ms(0), map[string]string{"command": "its own words"})
	src.add("notify", ms(10*time.Minute), map[string]string{"text": "trimmed, never archived"})
	src.add("status", ms(time.Hour), map[string]string{"state": "idle"})
	src.trim("notify", 0)
	other := newSource()
	other.add("notify", ms(30*time.Minute), map[string]string{"text": "another broker's"})
	oldBuild(t, from, other, ms(31*time.Minute))
	oldBuild(t, from, src, ms(2*time.Hour))
	got, err := Import(context.Background(), root, from, testID, liveOf(src))
	if err != nil || got != (Imported{Left: 3}) {
		t.Fatalf("import %+v %v", got, err)
	}
}

// Two streams number one millisecond apart: an entry added since, of the
// millisecond the streams ended in, refuses nothing.
func TestImportLeavesOutAnEntryOfTheLastMillisecond(t *testing.T) {
	root, _ := leftover(t)
	from := filepath.Join(t.TempDir(), "unpacked")
	src := newSource()
	src.add("cmd", ms(0), map[string]string{"command": "one"})
	src.streams["status"] = []Entry{{Stream: "status", ID: fmt.Sprintf("%d-5", ms(time.Hour)), F: map[string]string{"state": "idle"}}}
	src.last["status"] = src.streams["status"][0].ID
	then := newSource()
	then.streams, then.last = map[string][]Entry{"cmd": slices.Clone(src.streams["cmd"]), "status": src.streams["status"]}, map[string]string{"cmd": src.last["cmd"], "status": src.last["status"]}
	src.add("cmd", ms(time.Hour), map[string]string{"command": "since"})
	oldBuild(t, from, src, ms(2*time.Hour))
	got, err := Import(context.Background(), root, from, testID, liveOf(then))
	if err != nil || got != (Imported{Copied: 2, Left: 1}) {
		t.Fatalf("import %+v %v", got, err)
	}
}
