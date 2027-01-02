package agentstate

import (
	"cmp"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
)

// Background work: herdr exit step 2b, spec 2026-11-10-herdr-exit-design.md
// 4.3b. An agent can end its turn while a subagent or a background command
// still runs; a /clear, relaunch or drain then loses work. A pure judgement,
// wired to nothing yet (step 9 makes the dispatcher skip on it).

// The sources of background facts a profile may declare authoritative.
const (
	SourceHooks   = "hooks"   // subagent start/stop pairs, agy's Stop field fullyIdle
	SourceProcess = "process" // the agent's descendants, seen by its host
	SourceScreen  = "screen"  // a running-tasks list the client shows
	// SourceDeclared is the agent's own declared record (agentbus background):
	// always running while it lasts, never authoritative for none
	// (background-work-visible §4b).
	SourceDeclared = "declared"
)

var sources = map[string]bool{SourceHooks: true, SourceProcess: true, SourceScreen: true}

// HelperCPU is how active a helper may be and still be idle: CPU time grown
// by at most this share of the window (agentstate.helper_cpu, 4.3b; a setting
// once the dispatcher reads it).
const HelperCPU = 0.02

// Background is a client's background-work profile. Authoritative: the
// sources whose "none" counts; a client whose tools need not run under its
// own process (Codex's app-server, Grok's leader) never lists process.
// Helpers: command names of the client's long-lived children (MCP servers,
// its daemons), idle unless active. Screen: a running-tasks list on screen.
type Background struct {
	Authoritative []string
	Helpers       []*regexp.Regexp
	Screen        []*regexp.Regexp
	// DirectHelpers: the client's own direct children that are not a shell
	// are its helpers (its MCP stdio servers, its daemons), and so are their
	// descendants (npx's node, codegraph's watcher), never background work
	// whatever their CPU: the client runs every tool command under a
	// shell, so work it starts is a shell's descendant (Claude Code:
	// "bash -c source …snapshot…"). A client whose commands may be exec'd in
	// place by a one-command shell does not declare it.
	DirectHelpers bool
	// HelperBranches: the names of direct children that are the client's
	// helpers, with their subtrees, whatever their CPU (Codex's code-mode
	// host): for a client that cannot declare DirectHelpers, since only a
	// listed name is a helper and a command exec'd in place still counts.
	HelperBranches []*regexp.Regexp
	// HelperBranchArgs: the argv of direct children that are the client's
	// helpers, with their subtrees, whatever their CPU: an MCP server whose
	// name says nothing (codegraph's node is MainThread, like any node;
	// background-mcp-helper). An argv not read matches none: it counts.
	HelperBranchArgs []*regexp.Regexp
	// CodeIntelRelay: the code-intel relay the launcher declares to this
	// client is its helper, with its backends (code-intel §8), when its host
	// proved it: its executable is an agentbus, any copy, and its argv
	// exactly the relay's (RelayHelperOf). Claude Code needs none
	// (DirectHelpers).
	CodeIntelRelay bool
}

// shells are the names a client's tool command runs under: a direct child by
// one of these names is a command, not a helper.
var shells = map[string]bool{"sh": true, "bash": true, "dash": true, "zsh": true, "fish": true, "ksh": true}

// IsShell: name is a shell a command runs under.
func IsShell(name string) bool { return shells[name] }

// Proc is one descendant of the agent's process. CPUGrowth: CPU time it used
// over the facts' window.
type Proc struct {
	Name string
	// Listen: a redis-server or valkey-server's address, from its process
	// title as its host read it (holder-drain-ux); "" for any other.
	Listen    string
	Start     time.Time
	CPUGrowth time.Duration
	// Branch: the name of the agent's direct child whose subtree holds it,
	// its own name when it is that child; "" when unknown (DirectHelpers
	// reads it: a process under a helper is the helper's).
	Branch string
	// BranchArgsHelper: that direct child's argv is one this client's profile
	// names (HelperBranchArgs), as its host matched it (HelperOf); false
	// when not, or not read.
	BranchArgsHelper bool
	// Seen is when the host first saw it (background-work-visible step 2):
	// OldestAge counts from it when Start is unknown. It never enters What(),
	// whose text the dispatcher's once-per-change records compare (foureyes).
	Seen time.Time
}

// ProcessFacts are the agent's descendants over the last Window.
type ProcessFacts struct {
	Window time.Duration
	Procs  []Proc
}

// HookFacts are what the client's hooks said since its session started:
// subagents running, and agy's fullyIdle from its last Stop (nil: not said).
type HookFacts struct {
	Subagents int
	Tasks     int // the other tasks in flight (shell, monitor…), from Claude's Stop list (background-work-visible step 1)
	// ProcTasks: of Tasks, those that run as a process of the client (a
	// shell, a command monitor; bus.BgTask.RunsProcess). Judge believes them
	// only while the process source, read, sees a descendant
	// (dispatch-bg-tasks).
	ProcTasks int
	FullyIdle *bool
}

// Apply counts one hook event. A start adds, a stop removes (never below
// zero), and SessionStart resets everything, so a lost stop cannot hold the
// fact forever. The caller starts from zero when the process ends.
func (h HookFacts) Apply(event string) HookFacts {
	switch event {
	case "SubagentStart":
		h.Subagents++
	case "SubagentStop":
		if h.Subagents > 0 {
			h.Subagents--
		}
	case "SessionStart":
		h = HookFacts{}
	}
	return h
}

// Facts are what is known of an agent now; a nil source was not read.
// ExtraHelpers: the MCP servers the launcher configured for it, by command
// name.
type Facts struct {
	Process      *ProcessFacts
	Hooks        *HookFacts
	Screen       *string
	Declared     *string // the agent's declared text, unexpired (nil: none)
	ExtraHelpers []string
	// Ignore: process names never counted as background work, whatever
	// their CPU or branch (dispatch.background_ignore): the clients' own
	// helpers, which may run under a shell or an unread branch.
	Ignore []string
}

// BackgroundState is the judgement. Its zero value is unknown: fail closed.
type BackgroundState int

const (
	BackgroundUnknown BackgroundState = iota
	BackgroundNone
	BackgroundRunning
)

func (s BackgroundState) String() string {
	return [...]string{"unknown", "none", "running"}[s]
}

// Judgement is the background fact of one agent, with what runs.
type Judgement struct {
	State    BackgroundState
	running  []string
	work     []Work        // what running says, by group (Work)
	procs    int           // the process source's active non-helper descendants
	oldest   time.Duration // the oldest of them's age (0: none, or no start known)
	source   string        // the first source that said running
	procRead bool          // the process source was read (dispatch-bg-tasks)
	base     *Judgement    // the judgement without the declaration (set only when it counted)
	// What an unknown judgement checked (holder-drain-ux): no authoritative
	// source at all, or the authoritative sources read and not read.
	noSource     bool
	read, unread []string
}

// sourceWords are a source as the person reads it.
var sourceWords = map[string]string{SourceHooks: "its hooks", SourceProcess: "its process list", SourceScreen: "its screen"}

// UnknownWhy says what an unknown judgement checked: "cannot inspect" when
// its client gives no authoritative source, else which source could not be
// read (and which were, with nothing in them); "" when it is not unknown.
func (j Judgement) UnknownWhy() string {
	if j.State != BackgroundUnknown {
		return ""
	}
	if j.noSource {
		return "cannot inspect: its client reports none"
	}
	words := func(srcs []string) string {
		var w []string
		for _, s := range srcs {
			w = append(w, cmp.Or(sourceWords[s], s))
		}
		return strings.Join(w, " and ")
	}
	why := "unknown: " + words(j.unread) + " could not be read"
	if len(j.read) > 0 {
		why += " (" + words(j.read) + " were read: none)"
	}
	return why
}

// Source is the source that made the judgement block: hooks, process,
// screen or declared; "unknown" when no authoritative source was read
// (background-work-visible §4a); "" when it does not block.
func (j Judgement) Source() string {
	switch {
	case j.State == BackgroundUnknown:
		return "unknown"
	case j.State == BackgroundRunning:
		return j.source
	}
	return ""
}

// WithoutDeclared is the judgement of the other sources alone: what the
// auto-clear reads once the agent's context episode has escalated (§4b).
func (j Judgement) WithoutDeclared() Judgement {
	if j.base != nil {
		return *j.base
	}
	return j
}

// ProcessRead is whether the process source was read for this judgement
// (dispatch-bg-tasks: Procs 0 is then a tree with none).
func (j Judgement) ProcessRead() bool { return j.procRead }

// Procs is how many active non-helper descendants the process source saw
// (background-work-visible step 2: the observation's bg_procs).
func (j Judgement) Procs() int { return j.procs }

// OldestAge is the oldest of them's age (bg_oldest), 0 when none.
func (j Judgement) OldestAge() time.Duration { return j.oldest }

// What lists what runs: `subagent ×2, process 'pytest' 4m`.
func (j Judgement) What() string { return strings.Join(j.running, ", ") }

// The groups of Work. WorkOthers is a reader's: the names it leaves out.
const (
	WorkSubagent = "subagent"
	WorkTask     = "task"
	WorkBroker   = "broker"
	WorkProgram  = "program"
	WorkOthers   = "others"
)

// ValidWork: what is a group of Work.
func ValidWork(what string) bool {
	return slices.Contains([]string{WorkSubagent, WorkTask, WorkBroker, WorkProgram, WorkOthers}, what)
}

// Work is N running things of one kind, by name for a broker and a program.
type Work struct {
	What string `json:"what"`
	Name string `json:"name,omitempty"`
	N    int    `json:"n"`
}

// Work is what runs, by group: the subagents, the tasks, then the brokers and
// the programs by name, the most frequent first. What is known to run but not
// counted (a client's word, its screen, the agent's own declaration) is one
// task when nothing else says one.
func (j Judgement) Work() []Work {
	var out []Work
	for _, w := range j.work {
		i := slices.IndexFunc(out, func(o Work) bool { return o.What == w.What && o.Name == w.Name })
		switch {
		case i < 0:
			out = append(out, w)
		case w.What == WorkBroker || w.What == WorkProgram:
			out[i].N += w.N
		}
	}
	order := []string{WorkSubagent, WorkTask, WorkBroker, WorkProgram}
	slices.SortStableFunc(out, func(a, b Work) int {
		kind := slices.Index(order, a.What) - slices.Index(order, b.What)
		if a.Name == "" || b.Name == "" {
			return kind
		}
		return cmp.Or(b.N-a.N, cmp.Compare(a.Name, b.Name), kind)
	})
	return out
}

// Blocks: running or unknown, so /clear, relaunch, swap, suspend, pop-retire
// and drain skip the agent (4.3b); a wake is still allowed.
func (j Judgement) Blocks() bool { return j.State != BackgroundNone }

// Judge: running when any source says so, even one not authoritative; none
// only when every authoritative source was read and says none; unknown
// otherwise (no authoritative source, or one not read).
func (b Background) Judge(f Facts, now time.Time) Judgement {
	var j Judgement
	read := map[string]bool{}
	say := func(src, what string, w ...Work) {
		j.work = append(j.work, w...)
		if len(j.running) == 0 {
			j.source = src
		}
		j.running = append(j.running, what)
	}
	var procWhat []string // the process source's, said after the hooks'
	var procWork []Work   // theirs
	if p := f.Process; p != nil {
		read[SourceProcess] = true
		j.procRead = true
		for _, pr := range p.Procs {
			if slices.Contains(f.Ignore, pr.Name) { // dispatch.background_ignore: a client's helper by name
				continue
			}
			if b.helperBranch(pr.Branch, pr.BranchArgsHelper) { // the client's own MCP server or daemon, or its child
				continue
			}
			if b.helper(pr.Name, f.ExtraHelpers) && float64(pr.CPUGrowth) <= HelperCPU*float64(p.Window) {
				continue
			}
			what, kind := "process '"+clean(pr.Name, 40)+"'", WorkProgram
			if pr.Listen != "" { // a broker it started: still its work, named (holder-drain-ux)
				what, kind = clean(pr.Name, 40)+" on "+clean(pr.Listen, 120), WorkBroker
			}
			procWork = append(procWork, Work{What: kind, Name: cmp.Or(clean(pr.Name, 40), "?"), N: 1})
			j.procs++
			if !pr.Start.IsZero() {
				what += " " + age(now.Sub(pr.Start))
				j.oldest = max(j.oldest, now.Sub(pr.Start))
			} else if !pr.Seen.IsZero() {
				j.oldest = max(j.oldest, now.Sub(pr.Seen))
			}
			if pr.Listen != "" {
				what += ", a test broker you can stop"
			}
			procWhat = append(procWhat, what)
		}
	}
	if h := f.Hooks; h != nil {
		read[SourceHooks] = true
		if h.Subagents > 0 {
			say(SourceHooks, fmt.Sprintf("subagent ×%d", h.Subagents), Work{What: WorkSubagent, N: h.Subagents})
		}
		tasks := h.Tasks
		if f.Process != nil && j.procs == 0 { // the tree read, none under the client: its process tasks are gone (dispatch-bg-tasks)
			tasks -= min(h.ProcTasks, tasks)
		}
		if tasks > 0 {
			say(SourceHooks, fmt.Sprintf("background task ×%d", tasks), Work{What: WorkTask, N: tasks})
		}
		if h.FullyIdle != nil && !*h.FullyIdle {
			say(SourceHooks, "background tasks", Work{What: WorkTask, N: 1})
		}
	}
	for i, w := range procWhat {
		say(SourceProcess, w, procWork[i])
	}
	if f.Screen != nil { // parseProfile refuses an authoritative screen with no pattern
		read[SourceScreen] = true
		if anyMatch(b.Screen, Strip(*f.Screen)) {
			say(SourceScreen, "background work on screen", Work{What: WorkTask, N: 1})
		}
	}
	switch {
	case len(j.running) > 0:
		j.State = BackgroundRunning
	case len(b.Authoritative) == 0:
		j.State, j.noSource = BackgroundUnknown, true
	default:
		j.State = BackgroundNone
		for _, a := range b.Authoritative {
			if !read[a] {
				j.State = BackgroundUnknown
				j.unread = append(j.unread, a)
			} else {
				j.read = append(j.read, a)
			}
		}
	}
	if d := f.Declared; d != nil { // the agent's own words: running while they last (§4b)
		base := j
		say(SourceDeclared, "declared: "+clean(*d, 60), Work{What: WorkTask, N: 1})
		j.State, j.base = BackgroundRunning, &base
	}
	return j
}

// helperBranch: a process under one of the client's own direct children,
// any non-shell one with DirectHelpers, a listed one with HelperBranches,
// one whose argv the host matched to HelperBranchArgs (argsHelper).
func (b Background) helperBranch(branch string, argsHelper bool) bool {
	if branch == "" {
		return false
	}
	return b.DirectHelpers && !shells[branch] || anyMatch(b.HelperBranches, branch) || argsHelper
}

// HelperOf names the clients whose profile's helper_branch_args match args,
// sorted; none for "" (an argv not read). The holder calls it on each
// process's argv, which it never sends (background-mcp-helper r2).
func HelperOf(args string) []string {
	if args == "" {
		return nil
	}
	var out []string
	for name, p := range profiles {
		if anyMatch(p.Background.HelperBranchArgs, args) {
			out = append(out, name)
		}
	}
	slices.Sort(out)
	return out
}

func (b Background) helper(name string, extra []string) bool {
	for _, e := range extra {
		if name == e {
			return true
		}
	}
	return anyMatch(b.Helpers, name)
}

// age is a short duration: 30s, 4m, 2h.
func age(d time.Duration) string {
	switch {
	case d < 0: // a clock behind the start
		return "0s"
	case d < time.Minute:
		return fmt.Sprintf("%ds", int(d/time.Second))
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d/time.Minute))
	}
	return fmt.Sprintf("%dh", int(d/time.Hour))
}

// relayName is ValidName's rule: a project, agent or role name.
var relayName = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,31}$`).MatchString

// RelayHelperOf names the clients whose profile declares the code-intel
// relay (CodeIntelRelay) when argv, every word, is exactly the relay the
// launcher declares: <agentbus> code-intel mcp --project <p> --agent <a>
// --role <r>, each name valid; nil for anything else. argv[0] is not read:
// the caller proves the executable (holder.relayHelperOf), since any
// process may set its argv (reviewer-codex on code-intel-2 r3).
func RelayHelperOf(argv []string) []string {
	if len(argv) != 9 || argv[1] != "code-intel" || argv[2] != "mcp" || argv[3] != "--project" || argv[5] != "--agent" || argv[7] != "--role" ||
		!relayName(argv[4]) || !relayName(argv[6]) || !relayName(argv[8]) {
		return nil
	}
	var out []string
	for name, p := range profiles {
		if p.Background.CodeIntelRelay {
			out = append(out, name)
		}
	}
	slices.Sort(out)
	return out
}
