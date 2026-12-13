package holderdrain

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

const qSession = "0b9a1c2d-3e4f-4a5b-8c6d-7e8f9a0b1c2d"

// qTree lays out <home>/.claude/projects/<enc>/<session>.jsonl and returns
// home and the project folder (holder-drain-auto §3.1 E).
func qTree(t *testing.T) (home, proj string) {
	t.Helper()
	home = t.TempDir()
	proj = filepath.Join(home, ".claude", "projects", "-data-projects-x")
	if err := os.MkdirAll(proj, 0o700); err != nil {
		t.Fatal(err)
	}
	qWrite(t, filepath.Join(proj, qSession+".jsonl"), "{}\n")
	return home, proj
}

func qWrite(t *testing.T, p, s string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(s), 0o600); err != nil {
		t.Fatal(err)
	}
}

func qSub(t *testing.T, proj, id, meta string) {
	t.Helper()
	dir := filepath.Join(proj, qSession, "subagents")
	qWrite(t, filepath.Join(dir, "agent-"+id+".jsonl"), "{}\n")
	if meta != "" {
		qWrite(t, filepath.Join(dir, "agent-"+id+".meta.json"), meta)
	}
}

var qSnap = quietSnap{State: "idle", TS: 10, DeclTS: 9, RecAt: 11}

// A transcript and its finished sub-agents give a reading: their names,
// sizes and mtimes, with the snapshot's fields and the record's.
func TestQuietReadingFound(t *testing.T) {
	home, proj := qTree(t)
	qSub(t, proj, "a1", `{"agentType":"Explore","finished":true}`)
	r, why, hold := quietRead(home, "", qSession, qSnap)
	if why != "" || hold {
		t.Fatalf("no reading: %q hold %v", why, hold)
	}
	if len(r.Files) != 2 || r.State != "idle" || r.TS != 10 || r.DeclTS != 9 || r.RecAt != 11 || r.Session != qSession {
		t.Fatalf("reading %+v", r)
	}
	for _, f := range r.Files {
		if f.Size == 0 || f.MTime == 0 {
			t.Errorf("file %+v: no size or mtime", f)
		}
	}
}

// Each case is no proof; a sub-agent signal is a hard hold (never waived).
func TestQuietReadingNoProof(t *testing.T) {
	for _, c := range []struct {
		name    string
		session string
		setup   func(t *testing.T, home, proj string)
		why     string
		hold    bool
	}{
		{"session ../x", "../x", func(t *testing.T, home, _ string) { // a file that ../x would reach: never looked at
			qWrite(t, filepath.Join(home, ".claude", "projects", "x.jsonl"), "{}\n")
		}, "no valid session", false},
		{"session *", "*", nil, "no valid session", false},
		{"empty session", "", nil, "no valid session", false},
		{"no transcript", "1b9a1c2d-3e4f-4a5b-8c6d-7e8f9a0b1c2d", nil, "transcript", false},
		{"two transcripts", qSession, func(t *testing.T, home, _ string) {
			qWrite(t, filepath.Join(home, ".claude", "projects", "-other", qSession+".jsonl"), "{}\n")
		}, "transcript", false},
		{"symlinked transcript", qSession, func(t *testing.T, _, proj string) {
			p := filepath.Join(proj, qSession+".jsonl")
			os.Remove(p)
			qWrite(t, p+".real", "{}\n")
			if err := os.Symlink(p+".real", p); err != nil {
				t.Fatal(err)
			}
		}, "transcript", false},
		{"sub-agent with no meta", qSession, func(t *testing.T, _, proj string) { qSub(t, proj, "a1", "") }, "cannot be read", true},
		{"meta not finished", qSession, func(t *testing.T, _, proj string) {
			qSub(t, proj, "a1", `{"agentType":"Explore"}`)
		}, "a sub-agent not marked finished: Explore", true},
		{"meta finished false", qSession, func(t *testing.T, _, proj string) {
			qSub(t, proj, "a1", `{"agentType":"Plan","finished":false}`)
		}, "a sub-agent not marked finished: Plan", true},
		{"agentType with ESC", qSession, func(t *testing.T, _, proj string) {
			qSub(t, proj, "a1", `{"agentType":"x\u001b[2Jy"}`)
		}, "a sub-agent not marked finished: sub-agent", true},
		{"agentType with a newline", qSession, func(t *testing.T, _, proj string) {
			qSub(t, proj, "a1", `{"agentType":"x\ny"}`)
		}, "a sub-agent not marked finished: sub-agent", true},
		{"meta unparsable", qSession, func(t *testing.T, _, proj string) { qSub(t, proj, "a1", `{"finished":tru`) }, "cannot be read", true},
		{"meta over 64 KiB", qSession, func(t *testing.T, _, proj string) {
			qSub(t, proj, "a1", `{"finished":true,"pad":"`+strings.Repeat("x", 64<<10)+`"}`)
		}, "cannot be read", true},
		{"meta over 64 KiB that would parse whole", qSession, func(t *testing.T, _, proj string) {
			qSub(t, proj, "a1", `{"finished":true}`+strings.Repeat(" ", 70<<10)) // cut at 64 KiB it still parses: the size alone refuses it
		}, "cannot be read", true},
		{"lone meta not finished", qSession, func(t *testing.T, _, proj string) {
			qWrite(t, filepath.Join(proj, qSession, "subagents", "agent-a9.meta.json"), `{"agentType":"Explore"}`)
		}, "a sub-agent not marked finished: Explore", true},
		{"symlinked meta", qSession, func(t *testing.T, _, proj string) {
			qSub(t, proj, "a1", "")
			dir := filepath.Join(proj, qSession, "subagents")
			qWrite(t, filepath.Join(dir, "real.json"), `{"finished":true}`)
			if err := os.Symlink(filepath.Join(dir, "real.json"), filepath.Join(dir, "agent-a1.meta.json")); err != nil {
				t.Fatal(err)
			}
		}, "cannot be read", true},
		{"FIFO meta", qSession, func(t *testing.T, _, proj string) {
			qSub(t, proj, "a1", "")
			if err := syscall.Mkfifo(filepath.Join(proj, qSession, "subagents", "agent-a1.meta.json"), 0o600); err != nil {
				t.Fatal(err)
			}
		}, "cannot be read", true},
		{"symlinked subagents folder", qSession, func(t *testing.T, home, proj string) {
			real := filepath.Join(home, "elsewhere")
			qWrite(t, filepath.Join(real, "agent-a1.jsonl"), "{}\n")
			qWrite(t, filepath.Join(real, "agent-a1.meta.json"), `{"finished":true}`)
			if err := os.MkdirAll(filepath.Join(proj, qSession), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(real, filepath.Join(proj, qSession, "subagents")); err != nil {
				t.Fatal(err)
			}
		}, "cannot be read", true},
		{"symlinked session folder", qSession, func(t *testing.T, home, proj string) { // security r1 note 1
			real := filepath.Join(home, "elsewhere")
			qWrite(t, filepath.Join(real, "subagents", "agent-a1.jsonl"), "{}\n")
			qWrite(t, filepath.Join(real, "subagents", "agent-a1.meta.json"), `{"finished":true}`)
			if err := os.Symlink(real, filepath.Join(proj, qSession)); err != nil {
				t.Fatal(err)
			}
		}, "cannot be read", true},
		{"symlinked sub-agent transcript", qSession, func(t *testing.T, _, proj string) {
			dir := filepath.Join(proj, qSession, "subagents")
			qWrite(t, filepath.Join(dir, "agent-a1.meta.json"), `{"finished":true}`)
			qWrite(t, filepath.Join(dir, "x.real"), "{}\n")
			if err := os.Symlink(filepath.Join(dir, "x.real"), filepath.Join(dir, "agent-a1.jsonl")); err != nil {
				t.Fatal(err)
			}
		}, "transcript", false},
	} {
		t.Run(c.name, func(t *testing.T) {
			home, proj := qTree(t)
			if c.setup != nil {
				c.setup(t, home, proj)
			}
			done := make(chan struct{})
			var why string
			var hold bool
			go func() { _, why, hold = quietRead(home, "", c.session, qSnap); close(done) }()
			select {
			case <-done:
			case <-time.After(5 * time.Second):
				t.Fatal("the reading blocked")
			}
			if why == "" || !strings.Contains(why, c.why) || hold != c.hold {
				t.Fatalf("why %q hold %v, want %q hold %v", why, hold, c.why, c.hold)
			}
		})
	}
}

// The config folder is the process's CLAUDE_CONFIG_DIR when absolute and
// clean, else <home>/.claude; a folder name with [ is listed, not globbed.
func TestQuietConfigDir(t *testing.T) {
	home := "/h"
	for env, want := range map[string]string{
		"":             "/h/.claude",
		"/cfg/claude":  "/cfg/claude",
		"rel/claude":   "/h/.claude",
		"/cfg/../x":    "/h/.claude",
		"/cfg/claude/": "/h/.claude",
	} {
		if got := configDir(home, env); got != want {
			t.Errorf("configDir(%q) = %q, want %q", env, got, want)
		}
	}
	cfg := filepath.Join(t.TempDir(), "c[1]")
	proj := filepath.Join(cfg, "projects", "p[a]*")
	qWrite(t, filepath.Join(proj, qSession+".jsonl"), "{}\n")
	if _, why, _ := quietRead("/nonexistent", cfg, qSession, qSnap); why != "" {
		t.Fatalf("a folder with [ and * in its name: %q", why)
	}
}

// Only CLAUDE_CONFIG_DIR is taken from the environment block.
func TestConfigEnvFrom(t *testing.T) {
	env := []byte("A=1\x00CLAUDE_CONFIG_DIRX=/no\x00XCLAUDE_CONFIG_DIR=/no\x00CLAUDE_CONFIG_DIR=/cfg\x00SECRET=s\x00")
	if got := configEnvFrom(env); got != "/cfg" {
		t.Fatalf("got %q", got)
	}
	if got := configEnvFrom([]byte("A=1\x00")); got != "" {
		t.Fatalf("unset: %q", got)
	}
}

// Quiet: an equal reading at least 4 minutes old. A first sighting writes
// the reading and is no proof; a change rewrites it.
func TestQuietStore(t *testing.T) {
	home, proj := qTree(t)
	s := quietStore{Path: filepath.Join(t.TempDir(), "drain-quiet.json")}
	read := func() quietReading {
		r, why, _ := quietRead(home, "", qSession, qSnap)
		if why != "" {
			t.Fatal(why)
		}
		return r
	}
	const min = int64(60_000)
	steps := []struct {
		at     int64
		change func()
		proved bool
	}{
		{0, nil, false},       // first sighting
		{3 * min, nil, false}, // under 4 minutes
		{4 * min, nil, true},  // equal, 4 minutes old
		{5 * min, nil, true},  // the re-check, still equal
		{6 * min, func() { qWrite(t, filepath.Join(proj, qSession+".jsonl"), "{}\n{}\n") }, false}, // grown
		{9 * min, nil, false}, // 3 minutes after the change
		{10 * min, nil, true}, // 4 minutes after
		{11 * min, func() { qSub(t, proj, "b2", `{"finished":true}`) }, false}, // a sub-agent added
	}
	for i, st := range steps {
		if st.change != nil {
			st.change()
		}
		proved, why, err := s.observe("coder:42-7", read(), st.at)
		if err != nil {
			t.Fatal(err)
		}
		if proved != st.proved || (!proved && why == "") {
			t.Fatalf("step %d at %dm: proved %v (%q), want %v", i, st.at/min, proved, why, st.proved)
		}
	}
	for i, ch := range []struct {
		name string
		mod  func(*quietSnap)
	}{ // each changed alone, 4 minutes after the last proof (foureyes r1)
		{"State", func(s *quietSnap) { s.State = "done" }},
		{"TS", func(s *quietSnap) { s.TS++ }},
		{"DeclTS", func(s *quietSnap) { s.DeclTS++ }},
		{"the record's At", func(s *quietSnap) { s.RecAt++ }},
	} {
		key := fmt.Sprintf("coder:9%d-1", i)
		if _, _, err := s.observe(key, read(), 0); err != nil {
			t.Fatal(err)
		}
		if proved, _, _ := s.observe(key, read(), 4*min); !proved {
			t.Fatalf("%s: the unchanged reading is not proved", ch.name)
		}
		snap := qSnap
		ch.mod(&snap)
		r, _, _ := quietRead(home, "", qSession, snap)
		if proved, _, _ := s.observe(key, r, 8*min); proved {
			t.Errorf("a changed %s read as quiet", ch.name)
		}
	}
	if fi, err := os.Stat(s.Path); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("store mode %v %v", fi, err)
	}
	if proved, _, _ := s.observe("coder:42-8", read(), 60*min); proved {
		t.Error("another process's first sighting read as quiet")
	}
}

// The config folder is read from the proved process's own environment, that
// variable alone: a child started with CLAUDE_CONFIG_DIR set gives it back.
func TestProcConfigEnv(t *testing.T) {
	cmd := exec.Command("sleep", "30")
	cmd.Env = []string{"CLAUDE_CONFIG_DIR=/cfg/x", "OTHER=y"}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { cmd.Process.Kill(); cmd.Wait() }()
	var got string
	var err error
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		if got, err = procConfigEnv(cmd.Process.Pid); got == "/cfg/x" { // before its exec the child holds the parent's block
			break
		}
	}
	if err != nil || got != "/cfg/x" {
		t.Fatalf("got %q, %v", got, err)
	}
	if _, err := procConfigEnv(1 << 30); err == nil {
		t.Fatal("no error for a pid that does not exist")
	}
}

// A store that does not decode whole gives no earlier reading, even when a
// whole entry for the key decodes before the error (reviewer-codex r1, r2).
func TestQuietStoreCorrupt(t *testing.T) {
	home, _ := qTree(t)
	s := quietStore{Path: filepath.Join(t.TempDir(), "drain-quiet.json")}
	r, why, _ := quietRead(home, "", qSession, qSnap)
	if why != "" {
		t.Fatal(why)
	}
	if _, _, err := s.observe("coder:42-7", r, 0); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(s.Path)
	if err != nil {
		t.Fatal(err)
	}
	broken := append(bytes.TrimSuffix(b, []byte("}")), []byte(`,"other:42-1":42}`)...) // valid JSON: the entry whole, then a wrong-typed one, which encoding/json reports after keeping the first (reviewer-codex r2)
	if err := os.WriteFile(s.Path, broken, 0o600); err != nil {
		t.Fatal(err)
	}
	if proved, _, _ := s.observe("coder:42-7", r, 10*60_000); proved {
		t.Fatal("a corrupt store gave an earlier reading")
	}
}
