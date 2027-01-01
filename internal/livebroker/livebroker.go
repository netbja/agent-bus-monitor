// Package livebroker keeps a test, and every program a test starts, off the native
// broker of the account it runs as: its folder holds the projects of this host, and its
// service serves them.
package livebroker

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
)

// Env names the paths a test must not reach, as Value writes them. Set, it says that this
// process is part of a test run. Not a setting: `agentbus run --test-broker` and a test
// binary set it for what they start.
const Env = "AGENTBUS_TEST_LIVE_BROKER"

// ErrLive is the refusal.
var ErrLive = errors.New("this is a test run, and that is the live native broker of this account: give the test a home of its own (HOME, XDG_DATA_HOME)")

// Value is paths as Env holds them: a path may have any character.
func Value(paths ...string) string {
	b, err := json.Marshal(paths)
	if err != nil {
		return "?" // no value: everything is refused
	}
	return string(b)
}

func paths(value string) (out []string, err error) {
	if err := json.Unmarshal([]byte(value), &out); err != nil {
		return nil, fmt.Errorf("%s: %w", Env, err)
	}
	for _, p := range out {
		if !filepath.IsAbs(p) {
			return nil, fmt.Errorf("%s: %q is not an absolute path", Env, p)
		}
	}
	return out, nil
}

// A test binary marks itself before any test moves its home, for the programs it starts.
func init() {
	if testing.Testing() && os.Getenv(Env) == "" {
		os.Setenv(Env, Paths(os.Getenv, above().test))
	}
	began = os.Getenv(Env)
}

// began is Env as this process began: a test that clears it is in the same run still.
var began string

// InTest is whether this process is part of a test run.
func InTest() bool {
	return os.Getenv(Env) != "" || began != "" || testing.Testing() || above().test
}

// folder is the broker's in the home getenv names, "" when it names none.
func folder(getenv func(string) string) string {
	return in(getenv, "XDG_DATA_HOME", ".local/share", "agentbus/broker")
}

func in(getenv func(string) string, xdg, def, path string) string {
	if d := getenv(xdg); filepath.IsAbs(d) {
		return filepath.Join(d, path)
	}
	if h := getenv("HOME"); filepath.IsAbs(h) {
		return filepath.Join(h, def, path)
	}
	return ""
}

// of is what the broker has in the home getenv names: its folder, and what its service
// is found by, with each manager (a test in service and one in holder hold the names).
func of(getenv func(string) string) (out []string) {
	for _, p := range []string{
		folder(getenv),
		in(getenv, "XDG_CONFIG_HOME", ".config", "systemd/user/agentbus-broker.service"),
		in(getenv, "XDG_STATE_HOME", ".local/state", "agentbus/broker-supervisor.lock"),
		in(getenv, "", "Library/LaunchAgents", "dev.agentbus.broker.plist"),
	} {
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

// Home is whether getenv leads this test run to a live broker: its home is not the
// test's own.
func Home(getenv func(string) string) bool {
	d := folder(getenv)
	return d == "" || Refuse(d) != nil
}

// Paths is Env's value for what a process with getenv starts: the account's, those of the
// run this process is in, and those getenv names. Not the latter in a test (inTest), whose
// home may be its own.
func Paths(getenv func(string) string, inTest bool) string {
	if v := getenv(Env); v != "" {
		return v
	}
	up := above()
	if up.err != nil {
		return "?"
	}
	out := append([]string{}, up.live...)
	if d, err := account(); err == nil {
		out = append(out, d...)
	}
	if !inTest {
		out = append(out, of(getenv)...)
	}
	return Value(out...)
}

// Mark is the entry of Env for the environment of a program that outlives the processes
// above it, when that environment is not this one's: nil outside a test run.
func Mark() []string {
	if !InTest() {
		return nil
	}
	return []string{Env + "=" + cmp.Or(os.Getenv(Env), began, Paths(os.Getenv, true))}
}

// account is what the broker has in the home of the user's account, whatever HOME says.
var account = sync.OnceValues(func() ([]string, error) {
	u, err := user.Current()
	if err != nil {
		return nil, err
	}
	if !filepath.IsAbs(u.HomeDir) {
		return nil, errors.New("the account has no home directory")
	}
	return of(func(k string) string { return map[string]string{"HOME": u.HomeDir}[k] }), nil
})

// Refuse is why this process may not use one of these, a live broker's folder, something
// in it, or its service: nil outside a test run.
func Refuse(these ...string) error {
	if !InTest() {
		return nil
	}
	up := above()
	live, err := account()
	live = append(append([]string{}, live...), up.live...)
	for _, env := range []string{os.Getenv(Env), began} {
		if env != "" {
			named, eerr := paths(env)
			live, err = append(live, named...), errors.Join(err, eerr)
		}
	}
	if began == "" { // else the mark it began with says what the processes above would
		err = errors.Join(err, up.err)
	}
	if err != nil {
		return fmt.Errorf("%s: this is a test run, and what the live broker has is unknown: %w", strings.Join(these, ", "), err)
	}
	for _, path := range these {
		for _, l := range live {
			if within(path, l) {
				return fmt.Errorf("%s: %w", path, ErrLive)
			}
		}
	}
	return nil
}

// within is whether path is dir or in it, by name or through a link.
func within(path, dir string) bool {
	path, dir = filepath.Clean(path), filepath.Clean(dir)
	there, err := os.Stat(dir)
	for p := path; ; p = filepath.Dir(p) {
		if p == dir {
			return true
		}
		if err == nil {
			if here, err := os.Stat(p); err == nil && os.SameFile(here, there) {
				return true
			}
		}
		if p == filepath.Dir(p) {
			return false
		}
	}
}

// testBinary is the name go test gives a package's test binary.
var testBinary = regexp.MustCompile(`\.test( \(deleted\))?$`)

// testRunner is whether the command line at path is that of `agentbus run --test-broker`,
// which marks what it starts: a shell may replace itself, and the mark with it.
func testRunner(path string) bool {
	b, _ := os.ReadFile(path)
	args := strings.Split(string(b), "\x00")
	if i := slices.Index(args, "--"); i >= 0 { // what follows is the command it runs
		args = args[:i]
	}
	i := slices.Index(args, "run")
	return i > 0 && slices.Contains(args[i:], "--test-broker")
}

// run is what the processes above this one say of the test run it is in.
type run struct {
	test bool
	live []string
	err  error
}

var above = sync.OnceValue(func() run { return lineage("/proc", os.Getppid()) })

// lineage finds the test run that started pid's child, itself or through others, and what
// was live where it began, for a program whose test gave it an environment of its own:
// /proc has the one each process above was started with. Linux alone has it.
func lineage(proc string, pid int) (r run) {
	var first run // the outermost test binary's, which go test gave its own environment
	marked := false
	for hops := 0; pid > 1 && hops < 256; hops++ {
		dir := filepath.Join(proc, strconv.Itoa(pid))
		b, unread := os.ReadFile(filepath.Join(dir, "environ"))
		getenv := func(k string) string {
			for _, kv := range strings.Split(string(b), "\x00") {
				if v, ok := strings.CutPrefix(kv, k+"="); ok {
					return v
				}
			}
			return ""
		}
		exe, err := os.Readlink(filepath.Join(dir, "exe"))
		if v := getenv(Env); v != "" {
			live, err := paths(v)
			r.test, r.live, r.err, marked = true, append(r.live, live...), errors.Join(r.err, err), true
			first = run{} // it is in a marked run, and its home may be a test's
		} else if testRunner(filepath.Join(dir, "cmdline")) {
			r.test, r.live = true, append(r.live, of(getenv)...)
			if !marked { // the mark below came from it; a sandbox hides the environment of those outside
				r.err = errors.Join(r.err, unread)
			}
			first = run{}
		} else if err == nil && testBinary.MatchString(exe) {
			first = run{test: true, live: of(getenv)}
			if !marked {
				first.err = unread
			}
		}
		stat, err := os.ReadFile(filepath.Join(dir, "stat"))
		if err != nil {
			break
		}
		// The name, in parentheses, may hold anything: what follows the last one.
		var state string
		if _, err := fmt.Sscan(string(stat[strings.LastIndexByte(string(stat), ')')+1:]), &state, &pid); err != nil {
			break
		}
	}
	return run{test: r.test || first.test, live: append(r.live, first.live...), err: errors.Join(r.err, first.err)}
}
