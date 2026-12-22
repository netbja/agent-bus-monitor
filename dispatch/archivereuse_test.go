package dispatch

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/history"
)

// SEC-01, the writer's side: the dispatcher never gives a project the
// archive of another one of its name, and never names it on its broker.

// archiver is a dispatcher's archive chore that takes the project's lease.
func archiver(t *testing.T, b *bus.Bus, token, dir string) *loop {
	t.Helper()
	l := &loop{b: b, token: token, cfg: Config{Log: &syncBuf{}, History: HistoryConfig{Dir: dir, KeepDays: 90}}}
	archivePass(t, l)
	return l
}

// archivePass takes the lease, archives once and releases it.
func archivePass(t *testing.T, l *loop) {
	t.Helper()
	ctx := context.Background()
	if ok, err := l.b.AcquireDispatch(ctx, l.token, 15*time.Second); !ok || err != nil {
		t.Fatalf("lease for %s: %v %v", l.token, ok, err)
	}
	l.historyPass(ctx)
	if err := l.b.ReleaseDispatch(ctx, l.token); err != nil {
		t.Fatal(err)
	}
}

func say(t *testing.T, b *bus.Bus, text string) {
	t.Helper()
	if _, err := b.HumanCmd(context.Background(), "charlie", "master", text); err != nil {
		t.Fatal(err)
	}
}

func deleteKeys(t *testing.T, r *redis.Client, project string) {
	t.Helper()
	if n, left, err := bus.DeleteProjectIfQuiet(context.Background(), r, project); err != nil || n == 0 || len(left) != 0 {
		t.Fatalf("delete: %d %v %v", n, left, err)
	}
	time.Sleep(2 * time.Millisecond) // the new streams' first ids are later ones
}

// attributed is what a reader that asks history.BelongsTo reads beside b:
// "" when the archive is not b's.
func attributed(t *testing.T, b *bus.Bus, dir string) string {
	t.Helper()
	if ok, _ := history.BelongsTo(context.Background(), dir, b.ArchiveID); !ok {
		return ""
	}
	return archived(t, dir)
}

func archived(t *testing.T, dir string) string {
	t.Helper()
	es, _, err := history.ReadDays(dir, time.Now().Add(-48*time.Hour), time.Now().Add(24*time.Hour), 0)
	if err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	for _, e := range es {
		_, text := history.WhoText(e)
		fmt.Fprintf(&out, "%s %s %s %v\n", e.Stream, e.ID, text, e.F["from"])
	}
	return out.String()
}

// SEC-T06 and T09: whatever state the deleted project's archive was left
// in, the new project's first pass does not take it over.
func TestANewProjectTakesOverNoResidualArchive(t *testing.T) {
	cursor := func(body string) func(*testing.T, string) {
		return func(t *testing.T, dir string) {
			if err := os.WriteFile(filepath.Join(dir, "cursor.json"), []byte(body), 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
	for name, left := range map[string]func(*testing.T, string){
		"as the delete leaves it": func(*testing.T, string) {},
		"with no id":              cursor(`{"cmd":"1-0"}`),
		"with a malformed id":     cursor(`{"cmd":"1-0","archive_id":"not hex"}`),
		"with a torn cursor":      cursor(`{"cmd":`),
		"with no cursor": func(t *testing.T, dir string) {
			if err := os.Remove(filepath.Join(dir, "cursor.json")); err != nil {
				t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			b, r := dialRun(t)
			dir := filepath.Join(t.TempDir(), "history")
			say(t, b, "old words")
			archiver(t, b, "first", dir)
			if got := attributed(t, b, dir); !strings.Contains(got, "old words") {
				t.Fatalf("the living project's archive:\n%s", got)
			}
			deleteKeys(t, r, b.Project())
			left(t, dir)
			say(t, b, "new words")
			archiver(t, b, "second", dir)
			if got := attributed(t, b, dir); strings.Contains(got, "old words") {
				t.Errorf("the new project's broker names an archive that holds the deleted one's:\n%s", got)
			}
		})
	}
}

// SEC-T07: the deleted project's positions say nothing in the new one: no
// gap line counts from them.
func TestANewProjectCountsNoGapFromAnOldCursor(t *testing.T) {
	b, r := dialRun(t)
	dir := filepath.Join(t.TempDir(), "history")
	say(t, b, "old words")
	archiver(t, b, "first", dir)
	old, err := b.StreamAfter(context.Background(), "cmd", "", 1)
	if err != nil || len(old) != 1 {
		t.Fatalf("%v %v", old, err)
	}
	deleteKeys(t, r, b.Project())
	say(t, b, "new words")
	archiver(t, b, "second", dir)
	gaps, err := history.ReadGaps(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, g := range gaps {
		if g.F["from"] == old[0].ID {
			t.Errorf("a gap of the new project counts from the deleted one's %s: %v", old[0].ID, g.F)
		}
	}
}

// SEC-T08: a dispatcher that served the deleted project, on a host the
// delete did not reach, takes the free lease of the new one (a standby
// service tries every 15 s). It never mixes the two in one archive, and never
// names the deleted one's.
func TestAnOldDispatcherMixesNoArchive(t *testing.T) {
	b, r := dialRun(t)
	dir := filepath.Join(t.TempDir(), "history")
	say(t, b, "old words")
	old := archiver(t, b, "old", dir)
	deleteKeys(t, r, b.Project())
	say(t, b, "new words")
	archivePass(t, old)
	if got := archived(t, dir); strings.Contains(got, "old words") && strings.Contains(got, "new words") {
		t.Errorf("the new project's words went into the deleted one's archive:\n%s", got)
	}
	if got := attributed(t, b, dir); strings.Contains(got, "old words") {
		t.Errorf("the new project's broker names the deleted one's archive:\n%s", got)
	}
}

// SEC-T04: two brokers hold a project of the same name, both archived on
// this host: neither reads the other's words.
func TestTwoBrokersOfOneNameShareNoArchive(t *testing.T) {
	b, _ := dialRun(t)
	o, err := redis.ParseURL(os.Getenv("REDIS_URL"))
	if err != nil {
		t.Fatal(err)
	}
	o.DB = 1 // another database: other keys, as another broker's
	r2 := redis.NewClient(o)
	b2, err := bus.Open(r2, b.Project())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = bus.DeleteProject(context.Background(), r2, b2.Project()); r2.Close() })
	dir := filepath.Join(t.TempDir(), "history")
	say(t, b, "words on the first broker")
	say(t, b2, "words on the second broker")
	archiver(t, b, "first", dir)
	archiver(t, b2, "second", dir)
	if got := attributed(t, b, dir); strings.Contains(got, "second broker") {
		t.Errorf("the first broker's project reads the second's:\n%s", got)
	}
	if got := attributed(t, b2, dir); strings.Contains(got, "first broker") {
		t.Errorf("the second broker's project reads the first's:\n%s", got)
	}
}
