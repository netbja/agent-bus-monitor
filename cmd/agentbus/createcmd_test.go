package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

type createWorld struct {
	*startWorld
	d      createDeps
	id     string // what the broker has
	claims []bool // each Claim's dry
}

func newCreateWorld(t *testing.T) *createWorld {
	w := &createWorld{startWorld: newStartWorld(t)}
	w.d = createDeps{startDeps: w.deps(), Holder: func(string) string { return "" },
		Lock: func(string) (func(), error) { return func() {}, nil },
		Claim: func(_ context.Context, _ string, dry bool) (string, string, error) {
			w.claims = append(w.claims, dry)
			before := w.id
			if !dry && w.id == "" {
				w.id = "id-1"
			}
			return before, w.id, nil
		}}
	w.d.Ancestor = func(context.Context) (string, error) { return "", nil }
	return w
}

func (w *createWorld) create(args ...string) int {
	w.out.Reset()
	w.err.Reset()
	return runCreate(context.Background(), "shop", args, w.d)
}

func (w *createWorld) template() string { return filepath.Join(w.projects, "shop.toml") }

// Who asks is checked three ways, each before anything is claimed or written;
// an ancestry that cannot be read is no person.
func TestCreateRefusesAnAgent(t *testing.T) {
	for name, set := range map[string]func(*createWorld){
		"its own name": func(w *createWorld) { w.env["AGENT_BUS_AGENT"] = "coder" },
		"under holder": func(w *createWorld) { w.d.Holder = func(string) string { return "the person's, under the holder" } },
		"an ancestor": func(w *createWorld) {
			w.d.Ancestor = func(context.Context) (string, error) { return "shop/coder", nil }
		},
		"cannot be told": func(w *createWorld) {
			w.d.Ancestor = func(context.Context) (string, error) { return "", errors.New("the broker is down") }
		},
	} {
		w := newCreateWorld(t)
		set(w)
		before := w.snapshot()
		if code := w.create(w.folder); code != 1 || w.err.Len() == 0 || len(w.claims) != 0 || w.snapshot() != before {
			t.Errorf("%s: exit %d, claims %v: %s", name, code, w.claims, w.err.String())
		}
	}
}

// A template that cannot be read, or that comes while create runs, is the
// person's: it stays as it is.
func TestCreateNeverWritesOverAFile(t *testing.T) {
	w := newCreateWorld(t)
	const mine = "working_dir = [broken\n"
	write(t, w.template(), mine)
	for _, args := range [][]string{{w.folder}, {w.folder, "--dry-run"}} {
		if code := w.create(args...); code != 1 || len(w.claims) != 0 {
			t.Errorf("%q over a template that cannot be read: exit %d, claims %v", args, code, w.claims)
		}
	}
	if b, _ := os.ReadFile(w.template()); string(b) != mine {
		t.Errorf("the template became %q", b)
	}

	w = newCreateWorld(t)
	const theirs = "# written by another command\n"
	claim := w.d.Claim
	w.d.Claim = func(ctx context.Context, p string, dry bool) (string, string, error) {
		write(t, w.template(), theirs)
		return claim(ctx, p, dry)
	}
	if code := w.create(w.folder); code != 1 || !strings.Contains(w.err.String(), "run it again") {
		t.Errorf("a template that came meanwhile: exit %d: %s", code, w.err.String())
	}
	if b, _ := os.ReadFile(w.template()); string(b) != theirs {
		t.Errorf("the template became %q", b)
	}
}

// A claim or a lock that fails writes no template; a template that could not
// be written is, by the next run, under the id already claimed.
func TestCreateThatStops(t *testing.T) {
	w := newCreateWorld(t)
	good := w.d
	w.d.Lock = func(string) (func(), error) { return nil, errors.New("held") }
	if code := w.create(w.folder); code != 1 || len(w.claims) != 0 {
		t.Errorf("without the lock: exit %d, claims %v", code, w.claims)
	}
	w.d = good
	w.d.Claim = func(context.Context, string, bool) (string, string, error) { return "", "", errors.New("no broker") }
	if code := w.create(w.folder); code != 1 {
		t.Errorf("without the claim: exit %d", code)
	}
	w.d = good
	away := w.projects + ".away"
	w.d.Claim = func(ctx context.Context, p string, dry bool) (string, string, error) { // the templates' folder goes meanwhile
		if err := errors.Join(os.Rename(w.projects, away), os.WriteFile(w.projects, nil, 0o600)); err != nil {
			t.Fatal(err)
		}
		return good.Claim(ctx, p, dry)
	}
	if code := w.create(w.folder); code != 1 || w.id == "" || !strings.Contains(w.err.String(), "run it again") {
		t.Errorf("without the template: exit %d, id %q: %s", code, w.id, w.err.String())
	}
	if err := errors.Join(os.Remove(w.projects), os.Rename(away, w.projects)); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(w.template()); !os.IsNotExist(err) {
		t.Errorf("a create that stopped left a template: %v", err)
	}
	w.d = good
	if code := w.create(w.folder); code != 0 || w.id != "id-1" {
		t.Errorf("run again: exit %d, id %q: %s", code, w.id, w.err.String())
	}
	if _, err := os.Stat(w.template()); err != nil {
		t.Error(err)
	}
}

// What the template is written from is looked for before the claim, and by a dry
// run too: without it neither says that create would work. A project that has
// its template needs none of it.
func TestCreateLooksForItsSourcesFirst(t *testing.T) {
	for name, set := range map[string]func(*createWorld){
		"no checkout": func(w *createWorld) { w.d.Repo = func() (string, error) { return "", errors.New("no checkout") } },
		"no roles.toml": func(w *createWorld) {
			w.d.ManifestPath = func() (string, error) { return "", errors.New("no manifest") }
		},
	} {
		w := newCreateWorld(t)
		set(w)
		before := w.snapshot()
		for _, args := range [][]string{{w.folder, "--dry-run"}, {w.folder}} {
			if code := w.create(args...); code != 1 || len(w.claims) != 0 || w.snapshot() != before || !strings.Contains(w.err.String(), "nothing done") {
				t.Errorf("%s, %q: exit %d, claims %v: %s", name, args, code, w.claims, w.err.String())
			}
		}
		w.writeTemplate("shop", completeTeam(w.m))
		if code := w.create(w.folder); code != 0 || len(w.claims) != 1 {
			t.Errorf("%s, a project with its template: exit %d, claims %v: %s", name, code, w.claims, w.err.String())
		}
	}
}

// -p names the project: a template named after the folder, or another project of
// the same folder, is not this one's, and says nothing of it.
func TestCreateReadsNoOtherProject(t *testing.T) {
	w := newCreateWorld(t)
	const broken = "working_dir = [broken\n"
	folder := filepath.Join(t.TempDir(), "zed") // the template of the folder's name does not parse
	if err := os.Mkdir(folder, 0o755); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(w.projects, "zed.toml"), broken)
	if code := w.create(folder); code != 0 || len(w.claims) != 1 {
		t.Errorf("exit %d, claims %v: %s", code, w.claims, w.err.String())
	}
	if b, _ := os.ReadFile(filepath.Join(w.projects, "zed.toml")); string(b) != broken {
		t.Errorf("zed's template became %q", b)
	}

	w = newCreateWorld(t)
	w.writeTemplate("other", completeTeam(w.m)[:1])
	if code := w.create(w.folder); code != 0 {
		t.Fatalf("exit %d: %s", code, w.err.String())
	}
	if team, err := rawTeam(w.template()); err != nil || teamKey(team) != teamKey(completeTeam(w.m)) {
		t.Errorf("the team %v, %v: want every boot role, not the other project's", team, err)
	}
}

// What --json says of each run, and that a dry run takes no lock and asks for a
// dry claim.
func TestCreateOutcomes(t *testing.T) {
	w := newCreateWorld(t)
	locks := 0
	w.d.Lock = func(string) (func(), error) { locks++; return func() {}, nil }
	for _, c := range []struct {
		args         []string
		outcome, id  string
		dry          bool
		locksByThen  int
		beforeTheRun func()
	}{
		{[]string{w.folder, "--json", "--dry-run"}, "planned", "", true, 0, nil},
		{[]string{w.folder, "--json"}, "created", "id-1", false, 1, nil},
		{[]string{w.folder, "--json"}, "unchanged", "id-1", false, 2, nil},
		{[]string{w.folder, "--json"}, "created", "id-1", false, 3, func() { w.id = "" }}, // start --save's template, no id yet
	} {
		if c.beforeTheRun != nil {
			c.beforeTheRun()
		}
		if code := w.create(c.args...); code != 0 {
			t.Fatalf("%q: exit %d: %s", c.args, code, w.err.String())
		}
		var r createResult
		if err := json.Unmarshal(w.out.Bytes(), &r); err != nil {
			t.Fatal(err)
		}
		want := createResult{1, "create", "shop", c.id, w.folder, w.template(), c.outcome}
		if r != want || w.claims[len(w.claims)-1] != c.dry || locks != c.locksByThen {
			t.Errorf("%q: %+v, want %+v; dry %v, locks %d", c.args, r, want, w.claims, locks)
		}
	}
}

func TestCreateUsage(t *testing.T) {
	w := newCreateWorld(t)
	for _, args := range [][]string{{w.folder, "more"}, {"--yes"}} {
		if code := w.create(args...); code != 2 {
			t.Errorf("%q: exit %d, want 2", args, code)
		}
	}
	w.d.BrokerGiven = true
	for _, args := range [][]string{{w.folder}, {w.folder, "--dry-run"}} {
		if code := w.create(args...); code != 2 || !strings.Contains(w.err.String(), "REDIS_URL") {
			t.Errorf("%q with a broker named: exit %d: %s", args, code, w.err.String())
		}
	}
	if len(w.claims) != 0 {
		t.Errorf("claims %v", w.claims)
	}
}

// main tells create of either option, in either place, before any connection.
func TestCreateBinaryTakesNoBroker(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "agentbus")
	if out, err := runOut("go", "build", "-o", bin, "."); err != nil {
		t.Fatalf("build: %v %s", err, out)
	}
	for _, k := range []string{"AGENT_BUS_AGENT", "AGENTBUS_TERM_ID", "REDIS_URL"} {
		t.Setenv(k, "")
	}
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_RUNTIME_DIR", t.TempDir())
	for _, args := range [][]string{{"--url", "redis://127.0.0.1:1", "-p", "shop", "create"}, {"-p", "shop", "create", "--url=redis://127.0.0.1:1"},
		{"-H", "127.0.0.1", "-p", "shop", "create"}, {"-p", "shop", "create", "--host", "127.0.0.1"}} {
		out, err := runOut(bin, args...)
		var ee *exec.ExitError
		if !errors.As(err, &ee) || ee.ExitCode() != 2 || !strings.Contains(string(out), "create takes no --url") {
			t.Errorf("%q: %v: %s", args, err, out)
		}
	}
}

// up <p> [<path>] and -p <p> up [<path>] are the same; the word after -p's up
// is a folder and never another project.
func TestNamedForUp(t *testing.T) {
	dirs := []string{"/src/demo", "here", "./here", "new", "recall", "broker"}
	for _, c := range []struct {
		project string
		args    []string
		want    string // "" for a refusal
	}{
		{"", []string{"demo", "/src/demo"}, "demo /src/demo"},
		{"", []string{"--yes"}, "--yes"}, // up refuses it: no project
		{"demo", nil, "demo"},
		{"demo", []string{"--yes"}, "demo --yes"},
		{"demo", []string{"/src/demo", "--yes"}, "demo /src/demo --yes"},
		{"demo", []string{"demo"}, "demo"},
		{"demo", []string{"demo", "/src/demo"}, "demo /src/demo"},
		{"here", []string{"here"}, "here ./here"}, // a folder of the project's name
		{"here", []string{"here", "/src/demo"}, "here /src/demo"},
		{"demo", []string{"other"}, ""},
		{"demo", []string{"other", "/src/demo"}, ""},
		{"demo", []string{"demo", "other"}, ""},
		// Every word is checked, wherever the options stand; an option's value is none.
		{"demo", []string{"--dry-run", "other"}, ""},
		{"demo", []string{"--as", "charlie", "other"}, ""},
		{"demo", []string{"/src/demo", "--yes", "other"}, ""},
		{"demo", []string{"/src/demo", "here"}, ""}, // two folders
		{"demo", []string{"--yes", "demo"}, "demo --yes"},
		{"demo", []string{"--yes", "demo", "--as", "charlie", "/src/demo"}, "demo --yes --as charlie /src/demo"},
		{"demo", []string{"--as", "a", "--escalate-to", "b", "--reload", "on", "--session", "c", "--roles", "d", "/src/demo"},
			"demo --as a --escalate-to b --reload on --session c --roles d /src/demo"},
		// bootstrap reads these three words as verbs: a folder is passed as a path.
		{"demo", []string{"new"}, "demo ./new"},
		{"demo", []string{"--yes", "recall"}, "demo --yes ./recall"},
		{"demo", []string{"demo", "broker"}, "demo ./broker"},
		{"demo", []string{"/src/demo", "new"}, ""},
	} {
		got, err := namedForUp(c.project, slices.Clone(c.args), func(p string) bool { return slices.Contains(dirs, p) })
		if (err != nil) != (c.want == "") || strings.Join(got, " ") != c.want {
			t.Errorf("-p %q up %q: %q, %v; want %q", c.project, c.args, got, err, c.want)
		}
	}
}

func TestNamedForDown(t *testing.T) {
	for _, c := range []struct {
		project string
		args    []string
		want    string
		refused bool
	}{
		{"", []string{"demo"}, "demo", false}, {"", nil, "", false}, {"demo", nil, "demo", false}, {"demo", []string{"demo"}, "demo", false},
		{"demo", []string{"other"}, "", true}, {"demo", []string{"demo", "x"}, "demo x", false}, // down's own usage
	} {
		got, err := namedForDown(c.project, c.args)
		if (err != nil) != c.refused || strings.Join(got, " ") != c.want {
			t.Errorf("-p %q down %q: %q, %v; want %q", c.project, c.args, got, err, c.want)
		}
	}
}
