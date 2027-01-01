// Package livebroker keeps a test, and every program a test starts, off the native
// broker of the account it runs as: its folder holds the projects of this host.
package livebroker

import (
	"errors"
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
)

// Env names the folders a test must not reach, as a PATH does. Set, it says that this
// process is part of a test run. Not a setting: `agentbus run --test-broker` and a test
// binary set it for what they start.
const Env = "AGENTBUS_TEST_LIVE_BROKER"

// ErrLive is the refusal.
var ErrLive = errors.New("this is a test run, and that is the live native broker of this account: give the test a home of its own (HOME, XDG_DATA_HOME)")

// under is the broker's folder in a data home.
func under(dataHome string) string { return filepath.Join(dataHome, "agentbus", "broker") }

// A test binary marks itself before any test moves its home, for the programs it starts.
func init() {
	if testing.Testing() && os.Getenv(Env) == "" {
		os.Setenv(Env, Folders(os.Getenv, startedByTest()))
	}
}

// named is the folder getenv leads to, "" when it names no home.
func named(getenv func(string) string) string {
	if d := getenv("XDG_DATA_HOME"); filepath.IsAbs(d) {
		return under(d)
	}
	if h := getenv("HOME"); filepath.IsAbs(h) {
		return under(filepath.Join(h, ".local", "share"))
	}
	return ""
}

// Home is whether getenv leads this test run to a live broker: its home is not the
// test's own.
func Home(getenv func(string) string) bool {
	d := named(getenv)
	return d == "" || Refuse(d) != nil
}

// Folders is Env's value for what a process with getenv starts: the account's folder,
// and the one getenv names. Not the latter in a test (inTest), whose home may be its own.
func Folders(getenv func(string) string, inTest bool) string {
	if v := getenv(Env); v != "" {
		return v
	}
	var out []string
	if d, err := account(); err == nil {
		out = append(out, d)
	}
	if !inTest {
		if d := named(getenv); d != "" {
			out = append(out, d)
		}
	}
	if len(out) == 0 {
		return "?" // still a test run
	}
	return strings.Join(out, string(filepath.ListSeparator))
}

// account is the folder in the home of the user's account, whatever HOME says.
var account = sync.OnceValues(func() (string, error) {
	u, err := user.Current()
	if err != nil {
		return "", err
	}
	if !filepath.IsAbs(u.HomeDir) {
		return "", errors.New("the account has no home directory")
	}
	return under(filepath.Join(u.HomeDir, ".local", "share")), nil
})

// Refuse is why this process may not use path, a live broker's folder or something in
// it: nil outside a test run.
func Refuse(path string) error {
	env := os.Getenv(Env)
	if env == "" && !testing.Testing() && !startedByTest() {
		return nil
	}
	live := filepath.SplitList(env)
	d, err := account()
	if err != nil {
		return fmt.Errorf("%s: this is a test run, and the live broker's folder is unknown: %w", path, err)
	}
	for _, dir := range append(live, d) {
		if within(path, dir) {
			return fmt.Errorf("%s: %w", path, ErrLive)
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

// startedByTest is whether a test binary started this process, itself or through others.
// It finds a program whose test gave it an environment without Env. Linux alone says it.
var startedByTest = sync.OnceValue(func() bool {
	pid := os.Getppid()
	for hops := 0; pid > 1 && hops < 256; hops++ {
		if exe, err := os.Readlink(fmt.Sprintf("/proc/%d/exe", pid)); err == nil && testBinary.MatchString(exe) {
			return true
		}
		b, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
		if err != nil {
			return false
		}
		// The name, in parentheses, may hold anything: what follows the last one.
		stat := string(b)
		var state string
		if _, err := fmt.Sscan(stat[strings.LastIndexByte(stat, ')')+1:], &state, &pid); err != nil {
			return false
		}
	}
	return false
})
