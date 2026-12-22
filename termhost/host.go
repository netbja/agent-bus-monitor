// Package termhost is the seam between agentbus and whatever hosts the
// agents' terminals (spec docs/superpowers/specs/2026-11-10-herdr-exit-design.md,
// 4.2): one interface, the holder's adapter (a later step) and an in-memory
// fake for tests. Nothing in the running system uses a Host yet; only Line
// already crosses dispatch's Runtime.
//
// Every call reports what it observed, never what it assumed.
package termhost

import (
	"context"
	"errors"
	"time"
)

// TermID identifies one terminal, unique for its host's lifetime.
type TermID string

// Spec is a terminal to start: role Name's launch in project (both
// bus.ValidName), optionally under another of its profiles and resuming a
// recorded session. It carries no argv, env or cwd (security S2a): the host
// builds the command from the role's launch template.
type Spec struct {
	Project, Name string
	Profile       string // "": the role's own
	ResumeSession string // "": a fresh session
	Cols, Rows    int
	// Sole: refused (ErrRoleLive) while the role has a live terminal in the
	// holder that would start it. StartSole sets it; reload and swap do not:
	// they saw the old client end, and its terminal may read alive a moment
	// longer.
	Sole bool
}

// Term is a terminal as the host sees it.
type Term struct {
	ID            TermID
	Project, Name string
	PID           int    // the program the host spawned
	PIDStart      uint64 // its start time, for the verified pid+start rule
	Alive         bool
	Viewers       int
	Build         string // the holder build that owns it
	// Profile is the client's agentstate profile (claude, codex, …; ""
	// unknown): what judges its screen and its background work.
	Profile string
}

// Screen is a snapshot of a terminal's rendered lines.
type Screen struct {
	Lines          []string // text
	Styled         []string // the same lines, SGR-styled
	CursorRow      int
	CursorCol      int
	BracketedPaste bool // the program enabled mode 2004
	AltScreen      bool
	FocusReporting bool
	Cols, Rows     int // the terminal's size; 0 unknown (an older holder)
}

// Activity is a terminal's recent input and output (spec 4.5).
type Activity struct {
	ViewerTypedAt time.Time // a viewer's last byte; zero: never
	Draft         bool      // a viewer typed since the last CR
	DraftSince    time.Time
	OutputAt      time.Time // the program's last output
	// InputRead: the holder reported its input (holder-drain-auto §3.1 C);
	// false from an older holder, whose input is unknown, never none.
	InputRead bool
	// InputMono: the last time the holder wrote input to the program (a
	// viewer's bytes but its focus reports, a held release, a submit's paste
	// and CR), on the host's CLOCK_MONOTONIC in ms (MonoMillis); 0 none
	// since the terminal started, InputMonoUnknown a failed clock read.
	// InputAt is the same time on the wall clock, for display only.
	InputMono int64
	InputAt   time.Time
	// FocusedViewers: non-observer viewers attached and not proven
	// unfocused (focused from attach until a focus-out, spec 4.5).
	FocusedViewers int
}

// PersonActive reports whether a person is at the terminal: a draft stands,
// a viewer typed within quiet of now, or a focused viewer is attached.
func (a Activity) PersonActive(now time.Time, quiet time.Duration) bool {
	return a.Draft || a.FocusedViewers > 0 || (!a.ViewerTypedAt.IsZero() && now.Sub(a.ViewerTypedAt) < quiet)
}

// Proc is one process of a terminal's tree (spec 4.3b).
type Proc struct {
	PID     int
	PPID    int
	Start   uint64
	Command string
	// HelperOf: the clients whose profile names its argv as their helper
	// (helper_branch_args), matched by the host, which never sends argv
	// (background-mcp-helper r2); nil when none matched or the host did not
	// read it (an older holder, another platform): such a process counts.
	HelperOf []string
	CPU      time.Duration
	RSS      int64 // resident bytes, 0 unknown (agent-resource-limits §5)
	// Listen: a redis-server or valkey-server's address from its process
	// title, read by the host (holder-drain-ux); "" for any other process.
	Listen string
}

// HostInfo describes the host for reports (health, About).
type HostInfo struct {
	Builds   []string
	Sockets  []string
	Terms    int
	Draining []string
}

// The errors a Host returns; Submit's are part of its contract (spec 4.2).
var (
	ErrUnknownTerm  = errors.New("termhost: no such terminal")
	ErrInvalidName  = errors.New("termhost: invalid project or terminal name")
	ErrInvalidLine  = errors.New("termhost: not a wake line or /clear")
	ErrPersonActive = errors.New("termhost: a person is active at the terminal")
	ErrNotReady     = errors.New("termhost: the program is not ready or its input is not empty")
	ErrNotLanded    = errors.New("termhost: the line was not seen in the input; nothing more sent")
	ErrLeftBehind   = errors.New("termhost: a line may be left in the input; no submit until it reads empty")
	// ErrScreenUntrusted: the host does not vouch for the terminal's screen
	// (lagging, invalid, stuck: holder hardening G1); read it unknown.
	ErrScreenUntrusted = errors.New("termhost: the terminal's screen is not vouched for")
)

// Host owns terminals. Its rules (spec 4.2) are part of the interface:
//
//   - Start runs spec as a new terminal; it never reuses one, and refuses a
//     project or name outside bus.ValidName.
//   - Submit types a Line, never text. Under the terminal's input lock it
//     checks that no person is active (ErrPersonActive), that the program is
//     ready and its input empty (ErrNotReady), and that the terminal is not
//     left behind (ErrLeftBehind); it holds every viewer byte, pastes the
//     line, waits until the line is seen in the input, and only then sends
//     CR. A line not seen sends nothing more, marks the terminal left behind
//     and returns ErrNotLanded; the mark clears only once a settled screen
//     shows the input empty.
//   - Close sends SIGHUP, then SIGKILL after a grace period.
//   - Look is the strict look (sole.go): a holder that gives no answer is
//     named in it, never left out as List leaves it out.
//   - Check proves that Start could start spec, and starts no terminal.
type Host interface {
	Start(ctx context.Context, spec Spec) (Term, error)
	Check(ctx context.Context, spec Spec) error
	List(ctx context.Context, project string) ([]Term, error)
	Look(ctx context.Context) (Look, error)
	Close(ctx context.Context, id TermID) error
	Screen(ctx context.Context, id TermID, lines int) (Screen, error)
	Activity(ctx context.Context, id TermID) (Activity, error)
	Processes(ctx context.Context, id TermID) ([]Proc, error)
	Submit(ctx context.Context, id TermID, line Line) error
	WaitScreen(ctx context.Context, id TermID, match string, d time.Duration) (bool, error)
	Ping(ctx context.Context) error
	Describe(ctx context.Context) (HostInfo, error)
}
