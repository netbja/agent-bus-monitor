package history

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func is(id string, err error) func(context.Context) (string, error) {
	return func(context.Context) (string, error) { return id, err }
}

// project-lifecycle §2.1 rules 2 and 4: an archive is reached through the id
// the broker gives, and no other way.
func TestOpenReachesOnlyTheArchiveTheBrokerNames(t *testing.T) {
	ctx := context.Background()
	root := filepath.Join(t.TempDir(), "history")
	src := newSource()
	src.add("cmd", ms(0), map[string]string{"command": "the name's words"})
	oldBuild(t, root, src, ms(time.Minute))
	own := newSource()
	own.add("cmd", ms(time.Hour), map[string]string{"command": "its own words"})
	pass(t, &Writer{ID: testID, Dir: create(t, root, liveOf(own))}, own, ms(2*time.Hour))
	read := func(a Archive) string {
		es, _, err := a.ReadDays(day0.AddDate(0, 0, -1), day0.AddDate(0, 0, 1), 0)
		if err != nil {
			t.Fatal(err)
		}
		back, _, _, err := a.ReadBack(day0.AddDate(0, 0, -1), Cursor{Day: "2026-11-02", Offset: -1}, 0)
		if err != nil || len(back) != len(es) {
			t.Fatalf("ReadBack %d entries, ReadDays %d: %v", len(back), len(es), err)
		}
		gaps, err := a.ReadGaps()
		if err != nil {
			t.Fatal(err)
		}
		var b strings.Builder
		for _, e := range append(es, gaps...) {
			b.WriteString(e.F["command"] + " " + e.F["of"] + "\n")
		}
		return b.String()
	}
	a, err := Open(ctx, root, is(testID, nil))
	if got := read(a); err != nil || !strings.Contains(got, "its own words") || strings.Contains(got, "the name's") || a.None() {
		t.Fatalf("its own archive: %v\n%s", err, got)
	}
	if n := a.Note(); n != "1 older entries kept under this name are not proved to be this project's: set apart in "+root {
		t.Errorf("note %q", n)
	}
	down := errors.New("dial: refused")
	for name, c := range map[string]struct {
		root string
		id   func(context.Context) (string, error)
		err  error  // nil: any
		says string // "" no error at all
	}{
		"no id yet":                {root, is("", nil), ErrNotReady, "agentbus health history says why"},
		"an id with no directory":  {root, is(oldID, nil), ErrNotReady, "agentbus health history says why"},
		"a broker that is down":    {root, is("", down), down, "dial: refused"},
		"an id of another form":    {root, is("../history", nil), nil, "malformed"},
		"no broker":                {root, nil, nil, "broker"},
		"no state directory":       {"", is(testID, nil), nil, ""},
		"no archive on this host":  {filepath.Join(t.TempDir(), "none"), is(testID, nil), nil, ""},
		"a file where the root is": {filepath.Join(root, cursorFile), is(testID, nil), nil, "not a directory"},
	} {
		a, err := Open(ctx, c.root, c.id)
		if (err != nil) != (c.says != "") || (err != nil && !strings.Contains(err.Error(), c.says)) || (c.err != nil && !errors.Is(err, c.err)) {
			t.Errorf("%s: %v", name, err)
		}
		if err != nil && strings.Contains(err.Error(), "../") {
			t.Errorf("%s: the malformed id is repeated: %v", name, err)
		}
		if got := read(a); got != "" || !a.None() || a.Note() != "" {
			t.Errorf("%s: read %q, note %q", name, got, a.Note())
		}
	}
}

// Nothing left behind, or a cursor that does not say: no note.
func TestAnArchiveWithNothingSetApartSaysNothing(t *testing.T) {
	root := filepath.Join(t.TempDir(), "history")
	dir := create(t, root, liveOf(oneLife(t, root)))
	a, err := Open(context.Background(), root, is(testID, nil))
	if err != nil || a.Note() != "" {
		t.Fatalf("%v %q", err, a.Note())
	}
	for _, body := range []string{`{torn`, `{"left_behind":"many"}`, `{"left_behind":"-3"}`} {
		os.WriteFile(filepath.Join(dir, cursorFile), []byte(body), 0o600)
		if n := a.Note(); n != "" {
			t.Errorf("%s: %q", body, n)
		}
	}
}

// §2.2 step 4: the writer writes in the archive of its own id only, and keeps
// what the copy recorded.
func TestTheWriterRefusesAnotherProjectsArchive(t *testing.T) {
	root := filepath.Join(t.TempDir(), "history")
	src := newSource()
	src.add("cmd", ms(0), nil)
	oldBuild(t, root, src, ms(time.Minute))
	src = newSource()
	src.add("cmd", ms(time.Hour), nil)
	dir := create(t, root, liveOf(src))
	before := tree(t, dir, "")
	for _, id := range []string{oldID, "", "../x"} {
		if n, err := (&Writer{ID: id, Dir: dir}).Pass(context.Background(), src, ms(2*time.Hour)); err == nil || n != 0 {
			t.Errorf("a writer of %q wrote %d: %v", id, n, err)
		}
	}
	if n, err := (&Writer{Dir: archiveDir(t)}).Pass(context.Background(), src, ms(2*time.Hour)); err == nil || n != 0 {
		t.Errorf("a writer of no project wrote %d in an archive that names none: %v", n, err)
	}
	after := tree(t, dir, "")
	delete(after, lockFile)
	sameTree(t, "the archive", after, before)
	w := &Writer{ID: testID, Dir: dir}
	pass(t, w, src, ms(2*time.Hour))
	src.add("cmd", ms(3*time.Hour), nil)
	pass(t, w, src, ms(4*time.Hour))
	c := cursorOf(t, dir)
	if c["project_id"] != testID || c["bound"] == "" || c["left_behind"] != "1" || c["cmd"] == "" {
		t.Errorf("cursor after two passes: %v", c)
	}
	// A cursor lost with its days there: the writer names it again.
	os.Remove(filepath.Join(dir, cursorFile))
	if n := pass(t, w, src, ms(5*time.Hour)); n != 0 {
		t.Errorf("archived %d again", n)
	}
	if c := cursorOf(t, dir); c["project_id"] != testID || c["cmd"] == "" {
		t.Errorf("cursor made again: %v", c)
	}
}

// The bound is an id too: it is no stream's position.
func TestTheCopysBoundIsNoPosition(t *testing.T) {
	dir := archiveDir(t)
	os.WriteFile(filepath.Join(dir, cursorFile), []byte(`{"project_id":"`+testID+`","bound":"9999999999999-0"}`), 0o600)
	src := newSource()
	src.add("cmd", ms(0), nil)
	w := &Writer{ID: testID, Dir: dir}
	if n := pass(t, w, src, ms(time.Minute)); n != 1 {
		t.Fatalf("archived %d", n)
	}
	if c := cursorOf(t, dir); c["bound"] != "9999999999999-0" {
		t.Fatalf("cursor %v", c)
	}
}

// §2.5: what a backup takes is the opened archive's files, under its id, and
// nothing else of the root.
func TestTheFilesOfAnArchiveAreItsOwn(t *testing.T) {
	root := filepath.Join(t.TempDir(), "history")
	oldBuild(t, root, oneLife(t, root), ms(40*time.Hour))
	other := filepath.Join(root, oldID)
	os.MkdirAll(other, 0o700)
	os.WriteFile(filepath.Join(other, "2026-11-01.jsonl"), []byte("another's\n"), 0o600)
	own := newSource()
	own.add("cmd", ms(time.Hour), nil)
	pass(t, &Writer{ID: testID, Dir: create(t, root, liveOf(own))}, own, ms(2*time.Hour))
	os.WriteFile(filepath.Join(root, testID, ".hidden"), nil, 0o600)
	a, err := Open(context.Background(), root, is(testID, nil))
	if err != nil {
		t.Fatal(err)
	}
	files, err := a.Files()
	if err != nil || a.ID() != testID {
		t.Fatalf("id %q %v", a.ID(), err)
	}
	var got []string
	for _, f := range files {
		if f.Path != filepath.Join(root, testID, f.Name) {
			t.Errorf("%s is at %s", f.Name, f.Path)
		}
		got = append(got, f.Name)
	}
	if strings.Join(got, " ") != "2026-11-01.jsonl cursor.json gaps.jsonl" {
		t.Errorf("files %v", got)
	}
	if files, err := (Archive{}).Files(); err != nil || files != nil || (Archive{}).ID() != "" {
		t.Errorf("no archive: %v %v", files, err)
	}
	if os.Geteuid() == 0 {
		t.Skip("root reads a 0000 folder")
	}
	sub := filepath.Join(root, testID, "sub")
	os.Mkdir(sub, 0o000)
	defer os.Chmod(sub, 0o700)
	if _, err := a.Files(); err == nil {
		t.Error("a folder that cannot be read was passed over")
	}
}
