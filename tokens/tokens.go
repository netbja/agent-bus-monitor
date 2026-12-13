// Package tokens counts the tokens agents spend, per local day, from the
// clients' own logs (spec docs/superpowers/specs/2026-10-28-tokens-dashboard-design.md):
// Claude Code transcripts and Codex rollouts. It reads files only, never a
// credential, keeps its offsets in memory (nothing persisted: a restart
// rescans, bounded per pass) and computes no cost, by rule.
package tokens

import (
	"bufio"
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"syscall"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
)

// Usage is one day's tokens: In (input, uncached), Write (cache creation),
// Read (cache read), Out (output), N (requests).
type Usage struct {
	In, Write, Read, Out, N int64
}

// Add adds o to u.
func (u *Usage) Add(o Usage) {
	u.In, u.Write, u.Read, u.Out, u.N = u.In+o.In, u.Write+o.Write, u.Read+o.Read, u.Out+o.Out, u.N+o.N
}

// DaySums are the usage per local day, "2006-01-02".
type DaySums map[string]Usage

// QuarterSize is a QuarterSums bucket: 15 minutes (usage overview).
const QuarterSize = 15 * 60

// QuarterSums are the usage per 15-minute bucket, keyed by the bucket's
// start in Unix seconds (a multiple of QuarterSize): instants, not local
// times, so a DST change moves no request.
type QuarterSums map[int64]Usage

// Budget bounds one pass: files opened and bytes read.
type Budget struct {
	Files int
	Bytes int64
}

// ValidSessionID reports an id SessionFiles accepts: bus's rule, one that can
// be joined into a path (no separator, no dot, no glob).
func ValidSessionID(id string) bool { return bus.ValidSessionID(id) }

// SessionFiles are a Claude Code session's transcript and its subagents'
// transcripts, under any project directory of root (~/.claude/projects).
func SessionFiles(root, id string) ([]string, error) {
	if !ValidSessionID(id) {
		return nil, errors.New("invalid session id")
	}
	var out []string
	for _, pat := range []string{filepath.Join(root, "*", id+".jsonl"), filepath.Join(root, "*", id, "subagents", "*.jsonl")} {
		m, err := filepath.Glob(pat)
		if err != nil {
			return nil, err
		}
		out = append(out, m...)
	}
	return out, nil
}

// CodexSessionFiles are a Codex session's rollouts under root
// ($CODEX_HOME/sessions): rollout-*-<id>.jsonl in any start-date folder
// (YYYY/MM/DD), since a resumed session keeps appending to the file of the
// day it began. The id is validated before any path is built.
func CodexSessionFiles(root, id string) ([]string, error) {
	if !ValidSessionID(id) {
		return nil, errors.New("invalid session id")
	}
	return filepath.Glob(filepath.Join(root, "*", "*", "*", "rollout-*-"+id+".jsonl"))
}

// fileState is what a pass keeps of one file between passes.
type fileState struct {
	ino      uint64
	offset   int64
	days     DaySums
	quarters QuarterSums
}

// add counts u at ts in its local day and its bucket; a timestamp that
// does not parse counts nowhere.
func (st *fileState) add(ts string, loc *time.Location, u Usage) {
	t, err := time.Parse(time.RFC3339Nano, ts)
	if err != nil {
		return
	}
	d := day(ts, loc) // the day's own tested rule; it parses, as t did
	du := st.days[d]
	du.Add(u)
	st.days[d] = du
	if st.quarters == nil {
		st.quarters = QuarterSums{}
	}
	q := t.Unix() - ((t.Unix()%QuarterSize)+QuarterSize)%QuarterSize
	qu := st.quarters[q]
	qu.Add(u)
	st.quarters[q] = qu
}

// quartersFrom copies the buckets starting at or after from, and forgets
// the older ones.
func (st *fileState) quartersFrom(from int64) QuarterSums {
	out := QuarterSums{}
	for q, u := range st.quarters {
		if q < from {
			delete(st.quarters, q)
			continue
		}
		out[q] = u
	}
	return out
}

// upToDate reports a file read to its end and unchanged since.
func (st *fileState) upToDate(path string) bool {
	info, err := os.Stat(path)
	if err != nil {
		return false
	}
	sys, ok := info.Sys().(*syscall.Stat_t)
	return ok && sys.Ino == st.ino && info.Size() == st.offset
}

// replaced reports a file read before that shrank or changed identity since.
func (st *fileState) replaced(path string) bool {
	info, err := os.Stat(path)
	if err != nil || st.ino == ^uint64(0) {
		return false
	}
	sys, ok := info.Sys().(*syscall.Stat_t)
	return info.Size() < st.offset || ok && sys.Ino != st.ino
}

// readAppended calls line for each complete line appended to path since st's
// offset, within room bytes, and moves the offset past the last complete
// line. A file that shrank or changed identity is reset (reset is called) and
// read from 0. It reports whether the file is read to its end.
func readAppended(path string, st *fileState, room int64, reset func(), line func([]byte)) (done bool, read int64, err error) {
	f, err := os.Open(path)
	if err != nil {
		return true, 0, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return true, 0, err
	}
	var ino uint64
	if sys, ok := info.Sys().(*syscall.Stat_t); ok {
		ino = sys.Ino
	}
	if info.Size() < st.offset || ino != st.ino {
		st.ino, st.offset, st.days, st.quarters = ino, 0, DaySums{}, QuarterSums{}
		reset()
	}
	want := min(info.Size()-st.offset, room)
	if want <= 0 {
		return st.offset >= info.Size(), 0, nil
	}
	buf := make([]byte, want)
	n, err := f.ReadAt(buf, st.offset)
	if err != nil && err != io.EOF {
		return false, 0, err
	}
	buf = buf[:n]
	end := bytes.LastIndexByte(buf, '\n')
	if end < 0 { // half a line, or a line longer than the room left: the next pass
		// (a single line longer than a whole pass's budget, 128 MiB, would never
		// complete and keep the file partial; transcripts' lines are far shorter)
		return false, int64(n), nil
	}
	sc := bufio.NewScanner(bytes.NewReader(buf[:end+1]))
	sc.Buffer(make([]byte, 0, 64<<10), len(buf))
	for sc.Scan() {
		line(sc.Bytes())
	}
	st.offset += int64(end + 1)
	return st.offset >= info.Size(), int64(n), nil
}

// day is the local date of an RFC 3339 timestamp, "" when it does not parse.
func day(ts string, loc *time.Location) string {
	t, err := time.Parse(time.RFC3339Nano, ts)
	if err != nil {
		return ""
	}
	return t.In(loc).Format("2006-01-02")
}
