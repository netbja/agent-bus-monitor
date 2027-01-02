package holderdrain

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"time"
	"unicode"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/termhost"
)

// The states of a Line. An agent's last one is where it stands.
const (
	StateStarted  = "started" // of no agent: the run's first line, with its pid
	StateWaiting  = "waiting"
	StateMoving   = "moving"
	StateClosing  = "closing" // its old terminal is about to close: with no moved after it, the agent may be stopped
	StateMoved    = "moved"
	StateLeft     = "left"
	StateFailed   = "failed"
	StateGone     = "gone"   // it left the old build by another way than this run's move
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
	// Kind is why it waits, is left or was stopped (Kind…), or how the run ended
	// (End…). It and PID, the run's own, are for display.
	Kind string `json:"kind,omitempty"`
	PID  int    `json:"pid,omitempty"`
	Text string `json:"text,omitempty"`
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

// maxRecord bounds what is read of a record at each of its ends. A run writes
// far less, one line per change of reason; a record any agent made longer, or a
// drain of an older build, still reads with its last lines.
const maxRecord = 1 << 20

// Record is the run's own record; a nil one keeps nothing.
type Record struct {
	f    *os.File
	now  func() time.Time
	work string // its NowFile
}

// RecordFile and LockFile are the drain's files in the project's state
// directory: its record, and the lock that holds its pid while it runs.
const (
	RecordFile = "drain.ndjson"
	LockFile   = "drain.lock"
)

// openRecord starts a new record, 0600, with this process's line and those
// carried over from the last run's, which it takes the place of at path only
// once they are in it. A killed run's NowFile goes with it.
func openRecord(path string, now func() time.Time, carried []Line) (*Record, error) {
	next := path + ".new"
	if err := os.Remove(next); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	f, err := os.OpenFile(next, os.O_CREATE|os.O_EXCL|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return nil, err
	}
	r := &Record{f: f, now: now, work: filepath.Join(filepath.Dir(path), NowFile)}
	for _, l := range append([]Line{{State: StateStarted, PID: os.Getpid()}}, carried...) {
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
	os.Remove(r.work)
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
	r.add(Line{Role: res.Agent, State: StateFailed, Kind: KindTerminalEnded, Text: Plain("failed: " + res.Reason), Profile: res.Profile, Session: res.Session})
}

// End writes the run's last line and closes the record; nothing runs now.
func (r *Record) End(rep Report) {
	kind := EndFailed
	switch {
	case rep.Exit == 0:
		kind = EndDrained
	case rep.stopped:
		kind = EndStopped
	case rep.Exit == Skipped:
		kind = EndLeft
	}
	r.add(Line{State: StateEnded, Kind: kind, Text: Plain(rep.Summary)})
	if r != nil {
		os.Remove(r.work)
		r.f.Close()
	}
}

// states are what a Line may say; a line with another is no line of a drain's.
var states = []string{StateStarted, StateWaiting, StateMoving, StateClosing, StateMoved, StateLeft, StateFailed, StateGone, StateAsking, StateAnswered, StateEnded}

// recordLines is the record at path, in order, nil when it cannot be read. A
// line whose role, profile, session, terminal or state is not one is dropped.
// Of one longer than twice maxRecord, the middle is not read: its start holds the
// agents that a cut run left stopped (Open) and the first moves, its end where
// the drain stands.
func recordLines(path string) []Line {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0) // a pipe there is not waited on
	if err != nil {
		return nil
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() {
		return nil
	}
	b, err := io.ReadAll(io.LimitReader(f, 2*maxRecord))
	if err != nil {
		return nil
	}
	if at := st.Size() - maxRecord; at > maxRecord {
		end, err := io.ReadAll(io.NewSectionReader(f, at, maxRecord))
		if err != nil {
			return nil
		}
		b = b[:min(len(b), maxRecord)]
		b = b[:bytes.LastIndexByte(b, '\n')+1]
		b = append(b, end[bytes.IndexByte(end, '\n')+1:]...) // each part to its last, from its first, whole line
	}
	var out []Line
	for raw := range strings.Lines(string(b)) {
		var l Line
		if json.Unmarshal([]byte(raw), &l) != nil || !slices.Contains(states, l.State) ||
			l.Role != "" && !bus.ValidName(l.Role) || l.Profile != "" && !bus.ValidName(l.Profile) ||
			l.Session != "" && !bus.ValidSessionID(l.Session) || l.Term != "" && !ValidTermID(l.Term) {
			continue
		}
		out = append(out, l)
	}
	return out
}

// stoppedBy is each agent that the run recorded in lines may have left with no
// terminal, by name: its closing, or its terminal's own end before any move, with
// no moved after it. Another failure stopped nobody: it may come before the close.
func stoppedBy(lines []Line) []Line {
	closing := map[string]Line{}
	for _, l := range lines {
		switch {
		case l.Role == "":
		case l.State == StateClosing, l.State == StateFailed && l.Kind == KindTerminalEnded:
			closing[l.Role] = l
		case l.State == StateMoved:
			delete(closing, l.Role)
		}
	}
	out := make([]Line, 0, len(closing))
	for _, role := range slices.Sorted(maps.Keys(closing)) {
		out = append(out, closing[role])
	}
	return out
}

// Progress is a drain as its record tells it, for one who only watches (busmon,
// dev-review D.9). Like the record, it is not trusted: its names and ids are
// well formed and its texts are one plain line each, and that is all.
type Progress struct {
	PID     int     // the run's process, 0 when it is not said
	Started int64   // its first line, ms
	Agents  []Agent // where each agent stands, in the order they came; none that is gone
	Asking  bool    // the question is on the screen the drain runs in
	Ended   bool
	EndKind string // how (End…), "" when it is not said
	Summary string // its last line, once ended
	At      int64  // when it ended, ms
}

// RunID tells one run's record from another's.
type RunID struct {
	PID     int   `json:"pid"`
	Started int64 `json:"started"` // ms
}

// ID is the run's.
func (r Progress) ID() RunID { return RunID{r.PID, r.Started} }

// Agent is where an agent stands in a drain: its last line.
type Agent struct {
	Line
	Since   int64 // its first line in this run, ms
	MovedAt int64 // ms, 0 when it did not move
	// MayBeStopped: it may have no terminal (stoppedBy). One that moves now may
	// too, until its move is done.
	MayBeStopped bool
}

// ReadProgress reads the record at path; a missing or unreadable one is no run.
func ReadProgress(path string) Progress {
	var r Progress
	at := map[string]int{}
	lines := recordLines(path)
	if len(lines) > 0 {
		r.Started = lines[0].At
	}
	for _, l := range lines {
		l.Text, l.Kind = Plain(l.Text), Plain(l.Kind)
		if l.Role == "" {
			switch l.State {
			case StateStarted:
				r.PID = cmp.Or(r.PID, l.PID)
			case StateAsking, StateAnswered:
				r.Asking = l.State == StateAsking
			case StateEnded:
				r.Ended, r.EndKind, r.Summary, r.At = true, l.Kind, l.Text, l.At
			}
			continue
		}
		i, known := at[l.Role]
		if l.State == StateClosing { // within a move, else carried over from a run cut in one (Open)
			if known {
				continue
			}
			switch l.Kind {
			case KindStoppedBefore:
				l.Text = "stopped by an earlier drain"
			case KindPerhapsStopped:
				l.Text = "perhaps stopped by an earlier drain"
			default: // an older agentbus wrote it
				l.Text = "stopped by a drain that was cut in its move"
			}
		}
		if !known {
			i = len(r.Agents)
			at[l.Role] = i
			r.Agents = append(r.Agents, Agent{Since: l.At})
		}
		r.Agents[i].Line = l
		switch l.State {
		case StateMoved:
			r.Agents[i].MovedAt = l.At
		case StateGone:
			delete(at, l.Role) // back, it is another wait
		}
	}
	r.Agents = slices.DeleteFunc(r.Agents, func(g Agent) bool { return g.State == StateGone })
	for _, s := range stoppedBy(lines) {
		if i := slices.IndexFunc(r.Agents, func(g Agent) bool { return g.Role == s.Role }); i >= 0 {
			r.Agents[i].MayBeStopped = true
		}
	}
	return r
}

// NeedYes are the agents left that only the person's yes moves, each with its
// terminal and what that yes must cover.
func (r Progress) NeedYes() []Line {
	var out []Line
	for _, l := range r.Agents {
		if l.State == StateLeft && l.Term != "" && (l.UnknownBackground || l.NewConversation) {
			out = append(out, l.Line)
		}
	}
	return out
}

// Obstacles says what a yes for l's terminal must cover, from its flags alone.
func (l Line) Obstacles() string { return obstacles(l.UnknownBackground, l.NewConversation) }

func obstacles(background, conversation bool) string {
	var out []string
	if background {
		out = append(out, "its background work cannot be read")
	}
	if conversation {
		out = append(out, LostConversation)
	}
	return strings.Join(out, "; ")
}

// YesArgs are the flags of the person's yes for the agents of ls, each in the
// terminal it was seen in: one flag for each thing a yes covers, an agent with
// both in both.
func YesArgs(ls []Line) []string {
	var background, conversation []string
	for _, l := range ls {
		pair := l.Role + "=" + l.Term
		if l.UnknownBackground {
			background = append(background, pair)
		}
		if l.NewConversation {
			conversation = append(conversation, pair)
		}
	}
	var out []string
	if len(background) > 0 {
		out = append(out, "--unknown-background", strings.Join(background, ","))
	}
	if len(conversation) > 0 {
		out = append(out, "--new-conversation", strings.Join(conversation, ","))
	}
	return out
}

// termID is a terminal's id as a holder gives it: its build's key, then t<n>.
var termID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._+-]*/t[0-9]+$`)

// ValidTermID: s is formed as a terminal's id.
func ValidTermID(s string) bool { return termID.MatchString(s) }

// ParsePairs parses YesArgs' <agent>=<terminal id>[,…].
func ParsePairs(v string) (map[string]termhost.TermID, bool) {
	out := map[string]termhost.TermID{}
	for pair := range strings.SplitSeq(v, ",") {
		role, id, _ := strings.Cut(pair, "=")
		if _, twice := out[role]; twice || !bus.ValidName(role) || !ValidTermID(id) {
			return nil, false
		}
		out[role] = termhost.TermID(id)
	}
	return out, true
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
