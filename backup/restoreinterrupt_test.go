package backup

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/netbja/agent-bus-monitor/bus"
)

// atLine cancels when the nth line that says an act is printed, and keeps what
// is on the disk then.
type atLine struct {
	bytes.Buffer
	n    int
	acts []string // the lines so far
	do   func()
}

func (w *atLine) Write(b []byte) (int, error) {
	for l := range strings.Lines(string(b)) {
		if strings.HasPrefix(l, "file ") || strings.HasPrefix(l, "secret ") || strings.Contains(l, ": history: ") {
			if w.acts = append(w.acts, l); len(w.acts) == w.n {
				w.do()
			}
		}
	}
	return w.Buffer.Write(b)
}

// Whatever a restore was at when it is interrupted, it begins nothing after:
// no file, no secret, no copy of a history. The archive is one small block,
// that the decoder holds whole.
func TestAnInterruptedRestoreWritesNothingMore(t *testing.T) {
	age, _ := fakeAge(t)
	src := t.TempDir()
	put := func(name, c string) string {
		p := filepath.Join(src, name)
		os.MkdirAll(filepath.Dir(p), 0o700)
		os.WriteFile(p, []byte(c), 0o600)
		return p
	}
	identity := put("key.txt", "AGE-SECRET-KEY-1...")
	p := plan(t, "demo", "olda", "oldb")
	keys := map[string][]bus.DumpedKey{}
	for _, name := range p.Projects {
		keys[name] = []bus.DumpedKey{{Key: name + ":board", Type: "string", Class: bus.KeyRecord, Dump: []byte("B")}}
	}
	keys["demo"] = append(keys["demo"], bus.DumpedKey{Key: "demo:project-id", Type: "string", Class: bus.KeyRecord, Dump: []byte(idA)})
	p.Dump = fakeDump(keys)
	p.Files = nil
	for _, m := range []string{"config/config.toml", "state/demo/history/" + idA + "/2026-11-03.jsonl", "state/demo/history/" + idA + "/2026-11-04.jsonl",
		"state/olda/history/2026-11-03.jsonl", "state/oldb/history/2026-11-03.jsonl", "config/projects/demo.toml", "config/projects/olda.toml"} {
		p.Files = append(p.Files, Source{Member: m, Path: put(m, "of the backup\n")})
	}
	var err error
	if p.Secrets, err = SealSecrets(context.Background(), age, testRecipient, []Source{
		{Member: "redis.env", Path: put("redis.env", "one\n")}, {Member: "notify.toml", Path: put("notify.toml", "two\n")}, {Member: "services/demo.env", Path: put("demo.env", "three\n")}}); err != nil {
		t.Fatal(err)
	}
	res, err := Run(context.Background(), t.TempDir(), p)
	if err != nil {
		t.Fatal(err)
	}
	// restore interrupts at the nth act; 0 never.
	restore := func(o RestoreOptions, n int) (acts []string) {
		copies := 2
		if o.FilesOnly {
			copies = 0
		}
		w := newRestoreWorld(t)
		w.archive, w.age = res.Path, age
		w.loc.PasswordFile = filepath.Join(w.loc.ConfigDir, "redis.env")
		root := filepath.Dir(w.loc.ConfigDir)
		os.MkdirAll(w.loc.ConfigDir, 0o700)
		os.WriteFile(filepath.Join(w.loc.ConfigDir, "config.toml"), []byte("on this host\n"), 0o600)
		disk := func() map[string]string {
			got := diskOf(t, root)
			maps.DeleteFunc(got, func(f, _ string) bool { return strings.Contains(f, "/.restore/") })
			return got
		}
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		var then map[string]string
		var imports int
		out := &atLine{n: n}
		out.do = func() { cancel(); then, imports = disk(), len(w.broker.imports) }
		_, err := w.runTo(ctx, out, o)
		if n == 0 {
			if err != nil || len(w.broker.imports) != copies {
				t.Fatalf("not interrupted: %v, imports %v\n%s", err, w.broker.imports, out)
			}
			return out.acts
		}
		if !errors.Is(err, context.Canceled) {
			t.Errorf("at %q: %v", out.acts[n-1], err)
		}
		if more := slices.DeleteFunc(slices.Clone(out.acts[n:]), func(l string) bool { return strings.Contains(l, "secrets.age: refused (") }); len(more) != 0 {
			t.Errorf("after %q it goes on: %q", out.acts[n-1], more)
		}
		if got := disk(); !maps.Equal(got, then) {
			t.Errorf("after %q the disk holds %v, was %v", out.acts[n-1], slices.Sorted(maps.Keys(got)), slices.Sorted(maps.Keys(then)))
		}
		if len(w.broker.imports) != imports {
			t.Errorf("after %q a history is copied", out.acts[n-1])
		}
		if left, _ := filepath.Glob(filepath.Join(root, "state", "*", "history", ".restore")); len(left) != 0 {
			t.Errorf("after %q: %v is left", out.acts[n-1], left)
		}
		return nil
	}
	for _, form := range []struct {
		o    RestoreOptions
		acts int
	}{
		{RestoreOptions{Force: true, Identity: identity}, 10},                 // 5 files, 3 secrets, 2 histories copied
		{RestoreOptions{Force: true, Identity: identity, FilesOnly: true}, 8}, // no history of before the ids
	} {
		acts := restore(form.o, 0)
		if len(acts) != form.acts {
			t.Fatalf("files only %v: %d acts: %q", form.o.FilesOnly, len(acts), acts)
		}
		for n := range acts {
			restore(form.o, n+1)
		}
	}
}

// Interrupted inside a file, the archive is not said to be damaged.
func TestAnInterruptInsideAMemberIsSaidAsOne(t *testing.T) {
	big := make([]byte, 8<<20)
	rand.Read(big) // it does not compress: the decoder reads it as it goes
	path := filepath.Join(t.TempDir(), "big")
	os.WriteFile(path, big, 0o600)
	p := plan(t, "demo")
	p.Files = []Source{{Member: "config/config.toml", Path: path}}
	res, err := Run(context.Background(), t.TempDir(), p)
	if err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(res.Path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	m, err := Verify(f)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	err = walkArchive(ctx, untilDone{f, ctx}, m, func(mem Member, body io.Reader) error {
		if mem.Path != "config/config.toml" {
			return nil
		}
		io.ReadFull(body, make([]byte, 1))
		cancel()
		n, err := io.Copy(io.Discard, body)
		if err == nil || n > 6<<20 {
			t.Errorf("read %d bytes more, %v", n, err)
		}
		return nil // as restore does: a file refused stops nothing
	})
	if err != context.Canceled {
		t.Errorf("walk: %v", err)
	}
	// While the archive is verified, before anything is written.
	w := newRestoreWorld(t)
	if rep, out, err := w.runUntil(ctx, RestoreOptions{}); !errors.Is(err, context.Canceled) || len(rep.Restored) != 0 || out != "" {
		t.Errorf("verified: %+v %v\n%s", rep, err, out)
	}
}
