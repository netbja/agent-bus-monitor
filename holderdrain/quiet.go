package holderdrain

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"golang.org/x/sys/unix"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/internal/files"
)

// The quiet fact (holder-drain-auto §3.1 E, §7 fact 4): the session's
// transcript and its sub-agents' files, with the snapshot's state and times
// and the turn record's, unchanged since a reading at least quietWindow old;
// and every sub-agent's meta read as "finished": true.

// quietWindow is how old an equal reading must be: the updater's loop is 5
// minutes (update/loop.go), so the reading of the loop before qualifies.
const quietWindow int64 = 4 * 60_000

// metaLimit is the most a sub-agent's meta may hold; more is no proof.
const metaLimit = 64 << 10

// agentTypeRule is the record's rule for a sub-agent's type (bus.BgTask):
// anything else is never echoed (security r21).
var agentTypeRule = regexp.MustCompile(`^[A-Za-z0-9_-]{1,32}$`)

// quietSnap is the snapshot's and the record's part of a reading.
type quietSnap struct {
	State  string
	TS     int64 // the snapshot's TS
	DeclTS int64 // its declaration time
	RecAt  int64 // the turn record's At
}

type quietFile struct {
	Name  string `json:"name"`
	Size  int64  `json:"size"`
	MTime int64  `json:"mtime"` // ns
}

// quietReading is one reading of the session: compared whole.
type quietReading struct {
	Files   []quietFile `json:"files"`
	State   string      `json:"state"`
	TS      int64       `json:"ts"`
	DeclTS  int64       `json:"decl_ts"`
	RecAt   int64       `json:"rec_at"`
	Session string      `json:"session"`
}

func (r quietReading) equal(o quietReading) bool {
	a, _ := json.Marshal(r)
	b, _ := json.Marshal(o)
	return bytes.Equal(a, b)
}

// configDir is the process's own CLAUDE_CONFIG_DIR when it is absolute and
// already clean, else <home>/.claude.
func configDir(home, env string) string {
	if env != "" && filepath.IsAbs(env) && filepath.Clean(env) == env {
		return env
	}
	return filepath.Join(home, ".claude")
}

// configEnvFrom takes CLAUDE_CONFIG_DIR from a process's environment block
// (NUL-separated): that variable only, the rest holds the agent's secrets.
func configEnvFrom(environ []byte) string {
	const key = "CLAUDE_CONFIG_DIR="
	for _, kv := range bytes.Split(environ, []byte{0}) {
		if bytes.HasPrefix(kv, []byte(key)) {
			return string(kv[len(key):])
		}
	}
	return ""
}

// quietRead takes one reading of session under the config folder. why is
// "" with a reading, else why there is no proof; hold says the reason is a
// sub-agent signal, which no setting waives (§7).
//
// No glob: projects is listed and each entry looked into by exact name;
// transcripts are Lstat'ed, never read, a symlink is no proof; a meta is
// opened without following links or blocking, fstat'ed, and read through
// metaLimit.
func quietRead(home, configEnv, session string, snap quietSnap) (r quietReading, why string, hold bool) {
	if !bus.ValidSessionID(session) {
		return r, "no valid session in the turn record", false
	}
	projects := filepath.Join(configDir(home, configEnv), "projects")
	entries, err := os.ReadDir(projects)
	if err != nil {
		return r, "the session transcript cannot be listed", false
	}
	var proj string
	n := 0
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		if _, err := os.Lstat(filepath.Join(projects, e.Name(), session+".jsonl")); err == nil {
			proj, n = filepath.Join(projects, e.Name()), n+1
		}
	}
	if n != 1 {
		return r, "no single session transcript", false
	}
	main, ok := regularStat(filepath.Join(proj, session+".jsonl"))
	if !ok {
		return r, "the session transcript is not a regular file", false
	}
	main.Name = session + ".jsonl"
	r = quietReading{Files: []quietFile{main}, State: snap.State, TS: snap.TS, DeclTS: snap.DeclTS, RecAt: snap.RecAt, Session: session}

	if fi, err := os.Lstat(filepath.Join(proj, session)); err == nil && !fi.IsDir() {
		return quietReading{}, "a sub-agent's state cannot be read", true // a symlinked session folder is followed by nothing (security r1)
	}
	dir := filepath.Join(proj, session, "subagents")
	subs, err := os.ReadDir(dir)
	switch {
	case errors.Is(err, os.ErrNotExist):
		return r, "", false
	case err != nil:
		return quietReading{}, "a sub-agent's state cannot be read", true
	}
	if fi, err := os.Lstat(dir); err != nil || !fi.IsDir() {
		return quietReading{}, "a sub-agent's state cannot be read", true
	}
	metas := map[string]bool{}
	var unfinished string
	for _, e := range subs {
		name := e.Name()
		if id, ok := strings.CutSuffix(strings.TrimPrefix(name, "agent-"), ".meta.json"); ok && strings.HasPrefix(name, "agent-") {
			metas[id] = true
			finished, typ, ok := readMeta(filepath.Join(dir, name))
			if !ok {
				return quietReading{}, "a sub-agent's state cannot be read", true
			}
			if !finished && unfinished == "" {
				unfinished = typ
			}
		}
	}
	for _, e := range subs {
		name := e.Name()
		id, ok := strings.CutSuffix(strings.TrimPrefix(name, "agent-"), ".jsonl")
		if !ok || !strings.HasPrefix(name, "agent-") {
			continue
		}
		if !metas[id] {
			return quietReading{}, "a sub-agent's state cannot be read", true
		}
		f, ok := regularStat(filepath.Join(dir, name))
		if !ok {
			return quietReading{}, "a sub-agent transcript is not a regular file", false
		}
		f.Name = filepath.Join(session, "subagents", name)
		r.Files = append(r.Files, f)
	}
	if unfinished != "" {
		return quietReading{}, "a sub-agent not marked finished: " + unfinished, true
	}
	sort.Slice(r.Files, func(i, j int) bool { return r.Files[i].Name < r.Files[j].Name })
	return r, "", false
}

// regularStat Lstats p: a regular file's size and mtime, never its content.
func regularStat(p string) (quietFile, bool) {
	fi, err := os.Lstat(p)
	if err != nil || !fi.Mode().IsRegular() {
		return quietFile{}, false
	}
	return quietFile{Size: fi.Size(), MTime: fi.ModTime().UnixNano()}, true
}

// readMeta reads a sub-agent's meta with no check-then-use gap (security
// r19): O_NOFOLLOW so a symlink fails, O_NONBLOCK so a FIFO never blocks the
// open, fstat on the descriptor, then at most metaLimit+1 bytes. Only
// "finished" and a type passing agentTypeRule are kept; typ is "sub-agent"
// otherwise.
func readMeta(p string) (finished bool, typ string, ok bool) {
	fd, err := unix.Open(p, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return false, "", false
	}
	f := os.NewFile(uintptr(fd), p)
	defer f.Close()
	fi, err := f.Stat()
	if err != nil || !fi.Mode().IsRegular() {
		return false, "", false
	}
	b, err := io.ReadAll(io.LimitReader(f, metaLimit+1))
	if err != nil || len(b) > metaLimit {
		return false, "", false
	}
	var m struct {
		AgentType string `json:"agentType"`
		Finished  *bool  `json:"finished"`
	}
	if json.Unmarshal(b, &m) != nil {
		return false, "", false
	}
	typ = "sub-agent"
	if agentTypeRule.MatchString(m.AgentType) {
		typ = m.AgentType
	}
	return m.Finished != nil && *m.Finished, typ, true
}

// quietStore keeps one reading per (agent, pid, start) in a 0600 file
// written atomically (<home>/.local/state/agentbus/drain-quiet.json).
type quietStore struct{ Path string }

type quietEntry struct {
	Reading quietReading `json:"reading"`
	Mono    int64        `json:"mono"` // CLOCK_MONOTONIC, ms, when it was taken
}

// observe compares r, taken at mono, with the reading kept for key. Equal
// and at least quietWindow old: proved, and the old reading is kept (so the
// re-check compares with it too). Equal and younger: not yet. Otherwise r
// replaces it: a first sighting, or a change, starts the window again. An
// unreadable store holds no earlier reading.
func (s quietStore) observe(key string, r quietReading, mono int64) (proved bool, why string, err error) {
	m := map[string]quietEntry{}
	if b, err := os.ReadFile(s.Path); err == nil && json.Unmarshal(b, &m) != nil {
		m = map[string]quietEntry{} // a corrupt store holds no earlier reading, whatever decoded before the damage (reviewer-codex r1)
	}
	prev, seen := m[key]
	switch {
	case seen && prev.Reading.equal(r) && mono-prev.Mono >= quietWindow:
		return true, "", nil
	case seen && prev.Reading.equal(r):
		return false, "quiet window open", nil
	case seen:
		why = "the session changed: quiet window started again"
	default:
		why = "quiet window started"
	}
	m[key] = quietEntry{Reading: r, Mono: mono}
	b, err := json.Marshal(m)
	if err != nil {
		return false, why, err
	}
	return false, why, files.WriteAtomic(s.Path, b)
}
