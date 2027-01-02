package main

import (
	"context"
	"slices"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/codeintel"
)

// The Elm shell (busmon Charm spec, step b): one Model, Update drives every
// change, View paints the model and does nothing else. main.go runs it (step c).

// pollMsg is one tick's snapshot, taken by pollCmd at `at`.
type pollMsg struct {
	snap     snapshot
	at       time.Time
	swaps    []bus.SwapEvent // the swap ledger's entries new since the last pollMsg
	swapLost bool            // entries were trimmed before they were read
}

// tickMsg schedules the next poll.
type tickMsg time.Time

// tailMsg is a batch of events from the tail goroutine (Program.Send).
type tailMsg struct {
	events   []bus.Event
	backfill bool // the start's backfill: history, never a notice
}

// fadeMsg is a fade frame: only the waiting words change (busmon Charm spec,
// "Caching"). It moves the clock and bumps no data; scheduleFade sends it
// only while an agent waits.
type fadeMsg time.Time

// shellConfig is what the shell is started with.
type shellConfig struct {
	// fullPath sends every key through refresh and a fresh base: the twin
	// the fast path's frames are compared with (compose-input-latency §7).
	fullPath bool
	// memoryLocal answers where the Memory page reads (tests); nil: the rule
	// on this machine (memoryLocalOf).
	memoryLocal func() (bool, string)
	// badge makes the project's name a badge for its first projectBadgeFor
	// (busmon-project-badge); main sets it, and lastProject when busmon chose
	// the project itself (no -p, no AGENT_BUS_PROJECT): the bottom line says so.
	badge, lastProject bool
	// holders reads the project's holders on this host for the Services page
	// (agent-screen-blocked §4); nil reads none.
	holders func(context.Context) ([]holderRow, error)
	ctx     context.Context
	// worktrees is the project's checkout on this machine and its delivery
	// base, for the worktree overlay (F); nil: none known.
	worktrees     func() (repo, base string, err error)
	reader        busReader
	w             busWriter // sends, answers, thread reads, removals, resume
	st            *shared
	project, self string
	// codeIntelPins are the pins an install ask is checked against (code-intel
	// 3b, security F1); nil: busmon's own embedded pins.
	codeIntelPins func() (codeintel.Pins, error)
	settings      busmonSettings // bell, fade and reminder timings (config.toml, busmon.toml)
	// sound plays the events' sounds (sound.go); nil = the terminal bell
	// alone, as before sounds (tests that inject none).
	sound      *soundOut
	cache      *busmonCache // the local cache: snoozes, last visit
	cachePath  string       // where it is saved ("" never saves)
	tour       *tourMarker  // the machine's tour marker; nil = the tour never opens by itself
	// docker runs the F3 pages' docker reads; nil = none at all (tests).
	docker svcRunner
	// about is where About reads the versions it cannot know itself.
	about aboutSources
	// brokerHost is --host, which overrides REDIS_HOST (bus.Connect): the
	// Redis page states container facts only for the broker it reads.
	brokerHost string
	// liveFrom is busmon's start: a tail event older than it is history,
	// never a notice (the --limit 0 replay comes through the live tail).
	liveFrom time.Time
	// histDir is the history archive on this host ("" = none: live streams only).
	histDir string
	// clip reads the clipboard's image for the compose window's ^V (zero =
	// the machine's tools); attachDir is where a pasted image is saved ("" =
	// pasting says so and saves nothing).
	clip      clipTools
	opener    urlOpener // the browser of Details on a merge's card (zero = none)
	attachDir string
	// The settings page (C): the environment its config.toml is found and
	// resolved through (nil = none: a test reads no file), busmon's flags
	// (read-only rows), and how a theme applies at once (nil = next start).
	getenv func(string) string
	// ancestor names the registered agent this busmon descends from, for the
	// person-only acts (X on a service card); nil = no check.
	ancestor func(context.Context) (string, error)
	flags    settingsFlags
	retheme  func(name string) (*Theme, error)
	// Z (sleep.go): the runner of agentbus suspend/resume, the project's
	// suspend.log, suspend.wait; nil = Z says there is no agentbus to run.
	sleepRunner func(args []string, log string) (<-chan error, error)
	sleepLog    func(project string) string
	sleepWait   func() time.Duration
	drain       *drainSource // /drain (drain.go); nil = this busmon drains nothing
	// terms reads the project's holder terminals for an agent page's preview
	// (termpreview.go); nil = no preview. agentbusBin runs attach (t).
	terms       termReader
	agentbusBin string
	// acl runs the broker ACL's check and sync (aclsync.go); nil = this busmon
	// runs none (tests, a busmon not given one).
	acl *aclWatch
	// admin is the Projects page's sources (M); nil = every part unknown.
	admin *adminSource
	// native reads this host's native broker (projects_native.go); nil: none.
	native *nativeSource
	// The project switch (project-switch note): the target's keys on this
	// broker, and the broker's projects (/project's completions).
	projectHasKeys func(ctx context.Context, project string) (bool, error)
	listProjects   func(ctx context.Context) ([]string, error)
	// from is the project a switch left (--from): B goes back to it; ""
	// when busmon did not start from a switch (project-switch-ux item 4).
	from string
	// files is where the compose window's @ lists from; nil = no checkout
	// and no home on this machine (compose-at-file).
	files *atSource
}

// uiState is the person's place on the screen.
type uiState struct {
	// waitScreens are the last reads of the terminals of the agents For you
	// shows waiting in them (foryou_terminal.go): this busmon's memory only.
	waitScreens    map[string]termView
	focus          PanelID
	tab            PanelID   // the tabbed panel's tab
	view           PanelID   // the narrow tier's view
	showAll        bool      // dormant agents listed (a)
	agentsTouched  bool      // the person moved in Agents: stop following the top row
	agentsView     agentsView // the agents' strip: one line, at work or all, remembered in the local file (agents_view.go)
	agentsMore     bool      // X: the rows' five other columns, while busmon runs
	agentOpen      string    // the agent opened under its row, "" none
	agentHeld      bool      // its lines stay until what runs is done (holdAgentOpen)
	now            nowUI     // the Now tab's drawer, folds, Done and filter (busmon-three-tabs §4)
	planDone       bool      // d on the Plan tab: DONE shown (views-redesign §4)
	planDraft      bool      // D on the Plan tab: the draft over the active plan shown (onboarding §12.2)
	plan           planTabUI // the Plan tab's folds and filter (plan-lifecycle §B3, §B7)
	filter         feedFilter
	line           lineKind // what the input line edits (tea_input.go)
	edit           string   // its text
	tail           int      // its cursor, as the bytes after it (0: at the end; lineedit.go)
	pick           int      // the highlighted "@" completion
	msgDraft       string   // the message line's draft, kept by Esc
	pause          pauseCursor
	flash          string
	flashErr       bool
	themeSaving    bool // the switch's write of display.theme is running (theme_toggle.go)
	expanded       string                  // the row expanded in place (its list key), "" none
	expandIn       PanelID                 // the list it is in: Activity or For you
	prioBusy       bool                    // a priority write is in flight: + and - wait for its answer
	prioSeen       map[string]prioOverride // task -> the level this busmon wrote, until a board read begun after it
	compose        *composeState           // the compose window, when open (tea_compose.go)
	drafts         map[string]composeDraft // message drafts by recipient ("" a broadcast, "all", a name), each with its cursor (chat-v3-plan §2.1)
	lastDraft      string                  // the recipient whose draft was kept last: i and an opener with no recipient open it
	heldDrafts     []composeDraft          // a second draft to a recipient whose slot is taken, opening once that slot is spent
	chatAway       *chatAway               // the chat suspended by the page or dialog it opened (chat_session.go)
	beside         *composeState           // the chat beside the page while the page has the keyboard (chat_beside.go)
	esc            escMark                // the Esc just pressed, when a second one closes the chat (chat_close.go)
	chatOpen       bool                    // the chat is open beside the page, on a screen wide enough: remembered in the local file
	chats          map[string]*chatView    // each agent's thread as the person left it, while busmon runs
	chatEnds       map[string]time.Time    // the unread reports whose last row the chat shows, and since when (chat_read.go)
	askDrafts      map[string]string       // free answers being written, by ask|question
	inbox          map[string]inboxSeen      // the inbox's cards this busmon saw open, by key, while it runs (chat_inbox.go)
	chatSerial     int                     // the chat's thread loads, numbered: an older one's result is dropped
	chatSend       int                     // the chat's pending line the send in progress fills, 0 none
	// The compose window's deferred keys (compose_enter.go): their numbers,
	// a bracketed paste seen this session, the burst hint given once.
	deferSeq, runSeq      int
	sawPaste, burstHinted bool
	ideaDraft      string                  // a new idea's text while its window is closed (a on F6)
	ideaAdding     bool                    // an add is on its way: another waits for its result
	memoryDraft    string                  // the Memory page's a: its text while the window is closed
	ideaLast       *ideaChange             // this busmon's last state change, for u (ideas-triage)
	ideaReq        string                  // the request id of the text last sent (ideaReqText): a retry of it reuses the id
	ideaReqText    string
	askDraft       string            // a directive held once: its recipient has an open ask
	broadcastDraft string            // a broadcast warned about once: the next send sends it
	askChoose      *askChoice        // several recipients hold questions: the next digit picks one
	sending        bool              // a send is in flight
	pauseAck       string            // the send the person chose to make despite the pause
	pausePopup     *pauseDialog      // the pause popup, when open
	palSel         int               // the palette's chosen row (a leading / in the line)
	palMoved       bool              // ↑↓ moved it since the last edit: Enter runs that row
	palHidden      bool              // Esc hid the list; the next edit shows it again
	sleepAsk       *sleepAsk         // a Z waiting for its y
	// teamAsked: the team-start proposal was made in this episode (the
	// team down since it was last seen up); teamNotNow: its answer was Not
	// now (team_start.go).
	teamAsked, teamNotNow bool
	dialog         *confirmDialog    // an open yes/no question (busmon-confirm-dialog)
	about          *aboutModal       // About, open over the view (busmon-about-modal)
	aboutSeq       int               // the last About's id: an earlier open's read is dropped
	wt             *wtOverlay        // the worktree overlay (F), open over the view (busmon-worktree-overlay)
	wtSeq          int               // the last overlay's id: an earlier open's reads are dropped
	markAsk        []string          // the lines N asks about, as they were at the press (triage-unread §4)
	markUndo       *markAct          // the last N or m, z's to undo once
	sleepRun       *sleepRun         // agentbus suspend or resume running
	sleepSeq       int               // the last run's id
	drain          drainUI           // /drain: its look, its run, its last question (drain.go)
	reminder       *reminderDialog   // the reminder, when open
	merge          *mergeDialog      // m's question (merge_box.go, merge_y.go) or p's picker (merge_keys.go), when open
	promote        *promoteDialog    // the typed promotion's confirm (promote_keys.go), when open
	cleanup        *cleanupDialog    // /cleanup's overlay (cleanup.go), when open
	cleanupAsking  bool              // its directive to master is on its way
	base           *baseDialog       // the delivery base's diff and y (deliverybase.go), when open
	acl            *aclDialog        // v's typed-yes confirm on Now's ACL row (aclsync_view.go), when open
	tour           *tourState        // the first-launch tour, when open (tour.go)
	pastedImages   map[string]string // an image pasted in compose: its hash -> the file saved (never saved twice)
	atRecent       []string          // the @ popup's picks this session, most recent first (compose-at-file §4.2)
	del            *deletePanel      // the Projects page's delete confirmation (projects_delete.go)
	// The idle view (idleview.go): shown after display.idle_view_after with
	// no input; lastInput is the last input's poll time (the first poll's
	// until then), idleSince when the view was entered.
	idle                 bool
	idleBlurred          bool       // the window was left while the view is shown: the next focus wakes it
	pointer              [2]int     // the mouse's last cell, x and y (chatHoverRow)
	hover                hoverState // the header label shown (busmon-kanban §7.2), hitNone for none
	lastInput, idleSince time.Time
	// activitySeen is the feed's seq when Activity was last shown: what came
	// after is "N new" on its tab (plan-tab-r3 item 1).
	activitySeen int
	// releases: V's release list is open, an overlay over the Plan
	// (plan-lifecycle r7 §B10.6).
	releases bool
	// planFull: P (or p) shows the Plan tab's renderer over the whole body,
	// planBack the tab to return to on esc (r7 §B10.5, §B10.7).
	planFull bool
	planBack PanelID
	// releaseMonth is the release list's month opened in place (YYYY-MM,
	// "" none; plan-lifecycle §B5), per session.
	releaseMonth string
	// badgeUntil is when the launch's project badge ends (busmon-project-badge).
	badgeUntil time.Time

	// inputAt is the compose window's last input, by inputClock (compose_enter.go).
	inputAt time.Time
	// mergeDone is when a yes or an Enter closed m's window, or its last dropped key (merge_y.go).
	mergeDone time.Time
	// cardDone is when a button of the chat's card was pressed, or its last dropped
	// Enter; the key being read: a held one's repeat, or come as a paste (chat_card.go).
	cardDone             time.Time
	keyRepeat, keyPasted bool
	cardLink             cardLink // the PR's page that Details opened last
}

// projectBadgeFor is how long the project's name stays a badge at launch.
const projectBadgeFor = 3 * time.Second

// newLaunchShell is the shell main starts: cfg with the launch's badge on,
// and lastProject when neither -p nor AGENT_BUS_PROJECT named the project
// (busmon-project-badge).
func newLaunchShell(opts busmonOpts, getenv func(string) string, cfg shellConfig) Model {
	cfg.badge, cfg.lastProject = true, projectFromLastUsed(opts.project, getenv("AGENT_BUS_PROJECT"))
	return newShell(cfg)
}

// projectFromLastUsed: busmon chose the project itself, the last one opened
// on this broker, since neither -p nor AGENT_BUS_PROJECT named one.
func projectFromLastUsed(flag, env string) bool { return flag == "" && env == "" }

// shellLists are the shell's lists. They live behind a pointer: the Model is
// copied by value through Update, the lists' selection rules are listState's.
type shellLists struct {
	agents, activity, plan, now listState
	releases                    listState // V's release list over the Plan tab (r7 §B10.6)
	reqView                     reqView   // the Requests view refresh computed: the layout, fillLists and the header read it
	agentNames                  string    // the roster fillAgents listed (agentRoster.key): a fade frame that would list another refreshes
}

func (ls *shellLists) of(p PanelID) *listState {
	switch p {
	case PanelAgents:
		return &ls.agents
	case PanelActivity:
		return &ls.activity
	case PanelPlan:
		return &ls.plan
	case PanelReleases:
		return &ls.releases
	case PanelNow:
		return &ls.now
	}
	return nil
}

// Model is the shell. snap is a copy of shared (never shared.mu in View);
// now comes from the last poll or tick, so View never reads the clock.
type Model struct {
	cfg     shellConfig
	histCap int64 // the History page's read cap; 0 = histReadCap (tests lower it)
	snap    snapshot
	feed    *activityFeed
	forYou  []attentionItem
	work    workModel    // who owes what: the one counter (work_model.go)
	nowM    nowModel     // the Now tab's rows (now_model.go)
	board   boardModel   // the Board's columns over nowM (board_model.go): For you's count
	motion  *motionState // the Board's motion: a column change's fade and its frame (motion.go)
	boardV  boardView    // the Board as the fill laid it out: what View draws and a click hits
	ui      uiState
	lists   *shellLists
	layout  shellLayout
	width   int
	height  int
	now     time.Time
	tick    int
	gen     int // data generation: bumped by pollMsg and tailMsg only
	// rev is bumped by every message but a motion that keeps the hovered
	// target; reuse says the last message was such a motion, so View may
	// return the frame it drew at rev (busmon-kanban §7.2, "the cost").
	rev    int
	reuse  bool
	// baseGen is bumped by every message but a field edit (compose-input-
	// latency §4 A): the base under the window drawn at a baseGen is still
	// what the full path would draw while it holds. fieldEdited says the
	// last message was a field edit, so View may draw the top alone over it.
	baseGen     int
	fieldEdited bool
	paint  *painter
	rd     *reader             // the reader's pages
	cache  *viewCache          // rendered markdown
	sig    *signalState        // bells, fade, reminder (tea_signals.go)
	bars   map[string]barSlide // the account gauges' slides (bars.go)
	notice *noticeState        // the quiet line for automatic actions (notice.go)
	// exitNote is printed once busmon has left the screen (the open
	// project deleted, projects-admin §5.2.3).
	exitNote string
	// switchTo is the project busmon ends to re-execute on (main finishes
	// the switch); knownProjects the broker's, for /project's completions.
	switchTo string
	// ro is the read-only guard's state (readonly.go), shared with the
	// guarded writer the commands call.
	ro *readOnlyFlag
	// others is the other projects' counts, by project (others.go).
	others        map[string]otherRead
	native        nativeProjects // the native broker's projects (projects_native.go)
	knownProjects []string
}

// newShell is the shell before its first poll and size.
func newShell(cfg shellConfig) Model {
	cfg.from = backTarget(cfg.from, cfg.project)
	ro := &readOnlyFlag{}
	cfg.w = guardWriter(cfg.w, ro) // a stopped project reached by a switch writes nothing (readonly.go)
	// board.wip_limit is per project: a switch reads the new project's (wip-limit §3.5).
	if cfg.getenv != nil {
		cfg.settings.WipLimit = projectWipLimit(cfg.getenv, cfg.project)
	}
	m := Model{cfg: cfg, feed: &activityFeed{unread: newUnreadState()}, lists: &shellLists{}, paint: newPainter(th),
		ui: uiState{focus: PanelNow, tab: PanelNow, view: PanelNow, askDrafts: map[string]string{}},
		rd: newReader(), cache: newViewCache(), sig: newSignals(cfg.cache), notice: &noticeState{}, ro: ro, motion: newMotion()}
	if c := cfg.cache; c != nil { // the person's read marks; nothing older than the last visit is marked
		for _, id := range c.Read {
			m.feed.unread.read[id] = true
		}
		for _, id := range c.Answered {
			m.feed.unread.answered[id] = true
		}
		m.feed.unread.floor = c.LastVisit
		m.ui.chatOpen = c.ChatOpen == nil || *c.ChatOpen // open where nothing was remembered (redesign plan §4.3)
		m.ui.agentsView = agentsView(max(0, slices.Index(agentsViewNames, c.AgentsView)))
	}
	m.lists.activity.SetTail(true)
	m.lists.activity.SetFollow(!cfg.settings.NoFollow) // display.follow (palette spec §8.3)
	for _, p := range shellPanels {
		m.lists.of(p).SetHue(panelHue[p])
	}
	return m
}

func (m Model) Init() tea.Cmd { return tea.Batch(m.pollCmd(1), m.projectNamesCmd(), m.othersCmd(), m.nativeCmd()) }

// pollCmd runs today's pollOnce against the reader and returns its snapshot.
func (m Model) pollCmd(tick int) tea.Cmd {
	cfg := m.cfg
	tokOpen := m.tokensOpen() // read on the update path: the command must not touch the model
	return func() tea.Msg {
		if cfg.st != nil {
			cfg.st.mu.Lock()
			cfg.st.tokOpen = tokOpen
			cfg.st.mu.Unlock()
		}
		pollOnce(cfg.ctx, cfg.reader, cfg.st, tick)
		now := time.Now()
		swaps, lost := takeSwapNews(cfg.st)
		return pollMsg{snap: takeSnapshot(cfg.st, now), at: now, swaps: swaps, swapLost: lost}
	}
}

func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	if mm, ok := msg.(tea.MouseMotionMsg); ok && !m.ui.idle {
		// A motion in the normal view is no input (§7.2): it only moves the
		// header label, and changes nothing when the target is the same.
		changed, cmd := m.hoverMove(mm.Mouse())
		if !changed {
			m.reuse = true
			return m, nil
		}
		m.reuse, m.rev, m.baseGen, m.fieldEdited = false, m.rev+1, m.baseGen+1, false
		return m, tea.Batch(cmd, m.afterUpdate())
	}
	m.reuse, m.rev, m.fieldEdited = false, m.rev+1, false
	cmd := m.update(msg)
	if !m.fieldEdited { // anything but a field edit may change what the base draws
		m.baseGen++
	}
	return m, tea.Batch(cmd, m.mergeMark(), m.afterUpdate())
}

func (m *Model) update(msg tea.Msg) tea.Cmd {
	if m.ui.idle && m.idleFocus(msg) {
		return nil
	}
	if isInput(msg) { // a motion reaches here only in the idle view: Update takes the others
		if m.ui.idle { // the waking input does nothing else (idle view §3)
			return m.leaveIdle()
		}
		m.ui.lastInput = m.now
	}
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		if m.chatBeside() && msg.Width < besideMin {
			m.closeBeside()
		}
		m.width, m.height = msg.Width, msg.Height
		m.motion.settle()       // a fade never outlives the layout it was drawn in (§8)
		m.refresh()
		m.noteCut()
		m.layoutCompose()
	case othersTickMsg:
		return m.othersCmd()
	case othersMsg:
		return m.gotOthers(msg)
	case nativeTickMsg:
		return m.nativeCmd()
	case nativeMsg:
		return m.gotNative(msg)
	case pollMsg:
		m.applySnapshot(msg.snap, msg.at)
		if c := m.chatState(); c != nil { // a question asked or answered: the chat's rows (busmon-future §8.4)
			m.chatLayout(c)
		}
		m.expireHover()                              // the timer's backstop, by the poll's clock
		if m.cfg.badge && m.ui.badgeUntil.IsZero() { // the launch's badge, from the first poll (busmon-project-badge)
			m.ui.badgeUntil = msg.at.Add(projectBadgeFor)
			if m.cfg.lastProject {
				m.notice.push(notice{text: "last project opened: " + m.cfg.project + " (no -p) " + GlyphNone + " M to switch", level: noticeInfo})
			}
		}
		if m.ui.lastInput.IsZero() { // a busmon left alone counts from its first poll (reviewer-codex)
			m.ui.lastInput = msg.at
		}
		m.enterIdle()
		m.resumeFollow()
		m.endPriorityOverrides(msg.snap.requestsReadAt) // only a successful board read begun after the write
		m.notice.fromPoll(msg.snap, m.cfg.self, msg.swaps, msg.swapLost)
		if m.sig.started.IsZero() {
			m.sig.started = msg.at
		}
		return tea.Batch(tea.Tick(time.Second, func(t time.Time) tea.Msg { return tickMsg(t) }), m.afterPoll())
	case motionTickMsg:
		m.motion.tick(msg) // a stale frame is dropped; afterUpdate arms the next while a fade lives
	case tickMsg:
		m.tick++
		return m.pollCmd(m.tick + 1)
	case fadeMsg:
		m.sig.fading = false
		sliding := m.barView().moving() // its last frame draws the bar at rest
		m.now = time.Time(msg)
		if top := m.rd.top(); top != nil && top.kind == ovTokens && (sliding || m.tokensSkeleton()) { // the shimmer and the bars are in the page body
			m.rd.top().dirty = true
		}
		m.clockData()
		return m.scheduleFade()
	case threadMsg:
		m.gotThread(msg)
	case historyMsg:
		m.gotHistory(msg)
	case auditMsg:
		m.gotAudit(msg)
	case servicesMsg:
		return m.gotServices(msg)
	case svcTickMsg:
		return m.svcRefresh(msg.serial)
	case termTickMsg:
		return m.termRead(msg.serial)
	case termViewMsg:
		return m.gotTermView(msg)
	case waitScreensMsg:
		m.applyWaitScreens(msg)
		m.refresh()
		return nil
	case attachDoneMsg:
		if f := attachFlash(msg.agent, msg.err, msg.stderr); f != "" {
			m.ui.flash = f
		}
		m.refresh()
	case serviceLogMsg:
		v := msg.view
		return m.push(page{kind: ovServiceLog, title: msg.kind + " log", slog: &v})
	case redisPageMsg:
		return m.gotRedisPage(msg)
	case aboutVersionsMsg:
		m.gotAboutVersions(msg)
	case buildHostMsg:
		m.gotBuildHost(msg)
	case wtInfoMsg:
		m.gotWorktree(msg)
	case wtDiffMsg:
		m.gotWorktreeDiff(msg)
	case answerMsg:
		return m.gotAnswer(msg)
	case draftReplyMsg:
		return m.gotDraftReply(msg)
	case baseWrittenMsg: // the delivery base written, or why not (deliverybase.go)
		return m.gotBaseWritten(msg)
	case mergeYesMsg:
		m.gotMergeYes(msg)
		m.refresh()
	case promoteYesMsg:
		m.gotPromoteYes(msg)
		m.refresh()
	case mergeSaidMsg:
		m.gotMergeSaid(msg)
		m.refresh()
	case mergeDueMsg:
	case aclSyncMsg:
		m.gotACLSync(msg)
		m.refresh()
	case cleanupAskedMsg:
		m.gotCleanupAsked(msg)
		m.refresh()
	case sendResultMsg:
		cmd := m.gotSend(msg)
		m.refresh()
		return cmd
	case sleepAskMsg:
		m.gotSleepAsk(msg)
	case sleepStartedMsg:
		return m.gotSleepStarted(msg)
	case sleepLineMsg:
		return m.gotSleepLine(msg)
	case sleepDoneMsg:
		return m.gotSleepDone(msg)
	case drainLookMsg:
		cmd := m.gotDrainLook(msg)
		m.refresh()
		return cmd
	case drainStartedMsg:
		cmd := m.gotDrainStarted(msg)
		m.refresh()
		return cmd
	case drainDoneMsg:
		m.gotDrainDone(msg)
		m.refresh()
	case pastedImageMsg:
		m.gotPastedImage(msg)
	case resumeMsg:
		cmd := m.gotResume(msg)
		m.refresh()
		return cmd
	case removeMsg:
		m.gotRemove(msg)
		m.refresh()
	case priorityMsg:
		m.gotPriority(msg)
	case sortMsg:
		m.gotSort(msg)
		m.refresh()
	case ideaMsg:
		m.gotIdea(msg)
		m.refresh()
	case settingsMsg:
		m.gotSettings(msg)
	case themeSavedMsg:
		return m.gotThemeSaved(msg)
	case followMsg:
		m.gotFollow(msg)
	case switchCheckedMsg:
		return m.gotSwitchChecked(msg)
	case projectNamesMsg:
		m.knownProjects = msg.names
	case projectMemoryMsg:
		m.gotMemory(msg)
	case personMemoryMsg:
		m.gotPersonMemory(msg)
	case memoryEditMsg:
		return m.gotMemoryEdit(msg)
	case projectsMsg:
		return m.gotProjects(msg)
	case deleteCheckMsg:
		m.gotDeleteCheck(msg)
		m.refresh()
	case deleteDoneMsg:
		cmd := m.gotDeleteDone(msg)
		m.refresh()
		return cmd
	case notifyAssistMsg:
		if m.settingsPageOpen() != nil { // the page it was asked from is still open
			return m.push(notifyAssistPage(msg.kind, msg.f))
		}
	case cacheSavedMsg:
		if msg.err != nil && m.cfg.st != nil {
			m.cfg.st.mu.Lock()
			m.cfg.st.configNote = joinNote(m.cfg.st.configNote, msg.note)
			m.cfg.st.mu.Unlock()
		}
	case tea.KeyPressMsg:
		m.clearHover() // any key takes the header label away (§7.2)
		m.keyed()
		m.ui.keyRepeat = msg.IsRepeat
		var read []string
		if c := m.chatState(); c != nil && m.ui.compose == c && !msg.IsRepeat { // a key held since before its end came is no act
			read = m.chatActReads()
		}
		cmd := m.key(msg)
		m.chatMarkRead(read)
		return cmd
	case hoverExpireMsg:
		if msg.seq == m.ui.hover.seq {
			m.clearHover()
		}
	case notifySetupMsg:
		if m.settingsPageOpen() != nil { // the page it was asked from is still open
			return m.openNotifySetup(msg)
		}
	case notifySetupDone:
		m.notifySetupResult(msg)
		m.refresh()
		return m.settingsCmd(func() error { return nil })
	case atListMsg:
		cmd := m.atListed(msg)
		m.refresh()
		return cmd
	case tea.PasteStartMsg:
		m.ui.sawPaste, m.ui.esc = true, escMark{}
		m.mergePaste()
		m.cardInput()
		// A pending Enter or Tab is text from the paste's start: its body may
		// come after the key's tick (reviewer-codex r1).
		cmd := m.composeInput()
		m.refresh()
		return cmd
	case tea.PasteMsg:
		m.ui.sawPaste, m.ui.esc = true, escMark{}
		m.mergePaste()
		m.cardInput()
		m.keyed()
		pre := m.composeInput() // a pending Enter or Tab becomes text first (compose_enter.go)
		switch {
		case m.rd.open() && m.rd.top().kind == ovNotifySetup:
			m.notifyPaste(msg.Content)
		case m.ui.compose != nil:
			m.pasteCompose(msg.Content)
		case m.ui.line != lineNone:
			m.pasteLine(msg.Content)
		}
		m.refresh()
		return pre
	case cardTick:
		cmd := m.gotCardTick(msg.seq)
		m.refresh()
		return cmd
	case cardLinkMsg:
		m.gotCardLink(msg)
		m.refresh()
		return nil
	case mergeYTick:
		cmd := m.gotMergeYTick(msg.seq)
		m.refresh()
		return cmd
	case deferTickMsg:
		cmd := m.deferTick(msg.seq)
		m.refresh()
		return cmd
	case runTickMsg:
		m.runTick(msg.seq)
	case tea.MouseClickMsg:
		m.ui.keyRepeat, m.ui.keyPasted = false, false // they say what the last key was, and this is none
		if c := m.ui.compose; c != nil && c.chat != nil {
			c.chat.wait = 0 // an Enter on the card that waited was not alone
		}
		var read []string
		if msg.Button == tea.MouseLeft && m.chatPane().contains(msg.X, msg.Y) {
			read = m.chatActReads()
		}
		cmd := m.click(msg.Mouse())
		m.chatMarkRead(read)
		return cmd
	case tea.MouseWheelMsg:
		m.wheel(msg.Mouse())
	case tailMsg:
		for _, e := range msg.events {
			if m.cfg.st != nil {
				ingestEvent(m.cfg.st, e)
			}
			m.feed.add(e, m.cfg.self)
			live := !msg.backfill && !bus.IDTime(e.ID).Before(m.cfg.liveFrom)
			if n, ok := tailNotice(e); ok && live {
				m.notice.push(n)
			}
		}
		m.chatTail(msg.events) // the open chat's thread, live (chat.go)
		if m.cfg.st != nil {
			m.setSnap(takeSnapshot(m.cfg.st, m.now))
		}
		m.gen++
		m.refresh()
		return m.chatSeenAdvance() // chat_seen starts at busmon's start; one read in the open chat on master moves it
	case chatLoadMsg:
		m.gotChatLoad(msg)
		return m.chatSeenAdvance()
	}
	return nil
}

// applySnapshot takes a poll's snapshot as the model's data.
func (m *Model) applySnapshot(s snapshot, at time.Time) {
	stampWip(s.agents, s.requests, m.cfg.settings.WipLimit, m.cfg.settings.NoReplyAfter)
	m.setSnap(s)
	m.now = at
	m.gen++
	m.bars = updateSlides(m.bars, barTargets(s.budgets), at, m.cfg.settings.Fade && th.Animated())
	// lookEvent reads the asks the last fill saw (activity.go): set here, on
	// the update path, never in View. Step c removes the global.
	currentAsks = map[string]bus.Ask{}
	for _, a := range s.asks {
		currentAsks[a.ID] = a
	}
	m.forgetAnswers()
	m.refresh()
}

// barView is the gauges' slides at the Model's now.
func (m Model) barView() barView { return barView{slides: m.bars, now: m.now} }

// counts is what the layout needs: the agents shown, and whether a message
// is being written (For you's sizes went with it, busmon-future §4.3).
func (m *Model) counts() shellCounts {
	c := shellCounts{View: m.ui.agentsView, More: m.ui.agentsMore, Composing: m.ui.line != lineNone}
	if c.View != agentsLine {
		c.Agents = len(m.agentRoster(c.View).names)
		if m.ui.agentOpen != "" {
			c.Agents += agentOpenRows
		}
	}
	return c
}

// refresh recomputes the marks, the For you list, the layout and every list's
// rows from the model. Update calls it after every change; View only draws.
// buildPages builds the reader's top page when it needs it; an ask answered
// elsewhere: its page goes, and the one under it is built.
func (m *Model) buildPages() {
	for m.rd.open() && !m.buildPage() {
		m.rd.pages = m.rd.pages[:len(m.rd.pages)-1]
		if p := m.rd.top(); p != nil {
			p.dirty = true
		}
	}
}

// clockData is a fade frame's update (compose-input-latency R2): only time
// moved, so no refresh; what the frame animates is rebuilt from m.now: the
// agents' rows (the waiting word's and the pulse's fade) and a page marked
// dirty (the Usage page's gauge and shimmer). Everything else the fade
// draws (a notice, a gauge in the shell, the idle breath, the Board's column fade)
// reads m.now at draw time. A frame at which the agents listed would change
// (one ages out of view) takes the full refresh, as does the twin the tests
// compare it to (cfg.fullPath).
func (m *Model) clockData() {
	if m.cfg.fullPath || m.width == 0 {
		m.refresh()
		return
	}
	if m.agentRoster(m.agentsShown()).key != m.lists.agentNames {
		m.refresh()
		return
	}
	m.fillAgents()
	m.buildPages()
}

func (m *Model) refresh() {
	if m.cache != nil {
		m.cache.refreshes++
	}
	m.syncMergeBox()
	m.syncMergeAgain()
	m.syncBeside()
	m.keepExpansion()
	m.syncAgentOpen()
	marks := m.feed.unread.marks(m.feed.feed, currentAsks)
	followed := answeredByFollow(m.feed.feed, m.snap.person)
	for i := range m.feed.feed {
		m.feed.feed[i].mark = marks[m.feed.feed[i].ev.ID]
		id := lineReportID(m.feed.feed[i])
		m.feed.feed[i].answered = m.feed.unread.answered[id] || followed[id]
	}
	m.feed.classifyPilot(m.snap.pilot) // every refresh: a line the tail just added is stamped too
	m.forYou = forYouAt(m.snap, m.feed.feed, m.now)
	if m.width == 0 {
		return
	}
	// One Requests view per refresh, before the layout: For you's empty state
	// is sized and filled from the same owed count (reviewer-codex).
	m.lists.reqView = requestGroups(m.requestInput())
	m.work = workOf(m.workInput())
	in := m.nowInput()
	m.nowM = nowOf(in)
	m.board = boardOf(m.nowM, in, parseNowFilter(m.ui.now.filter).all) // the one For you count (busmon-kanban §3.4)
	m.inboxSeeOpen(in.now)                                              // master's thread's cards, a cleared one's time (board-redesign §5)
	m.proposeDrainYes()                                                 // a drain's last question, the screen free (drain.go)
	m.proposeTeamStart()                                                // team-start-proposal: once per episode, the screen free
	c := m.counts()
	m.ro.set(m.readOnly())
	banner := m.bannerShown() // the pause banner, else the stopped project's (pausebanner.go)
	page := m.pageWidth()
	m.layout = withDrain(m.updateLine(page) != nil, m.height, func(h int) shellLayout {
		if banner {
			return withBanner(shellLayoutFor(page, h-1, c, m.ui.view, m.ui.tab))
		}
		return shellLayoutFor(page, h, c, m.ui.view, m.ui.tab)
	})
	if m.ui.planFull && m.ui.focus != PanelPlan && m.ui.focus != PanelReleases { // a digit or Tab left it
		m.ui.planFull = false
	}
	if m.ui.planFull {
		m.layout = planFullLayout(m.layout)
	}
	m.layout = withChat(m.layout, m.width, m.height)
	if m.ui.releases && !m.releasesShown() { // the focus went elsewhere: the list closes (r7 §B10.6)
		m.ui.releases, m.ui.releaseMonth = false, ""
	}
	if m.releasesShown() { // V's release list over the Plan (r7 §B10.6)
		m.layout = withReleases(m.layout)
	}
	if m.ui.focus == PanelReleases && m.layout.Side.W == 0 { // no room for it: back to the Plan
		m.ui.focus, m.ui.releases, m.ui.releaseMonth = PanelPlan, false, ""
	}
	m.fillLists()
	m.buildPages()
	if m.activityOnScreen() { // drawn: what it holds is seen (plan-tab-r3 item 1)
		m.ui.activitySeen = m.feed.seq
	}
}

// activityOnScreen says whether Activity is drawn: its tab (or the narrow
// tier's view) active, the dashboard shown (not the idle view) and no page
// over it.
func (m *Model) activityOnScreen() bool {
	l := m.layout
	return !m.ui.idle && l.Active == PanelActivity && l.Tier != TierTooSmall && !m.rd.open()
}

// placeLists gives every list its frame again, after the layout moved
// (fitPlanTab): only places change, never the rows.
func (m *Model) placeLists() {
	for _, p := range shellPanels {
		m.lists.of(p).rect = m.layout.rect(p)
	}
}
