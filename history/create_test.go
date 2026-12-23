package history

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/health"
)

// project-lifecycle §2.3: what is copied, once, from the archive the builds
// before kept under the project's name.

// fakeBroker answers Create from a source.
type fakeBroker struct {
	src            *fakeSource
	asked          int
	liveErr, still error
	afterErr       error
	onLive         func()
}

func liveOf(src *fakeSource) *fakeBroker { return &fakeBroker{src: src} }

func (b *fakeBroker) Live(context.Context) (map[string]Live, error) {
	b.asked++
	if b.onLive != nil {
		b.onLive()
	}
	out := map[string]Live{}
	for _, s := range Streams {
		l := Live{Removed: b.src.removed[s], Last: b.src.last[s]}
		for _, e := range b.src.streams[s] {
			l.IDs = append(l.IDs, e.ID)
		}
		out[s] = l
	}
	return out, b.liveErr
}

func (b *fakeBroker) After(ctx context.Context, stream, after string, count int64) ([]Entry, error) {
	if b.afterErr != nil {
		return nil, b.afterErr
	}
	return b.src.After(ctx, stream, after, count)
}

func (b *fakeBroker) Still(context.Context) error { return b.still }

// oldBuild archives src in root as a build before project ids does: by name
// alone, into whatever the directory holds, its id in cursor.json.
func oldBuild(t *testing.T, root string, src *fakeSource, now int64) {
	t.Helper()
	if err := os.MkdirAll(root, 0o700); err != nil {
		t.Fatal(err)
	}
	cursor := filepath.Join(root, cursorFile)
	if b, err := os.ReadFile(cursor); err == nil {
		os.WriteFile(cursor, bytes.ReplaceAll(b, []byte("archive_id"), []byte("project_id")), 0o600)
	}
	pass(t, &Writer{ID: oldID, Dir: root}, src, now)
	b, _ := os.ReadFile(cursor)
	os.WriteFile(cursor, bytes.ReplaceAll(b, []byte("project_id"), []byte("archive_id")), 0o600)
}

const oldID = "ffffffffffffffffffffffffffffffff"

// tree is every file under root with its bytes, but what is under skip.
func tree(t *testing.T, root, skip string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && d.Name() == skip {
			return filepath.SkipDir
		}
		rel, _ := filepath.Rel(root, p)
		if d.IsDir() {
			out[rel] = "dir"
			return nil
		}
		b, err := os.ReadFile(p)
		out[rel] = string(b)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func sameTree(t *testing.T, what string, got, want map[string]string) {
	t.Helper()
	for k, v := range want {
		if g, ok := got[k]; !ok || g != v {
			t.Errorf("%s: %s changed:\n%q\nwas\n%q", what, k, g, v)
		}
	}
	for k := range got {
		if _, ok := want[k]; !ok {
			t.Errorf("%s: %s is new", what, k)
		}
	}
}

func create(t *testing.T, root string, b Broker) string {
	t.Helper()
	dir, made, err := Create(context.Background(), root, testID, b)
	if err != nil || !made || dir != filepath.Join(root, testID) {
		t.Fatalf("create: %q %v %v", dir, made, err)
	}
	if st, err := os.Stat(dir); err != nil || st.Mode().Perm() != 0o700 {
		t.Fatalf("directory %v %v", st, err)
	}
	return dir
}

func cursorOf(t *testing.T, dir string) map[string]string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, cursorFile))
	if err != nil {
		t.Fatal(err)
	}
	c := map[string]string{}
	if err := json.Unmarshal(b, &c); err != nil {
		t.Fatal(err)
	}
	return c
}

// oneLife is a project of one life: verdicts keep its first entry, cmd and
// status were trimmed after they were archived.
func oneLife(t *testing.T, root string) *fakeSource {
	t.Helper()
	src := newSource()
	src.add("verdicts", ms(0), map[string]string{"decision": "approve"})
	for i := 1; i <= 6; i++ {
		src.add("cmd", ms(time.Duration(i)*time.Minute), map[string]string{"command": fmt.Sprintf("directive %d", i)})
		src.add("status", ms(time.Duration(i)*time.Minute), map[string]string{"state": "idle"})
	}
	oldBuild(t, root, src, ms(time.Hour))
	src.trim("cmd", 2)
	src.trim("status", 3)
	src.add("status", ms(30*time.Hour), map[string]string{"state": "working"}) // another day
	oldBuild(t, root, src, ms(31*time.Hour))
	return src
}

func TestCreateCopiesAProjectOfOneLifeWhole(t *testing.T) {
	for name, after := range map[string]func(*testing.T, string, *fakeSource){
		"as the older build leaves it": func(*testing.T, string, *fakeSource) {},
		"with no archive id": func(t *testing.T, root string, _ *fakeSource) {
			c := cursorOf(t, root)
			if c["archive_id"] == "" {
				t.Fatal("the fixture has no archive id")
			}
			delete(c, "archive_id")
			b, _ := json.Marshal(c)
			os.WriteFile(filepath.Join(root, cursorFile), b, 0o600)
		},
		"after busmon --reset": func(_ *testing.T, _ string, src *fakeSource) {
			for _, s := range []string{"status", "report", "notify", "cmd"} {
				src.trim(s, 0)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			root := filepath.Join(t.TempDir(), "history")
			src := oneLife(t, root)
			after(t, root, src)
			before := tree(t, root, testID)
			dir := create(t, root, liveOf(src))
			sameTree(t, "the archive of before", tree(t, root, testID), before)
			got := tree(t, dir, "")
			if len(got) < 5 { // ".", the cursor, two days, the gaps
				t.Fatalf("copied %v", got)
			}
			for _, f := range []string{"2026-11-01.jsonl", "2026-11-02.jsonl", gapsFile} {
				if got[f] != before[f] {
					t.Errorf("%s copied as\n%s\nnot\n%s", f, got[f], before[f])
				}
			}
			if c := cursorOf(t, dir); c["project_id"] != testID || c["bound"] != fmt.Sprintf("%d-0", ms(0)) || c["left_behind"] != "0" {
				t.Errorf("cursor %v", c)
			}
			if st, _ := os.Stat(filepath.Join(dir, "2026-11-01.jsonl")); st.Mode().Perm() != 0o600 {
				t.Errorf("mode %v", st.Mode())
			}
			// The writer goes on from it: no entry twice, no gap line.
			gaps := count(lines(t, dir), GapStream)
			if n := pass(t, &Writer{ID: testID, Dir: dir}, src, ms(32*time.Hour)); n != 0 || count(lines(t, dir), GapStream) != gaps {
				t.Errorf("a pass on the copy archived %d again, %d gap lines (were %d)", n, count(lines(t, dir), GapStream), gaps)
			}
		})
	}
}

// Security S1: a project deleted, made again and archived by an older build
// into the same directory. The second life alone is copied, and nothing dates
// the first, in the day files nor in gaps.jsonl.
func TestCreateCopiesTheSecondLifeAlone(t *testing.T) {
	root := filepath.Join(t.TempDir(), "history")
	first := newSource()
	first.add("cmd", ms(0), map[string]string{"command": "the first life's words"})
	first.add("status", ms(time.Second), map[string]string{"state": "idle"})
	oldBuild(t, root, first, ms(time.Minute))
	second := newSource()
	second.add("status", ms(time.Hour), map[string]string{"state": "idle"}) // the bound, no stretch before it
	second.add("cmd", ms(2*time.Hour), map[string]string{"command": "the second life's words"})
	oldBuild(t, root, second, ms(3*time.Hour))
	before := tree(t, root, testID)
	joins := 0
	for _, f := range []string{"2026-11-01.jsonl", gapsFile} {
		joins += strings.Count(before[f], fmt.Sprintf(`"from":"%d-0"`, ms(0))) // the join, in both files
	}
	if joins != 2 {
		t.Fatalf("the fixture has no gap line at the join: %v", before)
	}
	dir := create(t, root, liveOf(second))
	sameTree(t, "the archive of before", tree(t, root, testID), before)
	got := tree(t, dir, "")
	for f, body := range got {
		for _, old := range []string{"the first life", fmt.Sprint(ms(0)), fmt.Sprint(ms(time.Second))} {
			if strings.Contains(body, old) {
				t.Errorf("%s holds the first life's %q:\n%s", f, old, body)
			}
		}
	}
	es := lines(t, dir)
	if count(es, "cmd") != 1 || count(es, "status") != 1 {
		t.Errorf("the second life: %+v", es)
	}
	bound := fmt.Sprintf("%d-0", ms(time.Hour))
	gaps, err := Archive{dir: dir}.ReadGaps()
	if err != nil || len(gaps) != 1 || gaps[0].F["of"] != "cmd" || gaps[0].F["from"] != bound || gaps[0].F["to"] != fmt.Sprintf("%d-0", ms(2*time.Hour)) {
		t.Errorf("the join, made to start at the bound: %+v %v", gaps, err)
	}
	if day := slices.IndexFunc(es, func(e Entry) bool { return e.Stream == GapStream && e.F["from"] == bound }); day < 0 {
		t.Errorf("the day file's own gap line: %+v", es)
	}
	if c := cursorOf(t, dir); c["bound"] != bound || c["left_behind"] != "2" {
		t.Errorf("cursor %v", c)
	}
}

// A restart line of this life says no first date: it is copied as it is.
func TestCreateKeepsAnUnknownStart(t *testing.T) {
	root := filepath.Join(t.TempDir(), "history")
	src := newSource()
	src.add("verdicts", ms(0), nil)
	src.add("cmd", ms(time.Minute), nil)
	src.add("status", ms(2*time.Hour), nil)
	src.trim("verdicts", 0)
	os.MkdirAll(root, 0o700)
	line := Entry{Stream: GapStream, ID: fmt.Sprintf("%d-0", ms(time.Hour)), F: map[string]string{"of": "*", "from": "unknown", "to": fmt.Sprintf("%d-0", ms(2*time.Minute))}}
	os.WriteFile(filepath.Join(root, gapsFile), mustLine(t, line), 0o600)
	dir := create(t, root, liveOf(src))
	if gaps, _ := (Archive{dir: dir}).ReadGaps(); len(gaps) != 1 || gaps[0].F["from"] != "unknown" {
		t.Fatalf("gaps %+v", gaps)
	}
}

func TestCreateCopiesNoGapItCannotDate(t *testing.T) {
	root := filepath.Join(t.TempDir(), "history")
	src := newSource()
	bound := src.add("cmd", ms(time.Hour), nil)
	src.add("status", ms(2*time.Hour), nil)
	os.MkdirAll(root, 0o700)
	later := fmt.Sprintf("%d-0", ms(2*time.Hour))
	var b bytes.Buffer
	for _, g := range []Entry{
		{ID: later, F: map[string]string{"of": "cmd", "from": "1-0", "to": bound}},       // ends at the bound
		{ID: later, F: map[string]string{"of": "cmd", "from": "1-0", "to": later + "x"}}, // no end
		{ID: later, F: map[string]string{"of": "cmd", "from": "1-0", "to": "5-0"}},       // ends in a first life
		{ID: "2-0", F: map[string]string{"of": "cmd", "from": "1-0", "to": later}},       // its own id is a first life's
		{ID: later, F: map[string]string{"of": "report", "from": "long ago", "to": later}},
	} {
		g.Stream = GapStream
		b.Write(mustLine(t, g))
	}
	os.WriteFile(filepath.Join(root, gapsFile), b.Bytes(), 0o600)
	gaps, _ := Archive{dir: create(t, root, liveOf(src))}.ReadGaps()
	if len(gaps) != 1 || gaps[0].F["of"] != "report" || gaps[0].F["from"] != bound {
		t.Fatalf("gaps %+v", gaps)
	}
}

// S1: the streams restored from a backup end where it read them, and another
// project of the name may have been archived since. An entry past its stream's
// end is not this project's: also where the stream had emptied, and its count
// would let one more pass, and whatever the stream was given since.
func TestCreateRefusesAnEntryPastItsStreamsEnd(t *testing.T) {
	for name, c := range map[string]struct {
		arrange func(src *fakeSource)
		later   int64 // when the later project's entry was added; 0 = none
		copied  int
	}{
		"its own alone":                        {copied: 2},
		"a later project's":                    {later: ms(3 * time.Hour)},
		"one of the last millisecond":          {later: ms(2 * time.Hour)},
		"a later project's, then written here": {arrange: func(src *fakeSource) { writtenSince(src, ms(4*time.Hour)) }, later: ms(3 * time.Hour)},
		"its own alone, then written here":     {arrange: func(src *fakeSource) { writtenSince(src, ms(4*time.Hour)) }, copied: 2},
	} {
		t.Run(name, func(t *testing.T) {
			root := filepath.Join(t.TempDir(), "history")
			src := newSource()
			src.add("verdicts", ms(0), map[string]string{"decision": "approve"})
			src.add("status", ms(2*time.Hour), map[string]string{"state": "never archived"})
			src.add("cmd", ms(time.Hour), map[string]string{"command": "its own"})
			src.add("cmd", ms(time.Hour+time.Second), map[string]string{"command": "trimmed, never archived"})
			es := []Entry{src.streams["verdicts"][0], src.streams["cmd"][0]}
			src.trim("cmd", 0)
			if c.later != 0 {
				es = append(es, Entry{Stream: "cmd", ID: fmt.Sprintf("%d-7", c.later), F: map[string]string{"command": "a later project's"}})
			}
			os.MkdirAll(root, 0o700)
			writeDay(t, root, "", es...)
			if c.arrange != nil {
				c.arrange(src)
			}
			dir := create(t, root, liveOf(src))
			if got := lines(t, dir); len(got) != c.copied {
				t.Errorf("copied %+v, want %d", got, c.copied)
			}
			if got, want := cursorOf(t, dir)["left_behind"], fmt.Sprint(len(es)-c.copied); got != want {
				t.Errorf("left behind %s, want %s", got, want)
			}
		})
	}
}

// writtenSince is an entry added to every stream of a project after its
// restore: the broker still says where the streams ended (bus.HeldStream).
func writtenSince(src *fakeSource, at int64) {
	ends := maps.Clone(src.last)
	for i, s := range Streams {
		src.add(s, at+int64(i), map[string]string{"text": "since"})
	}
	src.last = ends
}

// A gap that ends past the streams' end is a later project's too: its date
// says when that one worked.
func TestCreateCopiesNoGapPastTheStreamsEnd(t *testing.T) {
	root := filepath.Join(t.TempDir(), "history")
	src := newSource()
	from := src.add("cmd", ms(0), map[string]string{"command": "one"})
	to := src.add("cmd", ms(time.Hour), map[string]string{"command": "two"})
	later := fmt.Sprintf("%d-0", ms(2*time.Hour))
	os.MkdirAll(root, 0o700)
	var b bytes.Buffer
	for _, end := range []string{to, later} {
		b.Write(mustLine(t, Entry{Stream: GapStream, ID: end, F: map[string]string{"of": "cmd", "from": from, "to": end}}))
	}
	os.WriteFile(filepath.Join(root, gapsFile), b.Bytes(), 0o600)
	if gaps, _ := (Archive{dir: create(t, root, liveOf(src))}).ReadGaps(); len(gaps) != 1 || gaps[0].F["to"] != to {
		t.Fatalf("gaps %+v", gaps)
	}
}

// The name proves nothing: with no live entry, nothing is this project's.
func TestCreateCopiesNothingForTheNameAlone(t *testing.T) {
	root := filepath.Join(t.TempDir(), "history")
	src := newSource()
	src.add("cmd", ms(0), map[string]string{"command": "a deleted project's words"})
	src.add("status", ms(time.Second), map[string]string{"state": "idle"})
	oldBuild(t, root, src, ms(time.Minute))
	before := tree(t, root, testID)
	empty := newSource()
	empty.removed = map[string]int64{"cmd": 5, "status": 5} // its streams were emptied: they could have held them
	dir := create(t, root, liveOf(empty))
	sameTree(t, "the archive of before", tree(t, root, testID), before)
	if es := lines(t, dir); len(es) != 0 {
		t.Fatalf("copied %+v", es)
	}
	if c := cursorOf(t, dir); c["left_behind"] != "2" || c["bound"] != "" {
		t.Fatalf("cursor %v", c)
	}
	// It starts at its streams' oldest entries, and says so.
	empty.add("cmd", ms(time.Hour), map[string]string{"command": "b"})
	pass(t, &Writer{ID: testID, Dir: dir}, empty, ms(2*time.Hour))
	if es := lines(t, dir); len(es) != 2 || es[0].F["from"] != "unknown" || es[1].F["command"] != "b" {
		t.Fatalf("its first pass: %+v", es)
	}
}

// SEC-T04: an archive two brokers fed under one name: each check refuses the
// whole copy, where the other passes.
func TestCreateRefusesAnArchiveTwoBrokersFed(t *testing.T) {
	entry := func(stream string, at time.Duration) Entry {
		return Entry{Stream: stream, ID: fmt.Sprintf("%d-0", ms(at)), F: map[string]string{"command": "words"}}
	}
	write := func(t *testing.T, es ...Entry) string {
		root := filepath.Join(t.TempDir(), "history")
		os.MkdirAll(root, 0o700)
		writeDay(t, root, "", es...)
		os.WriteFile(filepath.Join(root, lockFile), nil, 0o600)
		return root
	}
	src := func() *fakeSource { // report keeps the first entry; cmd lost one, then holds two
		s := newSource()
		words := map[string]string{"command": "words"}
		s.add("report", ms(0), words)
		s.add("cmd", ms(time.Minute), words)
		s.add("cmd", ms(3*time.Minute), words)
		s.add("cmd", ms(5*time.Minute), words)
		s.trim("cmd", 2)
		return s
	}
	own := []Entry{entry("report", 0), entry("cmd", time.Minute), entry("cmd", 3*time.Minute)}
	for name, c := range map[string]struct {
		more   []Entry
		copied int
		left   string
	}{
		"its own":                       {nil, 3, "0"},
		"its own, a line written twice": {own[1:2], 4, "0"},
		"an entry among the live ones that is not live":      {[]Entry{entry("cmd", 4*time.Minute)}, 0, "4"},
		"an entry newer than the newest live one":            {[]Entry{entry("cmd", 9*time.Minute)}, 0, "4"},
		"more entries where the stream was trimmed":          {[]Entry{entry("cmd", 2*time.Minute)}, 0, "4"},
		"entries of a stream the broker never had":           {[]Entry{entry("notify", 2*time.Minute)}, 0, "4"},
		"an older entry, left behind with no refusal":        {[]Entry{entry("cmd", -time.Minute)}, 3, "1"},
		"an entry of no archived stream, behind, no refusal": {[]Entry{entry("board", 2*time.Minute)}, 3, "1"},
	} {
		t.Run(name, func(t *testing.T) {
			root := write(t, append(slices.Clone(own), c.more...)...)
			before := tree(t, root, testID)
			dir := create(t, root, liveOf(src()))
			sameTree(t, "the archive of before", tree(t, root, testID), before)
			if es := lines(t, dir); len(es) != c.copied {
				t.Errorf("copied %d, want %d: %+v", len(es), c.copied, es)
			}
			if got := cursorOf(t, dir)["left_behind"]; got != c.left {
				t.Errorf("left behind %s, want %s", got, c.left)
			}
		})
	}
}

// SEC-T04: two brokers' clocks can give one id to two entries. A line whose
// entry the broker holds says what the broker says, or the archive is not one
// broker's: none of it is copied, and the project's own entry is archived.
func TestCreateRefusesALineThatSaysOtherThanItsBroker(t *testing.T) {
	entry := map[string]string{"from": "charlie", "target": "master", "command": "this project's words"}
	with := func(k, v string) map[string]string {
		f := maps.Clone(entry)
		f[k] = v
		return f
	}
	without := maps.Clone(entry)
	delete(without, "target")
	for name, line := range map[string]map[string]string{
		"other words":         with("command", "another broker's words"),
		"another field":       with("target", "coder"),
		"a field more":        with("note", "another broker's words"),
		"a field less":        without,
		"a field renamed":     {"from": "charlie", "target": "master", "text": "this project's words"},
		"no field":            {},
		"words, one redacted": {"from": health.Redacted, "target": "master", "command": "another broker's words"},
	} {
		t.Run(name, func(t *testing.T) {
			root := filepath.Join(t.TempDir(), "history")
			os.MkdirAll(root, 0o700)
			src := newSource()
			own := src.add("report", ms(0), map[string]string{"message": "its report"})
			id := src.add("cmd", ms(time.Minute), entry)
			writeDay(t, root, "", Entry{Stream: "report", ID: own, F: map[string]string{"message": "its report"}},
				Entry{Stream: "cmd", ID: id, F: line})
			os.WriteFile(filepath.Join(root, lockFile), nil, 0o600)
			before := tree(t, root, testID)
			dir := create(t, root, liveOf(src))
			sameTree(t, "the archive of before", tree(t, root, testID), before)
			if es := lines(t, dir); len(es) != 0 {
				t.Fatalf("copied %+v", es)
			}
			if c := cursorOf(t, dir); c["left_behind"] != "2" {
				t.Errorf("cursor %v", c)
			}
			// What is archived is the project's own, and still is once its
			// stream has trimmed it.
			w := &Writer{ID: testID, Dir: dir}
			pass(t, w, src, ms(time.Hour))
			src.trim("cmd", 0)
			pass(t, w, src, ms(2*time.Hour))
			var got []map[string]string
			for _, e := range lines(t, dir) {
				if e.Stream == "cmd" {
					got = append(got, e.F)
				}
			}
			if len(got) != 1 || !maps.Equal(got[0], entry) {
				t.Errorf("archived %+v, want %+v", got, entry)
			}
		})
	}
}

// What the older builds' writer changed of an entry is no difference: a field
// judged sensitive, by its rules or by today's, and bytes JSON does not hold.
func TestCreateCopiesALineAsItsWriterMadeIt(t *testing.T) {
	root := filepath.Join(t.TempDir(), "history")
	os.MkdirAll(root, 0o700)
	src := newSource()
	secret := "PASSWORD=" + strings.Repeat("x9", 12)
	if health.Redact(secret) != health.Redacted {
		t.Fatal("the fixture holds no secret")
	}
	src.add("cmd", ms(0), map[string]string{"command": secret, "target": "master"})
	src.add("cmd", ms(time.Minute), map[string]string{"command": "torn \xff\xfe bytes, <b> & é", "target": "master"})
	oldBuild(t, root, src, ms(time.Hour))
	plain := src.add("cmd", ms(2*time.Minute), map[string]string{"command": secret, "target": "master"})
	other := src.add("cmd", ms(3*time.Minute), map[string]string{"command": "plain today", "target": "master"})
	day := filepath.Join(root, "2026-11-01.jsonl")
	b, _ := os.ReadFile(day)
	b = append(b, mustLine(t, Entry{Stream: "cmd", ID: plain, F: map[string]string{"command": secret, "target": "master"}})...) // archived before its rule
	b = append(b, mustLine(t, Entry{Stream: "cmd", ID: other, F: map[string]string{"command": health.Redacted, "target": "master"}})...)
	os.WriteFile(day, b, 0o600)
	dir := create(t, root, liveOf(src))
	if got := tree(t, dir, "")["2026-11-01.jsonl"]; got != string(b) {
		t.Fatalf("copied\n%s\nnot\n%s", got, b)
	}
}

// The entries are read before the ids, page by page: one added between the
// two is in no older archive, so a line that has its id is another broker's.
func TestCreateRefusesALineOfAnEntryAddedSince(t *testing.T) {
	root := filepath.Join(t.TempDir(), "history")
	os.MkdirAll(root, 0o700)
	src := newSource()
	for i := range 1100 { // more than two pages
		src.add("cmd", ms(time.Duration(i)*time.Second), map[string]string{"command": fmt.Sprint(i)})
	}
	oldBuild(t, root, src, ms(time.Hour))
	if es := lines(t, create(t, root, liveOf(src))); count(es, "cmd") != 1100 {
		t.Fatalf("copied %d entries of its own", count(es, "cmd"))
	}
	os.RemoveAll(filepath.Join(root, testID))
	at := ms(2 * time.Hour)
	b := liveOf(src)
	b.onLive = func() { src.add("cmd", at, map[string]string{"command": "added since"}) }
	day := filepath.Join(root, "2026-11-01.jsonl")
	whole, _ := os.ReadFile(day)
	os.WriteFile(day, append(whole, mustLine(t, Entry{Stream: "cmd", ID: fmt.Sprintf("%d-0", at), F: map[string]string{"command": "added since"}})...), 0o600)
	if es := lines(t, create(t, root, b)); len(es) != 0 {
		t.Fatalf("copied %d lines", len(es))
	}
}

// A trim between the entries' read and the ids': what was read still judges a
// line. Another broker's words are no copy of an entry the trim took, and
// still show two brokers when the trim moved the bound past them.
func TestCreateJudgesALineByAnEntryTrimmedSince(t *testing.T) {
	const own, other = "this project's words", "another broker's words"
	for name, c := range map[string]struct {
		line   string
		bound  bool // the trim takes the oldest entry of all
		copied int
	}{
		"its own words":                          {own, false, 3},
		"another broker's words":                 {other, false, 0},
		"its own words, now before the bound":    {own, true, 1},
		"another broker's, now before the bound": {other, true, 0},
	} {
		t.Run(name, func(t *testing.T) {
			root := filepath.Join(t.TempDir(), "history")
			src := newSource()
			var es []Entry
			add := func(stream string, at time.Duration, words, line string) {
				id := src.add(stream, ms(at), map[string]string{"command": words})
				es = append(es, Entry{Stream: stream, ID: id, F: map[string]string{"command": line}})
			}
			if !c.bound {
				add("report", 0, own, own)
			}
			add("cmd", time.Minute, own, c.line)
			add("cmd", 2*time.Minute, own, own)
			writeDay(t, root, "", es...)
			b := liveOf(src)
			b.onLive = func() { src.trim("cmd", 1) }
			if got := lines(t, create(t, root, b)); len(got) != c.copied {
				t.Fatalf("copied %+v, want %d lines", got, c.copied)
			}
		})
	}
}

// A crash's torn last line is no error: it is skipped, in the day files and
// in gaps.jsonl, and the original is not cut. A complete entry with no
// newline is torn too: the writer takes it from its stream again.
func TestCreateSkipsATornLastLine(t *testing.T) {
	for name, tail := range map[string]string{"cut": `{"stream":"cmd","id":"17`,
		"whole but its newline": fmt.Sprintf(`{"stream":"cmd","id":"%d-0","f":{}}`, ms(6*time.Minute))} {
		t.Run(name, func(t *testing.T) {
			root := filepath.Join(t.TempDir(), "history")
			src := oneLife(t, root)
			for _, f := range []string{"2026-11-01.jsonl", gapsFile} {
				p := filepath.Join(root, f)
				b, _ := os.ReadFile(p)
				os.WriteFile(p, append(b, tail...), 0o600)
			}
			before := tree(t, root, testID)
			dir := create(t, root, liveOf(src))
			sameTree(t, "the archive of before", tree(t, root, testID), before)
			got := tree(t, dir, "")
			for _, f := range []string{"2026-11-01.jsonl", gapsFile} {
				if got[f]+tail != before[f] {
					t.Errorf("%s: %q", f, got[f])
				}
			}
		})
	}
}

// A line no reader can read, in the middle of a file, is skipped: as an error
// it would never end.
func TestCreateSkipsALineNoReaderShows(t *testing.T) {
	root := filepath.Join(t.TempDir(), "history")
	src := oneLife(t, root)
	whole := tree(t, root, testID)
	for _, f := range []string{"2026-11-01.jsonl", gapsFile} {
		os.WriteFile(filepath.Join(root, f), []byte("not an entry\n{\"stream\":\"cmd\",\"id\":\"soon\"}\n"+whole[f]), 0o600)
	}
	got := tree(t, create(t, root, liveOf(src)), "")
	for _, f := range []string{"2026-11-01.jsonl", gapsFile} {
		if got[f] != whole[f] {
			t.Errorf("%s: %q", f, got[f])
		}
	}
}

// §2.2 step 3: any error before the rename ends the attempt with nothing
// written, and the next attempt copies everything.
func TestAFailedCreateWritesNothingAndIsTriedAgain(t *testing.T) {
	boom := errors.New("boom")
	type world struct {
		root string
		b    *fakeBroker
		ctx  context.Context
	}
	for name, fail := range map[string]func(*testing.T, *world) (undo func()){
		"the broker does not answer": func(_ *testing.T, w *world) func() {
			w.b.liveErr = boom
			return func() { w.b.liveErr = nil }
		},
		"the broker's entries cannot be read": func(_ *testing.T, w *world) func() {
			w.b.afterErr = boom
			return func() { w.b.afterErr = nil }
		},
		"the lease or the id changed before the rename": func(_ *testing.T, w *world) func() {
			w.b.still = boom
			return func() { w.b.still = nil }
		},
		"the older writer holds its lock": func(t *testing.T, w *world) func() {
			unlock, err := lockDir(w.root)
			if err != nil {
				t.Fatal(err)
			}
			return unlock
		},
		"a day file cannot be read": func(t *testing.T, w *world) func() {
			p := filepath.Join(w.root, "2026-11-02.jsonl")
			os.Chmod(p, 0)
			return func() { os.Chmod(p, 0o600) }
		},
		"the gaps cannot be read": func(t *testing.T, w *world) func() {
			p := filepath.Join(w.root, gapsFile)
			os.Rename(p, p+".aside")
			os.Mkdir(p, 0o700)
			return func() { os.Remove(p); os.Rename(p+".aside", p) }
		},
		"a line past the bound of one": func(t *testing.T, w *world) func() {
			p := filepath.Join(w.root, "2026-10-31.jsonl")
			os.WriteFile(p, append(bytes.Repeat([]byte("x"), maxLine+1), '\n'), 0o600)
			return func() { os.Remove(p) }
		},
		"the disk refuses the copy": func(t *testing.T, w *world) func() {
			os.Chmod(w.root, 0o500)
			return func() { os.Chmod(w.root, 0o700) }
		},
		"the time limit": func(_ *testing.T, w *world) func() {
			ctx, cancel := context.WithCancel(w.ctx)
			w.b.onLive = cancel
			old := w.ctx
			w.ctx = ctx
			return func() { w.ctx, w.b.onLive = old, nil }
		},
	} {
		t.Run(name, func(t *testing.T) {
			if os.Getuid() == 0 {
				t.Skip("root reads and writes everything")
			}
			w := &world{root: filepath.Join(t.TempDir(), "history"), ctx: context.Background()}
			w.b = liveOf(oneLife(t, w.root))
			whole := tree(t, w.root, testID)
			undo := fail(t, w)
			dir, made, err := Create(w.ctx, w.root, testID, w.b)
			if err == nil || made || dir != "" {
				t.Fatalf("the attempt gave %q %v %v", dir, made, err)
			}
			undo()
			sameTree(t, "after the failed attempt", tree(t, w.root, ""), whole)
			dir = create(t, w.root, w.b)
			if got := tree(t, dir, ""); got["2026-11-01.jsonl"] != whole["2026-11-01.jsonl"] || got["2026-11-02.jsonl"] != whole["2026-11-02.jsonl"] {
				t.Fatalf("the next attempt copied %v", got)
			}
		})
	}
}

// The broker is read under the older writer's lock (security, r3): nothing is
// appended between the read and the copy.
func TestCreateReadsTheBrokerUnderTheOldLock(t *testing.T) {
	root := filepath.Join(t.TempDir(), "history")
	b := liveOf(oneLife(t, root))
	b.onLive = func() {
		if _, err := lockDir(root); !errors.Is(err, ErrLocked) {
			t.Errorf("the old directory is not locked while the broker is read: %v", err)
		}
	}
	create(t, root, b)
	if b.asked != 1 {
		t.Fatalf("the broker was read %d times, not at once", b.asked)
	}
}

// A copy a crash left is made again, whatever it held.
func TestCreateRemovesACrashedCopy(t *testing.T) {
	root := filepath.Join(t.TempDir(), "history")
	src := oneLife(t, root)
	tmp := filepath.Join(root, "."+testID+".tmp")
	os.Mkdir(tmp, 0o700)
	os.WriteFile(filepath.Join(tmp, "2026-01-01.jsonl"), []byte("another\n"), 0o600)
	dir := create(t, root, liveOf(src))
	if _, err := os.Stat(tmp); err == nil {
		t.Error("the crashed copy stays")
	}
	if _, err := os.Stat(filepath.Join(dir, "2026-01-01.jsonl")); err == nil {
		t.Error("the crashed copy's file was taken")
	}
}

func TestCreateMakesAnArchiveOnce(t *testing.T) {
	root := filepath.Join(t.TempDir(), "history")
	src := newSource()
	src.add("cmd", ms(0), nil)
	b := liveOf(src)
	dir := create(t, root, b) // no archive of before at all
	pass(t, &Writer{ID: testID, Dir: dir}, src, ms(time.Minute))
	before := tree(t, dir, "")
	if again, made, err := Create(context.Background(), root, testID, b); again != dir || made || err != nil || b.asked != 1 {
		t.Fatalf("a second create: %q %v %v, the broker read %d times", again, made, err, b.asked)
	}
	sameTree(t, "the archive", tree(t, dir, ""), before)
	for _, id := range []string{"", "..", "../" + testID, strings.ToUpper(testID)} {
		if _, made, err := Create(context.Background(), root, id, b); made || err == nil {
			t.Errorf("made an archive for %q", id)
		}
	}
	if es, _ := os.ReadDir(filepath.Dir(root)); len(es) != 1 {
		t.Errorf("wrote beside the root: %v", es)
	}
}

// An entry left behind counts once, whatever its lines.
func TestALeftEntryCountsOnce(t *testing.T) {
	root := filepath.Join(t.TempDir(), "history")
	b := liveOf(oneLife(t, root))
	line := []byte(`{"stream":"cmd","id":"1000-0","f":{"a":"b"}}` + "\n")
	if err := os.WriteFile(filepath.Join(root, "1970-01-01.jsonl"), append(line, line...), 0o600); err != nil {
		t.Fatal(err)
	}
	dir, _, err := Create(context.Background(), root, testID, b)
	if err != nil {
		t.Fatal(err)
	}
	c, err := readCursor(dir)
	if err != nil || c[leftField] != "1" {
		t.Errorf("left behind %q, want 1 (%v)", c[leftField], err)
	}
}
