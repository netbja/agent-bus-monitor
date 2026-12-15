package history

import (
	"os"
	"path/filepath"
	"regexp"
	"testing"
	"time"
)

var testArchiveIDForm = regexp.MustCompile(`^[0-9a-f]{32}$`)

// archive-isolation: the writer names its archive with a random id kept in
// cursor.json, the same across restarts, so a reader can ask the broker it
// connects to whether this archive is its own.
func TestTheWriterKeepsOneArchiveID(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "history")
	src := newSource()
	src.add("cmd", ms(0), map[string]string{"command": "a"})
	w := &Writer{Dir: dir}
	if w.ID() != "" {
		t.Fatalf("an id before any pass: %q", w.ID())
	}
	pass(t, w, src, ms(time.Minute))
	id, err := ArchiveID(dir)
	if err != nil || !testArchiveIDForm.MatchString(id) || w.ID() != id {
		t.Fatalf("archive id %q (%v), writer's %q", id, err, w.ID())
	}
	// A restart keeps it, and the cursor still holds the positions.
	w2 := &Writer{Dir: dir}
	if n := pass(t, w2, src, ms(2*time.Minute)); n != 0 {
		t.Fatalf("a restart archived %d again", n)
	}
	if got, _ := ArchiveID(dir); got != id || w2.ID() != id {
		t.Fatalf("a restart changed the id: %q %q, want %q", got, w2.ID(), id)
	}
	// A cursor lost: a new id, never none.
	if err := os.Remove(filepath.Join(dir, cursorFile)); err != nil {
		t.Fatal(err)
	}
	w3 := &Writer{Dir: dir}
	pass(t, w3, src, ms(3*time.Minute))
	if got, _ := ArchiveID(dir); !testArchiveIDForm.MatchString(got) || got == id || w3.ID() != got {
		t.Fatalf("after a lost cursor: %q (writer %q), old %q", got, w3.ID(), id)
	}
	// Another archive gets another id.
	other := filepath.Join(t.TempDir(), "history")
	pass(t, &Writer{Dir: other}, src, ms(time.Minute))
	if o, _ := ArchiveID(other); o == "" || o == id {
		t.Fatalf("two archives share an id: %q", o)
	}
}

// ArchiveID: no archive or a cursor from before ids is "" (no id: never
// read), an unreadable cursor an error; never a guess.
func TestArchiveIDReads(t *testing.T) {
	dir := t.TempDir()
	if id, err := ArchiveID(filepath.Join(dir, "none")); id != "" || err != nil {
		t.Fatalf("no archive: %q %v", id, err)
	}
	os.WriteFile(filepath.Join(dir, cursorFile), []byte(`{"cmd":"1-0"}`), 0o600)
	if id, err := ArchiveID(dir); id != "" || err != nil {
		t.Fatalf("an old cursor: %q %v", id, err)
	}
	os.WriteFile(filepath.Join(dir, cursorFile), []byte(`{"cmd":"1-0","archive_id":"not hex"}`), 0o600)
	if id, err := ArchiveID(dir); id != "" || err == nil {
		t.Fatalf("a malformed id: %q %v", id, err)
	}
	os.WriteFile(filepath.Join(dir, cursorFile), []byte(`{torn`), 0o600)
	if id, err := ArchiveID(dir); id != "" || err == nil {
		t.Fatalf("a torn cursor: %q %v", id, err)
	}
	if err := os.Chmod(filepath.Join(dir, cursorFile), 0); err == nil && os.Getuid() != 0 {
		if id, err := ArchiveID(dir); id != "" || err == nil {
			t.Fatalf("an unreadable cursor: %q %v", id, err)
		}
	}
}
