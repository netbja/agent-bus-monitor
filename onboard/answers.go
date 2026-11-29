package onboard

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"
)

// The person's answers, local (onboarding §5.5): state.json holds each
// answered topic's reply id and a MAC of its said under a key that never
// leaves this machine. A plain SHA-256 of a short answer is guessable; a
// keyed MAC is not, so a copy of the repository elsewhere cannot test
// guesses. The key file is readable by the local user, and so by agents
// (§13): it protects the words from the repository's readers only.

// KeySize is the key's length: 32 random bytes.
const KeySize = 32

// CacheDir is os.UserCacheDir read through getenv (busmon's caches live
// there too): $XDG_CACHE_HOME or ~/.cache on Linux and the other Unixes,
// ~/Library/Caches on macOS.
func CacheDir(getenv func(string) string) (string, error) {
	if runtime.GOOS == "darwin" {
		if h := getenv("HOME"); h != "" {
			return filepath.Join(h, "Library", "Caches"), nil
		}
		return "", errors.New("$HOME is not set")
	}
	if d := getenv("XDG_CACHE_HOME"); d != "" {
		if !filepath.IsAbs(d) {
			return "", errors.New("$XDG_CACHE_HOME is a relative path")
		}
		return d, nil
	}
	if h := getenv("HOME"); h != "" {
		return filepath.Join(h, ".cache"), nil
	}
	return "", errors.New("neither $XDG_CACHE_HOME nor $HOME is set")
}

// KeyPath is the project's key file under the cache directory.
func KeyPath(cacheDir, project string) string {
	return filepath.Join(cacheDir, "agentbus", "onboarding-"+project+".key")
}

// LoadKey reads the key at path, creating it first when absent: 32 random
// bytes, mode 0600, written to a temporary file and linked into place, so
// the file appears whole and only once (two processes never make two keys:
// the second's link fails with EEXIST and it reads the first's). A key that
// is not a regular file, is readable by group or others, or is not 32 bytes
// is refused, never replaced.
func LoadKey(path string) ([]byte, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	if _, err := os.Lstat(path); errors.Is(err, fs.ErrNotExist) {
		if err := createKey(path); err != nil && !errors.Is(err, fs.ErrExist) {
			return nil, err
		}
	} else if err != nil {
		return nil, err
	}
	fi, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	switch {
	case !fi.Mode().IsRegular():
		return nil, fmt.Errorf("the onboarding key %s is not a regular file", path)
	case fi.Mode().Perm()&0o077 != 0:
		return nil, fmt.Errorf("the onboarding key %s is readable by others (mode %04o): chmod 600 it", path, fi.Mode().Perm())
	}
	key, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	if len(key) != KeySize {
		return nil, fmt.Errorf("the onboarding key %s holds %d bytes, not %d", path, len(key), KeySize)
	}
	return key, nil
}

func createKey(path string) error {
	key := make([]byte, KeySize)
	if _, err := rand.Read(key); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".onboarding-key-*") // 0600
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(key); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Link(tmp.Name(), path) // EEXIST: another made it first
}

// MAC is state.json's mac of an answer: hmac-sha256:<hex> of said under key.
func MAC(key []byte, said string) string {
	m := hmac.New(sha256.New, key)
	m.Write([]byte(said))
	return "hmac-sha256:" + hex.EncodeToString(m.Sum(nil))
}

// Answer is one kept answer as exported.
type Answer struct {
	ID, Ask, QID, Said string
	At                 int64 // ms
}

// ExportMarkdown is the kept answers as Markdown, oldest first (by time,
// then reply id).
func ExportMarkdown(project string, answers []Answer) string {
	sort.Slice(answers, func(i, j int) bool {
		if answers[i].At != answers[j].At {
			return answers[i].At < answers[j].At
		}
		return answers[i].ID < answers[j].ID
	})
	var b strings.Builder
	fmt.Fprintf(&b, "# Onboarding answers: %s\n\nThe person's own words, as kept on the broker (agentbus init keep). Not for the repository.\n", project)
	for _, a := range answers {
		fmt.Fprintf(&b, "\n## %s (ask %s, reply %s, %s)\n\n", a.QID, a.Ask, a.ID, time.UnixMilli(a.At).UTC().Format(time.RFC3339))
		for _, l := range strings.Split(a.Said, "\n") {
			fmt.Fprintf(&b, "> %s\n", l)
		}
	}
	return b.String()
}
