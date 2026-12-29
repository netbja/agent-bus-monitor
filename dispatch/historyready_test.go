package dispatch

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/health"
	"github.com/netbja/agent-bus-monitor/history"
)

// project-lifecycle §2.2: what the archive chore does before it appends.

// beforeCmd runs f before each command, or transaction, a client sends.
type beforeCmd struct{ f func(name string) }

func (beforeCmd) DialHook(next redis.DialHook) redis.DialHook { return next }
func (h beforeCmd) ProcessHook(next redis.ProcessHook) redis.ProcessHook {
	return func(ctx context.Context, cmd redis.Cmder) error {
		h.f(cmd.Name())
		return next(ctx, cmd)
	}
}
func (h beforeCmd) ProcessPipelineHook(next redis.ProcessPipelineHook) redis.ProcessPipelineHook {
	return func(ctx context.Context, cmds []redis.Cmder) error {
		h.f("multi")
		if slices.ContainsFunc(cmds, func(c redis.Cmder) bool { return c.Name() == "xinfo" }) {
			h.f("streams")
		}
		return next(ctx, cmds)
	}
}

// secondClient is another connection to the test broker for b's project.
func secondClient(t *testing.T, project string, user, pass string) (*bus.Bus, *redis.Client) {
	t.Helper()
	o, err := redis.ParseURL(os.Getenv("REDIS_URL"))
	if err != nil {
		t.Fatal(err)
	}
	if user != "" {
		o.Username, o.Password = user, pass
	}
	r := redis.NewClient(o)
	t.Cleanup(func() { r.Close() })
	b, err := bus.Open(bus.OnRedis(r), project)
	if err != nil {
		t.Fatal(err)
	}
	return b, r
}

// olderBuild archives b's streams in root as a build before project ids
// does: by the project's name, an id of its own in the cursor.
func olderBuild(t *testing.T, b *bus.Bus, root string) {
	t.Helper()
	const its = "ffffffffffffffffffffffffffffffff"
	if err := os.MkdirAll(root, 0o700); err != nil {
		t.Fatal(err)
	}
	cursor := filepath.Join(root, "cursor.json")
	swap := func(from, to string) {
		if c, err := os.ReadFile(cursor); err == nil {
			os.WriteFile(cursor, []byte(strings.ReplaceAll(string(c), from, to)), 0o600)
		}
	}
	swap("archive_id", "project_id")
	if _, err := (&history.Writer{ID: its, Dir: root}).Pass(context.Background(), streams{b}, time.Now().UnixMilli()); err != nil {
		t.Fatal(err)
	}
	swap("project_id", "archive_id")
}

type streams struct{ b *bus.Bus }

func (s streams) After(ctx context.Context, stream, after string, n int64) ([]history.Entry, error) {
	raw, err := s.b.StreamAfter(ctx, stream, after, n)
	var out []history.Entry
	for _, r := range raw {
		out = append(out, history.Entry{Stream: stream, ID: r.ID, F: r.Fields})
	}
	return out, err
}

func (s streams) Oldest(ctx context.Context, stream string) (string, bool, error) {
	es, err := s.After(ctx, stream, "", 1)
	if err != nil || len(es) == 0 {
		return "", false, err
	}
	return es[0].ID, true, nil
}

// files is every file under root and its bytes.
func files(t *testing.T, root string) map[string]string {
	t.Helper()
	out := map[string]string{}
	filepath.Walk(root, func(p string, st os.FileInfo, err error) error {
		if err == nil && !st.IsDir() {
			b, _ := os.ReadFile(p)
			out[p] = string(b)
		}
		return nil
	})
	return out
}

func same(a, b map[string]string) string {
	for p, v := range a {
		if w, ok := b[p]; !ok || w != v {
			return p
		}
	}
	for p := range b {
		if _, ok := a[p]; !ok {
			return p
		}
	}
	return ""
}

func gapsOf(t *testing.T, b *bus.Bus, dir string) []history.Entry {
	t.Helper()
	a, err := history.Open(context.Background(), dir, b.ProjectID)
	if err != nil {
		t.Fatal(err)
	}
	gaps, err := a.ReadGaps()
	if err != nil {
		t.Fatal(err)
	}
	return gaps
}

// SEC-T02 and T03: the id, the directory and the positions stay across
// dispatchers, in an archive that starts here and in one copied.
func TestARestartedDispatcherKeepsTheProjectsArchive(t *testing.T) {
	for name, older := range map[string]bool{"a new archive": false, "a copied archive": true} {
		t.Run(name, func(t *testing.T) {
			b, _ := dialRun(t)
			ctx := context.Background()
			dir := filepath.Join(t.TempDir(), "history")
			say(t, b, "before the restart")
			if older {
				olderBuild(t, b, dir)
			}
			archiver(t, b, "first", dir)
			id, err := b.ProjectID(ctx)
			if err != nil || id == "" {
				t.Fatalf("no id: %q %v", id, err)
			}
			gaps := len(gapsOf(t, b, dir))
			say(t, b, "after the restart")
			l := archiver(t, b, "second", dir)
			archivePass(t, l)
			if again, err := b.ProjectID(ctx); again != id || err != nil {
				t.Fatalf("the id is now %q (%v), was %q", again, err, id)
			}
			dirs, _ := filepath.Glob(filepath.Join(dir, strings.Repeat("[0-9a-f]", 32)))
			if len(dirs) != 1 || filepath.Base(dirs[0]) != id {
				t.Fatalf("archives %v, want %s", dirs, id)
			}
			got := attributed(t, b, dir)
			for _, words := range []string{"before the restart", "after the restart"} {
				if strings.Count(got, words) != 1 {
					t.Errorf("%q %d times in\n%s", words, strings.Count(got, words), got)
				}
			}
			if n := len(gapsOf(t, b, dir)); n != gaps {
				t.Errorf("%d gap lines, were %d", n, gaps)
			}
		})
	}
}

// history.keep_days 0: nothing is archived, but the project has its id, and
// the archive an older build kept is still its own to read.
func TestWithHistoryOffTheProjectKeepsItsArchive(t *testing.T) {
	b, _ := dialRun(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	dir := filepath.Join(t.TempDir(), "history")
	say(t, b, "archived when history was on")
	olderBuild(t, b, dir)
	old := filepath.Join(dir, time.Now().AddDate(0, 0, -40).UTC().Format("2006-01-02")+".jsonl")
	line, _ := json.Marshal(history.Entry{Stream: "notify", ID: "1-0", F: map[string]string{"text": "x"}})
	if err := os.WriteFile(old, append(line, '\n'), 0o600); err != nil {
		t.Fatal(err)
	}
	say(t, b, "said with history off")
	done := make(chan error, 1)
	go func() {
		done <- Run(ctx, b, struct{ Runtime }{}, Config{Log: &syncBuf{}, History: HistoryConfig{Dir: dir, Every: 20 * time.Millisecond}})
	}()
	waitFor(t, 10*time.Second, "the copied archive", func() bool { return attributed(t, b, dir) != "" })
	time.Sleep(100 * time.Millisecond) // a few more ticks
	cancel()
	<-done
	got := attributed(t, b, dir)
	if !strings.Contains(got, "archived when history was on") || strings.Contains(got, "said with history off") {
		t.Fatalf("the archive:\n%s", got)
	}
	if _, err := os.Stat(old); err != nil {
		t.Errorf("pruned with history off: %v", err)
	}
}

// §2.2: a trim between any two reads of the first pass refuses nothing and
// loses nothing.
func TestATrimDuringTheCopyLosesNothing(t *testing.T) {
	b, r := dialRun(t)
	ctx := context.Background()
	dir := filepath.Join(t.TempDir(), "history")
	if _, err := b.Notify(ctx, "dispatch", "hello"); err != nil { // the bound stays: notify is not trimmed
		t.Fatal(err)
	}
	time.Sleep(2 * time.Millisecond)
	for i := range 30 {
		say(t, b, fmt.Sprintf("words %02d;", i))
	}
	olderBuild(t, b, dir)
	b2, r2 := secondClient(t, b.Project(), "", "")
	keep, reads := int64(30), 0
	r2.AddHook(beforeCmd{func(string) {
		keep, reads = keep-1, reads+1
		r.XTrimMaxLen(ctx, bus.StreamKey(b.Project(), "cmd"), max(keep, 1))
	}})
	archiver(t, b2, "first", dir)
	if reads < 5 {
		t.Fatalf("only %d reads trimmed", reads)
	}
	got := attributed(t, b, dir)
	for i := range 30 {
		if w := fmt.Sprintf("words %02d;", i); strings.Count(got, w) != 1 {
			t.Errorf("%q %d times", w, strings.Count(got, w))
		}
	}
	for _, g := range gapsOf(t, b, dir) {
		if g.F["from"] != "unknown" {
			t.Errorf("a gap line for entries the archive has: %v", g.F)
		}
	}
}

// SEC-T08, first case: the pass stops between its lease check and its reads,
// the project is deleted and made again, and the pass goes on. It reads none
// of the new project's entries, and changes nothing.
func TestAPassThatSleptThroughADeleteChangesNothing(t *testing.T) {
	b, r := dialRun(t)
	ctx := context.Background()
	dir := filepath.Join(t.TempDir(), "history")
	say(t, b, "old words")
	b2, r2 := secondClient(t, b.Project(), "", "")
	old := archiver(t, b2, "old", dir)
	say(t, b, "more old words")
	var before map[string]string
	var id string
	slept := false
	r2.AddHook(beforeCmd{func(name string) {
		if name != "time" || slept { // the chore reads the clock after it checked the lease and the id
			return
		}
		slept = true
		if err := b.ReleaseDispatch(ctx, "old"); err != nil {
			t.Error(err)
		}
		deleteKeys(t, r, b.Project())
		say(t, b, "new words")
		archiver(t, b, "new", dir)
		if ok, err := b.AcquireDispatch(ctx, "new", 15*time.Second); !ok || err != nil {
			t.Errorf("the new dispatcher's lease: %v %v", ok, err)
		}
		before = files(t, dir)
		id, _ = b.ProjectID(ctx)
	}})
	if ok, err := b.AcquireDispatch(ctx, "old", 15*time.Second); !ok || err != nil {
		t.Fatalf("%v %v", ok, err)
	}
	old.historyPass(ctx)
	if !slept || id == "" {
		t.Fatalf("the pass did not sleep (%v), or no new id %q", slept, id)
	}
	if p := same(before, files(t, dir)); p != "" {
		t.Errorf("the resumed pass changed %s", p)
	}
	if now, _ := b.ProjectID(ctx); now != id {
		t.Errorf("the id is %q, was %q", now, id)
	}
	if got := attributed(t, b, dir); strings.Contains(got, "old words") || !strings.Contains(got, "new words") {
		t.Errorf("the new project's archive:\n%s", got)
	}
}

// The same sleep before the directory's rename: the archive of a project
// that is gone never appears.
func TestACreateThatSleptThroughADeleteMakesNothing(t *testing.T) {
	b, r := dialRun(t)
	ctx := context.Background()
	dir := filepath.Join(t.TempDir(), "history")
	say(t, b, "old words")
	olderBuild(t, b, dir)
	b2, r2 := secondClient(t, b.Project(), "", "")
	read, slept := false, false
	r2.AddHook(beforeCmd{func(name string) {
		read = read || name == "streams"       // the broker's evidence for the copy
		if name != "multi" || !read || slept { // the check right before the rename
			return
		}
		slept = true
		b.ReleaseDispatch(ctx, "mine")
		deleteKeys(t, r, b.Project())
		say(t, b, "new words")
		b.AcquireDispatch(ctx, "mine", 15*time.Second) // SEC-T08's second case: it takes the free lease
	}})
	l := &loop{b: b2, token: "mine", cfg: Config{Log: &syncBuf{}, History: HistoryConfig{Dir: dir, KeepDays: 90}}}
	b.AcquireDispatch(ctx, "mine", 15*time.Second)
	l.historyPass(ctx)
	if !slept {
		t.Fatal("no check of the lease and the id before the rename")
	}
	if left, _ := filepath.Glob(filepath.Join(dir, "*"+strings.Repeat("[0-9a-f]", 32)+"*")); len(left) != 0 {
		t.Errorf("the gone project's archive appeared: %v", left)
	}
}

// SEC-T08, third case: an older build runs again beside this one's archive.
// What it writes names nothing.
func TestAnOlderBuildsArchiveIDNamesNothing(t *testing.T) {
	b, r := dialRun(t)
	ctx := context.Background()
	dir := filepath.Join(t.TempDir(), "history")
	say(t, b, "the deleted project's words")
	olderBuild(t, b, dir)
	deleteKeys(t, r, b.Project())
	say(t, b, "new words")
	archiver(t, b, "new", dir)
	id, _ := b.ProjectID(ctx)
	olderBuild(t, b, dir)
	r.Set(ctx, bus.ArchiveIDKey(b.Project()), "ffffffffffffffffffffffffffffffff", 0)
	if got := attributed(t, b, dir); strings.Contains(got, "deleted project") || !strings.Contains(got, "new words") {
		t.Errorf("the project reads:\n%s", got)
	}
	archiver(t, b, "again", dir)
	if now, _ := b.ProjectID(ctx); now != id || id == "" {
		t.Errorf("the id is %q, was %q", now, id)
	}
}

// SEC-T09: an id of another form, or that cannot be read, is never replaced,
// nothing is written, and it is said once in the log and in the check, without
// the value.
func TestAMalformedIDStopsTheArchive(t *testing.T) {
	for name, c := range map[string]struct {
		set  func(*redis.Client, string)
		says string
	}{
		"a path":        {func(r *redis.Client, key string) { r.Set(context.Background(), key, "../../elsewhere", 0) }, "malformed"},
		"another shape": {func(r *redis.Client, key string) { r.LPush(context.Background(), key, "elsewhere") }, "WRONGTYPE"},
	} {
		t.Run(name, func(t *testing.T) {
			b, r := dialRun(t)
			ctx := context.Background()
			dir := filepath.Join(t.TempDir(), "history")
			key := bus.ProjectIDKey(b.Project())
			c.set(r, key)
			before := r.Dump(ctx, key).Val()
			say(t, b, "words")
			l := archiver(t, b, "first", dir)
			archivePass(t, l)
			if r.Dump(ctx, key).Val() != before {
				t.Error("the id was replaced")
			}
			if fs := files(t, filepath.Dir(dir)); len(fs) != 0 {
				t.Errorf("wrote %v", fs)
			}
			log := l.cfg.Log.(*syncBuf).String()
			if strings.Count(log, c.says) != 1 || strings.Contains(log, "elsewhere") {
				t.Errorf("log:\n%s", log)
			}
			o := l.history.status().outcome(time.Now())
			if o.Status != health.Warn || !strings.Contains(o.Detail, c.says) || strings.Contains(o.Detail, "elsewhere") {
				t.Errorf("check %+v", o)
			}
		})
	}
}

// SEC-T11: two dispatchers claim at once: one id, and each uses it.
func TestTwoClaimsMakeOneArchive(t *testing.T) {
	b, _ := dialRun(t)
	ctx := context.Background()
	dir := filepath.Join(t.TempDir(), "history")
	say(t, b, "words")
	b2, r2 := secondClient(t, b.Project(), "", "")
	var theirs string
	r2.AddHook(beforeCmd{func(name string) {
		if name != "evalsha" || theirs != "" { // after this one read no id
			return
		}
		theirs, _ = b.ClaimProjectID(ctx, "mine", strings.Repeat("ab", 16))
	}})
	archiver(t, b2, "mine", dir)
	if id, _ := b.ProjectID(ctx); theirs == "" || id != theirs {
		t.Fatalf("the id %q, claimed first %q", id, theirs)
	}
	if got := attributed(t, b, dir); !strings.Contains(got, "words") {
		t.Errorf("archived elsewhere:\n%s", got)
	}
}

// §2.6: the dispatcher's user may write the id only once acl sync has run.
// Until then the check says so, with the command; then the pass goes on from
// the older archive, with no gap line.
func TestTheArchiveWaitsForTheACLSync(t *testing.T) {
	b, r := dialRun(t)
	ctx := context.Background()
	dir := filepath.Join(t.TempDir(), "history")
	p := b.Project()
	rules := func(without string) { // the dispatcher's own rules
		t.Helper()
		args := []any{"ACL", "SETUSER", "dispatcher-" + p, "reset", "on", ">secret"}
		for _, rule := range bus.ACLRules(bus.ACLDispatcher) {
			if rule != without {
				args = append(args, rule)
			}
		}
		if err := r.Do(ctx, args...).Err(); err != nil {
			t.Fatal(err)
		}
	}
	rules("~*:project-id") // as before the sync
	t.Cleanup(func() { r.Do(context.Background(), "ACL", "DELUSER", "dispatcher-"+p) })
	say(t, b, "before the update")
	olderBuild(t, b, dir)
	say(t, b, "while the claim is refused")
	gaps := strings.Count(files(t, dir)[filepath.Join(dir, "gaps.jsonl")], "\n")
	b2, _ := secondClient(t, p, "dispatcher-"+p, "secret")
	before := files(t, dir)
	l := archiver(t, b2, "mine", dir)
	st := l.history.status()
	o := st.outcome(time.Now())
	if d, _ := health.ByID("history"); o.Status != health.Warn || !strings.Contains(o.Detail, "acl sync") || d.CommandOf(health.Record{Status: o.Status, Reason: o.Reason}) != "agentbus acl check" {
		t.Fatalf("check %+v", o)
	}
	if p := same(before, files(t, dir)); p != "" {
		t.Errorf("a refused claim changed %s", p)
	}
	rules("")
	archivePass(t, l)
	if o := l.history.status().outcome(time.Now()); o.Status != health.OK {
		t.Fatalf("after the sync: %+v", o)
	}
	got := attributed(t, b, dir)
	for _, w := range []string{"before the update", "while the claim is refused"} {
		if strings.Count(got, w) != 1 {
			t.Errorf("%q %d times in\n%s", w, strings.Count(got, w), got)
		}
	}
	if n := len(gapsOf(t, b, dir)); n != gaps {
		t.Errorf("%d gap lines, the older archive had %d", n, gaps)
	}
}

// project-admin §2.3: a dispatcher that the broker's rules do not let write the
// copy, before acl sync has run, archives all the same, says so once, and
// draws it once it may.
func TestADispatcherWhoseCopyIsRefusedGoesOn(t *testing.T) {
	b, r := dialRun(t)
	ctx := context.Background()
	dir := filepath.Join(t.TempDir(), "history")
	p := b.Project()
	if _, err := b.ClaimLife(ctx, strings.Repeat("ab", 16)); err != nil {
		t.Fatal(err)
	}
	rules := func(without string) {
		t.Helper()
		args, cut := []any{"ACL", "SETUSER", "dispatcher-" + p, "reset", "on", ">secret"}, without == ""
		for _, rule := range bus.ACLRules(bus.ACLDispatcher) {
			if rule == without {
				cut = true
				continue
			}
			args = append(args, rule)
		}
		if !cut {
			t.Fatalf("the dispatcher has no rule %s", without)
		}
		if err := r.Do(ctx, args...).Err(); err != nil {
			t.Fatal(err)
		}
	}
	rules("~*:project-copy")
	t.Cleanup(func() { r.Do(context.Background(), "ACL", "DELUSER", "dispatcher-"+p) })
	say(t, b, "words")
	mine, _ := secondClient(t, p, "dispatcher-"+p, "secret")
	l := archiver(t, mine, "mine", dir)
	archivePass(t, l)
	if got := attributed(t, b, dir); !strings.Contains(got, "words") {
		t.Errorf("nothing is archived:\n%s", got)
	}
	if o := l.history.status().outcome(time.Now()); o.Status != health.OK {
		t.Errorf("the check %+v", o)
	}
	if log := l.cfg.Log.(*syncBuf).String(); strings.Count(log, "the project's copy") != 1 {
		t.Errorf("the refusal is not said once:\n%s", log)
	}
	if life, err := b.Life(ctx); err != nil || life.Copy != "" {
		t.Fatalf("%+v %v", life, err)
	}
	rules("") // acl sync has run
	archivePass(t, l)
	life, err := b.Life(ctx)
	if err != nil || life.Copy == "" {
		t.Fatalf("no copy since: %+v %v\n%s", life, err, l.cfg.Log.(*syncBuf).String())
	}
	archivePass(t, l)
	if again, _ := b.Life(ctx); again != life {
		t.Errorf("drawn again: %+v, was %+v", again, life)
	}
}

// The check: a warn at the first failed attempt, with the reason; a fail
// after an hour; ok again at the first that succeeds.
func TestTheHistoryCheckSaysWhyNothingIsArchived(t *testing.T) {
	b, _ := dialRun(t)
	root := t.TempDir()
	dir := filepath.Join(root, "history")
	if err := os.WriteFile(dir, []byte("not a directory: a private line"), 0o600); err != nil {
		t.Fatal(err)
	}
	l := &loop{b: b, token: "mine", cfg: Config{Log: &syncBuf{}, History: HistoryConfig{Dir: dir, KeepDays: 90}}}
	now := time.Now()
	if o := l.history.status().outcome(now); o.Status != health.Unknown {
		t.Errorf("before the first attempt: %+v", o)
	}
	say(t, b, "words")
	archivePass(t, l)
	first := l.history.status().since
	archivePass(t, l)
	st := l.history.status()
	if !st.since.Equal(first) {
		t.Errorf("a second failure moved the first one's time: %v, was %v", st.since, first)
	}
	for at, want := range map[time.Duration]health.Status{time.Minute: health.Warn, 59 * time.Minute: health.Warn, 61 * time.Minute: health.Fail} {
		o := st.outcome(now.Add(at))
		if o.Status != want || !strings.Contains(o.Detail, "not a directory") || strings.Contains(o.Detail, "private line") || !health.SafeText(o.Detail) {
			t.Errorf("after %v: %+v", at, o)
		}
	}
	os.Remove(dir)
	archivePass(t, l)
	if o := l.history.status().outcome(now.Add(2 * time.Hour)); o.Status != health.OK {
		t.Errorf("once it succeeds: %+v", o)
	}
	// What stops the appends is said too: nothing is archived either way.
	id, _ := b.ProjectID(context.Background())
	if err := os.WriteFile(filepath.Join(dir, id, "cursor.json"), []byte(`{"project_id":"`+strings.Repeat("0", 32)+`"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	l2 := archiver(t, b, "next", dir)
	if o := l2.history.status().outcome(time.Now()); o.Status != health.Warn || !strings.Contains(o.Detail, "another project") {
		t.Errorf("a refused cursor: %+v", o)
	}
}

// An append that fails at every pass is one failure: the check keeps its first
// time, fails after an hour, and the log says it once.
func TestALastingAppendErrorIsOneFailure(t *testing.T) {
	b, _ := dialRun(t)
	dir := filepath.Join(t.TempDir(), "history")
	say(t, b, "words")
	l := archiver(t, b, "mine", dir)
	id, err := b.ProjectID(context.Background())
	if err != nil || id == "" {
		t.Fatalf("setup: %q %v", id, err)
	}
	day := filepath.Join(dir, id, time.Now().UTC().Format("2006-01-02")+".jsonl")
	if err := os.Remove(day); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(day, 0o700); err != nil { // stands for any write that fails
		t.Fatal(err)
	}
	say(t, b, "more words")
	archivePass(t, l)
	first := l.history.status().since
	if first.IsZero() {
		t.Fatal("setup: the append did not fail")
	}
	time.Sleep(20 * time.Millisecond)
	archivePass(t, l)
	last := l.history.status()
	if !last.since.Equal(first) {
		t.Errorf("the failure began at %v, and is now said to begin at %v", first, last.since)
	}
	if o := last.outcome(first.Add(time.Hour)); o.Status != health.Fail {
		t.Errorf("an hour after the first failure: %+v", o)
	}
	if n := strings.Count(l.cfg.Log.(*syncBuf).String(), "is a directory"); n != 1 {
		t.Errorf("logged %d times, want once", n)
	}
	if err := os.Remove(day); err != nil {
		t.Fatal(err)
	}
	archivePass(t, l)
	if o := l.history.status().outcome(time.Now()); o.Status != health.OK {
		t.Errorf("once it succeeds: %+v", o)
	}
}

// The archive's directory is deleted by hand while the dispatcher runs: the
// one made again holds what the streams still hold.
func TestADirectoryMadeAgainIsFilledFromTheStreams(t *testing.T) {
	b, _ := dialRun(t)
	dir := filepath.Join(t.TempDir(), "history")
	say(t, b, "first words")
	l := archiver(t, b, "mine", dir)
	id, err := b.ProjectID(context.Background())
	if err != nil || id == "" {
		t.Fatalf("setup: %q %v", id, err)
	}
	if err := os.RemoveAll(filepath.Join(dir, id)); err != nil {
		t.Fatal(err)
	}
	say(t, b, "later words")
	archivePass(t, l)
	got := attributed(t, b, dir)
	if !strings.Contains(got, "first words") || !strings.Contains(got, "later words") {
		t.Errorf("the archive made again:\n%s", got)
	}
}

// A reason too long or too odd for a health record still leaves a record.
func TestTheHistoryCheckIsAlwaysStorable(t *testing.T) {
	for why, says := range map[string]string{strings.Repeat("é", 2000): "ééé…", "bad\x00byte": "the dispatcher's log has the error"} {
		o := (historyStatus{tried: true, since: time.Now(), why: why}).outcome(time.Now())
		if o.Status != health.Warn || !strings.HasSuffix(o.Detail, says) || !health.SafeText(o.Detail) {
			t.Errorf("%+v", o)
		}
	}
}

// A dispatcher that finds its lease again after the project was remade and
// archived by another goes on in the new project's archive.
func TestADispatcherGoesOnInTheArchiveAnotherMade(t *testing.T) {
	b, r := dialRun(t)
	dir := filepath.Join(t.TempDir(), "history")
	say(t, b, "old words")
	l := archiver(t, b, "first", dir)
	deleteKeys(t, r, b.Project())
	say(t, b, "new words")
	archiver(t, b, "second", dir)
	say(t, b, "later words")
	archivePass(t, l)
	got := attributed(t, b, dir)
	if strings.Contains(got, "old words") || !strings.Contains(got, "new words") || !strings.Contains(got, "later words") {
		t.Errorf("the new project's archive:\n%s", got)
	}
}

// The dispatcher stores the check with its others.
func TestTheDispatcherStoresTheHistoryCheck(t *testing.T) {
	b, _ := dialRun(t)
	ctx := context.Background()
	if err := b.MarkServicesInstalled(ctx, bus.ServicesInstall{Kinds: []string{"dispatch"}, Manager: "test"}); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(t.TempDir(), "history")
	os.WriteFile(dir, nil, 0o600)
	l := archiver(t, b, "mine", dir)
	l.cfg.EscalateTo = "master"
	l.cfg.Health = HealthConfig{Tick: 10 * time.Millisecond}
	if ok, err := b.AcquireDispatch(ctx, "mine", 15*time.Second); !ok || err != nil {
		t.Fatalf("%v %v", ok, err)
	}
	run, cancel := context.WithTimeout(ctx, 200*time.Millisecond)
	defer cancel()
	l.healthLoop(run)
	recs, err := b.Health(ctx)
	if rec := recs["history"]; err != nil || rec.Status != health.Warn || !strings.Contains(rec.Detail, "not a directory") {
		t.Fatalf("stored %+v %v", rec, err)
	}
}
