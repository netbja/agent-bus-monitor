package onboard

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"testing"
)

// onboarding §5.5: the key is 32 random bytes, 0600, made once; a second
// load reads the same; a key with loose modes, a link or the wrong size is
// refused, never replaced.
func TestLoadKey(t *testing.T) {
	path := KeyPath(t.TempDir(), "demo")
	k1, err := LoadKey(path)
	if err != nil || len(k1) != KeySize {
		t.Fatalf("%x %v", k1, err)
	}
	fi, _ := os.Stat(path)
	if fi.Mode().Perm() != 0o600 {
		t.Errorf("mode %04o", fi.Mode().Perm())
	}
	if di, _ := os.Stat(filepath.Dir(path)); di.Mode().Perm() != 0o700 {
		t.Errorf("dir mode %04o", di.Mode().Perm())
	}
	if k2, err := LoadKey(path); err != nil || string(k2) != string(k1) {
		t.Fatal("a second load made another key")
	}
	if left, _ := filepath.Glob(filepath.Join(filepath.Dir(path), ".onboarding-key-*")); len(left) != 0 {
		t.Errorf("temporary files left: %v", left)
	}
	os.Chmod(path, 0o640)
	if _, err := LoadKey(path); err == nil || !strings.Contains(err.Error(), "readable by others") {
		t.Errorf("loose mode: %v", err)
	}
	os.Chmod(path, 0o600)
	short := KeyPath(t.TempDir(), "demo")
	os.MkdirAll(filepath.Dir(short), 0o700)
	os.WriteFile(short, []byte("short"), 0o600)
	if _, err := LoadKey(short); err == nil {
		t.Error("a 5-byte key used")
	}
	if b, _ := os.ReadFile(short); string(b) != "short" {
		t.Error("a bad key replaced")
	}
	fifo := KeyPath(t.TempDir(), "demo") // read, it would block: refused unread
	os.MkdirAll(filepath.Dir(fifo), 0o700)
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadKey(fifo); err == nil || !strings.Contains(err.Error(), "not a regular file") {
		t.Errorf("a fifo: %v", err)
	}
	link := KeyPath(t.TempDir(), "demo")
	os.MkdirAll(filepath.Dir(link), 0o700)
	os.Symlink(path, link)
	if _, err := LoadKey(link); err == nil {
		t.Error("a link followed")
	}
}

// Many first loads at once make one key.
func TestLoadKeyRace(t *testing.T) {
	path := KeyPath(t.TempDir(), "demo")
	keys := make([][]byte, 16)
	var wg sync.WaitGroup
	for i := range keys {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			k, err := LoadKey(path)
			if err != nil {
				t.Error(err)
			}
			keys[i] = k
		}(i)
	}
	wg.Wait()
	for _, k := range keys {
		if string(k) != string(keys[0]) {
			t.Fatal("two keys made")
		}
	}
}

func TestMAC(t *testing.T) {
	key := []byte(strings.Repeat("k", KeySize))
	m := hmac.New(sha256.New, key)
	m.Write([]byte("Go"))
	want := "hmac-sha256:" + hex.EncodeToString(m.Sum(nil))
	if got := MAC(key, "Go"); got != want || !macRe.MatchString(got) {
		t.Errorf("%s, want %s", got, want)
	}
	if MAC([]byte(strings.Repeat("j", KeySize)), "Go") == want {
		t.Error("another key, the same MAC")
	}
	plain := sha256.Sum256([]byte("Go"))
	if strings.Contains(want, hex.EncodeToString(plain[:])) {
		t.Error("an unkeyed hash")
	}
}

func TestCacheDir(t *testing.T) {
	env := func(m map[string]string) func(string) string { return func(k string) string { return m[k] } }
	if runtime.GOOS == "darwin" {
		if d, _ := CacheDir(env(map[string]string{"HOME": "/h", "XDG_CACHE_HOME": "/x"})); d != "/h/Library/Caches" {
			t.Errorf("%s", d)
		}
	} else {
		if d, _ := CacheDir(env(map[string]string{"HOME": "/h", "XDG_CACHE_HOME": "/x"})); d != "/x" {
			t.Errorf("%s", d)
		}
		if d, _ := CacheDir(env(map[string]string{"HOME": "/h"})); d != "/h/.cache" {
			t.Errorf("%s", d)
		}
		if _, err := CacheDir(env(map[string]string{"XDG_CACHE_HOME": "rel"})); err == nil {
			t.Error("a relative XDG_CACHE_HOME")
		}
	}
	if _, err := CacheDir(env(nil)); err == nil {
		t.Error("no home")
	}
	want, err := os.UserCacheDir()
	if got, err2 := CacheDir(os.Getenv); err == nil && (err2 != nil || got != want) {
		t.Errorf("CacheDir %s, os.UserCacheDir %s", got, want)
	}
}

func TestExportMarkdown(t *testing.T) {
	md := ExportMarkdown("demo", []Answer{
		{ID: "2-0", Ask: "1-0", QID: "dod", Said: "tests pass\nand it ships", At: 2000},
		{ID: "1-5", Ask: "1-0", QID: "goal", Said: "a CLI", At: 1000},
	})
	goal, dod := strings.Index(md, "## goal (ask 1-0, reply 1-5"), strings.Index(md, "## dod (ask 1-0, reply 2-0")
	if goal < 0 || dod < goal || !strings.Contains(md, "> tests pass\n> and it ships\n") || !strings.HasPrefix(md, "# Onboarding answers: demo\n") {
		t.Errorf("%s", md)
	}
}
