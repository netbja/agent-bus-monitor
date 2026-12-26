package main

import (
	"strconv"
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
)

// fakeWriter records sends; Thread blocks until release is closed (when set).
type fakeWriter struct {
	mu        sync.Mutex
	sent      []string
	threads   int
	release   chan struct{}
	fail      error           // returned by Cmd and Notify when set
	left      int             // questions left after an Answer
	answerID  string          // the ask id Answer reports (default: the one given)
	asks      []bus.Ask       // what Asks returns
	failFor   map[string]bool // TypedCmd fails for these targets
	resumeErr error           // returned by Resume when set
	ideas     []bus.Idea      // what Ideas returns; AddIdea and SetIdeaState change it
	ideaReqs  []string        // each AddIdea's request id
	// failAfterCommit: the next AddIdea stores the idea, then fails (a reply lost)
	failAfterCommit bool
	ids             []string // the ids the typed sends return, in order; then 1-0
}

// nextID is a typed send's id: the next of ids, else 1-0. Called locked.
func (f *fakeWriter) nextID() string {
	if len(f.ids) == 0 {
		return "1-0"
	}
	id := f.ids[0]
	f.ids = f.ids[1:]
	return id
}

func (f *fakeWriter) Resume(_ context.Context, by, message string) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sent = append(f.sent, "resume "+by)
	return f.resumeErr == nil, f.resumeErr
}

func (f *fakeWriter) TypedCmd(_ context.Context, from, target, command string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sent = append(f.sent, "cmd "+target+" "+command)
	if f.failFor[target] {
		return "", errors.New("refused")
	}
	return f.nextID(), f.fail
}

// HumanCmd records a directive busmon composed in the person's name.
func (f *fakeWriter) HumanCmd(_ context.Context, from, target, command string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sent = append(f.sent, "human "+target+" "+command)
	return f.nextID(), f.fail
}

func (f *fakeWriter) TypedCmdIntent(_ context.Context, from, target, command, intent, context string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sent = append(f.sent, "cmd "+target+" "+command+" intent="+intent+" context="+context)
	if f.failFor[target] {
		return "", errors.New("refused")
	}
	return f.nextID(), f.fail
}

// DraftReply records a pressed reply action (status-summary §5.4).
func (f *fakeWriter) DraftReply(_ context.Context, from, target, text, draftBy, ref string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sent = append(f.sent, "draft "+from+" "+target+" "+text+" by="+draftBy+" ref="+ref)
	return "2-0", f.fail
}

// AuditOpen records a pressed open action's audit line.
func (f *fakeWriter) AuditOpen(_ context.Context, by, reportID, arg string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sent = append(f.sent, "audit open "+by+" "+reportID+" "+arg)
	return nil
}

func (f *fakeWriter) TypedNotify(_ context.Context, from, message string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sent = append(f.sent, "notify "+message)
	return "1-0", f.fail
}

func (f *fakeWriter) HumanClose(_ context.Context, from, target, ref, message string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sent = append(f.sent, "close "+target+" "+ref)
	return "1-0", f.fail
}

func (f *fakeWriter) SetRequestPriority(_ context.Context, task, level, by string) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sent = append(f.sent, "priority "+task+" "+level+" "+by)
	return true, f.fail
}

func (f *fakeWriter) SetPlanPriority(_ context.Context, task, level, by string) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sent = append(f.sent, "plan priority "+task+" "+level+" "+by)
	return true, f.fail
}

func (f *fakeWriter) SortUnplanned(_ context.Context, s bus.Sort) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	who := s.By
	if s.Person {
		who += " person"
	}
	f.sent = append(f.sent, "sort "+s.Action+" "+s.Item+" "+s.Task+" "+who)
	return true, f.fail
}

func (f *fakeWriter) AddIdea(_ context.Context, d bus.IdeaDef) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sent = append(f.sent, "idea add "+d.By+" "+d.Title)
	f.ideaReqs = append(f.ideaReqs, d.Request)
	if f.fail != nil && !f.failAfterCommit {
		return "", f.fail
	}
	for _, it := range f.ideas { // the bus's request dedupe
		if d.Request != "" && it.Request == d.Request {
			return it.ID, nil
		}
	}
	f.ideas = append(f.ideas, bus.Idea{ID: "i" + strconv.Itoa(len(f.ideas)+1), IdeaDef: d, State: bus.IdeaToDiscuss})
	if f.failAfterCommit { // committed, the reply lost
		f.failAfterCommit = false
		return "", errors.New("i/o timeout")
	}
	return f.ideas[len(f.ideas)-1].ID, f.fail
}

func (f *fakeWriter) SetIdeaState(_ context.Context, id, expect, to, by string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sent = append(f.sent, "idea set "+id+" "+expect+" -> "+to+" "+by)
	if f.fail != nil {
		return f.fail
	}
	for i := range f.ideas {
		if f.ideas[i].ID == id {
			f.ideas[i].State = to
			f.ideas[i].Log = append(f.ideas[i].Log, bus.IdeaChange{From: expect, To: to, By: by, At: 1})
		}
	}
	return nil
}

func (f *fakeWriter) Ideas(context.Context) ([]bus.Idea, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]bus.Idea(nil), f.ideas...), nil
}

func (f *fakeWriter) MarkSeen(_ context.Context, person string, ids ...string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sent = append(f.sent, "seen "+person+" "+strings.Join(ids, ","))
	return f.fail
}

func (f *fakeWriter) ForgetAgent(_ context.Context, agent string) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sent = append(f.sent, "forget "+agent)
	return true, f.fail
}

func (f *fakeWriter) Thread(_ context.Context, id string) ([]bus.Event, error) {
	f.mu.Lock()
	f.threads++
	rel := f.release
	f.mu.Unlock()
	if rel != nil {
		<-rel
	}
	return []bus.Event{{ID: id, Kind: "cmd", Type: "directive", From: "master", Target: "codex", Message: "THREADROOT"}}, nil
}

func demoShared(now time.Time) *shared {
	return &shared{
		agents: map[string]*agentState{
			"coder": {state: "working", message: "refactoring the parser",
				stateAt: now.Add(-18 * time.Minute), lastSeen: now.Add(-18 * time.Minute), registered: true},
			"foureyes": {state: "blocked", message: "waiting for the API key", stateAt: now.Add(-30 * time.Second), gated: 1, registered: true},
			"sentinel": {lastSeen: now.Add(-90 * time.Second), registered: true},
		},
		budgets: map[string]bus.BudgetSnapshot{"anthropic": {SessionPct: 25, WeeklyPct: 44}},
		board:   map[string]bus.BoardEntry{"ui-theme": {Owner: "coder", State: "working", Updated: now.Unix()}},
		health:  health{ok: true, since: now},
		pilot:   "master",
	}
}

func feedEvents() []bus.Event {
	return []bus.Event{
		{ID: "1791649424000-0", Kind: "status", Agent: "coder", State: "working", Message: "parser"},
		{ID: "1791649425000-0", Kind: "cmd", Type: "directive", From: "master", Target: "codex", Message: "review render.go"},
		{ID: "1791649426000-0", Kind: "report", Agent: "kimi", RKind: "note", Message: "tests green"},
	}
}

// A silent agent keeps the state it declared; silence is shown as an age.
func TestScreenSilentAgentKeepsItsDeclaredState(t *testing.T) {
	screen := drawShell(t, demoShared(time.Now()), 160, 40)
	for _, want := range []string{"coder", "working", "18m", "foureyes", "blocked", "gate 1", "sentinel"} {
		if !strings.Contains(screen, want) {
			t.Errorf("screen lacks %q:\n%s", want, screen)
		}
	}
	if strings.Contains(screen, "offline") {
		t.Errorf("silence rendered as a guess:\n%s", screen)
	}
	// A report-only agent declared nothing: "—", never an invented state.
	for _, line := range strings.Split(screen, "\n") {
		if strings.Contains(line, "sentinel") && !strings.Contains(line, GlyphDash) {
			t.Errorf("sentinel row should show no declared state: %q", line)
		}
	}
}

func TestScreenReportsTheMonitorsOwnConnection(t *testing.T) {
	now := time.Now()
	st := demoShared(now)
	st.health = health{ok: false, since: now.Add(-12 * time.Second), err: "connection refused"}
	if screen := drawShell(t, st, 160, 40); !strings.Contains(screen, GlyphBlocked+" bus down 12s") {
		t.Errorf("a broken monitor link must be named:\n%s", screen)
	}
	if screen := drawShell(t, st, 64, 22); !strings.Contains(screen, GlyphBlocked+" bus 12s") {
		t.Errorf("narrow header must keep health:\n%s", screen)
	}
}

// fakeReader counts every read; fail makes PilotDriver fail (broker down).
type fakeReader struct {
	calls map[string]int
	fail  bool

	conductor  bool     // ConductorAlive
	changes    []string // ChangeNames
	missionHashes map[string]map[string]string // ReadMissionHash, by change
	missionErr    error
	conductorErr  error // ConductorAlive
	svcInst    *bus.ServicesInstall
	svcRecs    map[string]bus.ServiceRecord
	snaps      map[string]bus.AgentSnapshot // Agents, when set
	armed      map[string]string            // ArmedAgents, when set
	pause      *bus.PauseRecord
	marks      map[string]string
	observed   map[string]bus.Observation
	swaps      map[string]bool
	intents    map[string]bus.SwapIntent // SwapIntents, beside swaps (plain swaps)
	handoffs   map[string]bus.Handoff
	fallbacks  map[string]bus.FallbackRecord
	helpers    map[string]bus.HelperRecord // {p}:helpers (code-intel §8)
	helpersErr error
	run        *bus.RunRecord // {p}:run (busmon-quota-hold-mark)
	runErr     error
	board      map[string]bus.BoardEntry // Board, when set
	boardErr   error                     // Board fails with it, when set
	verdicts   map[string]bus.ModelVerdict
	asks       []bus.Ask
	pauseErr   error // returned by Pause when set
	contexts   map[string]bus.ContextFill
	// backgrounds is each agent's background work (progress-line §4);
	// backgroundErr fails its read.
	backgrounds   map[string]bus.Background
	backgroundErr error
	// bgTasks is each agent's hooks record (background-work-visible step 3);
	// bgTasksErr fails its read.
	bgTasks    map[string]bus.BgTasks
	bgProcs    map[string]bus.ProcID // the last BgTasksOf's processes
	bgTasksErr error
	contextErr error                        // returned by Context when set
	gates      map[string]map[string]string // OpenChallenges by gated name, when set
	// agentsErr, asksErr and gatesErr fail those reads (the Projects page's
	// counts: a partial read is ?).
	agentsErr, asksErr, gatesErr, recentErr error
}

func (f *fakeReader) n(name string) { f.calls[name]++ }
func (f *fakeReader) PilotDriver(context.Context) (string, error) {
	f.n("PilotDriver")
	if f.fail {
		return "", errors.New("connection refused")
	}
	return "master", nil
}
func (f *fakeReader) ArmedAgents(context.Context) (map[string]string, error) {
	f.n("ArmedAgents")
	if f.armed != nil {
		return f.armed, nil
	}
	return map[string]string{}, nil
}
func (f *fakeReader) CmdLag(context.Context) (map[string]int64, error) {
	f.n("CmdLag")
	return nil, nil
}
func (f *fakeReader) Agents(context.Context) (map[string]bus.AgentSnapshot, error) {
	f.n("Agents")
	if f.agentsErr != nil {
		return nil, f.agentsErr
	}
	if f.snaps != nil {
		return f.snaps, nil
	}
	return map[string]bus.AgentSnapshot{"coder": {State: "working", TS: 1, PID: 42}, "kimi": {State: "idle", TS: 1}}, nil
}
func (f *fakeReader) Usage(context.Context) (map[string]bus.UsageSnapshot, error) {
	f.n("Usage")
	return map[string]bus.UsageSnapshot{"coder": {Ctx: "120k ctx"}}, nil
}
func (f *fakeReader) Budgets(context.Context) (map[string]bus.BudgetSnapshot, error) {
	f.n("Budgets")
	return map[string]bus.BudgetSnapshot{"anthropic": {SessionPct: 25}}, nil
}
func (f *fakeReader) Board(context.Context) (map[string]bus.BoardEntry, error) {
	f.n("Board")
	if f.boardErr != nil {
		return nil, f.boardErr
	}
	if f.board != nil {
		return f.board, nil
	}
	return map[string]bus.BoardEntry{"t": {Owner: "coder", State: "working"}}, nil
}
func (f *fakeReader) Recent(context.Context, []string, int) ([]bus.Event, map[string]string, error) {
	f.n("Recent")
	return nil, nil, f.recentErr
}
func (f *fakeReader) ServiceStates(context.Context) (*bus.ServicesInstall, map[string]bus.ServiceRecord, error) {
	f.n("ServiceStates")
	return f.svcInst, f.svcRecs, nil
}
func (f *fakeReader) DispatchAlive(context.Context) (bool, error) {
	f.n("DispatchAlive")
	return true, nil
}
func (f *fakeReader) Obligation(context.Context, string, time.Duration) (bus.Obligation, error) {
	f.n("Obligation")
	return bus.Obligation{Unread: 2}, nil
}
func (f *fakeReader) Wake(context.Context, string) (bus.WakeRecord, bool, error) {
	f.n("Wake")
	return bus.WakeRecord{}, false, nil
}
func (f *fakeReader) OpenChallenges(_ context.Context, agent string) (map[string]string, error) {
	f.n("OpenChallenges")
	if f.gatesErr != nil {
		return nil, f.gatesErr
	}
	return f.gates[agent], nil
}

// The person's own gate is read when the person is no agent, and kept as the
// snapshot's personGates; the default identity "pilot" is never read.
func TestPollReadsThePersonsGate(t *testing.T) {
	f := &fakeReader{calls: map[string]int{}, gates: map[string]map[string]string{
		"charlie": {"1793000000001-0": "master|sign off"}, "coder": {"1793000000002-0": "master|review"}}}
	st := &shared{person: "charlie", agents: map[string]*agentState{}, budgets: map[string]bus.BudgetSnapshot{}, board: map[string]bus.BoardEntry{}}
	pollOnce(context.Background(), f, st, 1) // the agents arrive
	pollOnce(context.Background(), f, st, 2)
	if len(st.personGates) != 1 || st.personGates["1793000000001-0"] == "" {
		t.Fatalf("personGates = %v", st.personGates)
	}
	items := forYou(takeSnapshot(st, time.Now()), nil)
	if len(items) != 1 || items[0].Agent != "charlie" || items[0].By != "master" {
		t.Fatalf("for you = %+v", items)
	}
	pilot := &shared{person: defaultHuman, agents: map[string]*agentState{}, budgets: map[string]bus.BudgetSnapshot{}, board: map[string]bus.BoardEntry{}}
	f.gates[defaultHuman] = map[string]string{"x": "master|y"}
	pollOnce(context.Background(), f, pilot, 1)
	pollOnce(context.Background(), f, pilot, 2)
	if len(pilot.personGates) != 0 {
		t.Fatalf("the default identity's gate was read: %v", pilot.personGates)
	}
}

func TestBrokerDownKeepsValues(t *testing.T) {
	f := &fakeReader{calls: map[string]int{}}
	st := &shared{agents: map[string]*agentState{}, budgets: map[string]bus.BudgetSnapshot{}, board: map[string]bus.BoardEntry{}, health: health{ok: true}}
	pollOnce(context.Background(), f, st, 1)
	pollOnce(context.Background(), f, st, 6)
	f.fail = true
	pollOnce(context.Background(), f, st, 7)
	if st.health.ok || len(st.budgets) == 0 || len(st.board) == 0 || st.pilot != "master" {
		t.Fatalf("broker down blanked the model: %+v", st)
	}
	if c := queueCell(st.agents["coder"], TierWide); c.Text != "2?" {
		t.Fatalf("queue after failure %q, want 2?", c.Text)
	}
	if s := drawShell(t, st, 160, 45); !strings.Contains(s, "bus down") || !strings.Contains(s, "2?") {
		t.Fatalf("screen:\n%s", s)
	}
}

// A free-text ref can neither inject tview tags nor add rows (final review #3).
func TestDetailRefIsSanitised(t *testing.T) {
	now := time.Now()
	base := bus.Event{ID: "1791649884000-0", Kind: "cmd", From: "a", Target: "b", Type: "directive", Message: "m", Ref: "pr-42"}
	hostile := base
	hostile.Ref = "[red]pr-42\ntext  complete"
	clean := detailText(base, now, now, threadState{Loaded: true})
	got := detailText(hostile, now, now, threadState{Loaded: true})
	if strings.Count(plainOf(got), "\n") != strings.Count(plainOf(clean), "\n") {
		t.Fatalf("a ref newline added rows:\n%s", plainOf(got))
	}
	if !strings.Contains(drawnText(got), "[red]pr-42") {
		t.Fatalf("ref tag not escaped:\n%s", drawnText(got))
	}
}

func (f *fakeReader) ConductorAlive(context.Context) (bool, error) {
	f.n("ConductorAlive")
	return f.conductor, f.conductorErr
}
func (f *fakeReader) ChangeNames(context.Context) ([]string, error) {
	f.n("ChangeNames")
	return f.changes, nil
}

func TestPollMissionsState(t *testing.T) {
	for _, c := range []struct {
		alive   bool
		changes []string
		want    string
	}{{true, nil, "up"}, {false, []string{"chg"}, "down"}, {false, nil, ""}} {
		f := &fakeReader{calls: map[string]int{}, conductor: c.alive, changes: c.changes}
		st := &shared{agents: map[string]*agentState{}, budgets: map[string]bus.BudgetSnapshot{}, board: map[string]bus.BoardEntry{}, health: health{ok: true}}
		pollOnce(context.Background(), f, st, 1)
		if st.missions != c.want {
			t.Errorf("alive=%v changes=%v: missions %q, want %q", c.alive, c.changes, st.missions, c.want)
		}
	}
}

func (f *fakeReader) Pause(context.Context) (*bus.PauseRecord, error) {
	f.n("Pause")
	if f.pauseErr != nil {
		return nil, f.pauseErr
	}
	return f.pause, nil
}

func (f *fakeReader) Backgrounds(_ context.Context, agents []string) (map[string]bus.Background, error) {
	f.n("Backgrounds")
	out := map[string]bus.Background{}
	for _, a := range agents {
		if v, ok := f.backgrounds[a]; ok {
			out[a] = v
		}
	}
	return out, f.backgroundErr
}

func (f *fakeReader) Run(context.Context) (*bus.RunRecord, error) {
	f.n("Run")
	return f.run, f.runErr
}

func (f *fakeReader) Helpers(context.Context) (map[string]bus.HelperRecord, error) {
	f.n("Helpers")
	return f.helpers, f.helpersErr
}

func (f *fakeReader) BgTasksOf(_ context.Context, procs map[string]bus.ProcID) (map[string]bus.BgTasks, error) {
	f.n("BgTasksOf")
	f.bgProcs = procs
	out := map[string]bus.BgTasks{}
	for a := range procs {
		if v, ok := f.bgTasks[a]; ok {
			out[a] = v
		}
	}
	return out, f.bgTasksErr
}

func (f *fakeReader) Context(context.Context) (map[string]bus.ContextFill, error) {
	f.n("Context")
	return f.contexts, f.contextErr
}
func (f *fakeReader) Observed(context.Context) (map[string]bus.Observation, error) {
	f.n("Observed")
	return f.observed, nil
}
func (f *fakeReader) SwapIntents(context.Context) (map[string]bus.SwapIntent, error) {
	f.n("SwapIntents")
	out := map[string]bus.SwapIntent{}
	for r, ok := range f.swaps {
		if ok {
			out[r] = bus.SwapIntent{}
		}
	}
	for r, in := range f.intents {
		out[r] = in
	}
	return out, nil
}
func (f *fakeReader) Handoffs(context.Context) (map[string]bus.Handoff, error) {
	f.n("Handoffs")
	return f.handoffs, nil
}
func (f *fakeReader) Fallbacks(context.Context) (map[string]bus.FallbackRecord, error) {
	f.n("Fallbacks")
	return f.fallbacks, nil
}
func (f *fakeReader) ModelVerdicts(context.Context) (map[string]bus.ModelVerdict, error) {
	f.n("ModelVerdicts")
	return f.verdicts, nil
}
func (f *fakeReader) QuotaMarks(context.Context) (map[string]string, error) {
	f.n("QuotaMarks")
	return f.marks, nil
}

func (f *fakeWriter) Answer(_ context.Context, askID, qid, by, choice, text string) (string, int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sent = append(f.sent, "answer "+askID+" "+qid+" "+choice+text)
	if f.answerID != "" {
		askID = f.answerID
	}
	return askID, f.left, f.fail
}

func (f *fakeWriter) TypedDrainApproval(_ context.Context, person, askID, qid, choice string) (string, int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sent = append(f.sent, "drain yes "+askID+" "+qid+" "+choice+" by "+person)
	if f.answerID != "" {
		askID = f.answerID
	}
	return askID, f.left, f.fail
}

func (f *fakeWriter) TypedRetroApproval(_ context.Context, person, askID, qid, choice, digest string) (string, int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sent = append(f.sent, "retro yes "+askID+" "+qid+" "+choice+" by "+person+" digest "+digest)
	if f.answerID != "" {
		askID = f.answerID
	}
	return askID, f.left, f.fail
}

func (f *fakeWriter) TypedInstallApproval(_ context.Context, person, askID, qid, choice string) (string, int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sent = append(f.sent, "install yes "+askID+" "+qid+" "+choice+" by "+person)
	if f.answerID != "" {
		askID = f.answerID
	}
	return askID, f.left, f.fail
}

func (f *fakeReader) Asks(context.Context) ([]bus.Ask, error) {
	f.n("Asks")
	return f.asks, f.asksErr
}

func (f *fakeWriter) Asks(context.Context) ([]bus.Ask, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.asks, nil
}

func (f *fakeReader) Project() string { return "demo" }
func (f *fakeReader) ReadMissionHash(_ context.Context, key string) (map[string]string, error) {
	f.n("ReadMissionHash")
	if f.missionErr != nil {
		return nil, f.missionErr
	}
	return f.missionHashes[strings.TrimPrefix(key, bus.MissionsKey("demo", ""))], nil
}

// TypedReplyIntent records the chat's reply on the agent's newest message
// (busmon-future §8.3).
func (f *fakeWriter) TypedReplyIntent(_ context.Context, from, target, command, ref, intent, context string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sent = append(f.sent, "reply "+target+" "+command+" ref="+ref+" intent="+intent+" context="+context)
	if f.failFor[target] {
		return "", errors.New("refused")
	}
	return f.nextID(), f.fail
}
