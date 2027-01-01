package sqlitebroker

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/internal/livebroker"
)

// A test neither reads nor changes a file of the live broker's folder.
func TestATestNeverTouchesALiveFile(t *testing.T) {
	dir, out := t.TempDir(), t.TempDir()
	live, mine := filepath.Join(dir, "demo.db"), filepath.Join(out, "demo.db")
	for _, p := range []string{live, mine} {
		if err := Create(p, "demo"); err != nil {
			t.Fatal(err)
		}
	}
	old := time.Now().Add(-2 * replacedKept)
	for _, name := range []string{"demo.db.replaced", "gone.db.replaced"} {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(p, old, old); err != nil {
			t.Fatal(err)
		}
	}
	names := func() (out []string) {
		es, err := os.ReadDir(dir)
		if err != nil || len(es) == 0 {
			t.Fatal(es, err)
		}
		for _, e := range es {
			out = append(out, e.Name())
		}
		return out
	}
	before := names()
	t.Setenv(livebroker.Env, dir)
	for name, do := range map[string]func() error{
		"Open":    func() error { _, err := Open(live, "demo"); return err },
		"Create":  func() error { return Create(filepath.Join(dir, "new.db"), "new") },
		"Accept":  func() error { return Accept(live, "demo") },
		"Replace": func() error { return Replace(live, mine) },
		"PutBack": func() error { return PutBack(filepath.Join(dir, "gone.db")) },
		"Discard": func() error { return Discard(live) },
		"Forget":  func() error { return Forget(live) },
	} {
		if err := do(); err == nil || !strings.Contains(err.Error(), livebroker.ErrLive.Error()) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if after := names(); !slices.Equal(before, after) {
		t.Errorf("the folder had %v, has %v", before, after)
	}
}
