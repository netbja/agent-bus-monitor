// Package testhomes makes the folder a test binary uses in place of the
// host's own (its settings, state and cache), so that none is left behind.
// Only tests use it.
package testhomes

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"time"
)

// goTestDir is the folder go test builds a package's test binary in.
var goTestDir = regexp.MustCompile(`/go-build[0-9]+/b[0-9]+$`)

// place is where the binary exe makes its folder: beside itself when go test
// built it, since go test removes that folder when it ends, else "" (the
// temporary folder), as for a binary of go test -c.
func place(exe string) string {
	if dir := filepath.Dir(exe); goTestDir.MatchString(dir) {
		return dir
	}
	return ""
}

// New makes the folder and returns what removes it, for the end of TestMain.
// A test that runs its own binary again as a helper needs nothing more: a
// helper that ends in os.Exit, or is killed, never reaches the end of its
// TestMain, and its folder goes with go test's.
func New(prefix string) (dir string, remove func() error, err error) {
	exe, err := os.Executable()
	if err != nil {
		return "", nil, err
	}
	if dir, err = os.MkdirTemp(place(exe), prefix); err != nil {
		return "", nil, err
	}
	return dir, func() error { return removeAll(dir) }, nil
}

// removeAll removes dir, the folders a tool left read-only included. A
// process a test started may still write there as it ends: it is tried again
// for 2 seconds.
func removeAll(dir string) error {
	for end := time.Now().Add(2 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		_ = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
			if d != nil && d.IsDir() { // never a link: its target is not ours
				_ = os.Chmod(p, 0o700)
			}
			return nil
		})
		err := os.RemoveAll(dir)
		if err == nil || time.Now().After(end) {
			return err
		}
	}
}
