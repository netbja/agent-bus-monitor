package life

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
)

const (
	idX   = "11111111111111111111111111111111"
	idY   = "22222222222222222222222222222222"
	copyA = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	copyB = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	copyC = "cccccccccccccccccccccccccccccccc"
)

// machine is a home of the test's own: this package moves files.
func machine(t *testing.T, project string) Here {
	t.Helper()
	home := t.TempDir()
	env := map[string]string{
		"HOME": home, "XDG_STATE_HOME": home + "/state", "XDG_CACHE_HOME": home + "/cache",
		"XDG_CONFIG_HOME": home + "/config", "CODEX_HOME": home + "/codex",
	}
	h, err := On(project, func(k string) string { return env[k] })
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{h.dir(), h.root(), h.cache, h.rules, h.Paths.EnvFile(project)} {
		if !strings.HasPrefix(p, home) {
			t.Fatalf("%s is not below the test's home", p)
		}
	}
	return h
}

func put(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

func has(t *testing.T, path, want string) {
	t.Helper()
	if b, err := os.ReadFile(path); err != nil || string(b) != want {
		t.Errorf("%s: %q %v, want %q", path, b, err, want)
	}
}

func gone(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("%s is still there (%v)", path, err)
	}
}

func marked(t *testing.T, h Here, m Mark) {
	t.Helper()
	if err := h.write(m); err != nil {
		t.Fatal(err)
	}
}

func markOf(t *testing.T, h Here) *Mark {
	t.Helper()
	m, err := h.Mark()
	if err != nil {
		t.Fatal(err)
	}
	return m
}

// §2.3's first table, each line and each mark that waits.
func TestStateOfAMachine(t *testing.T) {
	mark := func(id, copy string) *Mark { return &Mark{Copy: Copy{ID: id, Copy: copy}} }
	pending := func(id, copy string) *Mark { m := mark(id, copy); m.Pending = true; return m }
	x := bus.Life{ID: idX, Copy: copyA}
	for name, c := range map[string]struct {
		l    bus.Life
		m    *Mark
		ids  []string
		want State
	}{
		"the mark's":                      {x, mark(idX, copyA), []string{idX}, Ours},
		"the mark's, beside another":      {x, mark(idX, copyA), []string{idX, idY}, Ours},
		"pending, and the claim was made": {x, pending(idX, copyA), nil, Ours},
		"restored":                        {x, mark(idX, copyB), nil, Moved},
		"a copy not drawn yet":            {bus.Life{ID: idX}, mark(idX, copyA), nil, Moved},
		"another life":                    {x, mark(idY, copyB), nil, Anothers},
		"no mark, no archive":             {x, nil, nil, Free},
		"no mark, its archive":            {x, nil, []string{idX}, Free},
		"no mark, another's archive":      {x, nil, []string{idX, idY}, Anothers},
		"nothing on the broker":           {bus.Life{}, nil, nil, Free},
		"an archive, nothing on it":       {bus.Life{}, nil, []string{idX}, Anothers},
		"a mark, nothing on it":           {bus.Life{}, mark(idX, copyA), nil, Anothers},
		"pending, never claimed":          {bus.Life{}, pending(idX, copyA), nil, Free},
		"pending, another won":            {x, pending(idY, copyB), nil, Free},
		"pending, another's archive":      {x, pending(idY, copyB), []string{idY}, Anothers},
		"waits, on its broker":            {bus.Life{Copy: copyA}, mark("", copyA), nil, Ours},
		"waits, since claimed":            {x, mark("", copyA), []string{idY}, Ours},
		"waits, on another broker":        {bus.Life{ID: idX, Copy: copyB}, mark("", copyA), []string{idX}, Anothers},
		"waits, a broker with nothing":    {bus.Life{}, mark("", copyA), nil, Anothers},
		"waits with no copy":              {x, mark("", ""), nil, Anothers},
		"both with no copy":               {bus.Life{}, mark("", ""), nil, Anothers},
	} {
		if got := state(c.l, c.m, c.ids); got != c.want {
			t.Errorf("%s: %s, want %s", name, got, c.want)
		}
	}
}

// A mark that goes from one copy to another keeps every earlier one (V1); one
// nobody could note is unknown (S1); another life's is never followed.
func TestTheNextMark(t *testing.T) {
	l := bus.Life{ID: idX, Copy: copyB}
	a, c := Copy{idX, copyA, "a:1"}, Copy{idX, copyC, "c:1"}
	for name, w := range map[string]struct {
		m       *Mark
		earlier []Copy
		err     bool
	}{
		"none":                     {nil, nil, false},
		"the same":                 {&Mark{Copy: Copy{idX, copyB, "b:1"}, Earlier: []Copy{a}}, []Copy{a}, false},
		"restored":                 {&Mark{Copy: c, Earlier: []Copy{a}}, []Copy{c, a}, false},
		"back to an earlier one":   {&Mark{Copy: c, Earlier: []Copy{a, {idX, copyB, "b:1"}}}, []Copy{c, a}, false},
		"waited, its own copy":     {&Mark{Copy: Copy{Copy: copyB}, Earlier: []Copy{a}}, []Copy{a}, false},
		"waited with no copy":      {&Mark{Copy: Copy{Broker: "b:1"}, Earlier: []Copy{a}}, []Copy{{Copy: Unknown, Broker: "b:1"}, a}, false},
		"waited, another's copy":   {&Mark{Copy: Copy{Copy: copyA}}, nil, true},
		"another life":             {&Mark{Copy: Copy{idY, copyA, "a:1"}}, nil, true},
		"pending, and another won": {&Mark{Copy: Copy{idY, copyA, "a:1"}, Pending: true}, nil, false},
		"pending, the claim's":     {&Mark{Copy: Copy{idX, copyB, "b:1"}, Pending: true}, nil, false},
	} {
		n, err := next(w.m, l, "b:1")
		if (err != nil) != w.err {
			t.Errorf("%s: %v", name, err)
		}
		if !w.err && (n.Copy != (Copy{idX, copyB, "b:1"}) || n.Pending || !slices.Equal(n.Earlier, w.earlier)) {
			t.Errorf("%s: %+v, want earlier %v", name, n, w.earlier)
		}
	}
	for _, half := range []bus.Life{{}, {ID: idX}, {Copy: copyA}} {
		if _, err := next(nil, half, ""); err == nil {
			t.Errorf("%+v was marked", half)
		}
	}
}

// An update writes over what it finds, and loses nothing of it.
func TestTheUpdatedMark(t *testing.T) {
	l, a := bus.Life{ID: idX, Copy: copyB}, Copy{idY, copyA, "a:1"}
	c := Copy{idX, copyC, "c:1"}
	for name, w := range map[string]struct {
		m    *Mark
		l    bus.Life
		want Mark
	}{
		"none":                 {nil, l, Mark{Copy: Copy{idX, copyB, "b:1"}}},
		"no id yet":            {nil, bus.Life{Copy: copyB}, Mark{Copy: Copy{"", copyB, "b:1"}}},
		"no copy written":      {nil, bus.Life{ID: idX}, Mark{Copy: Copy{"", "", "b:1"}}},
		"another life's":       {&Mark{Copy: a, Earlier: []Copy{c}}, l, Mark{Copy: Copy{idX, copyB, "b:1"}, Earlier: []Copy{a, c}}},
		"the same":             {&Mark{Copy: Copy{idX, copyB, "b:1"}, Earlier: []Copy{c}}, l, Mark{Copy: Copy{idX, copyB, "b:1"}, Earlier: []Copy{c}}},
		"it waited with none":  {&Mark{Copy: Copy{Broker: "b:1"}}, l, Mark{Copy: Copy{idX, copyB, "b:1"}, Earlier: []Copy{{Copy: Unknown, Broker: "b:1"}}}},
		"still with none":      {&Mark{Copy: Copy{Broker: "b:1"}, Earlier: []Copy{a}}, bus.Life{ID: idX}, Mark{Copy: Copy{"", "", "b:1"}, Earlier: []Copy{a}}},
		"pending, never taken": {&Mark{Copy: a, Pending: true}, l, Mark{Copy: Copy{idX, copyB, "b:1"}}},
		"another, none now":    {&Mark{Copy: a}, bus.Life{}, Mark{Copy: Copy{"", "", "b:1"}, Earlier: []Copy{a}}},
	} {
		if n := updated(w.m, w.l, "b:1"); n.Copy != w.want.Copy || !same(n, w.want) {
			t.Errorf("%s: %+v, want %+v", name, n, w.want)
		}
	}
}

// What cannot be read is an error, never "no mark" or "no archive".
func TestAnUnreadableMachineIsAnError(t *testing.T) {
	h := machine(t, "demo")
	if m, err := h.Mark(); m != nil || err != nil {
		t.Fatalf("no mark: %+v %v", m, err)
	}
	for _, text := range []string{"", "{", `{"id":"../../x"}`, `{"id":"` + idX + `","copy":"x"}`} {
		put(t, h.dir(markFile), text)
		if m, err := h.Mark(); err == nil {
			t.Errorf("%q read as %+v", text, m)
		}
	}
	os.Remove(h.dir(markFile))
	put(t, h.dir("history"), "a file, so its folder cannot be read")
	if ids, err := h.lives(); err == nil {
		t.Errorf("history unreadable read as %v", ids)
	}
	if err := os.Mkdir(h.dir(markFile), 0o700); err != nil {
		t.Fatal(err)
	}
	if m, err := h.Mark(); err == nil {
		t.Errorf("an unreadable mark read as %+v", m)
	}
	if _, err := On("../x", os.Getenv); err == nil {
		t.Error("a name that is a path was taken")
	}
}

// Two writers of one mark wait for each other; one that cannot have the lock
// ends with its context and writes nothing.
func TestTheMarkHasOneWriter(t *testing.T) {
	h := machine(t, "demo")
	in, out := make(chan struct{}), make(chan struct{})
	done := make(chan error, 1)
	go func() {
		done <- h.locked(context.Background(), func() error { close(in); <-out; return nil })
	}()
	<-in
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	if err := h.follow(ctx, bus.Life{ID: idX, Copy: copyA}, "a:1"); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("beside another writer: %v", err)
	}
	if m := markOf(t, h); m != nil {
		t.Errorf("it wrote %+v", m)
	}
	close(out)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if err := h.follow(context.Background(), bus.Life{ID: idX, Copy: copyA}, "a:1"); err != nil || markOf(t, h) == nil {
		t.Errorf("once free: %v", err)
	}
}

func TestForgetTakesOneCopy(t *testing.T) {
	h, ctx := machine(t, "demo"), context.Background()
	if err := h.Forget(ctx, copyA); err != nil {
		t.Fatal(err)
	}
	gone(t, h.dir(lockFile)) // with no mark, nothing is written
	unknown, a, c := Copy{Copy: Unknown}, Copy{idX, copyA, "a:1"}, Copy{idX, copyC, "c:1"}
	marked(t, h, Mark{Copy: Copy{idX, copyB, "b:1"}, Earlier: []Copy{unknown, a, c}})
	for _, f := range []string{copyA, Unknown, copyB} {
		if err := h.Forget(ctx, f); err != nil {
			t.Fatal(err)
		}
	}
	if m := markOf(t, h); m.Copy.Copy != copyB || !slices.Equal(m.Earlier, []Copy{unknown, c}) {
		t.Errorf("left %+v", m)
	}
}

// rows is every row of §5 that a close touches, of project h.P.
func rows(t *testing.T, h Here, id string) {
	t.Helper()
	put(t, h.dir("history", id, "cmd.jsonl"), "talk")
	put(t, h.dir("history", "status-2026-12-01.jsonl"), "old build's")
	put(t, h.dir("run.json"), "run")
	put(t, h.root("logs", h.P+"-dispatch.log"), "log")
	put(t, h.root("logs", h.P+"-dispatch.log.1"), "log1")
	put(t, h.root("codex-rules", h.P+".log"), "codex")
	put(t, h.root("reviewer-auth", h.P, "foureyes.env"), "password")
	put(t, filepath.Join(h.cache, "agentbus", "busmon", h.P+".json"), "cache")
	put(t, filepath.Join(h.cache, "agentbus", "onboarding-"+h.P+".key"), "key")
	put(t, h.rules, "rules")
	put(t, h.Paths.EnvFile(h.P), "PASSWORD=x")
}

// another is a project whose name begins with h's: no close of h touches it.
func another(t *testing.T, h Here) func() {
	t.Helper()
	p := h.P + "-2"
	paths := map[string]string{
		h.root(p, "run.json"):                                        "run2",
		h.root("logs", p+"-dispatch.log"):                            "log2",
		h.root("logs", p+"-dispatch.log.1"):                          "log2.1",
		h.root("codex-rules", p+".log"):                              "codex2",
		h.root("reviewer-auth", p, "r.env"):                          "password2",
		filepath.Join(h.cache, "agentbus", "busmon", p+".json"):      "cache2",
		filepath.Join(h.cache, "agentbus", "onboarding-"+p+".key"):   "key2",
		filepath.Join(filepath.Dir(h.rules), "agentbus-"+p+".rules"): "rules2",
		h.Paths.EnvFile(p):                                           "env2",
	}
	for f, text := range paths {
		put(t, f, text)
	}
	last := filepath.Join(h.cache, "agentbus", "busmon", "last-project")
	put(t, last, "a:1 "+h.P+"\nb:1 "+p+"\nc:1 "+h.P+"\n")
	return func() {
		t.Helper()
		for f, text := range paths {
			has(t, f, text)
		}
		has(t, last, "b:1 "+p+"\n")
	}
}

func TestACloseMovesTheLife(t *testing.T) {
	h, ctx := machine(t, "demo"), context.Background()
	rows(t, h, idX)
	untouched := another(t, h)
	what := Copy{idX, copyA, "a:1"}
	marked(t, h, Mark{Copy: what})
	c, err := h.Begin(ctx, what, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := c.KeepEnv(); err != nil {
		t.Fatal(err)
	}
	has(t, h.dir("run.json"), "run") // nothing moves before End
	if err := os.Remove(h.Paths.EnvFile("demo")); err != nil {
		t.Fatal(err)
	}
	if err := c.End(ctx, true); err != nil {
		t.Fatal(err)
	}
	d := h.dir("past", idX)
	if c.Dir() != d {
		t.Fatalf("in %s", c.Dir())
	}
	has(t, d+"/history/cmd.jsonl", "talk")
	has(t, d+"/run.json", "run")
	has(t, d+"/logs/demo-dispatch.log", "log")
	has(t, d+"/logs/demo-dispatch.log.1", "log1")
	has(t, d+"/logs/codex-rules.log", "codex")
	old, _ := filepath.Glob(h.dir("past", "legacy-*", "status-2026-12-01.jsonl"))
	if len(old) != 1 {
		t.Errorf("the older build's archive: %v", old)
	}
	for _, f := range []string{h.dir("history", idX), h.dir("run.json"), h.dir(markFile), h.root("reviewer-auth", "demo"), h.rules,
		filepath.Join(h.cache, "agentbus", "busmon", "demo.json"), filepath.Join(h.cache, "agentbus", "onboarding-demo.key"),
		d + "/services.env", d + "/cache"} {
		gone(t, f)
	}
	if st, err := os.Stat(d); err != nil || st.Mode().Perm() != 0o700 {
		t.Errorf("%v %v", st.Mode(), err)
	}
	untouched()
	was, _ := os.ReadDir(h.dir("past"))
	if err := c.End(ctx, true); err != nil { // run twice equals run once
		t.Fatal(err)
	}
	if is, _ := os.ReadDir(h.dir("past")); len(is) != len(was) {
		t.Errorf("a second End made %v of %v", is, was)
	}
	if c, err := h.unfinished(what); c != nil || err != nil {
		t.Errorf("still unfinished: %+v %v", c, err)
	}
}

// With an earlier copy nothing that cannot be made again is erased (§2.4).
func TestACloseBesideAnEarlierCopyErasesNothing(t *testing.T) {
	h, ctx := machine(t, "demo"), context.Background()
	rows(t, h, idX)
	what, earlier := Copy{idX, copyB, "b:1"}, []Copy{{idX, copyA, "a:1"}}
	marked(t, h, Mark{Copy: what, Earlier: earlier})
	c, err := h.Begin(ctx, what, earlier, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(c.KeepEnv(), c.End(ctx, true)); err != nil {
		t.Fatal(err)
	}
	d := c.Dir()
	has(t, d+"/services.env", "PASSWORD=x")
	has(t, d+"/cache/onboarding.key", "key")
	has(t, d+"/cache/busmon.json", "cache")
	if st, err := os.Stat(d + "/services.env"); err != nil || st.Mode().Perm() != 0o600 {
		t.Errorf("the settings: %v %v", st, err)
	}
}

// Without the mark, and beside another copy's mark, the life's archive moves alone.
func TestACloseOfALifeThatIsNotTheMarks(t *testing.T) {
	for name, m := range map[string]*Mark{"no mark": nil, "another life": {Copy: Copy{idY, copyB, "b:1"}}, "another copy": {Copy: Copy{idX, copyB, "b:1"}}} {
		t.Run(name, func(t *testing.T) {
			h, ctx := machine(t, "demo"), context.Background()
			rows(t, h, idX)
			if m != nil {
				marked(t, h, *m)
			}
			c, err := h.Begin(ctx, Copy{idX, copyA, "a:1"}, nil, "")
			if err != nil {
				t.Fatal(err)
			}
			if err := c.End(ctx, false); err != nil {
				t.Fatal(err)
			}
			has(t, c.Dir()+"/history/cmd.jsonl", "talk")
			has(t, h.dir("run.json"), "run")
			has(t, h.dir("history", "status-2026-12-01.jsonl"), "old build's")
			has(t, h.rules, "rules")
			has(t, h.root("reviewer-auth", "demo", "foureyes.env"), "password")
			if got := markOf(t, h); (got == nil) != (m == nil) || got != nil && !same(*got, *m) {
				t.Errorf("the mark became %+v", got)
			}
		})
	}
}

// A close that stopped is taken up again in its own folder; one that ended is
// followed by a second folder.
func TestACloseTakenUpAgain(t *testing.T) {
	h, ctx := machine(t, "demo"), context.Background()
	rows(t, h, idX)
	what := Copy{idX, copyA, "a:1"}
	marked(t, h, Mark{Copy: what})
	first, err := h.Begin(ctx, what, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := first.KeepEnv(); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(h.Paths.EnvFile("demo")); err != nil {
		t.Fatal(err)
	}
	// It stopped after some files had moved.
	put(t, first.Dir()+"/run.json", "run, moved before the stop")
	second, err := h.Begin(ctx, what, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	if second.Dir() != first.Dir() {
		t.Fatalf("taken up in %s, not %s", second.Dir(), first.Dir())
	}
	if err := second.KeepEnv(); err != nil { // the file has gone: the copy stays
		t.Fatal(err)
	}
	has(t, first.Dir()+"/services.env", "PASSWORD=x")
	if err := second.End(ctx, true); err != nil {
		t.Fatal(err)
	}
	has(t, first.Dir()+"/run.json", "run, moved before the stop")
	has(t, first.Dir()+"/run.json-2", "run") // neither replaces the other
	third, err := h.Begin(ctx, what, nil, "")
	if err != nil || third.Dir() != h.dir("past", idX+"-2") {
		t.Errorf("after it ended: %v %v", third, err)
	}
}

func TestACloseThatDoesNotHappen(t *testing.T) {
	h, ctx := machine(t, "demo"), context.Background()
	rows(t, h, idX)
	what := Copy{idX, copyA, "a:1"}
	marked(t, h, Mark{Copy: what})
	begin := func() *Close {
		t.Helper()
		c, err := h.Begin(ctx, what, nil, "")
		if err == nil {
			err = c.KeepEnv()
		}
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	c := begin()
	os.Remove(h.Paths.EnvFile("demo"))
	if err := c.Undo(); err != nil {
		t.Fatal(err)
	}
	has(t, h.Paths.EnvFile("demo"), "PASSWORD=x")
	gone(t, c.Dir())
	c = begin()
	put(t, h.Paths.EnvFile("demo"), "written since")
	if err := c.Undo(); err != nil {
		t.Fatal(err)
	}
	has(t, h.Paths.EnvFile("demo"), "written since")
	has(t, h.dir("run.json"), "run")
	if markOf(t, h) == nil {
		t.Error("the mark went")
	}
}

// Row 23: git's entry goes and the folder moves with what it holds, only on
// git's two-way link; no git of the repository's runs.
func TestAMissionsWorktreeMoves(t *testing.T) {
	h, ctx := machine(t, "demo"), context.Background()
	repo := filepath.Join(t.TempDir(), "repo")
	git := func(dir string, args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@t"}, args...)...)
		cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	if err := os.MkdirAll(repo, 0o700); err != nil {
		t.Fatal(err)
	}
	git(repo, "init", "-q", "-b", "main")
	git(repo, "commit", "-q", "--allow-empty", "-m", "one")
	tree, copied := h.dir("change", "integration"), h.dir("change", "check-1")
	git(repo, "worktree", "add", "-q", "-b", "mission/change", tree)
	put(t, tree+"/draft.txt", "not committed")
	link, err := os.ReadFile(tree + "/.git")
	if err != nil {
		t.Fatal(err)
	}
	put(t, copied+"/.git", string(link)) // names the other's entry: not its own
	ran := filepath.Join(t.TempDir(), "ran")
	put(t, ran+".sh", "#!/bin/sh\ntouch "+ran+"\n")
	if err := os.Chmod(ran+".sh", 0o700); err != nil {
		t.Fatal(err)
	}
	git(repo, "config", "core.fsmonitor", ran+".sh")
	what := Copy{idX, copyA, "a:1"}
	marked(t, h, Mark{Copy: what})
	c, err := h.Begin(ctx, what, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Worktrees) != 1 || c.Worktrees[0].Branch != "mission/change" || len(c.Worktrees[0].Commit) != 40 {
		t.Fatalf("noted %+v", c.Worktrees)
	}
	if err := c.End(ctx, true); err != nil {
		t.Fatal(err)
	}
	gone(t, ran)
	has(t, c.Dir()+"/change/integration/draft.txt", "not committed")
	has(t, c.Dir()+"/change/check-1/.git", string(link))
	gone(t, c.Worktrees[0].Entry)
	git(repo, "config", "--unset", "core.fsmonitor")
	git(repo, "worktree", "add", "-q", h.dir("change", "integration"), "mission/change") // the branch is free
}

func TestSetApart(t *testing.T) {
	h := machine(t, "demo")
	rows(t, h, idX)
	untouched := another(t, h)
	if err := h.setApart(); err != nil {
		t.Fatal(err)
	}
	ds, _ := filepath.Glob(h.dir("past", "unknown-*"))
	if len(ds) != 1 {
		t.Fatalf("%v", ds)
	}
	has(t, ds[0]+"/run.json", "run")
	has(t, ds[0]+"/logs/demo-dispatch.log", "log")
	has(t, h.root("reviewer-auth", "demo", "foureyes.env"), "password") // else nobody logs in
	has(t, h.dir("history", idX, "cmd.jsonl"), "talk")
	gone(t, h.rules)
	gone(t, filepath.Join(h.cache, "agentbus", "onboarding-demo.key"))
	untouched()
	if err := h.setApart(); err != nil {
		t.Fatal(err)
	}
	if again, _ := filepath.Glob(h.dir("past", "unknown-*")); len(again) != 1 {
		t.Errorf("nothing to set apart, and a folder was made: %v", again)
	}
}

func TestSetAsideKeepsEachVersion(t *testing.T) {
	h := machine(t, "demo")
	f := filepath.Join(t.TempDir(), "roles.toml")
	if to, err := h.SetAside(idX, f); to != "" || err != nil {
		t.Errorf("of no file: %q %v", to, err)
	}
	var kept []string
	for _, text := range []string{"one", "two", "three"} {
		put(t, f, text)
		to, err := h.SetAside(idX, f)
		if err != nil {
			t.Fatal(err)
		}
		kept = append(kept, to)
	}
	for i, text := range []string{"one", "two", "three"} {
		has(t, kept[i], text)
	}
	if err := os.Mkdir(f+".d", 0o700); err != nil {
		t.Fatal(err)
	}
	if to, err := h.SetAside(idX, f+".d"); err == nil {
		t.Errorf("one that cannot be read: %q", to)
	}
}

func TestPastsAndFind(t *testing.T) {
	h, ctx := machine(t, "demo"), context.Background()
	rows(t, h, idX)
	put(t, h.dir("history", idY, "cmd.jsonl"), "alive elsewhere")
	marked(t, h, Mark{Copy: Copy{idX, copyA, "a:1"}, Earlier: []Copy{{idX, copyB, "b:1"}}})
	kinds := func(current string) string {
		t.Helper()
		ps, err := h.Pasts(bus.Life{ID: current})
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, p := range ps {
			if p.Size <= 0 {
				t.Errorf("%s has no size", p.ID)
			}
			out = append(out, p.ID[:1]+p.Kind+p.Note)
		}
		slices.Sort(out)
		return strings.Join(out, ",")
	}
	if got := kinds(idX); got != "2unknown" {
		t.Errorf("beside the current: %s", got)
	}
	if got := kinds(""); got != "1unknownthis machine serves it from a:1,2unknown" {
		t.Errorf("with no broker: %s", got)
	}
	for _, arg := range []string{"", "1111", waiting, "33333333", idX + "0"} {
		if f, err := h.Find(arg); err == nil {
			t.Errorf("%q found %+v", arg, f)
		}
	}
	f, err := h.Find(idY[:8])
	if err != nil || f.Marked || f.ID != idY || f.Begun != nil {
		t.Fatalf("%+v %v", f, err)
	}
	if f, err = h.Find(idX[:8]); err != nil || !f.Marked || f.Copy.Copy != copyA {
		t.Fatalf("%+v %v", f, err)
	}
	if _, err := h.Begin(ctx, f.Copy, f.M.Earlier, ""); err != nil {
		t.Fatal(err)
	}
	if got := kinds(idX); got != "1pastdelete not finished,2unknown" {
		t.Errorf("begun: %s", got)
	}
	if f, err = h.Find(idX); err != nil || f.Begun == nil {
		t.Fatalf("the close that began: %+v %v", f, err)
	}
	c, err := h.Close(ctx, f)
	if err != nil {
		t.Fatal(err)
	}
	has(t, c.Dir()+"/cache/onboarding.key", "key") // its earlier copy may need it
	has(t, h.dir("history", "status-2026-12-01.jsonl"), "old build's")
	if got := kinds(""); got != "1past,2unknown" {
		t.Errorf("closed: %s", got)
	}
}

func TestFindAMarkThatWaits(t *testing.T) {
	for _, c := range []struct{ copy, arg string }{{copyA, copyA[:8]}, {"", waiting}} {
		h := machine(t, "demo")
		put(t, h.dir("run.json"), "run")
		marked(t, h, Mark{Copy: Copy{Copy: c.copy, Broker: "a:1"}})
		s := Seen{Here: h, M: markOf(t, h), State: Anothers}
		if _, name := s.Other(); name != c.arg {
			t.Errorf("the refusal calls it %q, want %q", name, c.arg)
		}
		f, err := h.Find(c.arg)
		if err != nil || !f.Marked || f.ID != "" {
			t.Fatalf("%q: %+v %v", c.arg, f, err)
		}
		got, err := h.Close(context.Background(), f)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.HasPrefix(filepath.Base(got.Dir()), "unknown-") {
			t.Errorf("in %s", got.Dir())
		}
		has(t, got.Dir()+"/run.json", "run")
		if markOf(t, h) != nil {
			t.Error("the mark stays")
		}
	}
}
