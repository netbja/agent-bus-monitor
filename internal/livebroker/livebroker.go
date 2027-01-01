// Package livebroker keeps a test, and every program a test starts, off the native
// broker of the account it runs as: its folder holds the projects of this host, and its
// service serves them.
package livebroker

import (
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
		os.Setenv(Env, Paths(os.Getenv, above().binary))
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
// above it, when that environment is not this one's: all that is known to be live here,
// for it may know none of it there. nil outside a test run.
func Mark() []string {
	if !InTest() {
		return nil
	}
	live, err := known()
	if err != nil {
		return []string{Env + "=?"} // no value: everything is refused
	}
	return []string{Env + "=" + Value(live...)}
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

// known is all that is live for this process of a test run: the account's, what the
// processes above say, and the mark as it is now and as this process began.
func known() (live []string, err error) {
	up := above()
	live, err = account()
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
	slices.Sort(live)
	return slices.Compact(live), err
}

// Refuse is why this process may not use one of these, a live broker's folder, something
// in it, or its service: nil outside a test run.
func Refuse(these ...string) error {
	if !InTest() {
		return nil
	}
	live, err := known()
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
// which marks what it starts: a shell may replace itself, and the mark with it. Its first
// two words are `run --cap`, the rule of isCapRun (cmd/agentbus); its own name may be any,
// a build is often renamed.
func testRunner(path string) bool {
	b, _ := os.ReadFile(path)
	args := strings.Split(string(b), "\x00")
	if i := slices.Index(args, "--"); i >= 0 { // what follows is the command it runs
		args = args[:i]
	}
	return len(args) > 3 && args[1] == "run" && args[2] == "--cap" && slices.Contains(args[3:], "--test-broker")
}

// run is what the processes above this one say of the test run it is in.
type run struct {
	test   bool
	binary bool // a test binary is above: the home this one was given may be a test's
	live   []string
	err    error
}

var above = sync.OnceValue(func() run { return lineage("/proc", os.Getpid()) })

// lineage finds the test run that started pid, itself or through others, and what was
// live where it began, for a program whose test gave it an environment of its own: /proc
// has the one each process was started with. Linux alone has it. A sandbox hides it for
// those outside: the outermost one that can be read has what came in.
func lineage(proc string, pid int) (r run) {
	door, unread := started(proc, pid)
	marked, hidden := false, false
	var first []string // what the outermost test binary's names: go test gave it its own
	for hops := 0; hops < 256; hops++ {
		stat, err := os.ReadFile(filepath.Join(proc, strconv.Itoa(pid), "stat"))
		if err != nil {
			break
		}
		// The name, in parentheses, may hold anything: what follows the last one.
		var state string
		if _, err := fmt.Sscan(string(stat[strings.LastIndexByte(string(stat), ')')+1:]), &state, &pid); err != nil || pid <= 1 {
			break
		}
		dir := filepath.Join(proc, strconv.Itoa(pid))
		getenv, err := started(proc, pid)
		readable := err == nil
		if readable {
			door, unread = getenv, nil
		}
		exe, err := os.Readlink(filepath.Join(dir, "exe"))
		binary := err == nil && testBinary.MatchString(exe)
		r.binary = r.binary || binary
		switch {
		case readable && getenv(Env) != "":
			live, err := paths(getenv(Env))
			r.live, r.err = append(r.live, live...), errors.Join(r.err, err)
			r.test, marked, first = true, true, nil // it is in a marked run, and its home may be a test's
		case testRunner(filepath.Join(dir, "cmdline")):
			r.test, first = true, nil
			if readable {
				r.live = append(r.live, of(getenv)...)
			}
			hidden = hidden || !readable
		case binary:
			r.test = true
			if readable {
				first = of(getenv)
			}
			hidden = hidden || !readable
		}
	}
	r.live = append(r.live, first...)
	if hidden && !marked { // a mark below says what those hidden would
		r.live, r.err = append(r.live, of(door)...), errors.Join(r.err, unread)
	}
	return r
}

// started is the environment that process pid was started with.
func started(proc string, pid int) (getenv func(string) string, err error) {
	b, err := os.ReadFile(filepath.Join(proc, strconv.Itoa(pid), "environ"))
	return func(k string) string {
		for _, kv := range strings.Split(string(b), "\x00") {
			if v, ok := strings.CutPrefix(kv, k+"="); ok {
				return v
			}
		}
		return ""
	}, err
}
