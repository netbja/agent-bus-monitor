package holderdrain

import (
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"maps"
	"os"
	"slices"
	"strings"
	"syscall"
	"time"
	"unicode"

	"github.com/netbja/agent-bus-monitor/bus"
)

// The states of a Line. An agent's last one is where it stands.
const (
	StateWaiting  = "waiting"
	StateMoving   = "moving"
	StateClosing  = "closing" // its old terminal is about to close: with no moved after it, the agent may be stopped
	StateMoved    = "moved"
	StateLeft     = "left"
	StateFailed   = "failed"
	StateAsking   = "asking" // of no agent: the question is on the screen the drain runs in
	StateAnswered = "answered"
	StateEnded    = "ended"
)

// Line is one line of the run's record, drain.ndjson, which busmon draws and
// the next drain reads (dev-review D.7). Every agent of the project runs as the
// same user and can write that file: it holds no command, and a reader trusts
// none of it.
type Line struct {
	At    int64  `json:"at"` // ms
	Role  string `json:"role,omitempty"`
	State string `json:"state"`
	Text  string `json:"text,omitempty"`
	// Profile and Session are how its new terminal starts (StateClosing), or how
	// one that ended before any move starts again (StateFailed).
	Profile string `json:"profile,omitempty"`
	Session string `json:"session,omitempty"`
	// Term is the old terminal it is left in, with what a yes for that
	// terminal must cover (StateLeft).
	Term              string `json:"term,omitempty"`
	UnknownBackground bool   `json:"unknown_background,omitempty"`
	NewConversation   bool   `json:"new_conversation,omitempty"`
}

// maxRecord bounds what is read of a record: a run writes far less.
const maxRecord = 1 << 20

// Record is the run's own record; a nil one keeps nothing.
type Record struct {
	f   *os.File
	now func() time.Time
}

// openRecord starts a new record, 0600, with the lines carried over from the
// last run's, which it takes the place of at path only once they are in it.
func openRecord(path string, now func() time.Time, carried []Line) (*Record, error) {
	next := path + ".new"
	if err := os.Remove(next); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	f, err := os.OpenFile(next, os.O_CREATE|os.O_EXCL|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return nil, err
	}
	r := &Record{f: f, now: now}
	for _, l := range carried {
		if err = r.write(l); err != nil {
			break
		}
	}
	if err == nil {
		err = os.Rename(next, path)
	}
	if err != nil {
		f.Close()
		os.Remove(next)
		return nil, err
	}
	return r, nil
}

func (r *Record) write(l Line) error {
	l.At = r.now().UnixMilli()
	b, err := json.Marshal(l)
	if err == nil {
		_, err = r.f.Write(append(b, '\n'))
	}
	return err
}

// add writes l. A line that cannot be written (a full disk) stops no drain.
func (r *Record) add(l Line) {
	if r != nil {
		_ = r.write(l)
	}
}

// Failed writes that r's agent ended before any move, with what brings it back.
func (r *Record) Failed(res Result) {
	r.add(Line{Role: res.Agent, State: StateFailed, Text: Plain("failed: " + res.Reason), Profile: res.Profile, Session: res.Session})
}

// End writes the run's last line and closes the record.
func (r *Record) End(rep Report) {
	r.add(Line{State: StateEnded, Text: Plain(rep.Summary)})
	if r != nil {
		r.f.Close()
	}
}

// stoppedBy is each agent that the run recorded at path may have left with no
// terminal, by name: its closing with no moved after it. A line whose role,
// profile or session is not one is dropped.
func stoppedBy(path string) []Line {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0) // a pipe there is not waited on
	if err != nil {
		return nil
	}
	defer f.Close()
	if st, err := f.Stat(); err != nil || !st.Mode().IsRegular() {
		return nil
	}
	b, err := io.ReadAll(io.LimitReader(f, maxRecord))
	if err != nil {
		return nil
	}
	closing := map[string]Line{}
	for raw := range strings.Lines(string(b)) {
		var l Line
		if json.Unmarshal([]byte(raw), &l) != nil || !bus.ValidName(l.Role) ||
			l.Profile != "" && !bus.ValidName(l.Profile) || l.Session != "" && !bus.ValidSessionID(l.Session) {
			continue
		}
		switch l.State {
		case StateClosing:
			closing[l.Role] = l
		case StateMoved:
			delete(closing, l.Role)
		}
	}
	out := make([]Line, 0, len(closing))
	for _, role := range slices.Sorted(maps.Keys(closing)) {
		out = append(out, closing[role])
	}
	return out
}

// Plain is s as one line of text a terminal draws and nothing more: control
// and format characters dropped, a line break or a tab a space.
func Plain(s string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r == '\n' || r == '\t' || r == '\r':
			return ' '
		case unicode.IsControl(r) || unicode.Is(unicode.Cf, r):
			return -1
		}
		return r
	}, s)
}
