package dispatch

import (
	"context"
	"errors"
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
	if n, left, err := bus.DeleteProjectIfQuiet(context.Background(), bus.OnRedis(r), project); err != nil || n == 0 || len(left) != 0 {
		t.Fatalf("delete: %d %v %v", n, left, err)
	}
	time.Sleep(2 * time.Millisecond) // the new streams' first ids are later ones
}

// attributed is what a reader reads beside b: "" when the project has no
// archive yet.
func attributed(t *testing.T, b *bus.Bus, dir string) string {
	t.Helper()
	a, err := history.Open(context.Background(), dir, b.ProjectID)
	if err != nil && !errors.Is(err, history.ErrNotReady) {
		t.Fatal(err)
	}
	es, _, err := a.ReadDays(time.Now().Add(-48*time.Hour), time.Now().Add(24*time.Hour), 0)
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

// SEC-T06: whatever state the deleted project's archive was left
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
			olderBuild(t, b, dir) // by the project's name
			archiver(t, b, "first", dir)
			if got := attributed(t, b, dir); !strings.Contains(got, "old words") {
				t.Fatalf("the living project's archive:\n%s", got)
			}
			id, _ := b.ProjectID(context.Background())
			deleteKeys(t, r, b.Project())
			left(t, dir)
			before := files(t, dir)
			say(t, b, "new words")
			archiver(t, b, "second", dir)
			if got := attributed(t, b, dir); strings.Contains(got, "old words") || !strings.Contains(got, "new words") {
				t.Errorf("the new project's archive:\n%s", got)
			}
			after := files(t, dir)
			for p := range before {
				if after[p] != before[p] {
					t.Errorf("the deleted project's %s changed", p)
				}
			}
			if now, _ := b.ProjectID(context.Background()); now == id || now == "" {
				t.Errorf("the new project's id %q, the deleted one's %q", now, id)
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
	for _, g := range gapsOf(t, b, dir) {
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
	for p, body := range files(t, dir) {
		if strings.Contains(body, "old words") && strings.Contains(body, "new words") {
			t.Errorf("the new project's words went into the deleted one's archive, %s", p)
		}
	}
	if got := attributed(t, b, dir); strings.Contains(got, "old words") {
		t.Errorf("the new project's broker names the deleted one's archive:\n%s", got)
	}
}

// secondBroker is a project of that name on another broker: another database,
// other keys.
func secondBroker(t *testing.T, project string) (*bus.Bus, *redis.Client) {
	t.Helper()
	o, err := redis.ParseURL(os.Getenv("REDIS_URL"))
	if err != nil {
		t.Fatal(err)
	}
	o.DB = 1
	r := redis.NewClient(o)
	b, err := bus.Open(bus.OnRedis(r), project)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = bus.DeleteProject(context.Background(), bus.OnRedis(r), project); r.Close() })
	return b, r
}

// SEC-T04: two brokers hold a project of the same name, both archived on
// this host: neither reads the other's words.
func TestTwoBrokersOfOneNameShareNoArchive(t *testing.T) {
	b, r1 := dialRun(t)
	b2, r2 := secondBroker(t, b.Project())
	for name, older := range map[string]bool{"from the start": false, "after an older build mixed them": true} {
		t.Run(name, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "history")
			for _, x := range []*bus.Bus{b, b2} { // two broker projects still made by the older build
				_, _ = bus.DeleteProject(context.Background(), bus.OnRedis(map[*bus.Bus]*redis.Client{b: r1, b2: r2}[x]), x.Project())
			}
			for range 2 { // in turn, so each broker's entries stand between the other's
				say(t, b, "words on the first broker")
				time.Sleep(2 * time.Millisecond)
				say(t, b2, "words on the second broker")
				time.Sleep(2 * time.Millisecond)
				if older {
					olderBuild(t, b, dir)
					olderBuild(t, b2, dir)
				}
			}
			before := files(t, dir)
			archiver(t, b, "first", dir)
			archiver(t, b2, "second", dir)
			got, got2 := attributed(t, b, dir), attributed(t, b2, dir)
			if strings.Contains(got, "second broker") || strings.Count(got, "first broker") != 2 {
				t.Errorf("the first broker's project reads:\n%s", got)
			}
			if strings.Contains(got2, "first broker") || strings.Count(got2, "second broker") != 2 {
				t.Errorf("the second broker's project reads:\n%s", got2)
			}
			id, _ := b.ProjectID(context.Background())
			id2, _ := b2.ProjectID(context.Background())
			if id == id2 {
				t.Errorf("one id for two projects: %s", id)
			}
			after := files(t, dir)
			for p := range before {
				if after[p] != before[p] {
					t.Errorf("the older archive's %s changed", p)
				}
			}
		})
	}
}

// SEC-T04: the two brokers' clocks gave one id to two directives. The older
// build archived the first broker's alone; the second broker's project takes
// none of it, and archives its own.
func TestTwoBrokersOfOneIDShareNoWords(t *testing.T) {
	b, r1 := dialRun(t)
	b2, r2 := secondBroker(t, b.Project())
	ctx := context.Background()
	id := fmt.Sprintf("%d-0", time.Now().UnixMilli())
	for r, text := range map[*redis.Client]string{r1: "words on the first broker", r2: "words on the second broker"} {
		if err := r.XAdd(ctx, &redis.XAddArgs{Stream: bus.StreamKey(b.Project(), "cmd"), ID: id,
			Values: []string{"from", "charlie", "target", "master", "type", "directive", "command", text}}).Err(); err != nil {
			t.Fatal(err)
		}
	}
	dir := filepath.Join(t.TempDir(), "history")
	olderBuild(t, b, dir)
	before := files(t, dir)
	archiver(t, b2, "second", dir)
	r2.XTrimMaxLen(ctx, bus.StreamKey(b.Project(), "cmd"), 0) // the archive alone has it now
	if got := attributed(t, b2, dir); strings.Contains(got, "first broker") || strings.Count(got, "second broker") != 1 {
		t.Errorf("the second broker's project reads:\n%s", got)
	}
	archiver(t, b, "first", dir)
	if got := attributed(t, b, dir); strings.Contains(got, "second broker") || strings.Count(got, "first broker") != 1 {
		t.Errorf("the first broker's project reads:\n%s", got)
	}
	after := files(t, dir)
	for p := range before {
		if after[p] != before[p] {
			t.Errorf("the older archive's %s changed", p)
		}
	}
}
