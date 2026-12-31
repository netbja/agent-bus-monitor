package rolecfg

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// The acceptance tests (tests/acceptance/pushlock) drive the lock through the
// built launcher and real git. These hold what they do not reach.

func TestMayHoldSecret(t *testing.T) {
	for address, want := range map[string]bool{
		"https://h/o/r.git":           false,
		"git@h:o/r.git":               false,
		"h:o/r.git":                   false,
		"ssh://git@h:2222/o/r.git":    false,
		"ssh://h/o/r.git":             false,
		"/home/me@corp/what?/r.git":   false, // a path on this machine
		"file:///home/me@corp/r.git":  false,
		"../me@corp/r.git":            false,
		"/x/a://tok@b/r.git":          false,
		"https://tok@h/o/r.git":       true,
		"https://git@h/o/r.git":       true, // git is a login over ssh alone
		"https:/tok@h/o/r.git":        true,
		"file://tok@h/o/r.git":        true,
		"SSH://git@h/o/r.git":         true, // not a form git reads
		"git+ssh://git@h/o/r.git":     true,
		"ext::https://tok@h/o/r.git":  true,
		"ext::helper --token tok h":   true, // a command line
		"ext-helper::h --token tok":   true, // every name git takes for a helper
		"my.helper::h --token tok":    true,
		"a+b::h --token tok":          true,
		"9p::h --token tok":           true,
		"::h --token tok":             true,
		"git@[::1]:o/r.git":           false,
		"git@h:tok@x/r.git":           true,
		"https://h/o/r.git?token=tok": true,
		"h:o/r.git?tok":               true,
	} {
		if got := mayHoldSecret(address); got != want {
			t.Errorf("%s: %v, want %v", address, got, want)
		}
	}
}

func TestUsualSpellings(t *testing.T) {
	hosted := func(h, p string) []string {
		return []string{"https://" + h + "/" + p, "ssh://git@" + h + "/" + p, "git@" + h + ":" + p}
	}
	for address, want := range map[string][]string{
		"https://H/o/r":              hosted("h", "o/r.git"),
		"ssh://git@h:2222/a/b/r.git": hosted("h", "a/b/r.git"),
		"ssh://git@[::1]/o/r.git":    hosted("[::1]", "o/r.git"),
		"h:r.git":                    nil, // no owner
		"../r.git":                   {"/work/r.git", "file:///work/r.git"},
		"file:///x/a%20b/r.git":      {"/x/a b/r.git", "file:///x/a b/r.git"},
		"/x/r.git/":                  {"/x/r.git", "file:///x/r.git"},
		"/x/r":                       nil, // would stop /x/r-docs.git too
		"file://host/x/r.git":        nil,
	} {
		if got := usualSpellings(address, "/work/demo"); !slices.Equal(got, want) {
			t.Errorf("%s: %q, want %q", address, got, want)
		}
	}
}

func lockEnv(kv ...string) *envMap { return newEnv(append([]string{"A=1"}, kv...)) }

// Strip takes the lock wherever it sits, and nothing else.
func TestStripPushLock(t *testing.T) {
	const k, v = "GIT_CONFIG_KEY_", "GIT_CONFIG_VALUE_"
	for name, c := range map[string]struct{ in, want []string }{
		"nothing":          {nil, nil},
		"the person's own": {[]string{"GIT_CONFIG_COUNT=1", k + "0=a.b", v + "0=c"}, []string{"GIT_CONFIG_COUNT=1", k + "0=a.b", v + "0=c"}},
		"a zero count":     {[]string{"GIT_CONFIG_COUNT=0"}, []string{"GIT_CONFIG_COUNT=0"}},
		"the lock alone":   {[]string{"GIT_CONFIG_COUNT=2", k + "0=" + lockPush, v + "0=x", k + "1=" + lockFetch, v + "1=y"}, nil},
		"between two": {[]string{"GIT_CONFIG_COUNT=3", k + "0=a.b", v + "0=c", k + "1=" + lockPush, v + "1=x", k + "2=d.e", v + "2=f"},
			[]string{"GIT_CONFIG_COUNT=2", k + "0=a.b", v + "0=c", k + "1=d.e", v + "1=f"}},
		"past a tool's own count": {[]string{"GIT_CONFIG_COUNT=1", k + "0=a.b", v + "0=c", k + "1=" + lockPush, v + "1=x"},
			[]string{"GIT_CONFIG_COUNT=1", k + "0=a.b", v + "0=c"}},
		"a count git refuses": {[]string{"GIT_CONFIG_COUNT=abc", k + "0=a.b", v + "0=c"}, []string{"GIT_CONFIG_COUNT=abc", k + "0=a.b", v + "0=c"}},
	} {
		e := lockEnv(c.in...)
		stripPushLock(e)
		got, want := e.list(), append([]string{"A=1"}, c.want...)
		slices.Sort(got)
		slices.Sort(want)
		if !slices.Equal(got, want) {
			t.Errorf("%s: %q, want %q", name, got, want)
		}
	}
}

// lockRepo is a repository with the given config, and an environment whose git
// reads no config of this machine.
func lockRepo(t *testing.T, config ...[2]string) (string, *envMap) {
	t.Helper()
	dir := t.TempDir()
	env := []string{"PATH=" + os.Getenv("PATH"), "HOME=" + t.TempDir(), "GIT_CONFIG_NOSYSTEM=1"}
	for _, args := range append([][]string{{"init", "-q"}}, func() (out [][]string) {
		for _, kv := range config {
			out = append(out, []string{"config", "--add", kv[0], kv[1]})
		}
		return out
	}()...) {
		c := exec.Command("git", append([]string{"-C", dir}, args...)...)
		c.Env = env
		if out, err := c.CombinedOutput(); err != nil {
			t.Fatalf("git %q: %v\n%s", args, err, out)
		}
	}
	return dir, newEnv(env)
}

// An empty address is git's way to forget those before it. As a rule it would
// be a prefix of every address, and stop a push anywhere.
func TestAnEmptyAddressIsNoRule(t *testing.T) {
	dir, e := lockRepo(t, [2]string{"remote.o.url", "https://h/old/r.git"}, [2]string{"remote.o.url", ""}, [2]string{"remote.o.url", "https://h/o/r.git"})
	rules, _ := applyPushLock(dir, e)
	if len(rules) == 0 {
		t.Fatal("no rule")
	}
	for _, r := range rules {
		if r.value == "" || strings.Contains(r.value, "old") {
			t.Errorf("rule %q", r)
		}
	}
}

// A remote named by a setting of the person's for every repository, with no
// address here, is nothing to lock.
func TestARemoteWithoutAnAddress(t *testing.T) {
	dir, e := lockRepo(t, [2]string{"remote.origin.prune", "true"})
	if rules, open := applyPushLock(dir, e); rules != nil || open != nil {
		t.Errorf("rules %q, open %q", rules, open)
	}
}

// A rule that would change a fetch is dropped, its remote reported, and the
// others stay locked (§3.4). Git fetches a remote with no url from its name.
func TestAFetchThatWouldChange(t *testing.T) {
	dir, e := lockRepo(t, [2]string{"remote.r.git.pushurl", "r.git"}, [2]string{"remote.o.url", "https://h/o/r.git"})
	rules, open := applyPushLock(dir, e)
	if len(open) != 1 || open[0].name != "r.git" {
		t.Errorf("open: %q", open)
	}
	if len(rules) == 0 || slices.ContainsFunc(rules, func(r gitEntry) bool { return r.key != lockPush }) {
		t.Errorf("rules: %q", rules)
	}
}

// git remote get-url refuses a remote that only the person's own config, or
// the environment, names, though git push takes it: that one is reported, with
// no rule on its pushurl, whose effect on a fetch cannot be seen; the others stay locked.
func TestARemoteOfThePersonsConfig(t *testing.T) {
	for where, set := range map[string]func(e *envMap){
		"global": func(e *envMap) {
			home, _ := e.get("HOME")
			must(t, os.WriteFile(filepath.Join(home, ".gitconfig"), []byte("[remote \"backup\"]\n\turl = https://h/o/b.git\n\tpushurl = git@h:o/b.git\n"), 0o600))
		},
		"environment": func(e *envMap) {
			setGitEntries(e, []gitEntry{{"remote.backup.url", "https://h/o/b.git"}, {"remote.backup.pushurl", "git@h:o/b.git"}})
		},
	} {
		dir, e := lockRepo(t, [2]string{"remote.origin.url", "https://h/o/r.git"}, [2]string{"remote.origin.pushurl", "git@h:o/r.git"})
		set(e)
		rules, open := applyPushLock(dir, e)
		if len(open) != 1 || open[0].name != "backup" {
			t.Errorf("%s: open %q", where, open)
		}
		if !slices.Contains(rules, gitEntry{lockFetch, "git@h:o/r.git"}) || slices.Contains(rules, gitEntry{lockFetch, "git@h:o/b.git"}) {
			t.Errorf("%s: rules %q", where, rules)
		}
		out, _ := lockGit{ctx: t.Context(), bin: "git", dir: dir}.run(e, "remote", "get-url", "--push", "origin")
		if !strings.HasPrefix(out, pushLockTarget) {
			t.Errorf("%s: a push to origin goes to %q", where, out)
		}
	}
}

// Any other failure of the same call is git failing: no lock, one line, and
// no remote blamed for it.
func TestGetURLThatFails(t *testing.T) {
	dir, e := lockRepo(t, [2]string{"remote.origin.url", "https://h/o/r.git"})
	real, err := exec.LookPath("git")
	must(t, err)
	bin := t.TempDir()
	must(t, os.WriteFile(filepath.Join(bin, "git"), []byte("#!/bin/sh\ncase \"$*\" in *get-url*) exit 128;; esac\nexec '"+real+"' \"$@\"\n"), 0o700))
	e.set("PATH", bin)
	rules, open := applyPushLock(dir, e)
	if _, set := e.get("GIT_CONFIG_COUNT"); rules != nil || set || len(open) != 1 || open[0] != (openRemote{"", "git failed"}) {
		t.Errorf("rules %q, open %q", rules, open)
	}
}

// A pushurl that cannot be locked leaves another remote's locked.
func TestOnePushurlOpenAnotherLocked(t *testing.T) {
	dir, e := lockRepo(t, [2]string{"remote.a.url", "https://h/o/a.git"}, [2]string{"remote.a.pushurl", "https://h/o/a.git"},
		[2]string{"remote.b.url", "https://h/o/b.git"}, [2]string{"remote.b.pushurl", "git@h:o/b.git"})
	rules, open := applyPushLock(dir, e)
	if len(open) != 1 || open[0].name != "a" {
		t.Errorf("open: %q", open)
	}
	if !slices.Contains(rules, gitEntry{lockFetch, "git@h:o/b.git"}) {
		t.Errorf("rules: %q", rules)
	}
}

// A repository git refuses to read is a failure, not a folder with nothing to lock.
func TestAConfigGitCannotRead(t *testing.T) {
	dir, e := lockRepo(t, [2]string{"remote.o.url", "https://h/o/r.git"})
	must(t, os.WriteFile(filepath.Join(dir, ".git", "config"), []byte("[remote\n"), 0o600))
	before := e.list()
	rules, open := applyPushLock(dir, e)
	if rules != nil || len(open) != 1 || open[0].name != "" || !slices.Equal(e.list(), before) {
		t.Errorf("rules %q, open %q, env %q", rules, open, e.list())
	}
}

// GIT_DIR in the launcher's environment names another repository than the folder's.
func TestTheLockIsOfTheFolder(t *testing.T) {
	dir, e := lockRepo(t, [2]string{"remote.o.url", "https://h/o/here.git"})
	other, _ := lockRepo(t, [2]string{"remote.o.url", "https://h/o/other.git"})
	e.set("GIT_DIR", filepath.Join(other, ".git"))
	if rules, _ := applyPushLock(dir, e); len(rules) == 0 || rules[0].value != "https://h/o/here.git" {
		t.Errorf("rules %q", rules)
	}
}

// Codex reads a -c value as TOML, and its arguments as UTF-8.
func TestCodexLockArgs(t *testing.T) {
	l := func(path string) pushLock { return pushLock{rules: []gitEntry{{lockPush, path}}, alone: true} }
	got := l("/x/\U0001F600 \"q\"\\.git").codexArgs("codex")
	if want := `shell_environment_policy.set.GIT_CONFIG_VALUE_0="/x/` + "\U0001F600" + ` \"q\"\\.git"`; len(got) != 6 || got[4] != "-c" || got[5] != want {
		t.Errorf("args %q", got)
	}
	if got := l("/x/\xff.git").codexArgs("codex"); got != nil {
		t.Errorf("a path that is not UTF-8: %q", got)
	}
	if got := l("/x.git").codexArgs("grok"); got != nil {
		t.Errorf("another client: %q", got)
	}
}

const lockMaster = "\n[roles.master]\ntier = \"boot\"\ndelivers = true\n"

// Codex's note that a push is not denied goes only when every remote is
// locked; and a dry run prints the command the launch would run.
func TestTheCodexNoteAndTheLock(t *testing.T) {
	f := newLaunchFixture(t)
	dir, _ := lockRepo(t, [2]string{"remote.origin.url", "https://h/o/r.git"})
	withLaunchDir(t, dir)
	const note = "is not denied for codex"
	m := f.config("codex", "", lockMaster, "")
	_, said, err := f.launch(m, "coder")
	must(t, err)
	if strings.Contains(said, note) || strings.Contains(said, "is not locked") {
		t.Errorf("locked: %s", said)
	}
	out, _, err := f.launch(m, "coder", "AGENT_LAUNCH_DRYRUN=1")
	must(t, err)
	if !strings.Contains(out, "shell_environment_policy.set.GIT_CONFIG_COUNT=") {
		t.Errorf("dry run: %s", out)
	}
	if b, err := exec.Command("git", "-C", dir, "config", "remote.fork.url", "https://tok@h/o/fork.git").CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, b)
	}
	_, said, err = f.launch(m, "coder")
	must(t, err)
	if !strings.Contains(said, note) || !strings.Contains(said, "a push to fork is not locked for coder: ") || strings.Contains(said, "tok@") {
		t.Errorf("one remote open: %s", said)
	}
}

// kimi-cli is not locked, and its own note says it all: no second line.
func TestKimiKeepsItsOneNote(t *testing.T) {
	f := newLaunchFixture(t)
	dir, _ := lockRepo(t, [2]string{"remote.origin.url", "https://h/o/r.git"})
	withLaunchDir(t, dir)
	_, said, err := f.launch(f.config("kimi-cli", "", lockMaster, ""), "coder")
	must(t, err)
	if !strings.Contains(said, "is not denied for kimi-cli") || strings.Contains(said, "is not locked") || strings.Contains(strings.Join(f.execEnv, "\n"), pushLockTarget) {
		t.Errorf("said %s, env %q", said, f.execEnv)
	}
}

// A client the lock was not tried on gets none, and one line, when there is
// something to lock.
func TestAnotherAdapterIsNotLocked(t *testing.T) {
	f := newLaunchFixture(t)
	f.fake("extra", "#!/bin/sh\nexit 0\n")
	must(t, os.WriteFile(f.manifest, []byte("schema_version = 2\n[defaults]\nprofile = \"main\"\n[adapters.extra]\nexecutable = \"bin/extra\"\n[profiles.main]\nclient = \"extra\"\nprovider = \"p\"\nmodel = \"m\"\n[roles.coder]\ntier = \"boot\"\n"+lockMaster), 0o644))
	m, err := Load(f.manifest)
	must(t, err)
	_, said, err := f.launch(m, "coder")
	must(t, err)
	if strings.Contains(said, "is not locked") {
		t.Errorf("no repository: %s", said)
	}
	dir, _ := lockRepo(t, [2]string{"remote.origin.url", "https://h/o/r.git"})
	withLaunchDir(t, dir)
	_, said, err = f.launch(m, "coder")
	must(t, err)
	if strings.Count(said, "is not locked for coder: ") != 1 || strings.Contains(strings.Join(f.execEnv, "\n"), pushLockTarget) {
		t.Errorf("said %s, env %q", said, f.execEnv)
	}
}
