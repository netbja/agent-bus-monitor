package main

import (
	"slices"
	"sort"
	"strconv"
	"strings"
)

// Mode is who owns the keyboard. Capture order (spec §6): overlay, then the
// text modes, then the focused panel.
type Mode int

const (
	ModePanel Mode = iota
	ModeInput
	ModeFilter
	ModeOverlay
	ModeAsk      // the ask panel: answering an agent's questions
	ModeCompose  // the compose window (v0.16): a message or a free answer, several lines
	ModePick     // busmon --pick (v0.20): the Projects picker, its own screen
	ModeShell    // the step-b shell's panels (busmon Charm spec): ModePanel's table with the shell's tabs
	ModeShellAsk // the shell's reader on an ask: ModeAsk's table, where a digit answers
	ModeCard     // a card's window over the Board (card_window.go)
	ModeTour     // the first-launch tour (tour.go): its pages own the keyboard
	ModeSettings // the settings page (C): its groups and their keys (settings_ui.go)
	// ModeNotifySetup is the guided notifications setup (notify_setup.go): its
	// own table, so q, t, s and r mean nothing of another page's there.
	ModeNotifySetup
	// ModeProjects is the Projects page (M, projects_admin.go): its own table.
	ModeProjects
	// ModeProjectDelete is the Projects page's delete confirmation
	// (projects_delete.go): its own small table, the name field's keys.
	ModeProjectDelete
	// ModeCleanup is /cleanup's overlay (cleanup.go): its own table.
	ModeCleanup
	// ModeComposeFile is ModeCompose with the @ popup open over the text
	// (compose-at-file §4.4): its own table first, any other key the window's.
	ModeComposeFile
	// ModeChatHistory and ModeChatReview are the chat's states (chat-v3-plan
	// §2.2): a selected message, an unfolded report. Their tables are in
	// chat_keys.go; a printable key they do not bind is typed in Compose.
	ModeChatHistory
	ModeChatReview
	// ModeChatDecision is the chat's Decision state (chat-v3-plan §2.2, C4):
	// an open ask's card holds the keyboard.
	ModeChatDecision
	// ModeChatPick is the chat's agent selector (chat-v3-plan §2.2, C5):
	// typing filters, the arrows select, Enter switches.
	ModeChatPick
)

// Action is what a key means in a mode; the ui performs it.
type Action int

const (
	ActNone Action = iota
	ActQuit
	ActNextPanel
	ActPrevPanel
	ActTab1
	ActTab2
	ActTab3
	ActTab4
	ActUp
	ActDown
	ActPageUp
	ActPageDown
	ActFirst
	ActLast
	ActLive
	ActOpen
	ActCopy
	ActCopyThread
	ActCopyList // Activity: Y copies the list it shows (busmon-kanban §6)
	ActFilter
	ActCompose
	ActComposeAt
	ActHelp
	ActServices
	ActEscape
	ActSend
	ActClose
	ActDelete
	ActShowAll
	ActAgentsView // E: the agents' next view (one line, at work, all)
	ActAgentsMore // X: the agents' rows with their five other columns
	ActConfirm
	ActNextUnread
	ActMarkAllRead // N: Activity's unread lines no card in master's chat holds, read (asks first; triage-unread §4)
	ActMarkToggle  // m: the selected Activity line read or unread
	ActMarkUndo    // z: the last N or m undone, once
	ActTriage      // T: walk what waits for the person (busmon-queue-triage §4)
	ActAsk
	ActAskNext
	ActAskPrev
	ActAskPick
	ActComposeOpen    // open the compose window
	ActChatNext       // the chat: Tab, its next state (Compose, History, the pending card; chat-v3-plan C5)
	ActChatPrev       // the chat: Shift+Tab, its state before
	ActChatPick       // the chat: Ctrl+A, the agent selector
	ActComposeAsk     // the window: answer the open question in its panel
	ActComposeContext // the window: attach the selected row as a chip (status-summary §4.1)
	ActComposeMode    // the window: directive, question, note (status-summary §4.2)
	ActPasteImage     // the window: paste the clipboard's image (saved locally, its path inserted)
	ActUndo           // the window: take back the last edit (a paste, a run of typing)
	ActRedo           // the window: do again what undo took back
	ActRecap          // R on the projects page: read every project again
	ActHealth         // open project health details
	ActPickType       // the picker: a typed character or backspace edits the filter
	ActPlan           // the Plan tab full screen (p, P; plan-lifecycle r7 §B10.5)
	ActShowDone       // the plan board: show or fold DONE (d)
	ActTabNext        // the lower panel's next tab, wrapping (busmon-keys)
	ActFieldNext      // the notifications setup: the next field (tab)
	ActFieldPrev      // the notifications setup: the field before (shift-tab)
	ActShowCode       // the notifications setup: the code alone, until any key (c)
	ActTestAgain      // the notifications setup: send the test again (t)
	ActPlaySound      // the settings page: play a sound key's sound now (p, busmon-sounds)
	ActEditSetup      // the notifications setup: back to the first step, values kept (e)
	ActRemoveTarget   // a target's page: remove it, y/n (x)
	ActRenameTarget   // a target's page: rename it (n)
	ActShowTopic      // an ntfy target's page: its topic and code (s)
	ActShowFormat     // the setup's first screen: the file's format, to write it by hand (?)
	ActTabPrev        // the lower panel's previous tab, wrapping
	ActAskOrWrite     // w: the open question, or with none the compose window to master
	ActSleep          // Z: suspend the open project, or resume it when it is suspended (agentbus suspend/resume)
	ActNextItem       // reader: the next item of the list the page came from (A5)
	ActPrevItem       // reader: the previous one
	ActAskOther       // the shell's ask: a free answer ("Other") in the compose window
	ActTour           // the help: the first-launch tour again
	ActAttach         // Agents: agentbus attach to the selected agent's terminal (t)
	ActComplete       // the line: complete the @agent (the field does it)
	ActServiceLog     // Services (F3): the selected service's log
	ActServiceRestart // Services (F3): restart the selected service, as the person (X)
	ActChat           // c: the chat on master (busmon-future §8.5; Plan keeps its c)
	ActNowMerge       // m on a Now row: its PR's yes (busmon-future §4.2)
	ActMergeYes       // a merge page: the person's yes to merge (m, merge-ready §6)
	ActMergeProblem   // a merge page: a problem's kind, then the compose window (p)
	ActPlanStart      // a plan task waiting for the person: write to master that they start it
	ActTokens         // open the tokens page (U)
	ActInspect        // the tokens page: inspect the 24h chart (enter)
	ActInspectStep    // the tokens page, inspecting: the bucket before or after
	ActReleases       // the Plan tab: the release list, an overlay (V, plan-lifecycle r7 §B10.6)
	ActSettings       // open the settings page (C)
	ActHistory        // open the history page (H)
	ActAbout          // open About (A): the versions, a modal over the view
	ActOlder          // History: load the days before
	ActLineEdit       // the line: move its cursor or delete at it (the field does it)
	ActClearText      // a text input: empty it (ctrl+l, ui-ctrl-l)
	ActGroupNext      // settings (C): → into the keys (or the next tab on a narrow page)
	ActGroupPrev      // settings (C): ← back to the groups (or the previous tab on a narrow page)
	ActFocusToggle    // settings (C): tab moves the focus between the groups and the keys
	ActReset          // settings (C): remove the selected key from config.toml (asks y)
	ActResetGroup     // settings (C): remove the group's keys from config.toml (asks y)
	ActPriorityUp     // Requests or a request's page: raise a tracked request's priority (the person's)
	ActPriorityDown   // and lower it
	ActProjects       // open the Projects page (M)
	ActSwitchProject  // projects (M): open the selected project in this busmon (project-switch note)
	ActBack           // B: back to the project a switch left (project-switch-ux)
	ActStartServices  // S: start a stopped project's services, as the person (project-switch-ux)
	ActOtherProject   // O: open the other project with the most for you (project-switch-ux)
	ActStopServices   // projects (M): stop the selected project's services here (agentbus down)
	ActBackupNow      // projects (M): back the selected project up (agentbus backup --project)
	ActPalette        // Ctrl+P: the command palette, the line opened with / (palette spec §4.3)
	ActIdeas          // open the Ideas page (F6)
	ActMemory         // open the Memory page (F7): the person's facts (person-memory §4.4)
	ActIdeaFilter     // Ideas (F6): tab, the next state shown
	ActAudit          // History: a, the Audit list
	ActIdeaAdd        // Ideas (F6): a, add an idea (its title on the line)
	ActIdeaState      // Ideas (F6) or an idea's page: s, the state picker (←→ choose, enter sets it)
	ActIdeaSet        // Ideas (F6) or an idea's page: y decided, l later, d doing, x dropped, at once (ideas-triage)
	ActIdeaUndo       // Ideas (F6) or an idea's page: u, this busmon's last state change undone
	ActContext        // an item's page: 1-3, open its n-th Context line in full (triage-dedupe §5)
	ActMemoryAdd      // Memory (F7) or a topic's page: a, the person's words in the compose window
	ActMemoryEdit     // Memory (F7) or a topic's page: e, the topic file in $EDITOR, checked on save
	ActMemoryForget   // a topic's page (F7, enter): x, forget the selected observation, after y
	ActPlanDraft      // the Plan tab: D, the active plan or the draft over it (onboarding §12.2)
	ActPlanGroups     // the Plan tab: F, every group open or folded (redesign build plan §5.2)
	ActPlanWaits      // the Plan tab: W, the tasks by what each waits for, or by group
	ActPlanInspector  // the Plan tab: L, hide or show the inspector (board-v3-plan §5.2)
	ActPlanAttach     // the Plan tab: a, attach the selected UNPLANNED item to a task picked in the list (plan-lifecycle §A3)
	ActPlanNext       // the Plan tab: n, add the selected UNPLANNED item to the next plan
	ActPlanIgnore     // the Plan tab: x, mark the selected UNPLANNED item not plan work
	ActPlanUndo       // the Plan tab: z, undo the selected UNPLANNED item's sort
	ActLinkNext       // a page with ids: tab, the next link (status-summary §5.2); enter opens it
	ActLinkPrev       // a page with ids: shift-tab, the link before
	ActInfoFold       // an agent's page below 30 rows: z, open or fold its Info frame (agent-detail-frames Q3)
	ActSources        // a report's page: s, unfold or fold its sources line (status-summary §5.3)
	ActRunAction      // a report's page: 1-3, run its n-th suggested action (status-summary §5.4)
	ActNowPage        // Now: v, the row's full page (busmon-three-tabs §4.5)
	ActNowFold        // Board: space, fold or unfold a group card
	ActColPrev        // Board: ← h, the previous column (busmon-kanban §5)
	ActColNext        // Board: → l, the next column
	ActQueue          // Board: Q, the Queue's line opened or closed (board-plan-chat-r3 §1.4)
	ActQueueNext      // Board: ], the Queue's next filter
	ActQueuePrev      // Board: [, the Queue's previous filter
	ActNowClose       // Now: x, close an untracked thread after y
	ActRetro          // Board: y n x on a retro card, its answer page with that choice (board-plan-chat-r3 §3 C11)
	ActNowReply       // Board: r, the cursor into the detail pane's box (board-redesign §B)
	ActCleanupApply   // Cleanup: y, the row's proposal
	ActCleanupKeep    // Cleanup: n, the row as it is
	ActCleanupEdit    // Cleanup: e, another answer
	ActCleanupAll     // Cleanup: A, apply to every row seen, asked first
	ActCleanupAsk     // Cleanup: enter, the directive to master, no table yet
	ActWorktree       // F: the task's worktree over the view (busmon-worktree-overlay)
	// The chat's states (chat-v3-plan §2.2, §4; their tables in chat_keys.go).
	ActChatReview  // Compose: Ctrl+R, review the focused pending item
	ActChatReply   // Review: R, the reply into an empty composer
	ActChatFull    // Review: V, the report's full page
	ActChatRead    // Review: m, mark the report read
	ActChatDetails // Review: t, the technical details folded or not
	ActChatSources // Review: s, the sources folded or not
	ActChatOther   // Decision: o, the free answer
)

// binding is one row of a mode's key table. The same rows drive the handler
// (lookup), the footer (footerHints) and the KEYS section of the help, so the
// footer can never advertise a key that does something else.
type binding struct {
	Keys   string // as displayed: "↑↓ j k"
	Hint   string // footer word; "" = not advertised in the footer
	Help   string // help description when Hint is empty; "" = folded into another row
	Alt    string // alternate keys shown in the help only: "v" for enter
	Act    Action
	Panels []PanelID // nil = every panel
	Tiers  []Tier    // nil = every tier
	OnPage bool      // advertised in the footer only on a page that offers it (footerHintsOn's offers)
	match  func(Key) bool
}

func (b binding) applies(p PanelID, t Tier) bool {
	return inPanels(b.Panels, p) && inTiers(b.Tiers, t)
}

func inPanels(ps []PanelID, p PanelID) bool {
	if ps == nil {
		return true
	}
	for _, x := range ps {
		if x == p {
			return true
		}
	}
	return false
}

func inTiers(ts []Tier, t Tier) bool {
	if ts == nil {
		return true
	}
	for _, x := range ts {
		if x == t {
			return true
		}
	}
	return false
}

// never is a help-only row's match: the key is handled outside the table.
func never(Key) bool { return false }

func keyIs(ks ...KeyCode) func(Key) bool {
	return func(ev Key) bool {
		for _, k := range ks {
			if ev.Code == k {
				return true
			}
		}
		return false
	}
}

func runeIs(rs ...rune) func(Key) bool {
	return func(ev Key) bool {
		if ev.Code != keyRune {
			return false
		}
		for _, r := range rs {
			if ev.Rune == r {
				return true
			}
		}
		return false
	}
}

func either(fs ...func(Key) bool) func(Key) bool {
	return func(ev Key) bool {
		for _, f := range fs {
			if f(ev) {
				return true
			}
		}
		return false
	}
}

var (
	quitBinding   = binding{Keys: "^C", Help: "quit (everywhere)", Act: ActQuit, match: keyIs(keyCtrlC)}
	notActivity   = []PanelID{PanelAgents, PanelPlan, PanelReleases, PanelNow}
	notBoard      = []PanelID{PanelAgents, PanelActivity, PanelPlan, PanelReleases}
	activityOnly  = []PanelID{PanelActivity}
	arrows        = GlyphUp + GlyphDownArrow
	panelBindings = []binding{
		{Keys: "tab", Hint: "frame", Help: "the next frame: Agents, Board, Plan, Activity, wrapping (shift-tab the previous)", Act: ActNextPanel, match: keyIs(keyTab)},
		{Keys: "shift-tab", Help: "the previous frame", Act: ActPrevPanel, match: keyIs(keyBacktab)},
		{Keys: "F5", Hint: "health", Act: ActHealth, match: keyIs(keyF5)},
		{Keys: "F6", Hint: "ideas", Act: ActIdeas, match: keyIs(keyF6)},
		{Keys: "F7", Help: "memory: the person's facts kept on this host (agentbus mem person), a topic per row; enter opens one, a remembers your words, e edits a topic's file, x forgets (on a topic's page)", Act: ActMemory, match: keyIs(keyF7)},
		{Keys: "/ ^P", Hint: "commands", Help: "the command palette: the line opened with /, every command searchable (also i then /)", Act: ActPalette, match: either(runeIs('/'), keyIs(keyCtrlP))},
		{Keys: "1-3", Hint: "view", Act: ActTab1, Tiers: []Tier{TierMedium}, match: runeIs('1')},
		{Keys: "1-4", Hint: "view", Act: ActTab1, Tiers: []Tier{TierNarrow}, match: runeIs('1')},
		{Keys: "2", Act: ActTab2, Tiers: []Tier{TierMedium, TierNarrow}, match: runeIs('2')},
		{Keys: "3", Act: ActTab3, Tiers: []Tier{TierMedium, TierNarrow}, match: runeIs('3')},
		{Keys: "4", Act: ActTab4, Tiers: []Tier{TierNarrow}, match: runeIs('4')},
		{Keys: GlyphArrowL + GlyphArrowR + " h l", Hint: "column", Help: "Board: the previous or next column with a card (tabs stay on 1-3)", Act: ActColNext, Panels: []PanelID{PanelNow}, match: either(keyIs(keyRight), runeIs('l'))},
		{Keys: "h", Act: ActColPrev, Panels: []PanelID{PanelNow}, match: either(keyIs(keyLeft), runeIs('h'))},
		{Keys: GlyphArrowL + GlyphArrowR, Hint: "tab", Help: "Plan and Activity: the lower panel's previous or next tab (Board, Plan, Activity), wrapping", Act: ActTabNext, Panels: []PanelID{PanelPlan, PanelActivity}, match: keyIs(keyRight)},
		{Keys: GlyphArrowL, Act: ActTabPrev, Panels: []PanelID{PanelPlan, PanelActivity}, match: keyIs(keyLeft)},
		{Keys: arrows + " j k", Hint: "select", Act: ActUp, match: either(keyIs(keyUp), runeIs('k'))},
		{Keys: "j", Act: ActDown, match: either(keyIs(keyDown), runeIs('j'))},
		{Keys: "pgup", Help: "page up", Act: ActPageUp, match: keyIs(keyPgUp)},
		{Keys: "pgdn", Help: "page down", Act: ActPageDown, match: keyIs(keyPgDn)},
		{Keys: "home g", Help: "first row", Act: ActFirst, match: either(keyIs(keyHome), runeIs('g'))},
		{Keys: "end G", Hint: "live", Act: ActLive, Panels: activityOnly, match: either(keyIs(keyEnd), runeIs('G'))},
		{Keys: "end G", Help: "last row", Act: ActLast, Panels: notActivity, match: either(keyIs(keyEnd), runeIs('G'))},
		// The Board (busmon-kanban §5): space folds a group, x
		// closes an untracked thread; v (enter's alias) opens the card's page (modeKey).
		{Keys: "space", Help: "Board: fold or unfold the selected group card", Act: ActNowFold, Panels: []PanelID{PanelNow}, match: runeIs(' ')},
		{Keys: "Q", Help: "Board: the Queue under the columns (waiting, other open, requested): its one line opened, the Board shrinking, with the focus in it, or closed; a click on its line does the same; j past the columns' bottom reaches it, esc returns to the columns", Act: ActQueue, Panels: []PanelID{PanelNow}, match: runeIs('Q')},
		{Keys: "[ ]", Help: "Board: the Queue's previous or next filter (All, Requested, Waiting, Other open); also " + GlyphArrowL + GlyphArrowR + " while the Queue has the focus", Act: ActQueueNext, Panels: []PanelID{PanelNow}, match: runeIs(']')},
		{Keys: "[", Act: ActQueuePrev, Panels: []PanelID{PanelNow}, match: runeIs('[')},
		{Keys: "m", Help: "Board: on a card whose PR is ready to merge, merge it: y, enter or a click on Merge in its box says yes (← → choose Cancel), a guardrail change asks for a typed word (master checks your yes and merges); on another card it says why not", Act: ActNowMerge, Panels: []PanelID{PanelNow}, match: runeIs('m')},
		{Keys: "r", Help: "Board: reply to the selected card in the detail pane's box (i stays the input line)", Act: ActNowReply, Panels: []PanelID{PanelNow}, match: runeIs('r')},
		{Keys: "x", Help: "Board: close the selected untracked thread, after y (a review ends with a verdict, a request with request done)", Act: ActNowClose, Panels: []PanelID{PanelNow}, match: runeIs('x')},
		// board-plan-chat-r3 §3 C11, C12: y n x on a retro card only (modeKey); n is free elsewhere on the Board.
		{Keys: "y/n/x", Help: "Board: on a retro card, open its answer with yes, no or later selected (you still type it there); on a retro prompt in a terminal, answer there (t)", Act: ActRetro, Panels: []PanelID{PanelNow}, match: runeIs('n')},
		{Keys: "enter", Hint: "detail", Alt: "v", Act: ActOpen, match: keyIs(keyEnter)},
		// v: enter's alternate, but on the Board the card's page (busmon-three-tabs §4.5), its own
		// binding so the footer and What to do name it when the card has one (board-plan-chat-r3 §1.2).
		{Keys: "v", Help: "Board: the selected card's page, its every field and its thread (enter opens its window; v in a question's window: the whole question)", Act: ActNowPage, Panels: []PanelID{PanelNow}, match: runeIs('v')},
		{Keys: "v", Act: ActOpen, Panels: []PanelID{PanelActivity, PanelPlan, PanelReleases}, match: runeIs('v')},
		{Keys: "y", Hint: "copy", Act: ActCopy, match: runeIs('y')},
		{Keys: "f", Hint: "filter", Help: "filter: Activity by @agent or words; the Board by @agent and words, and f all shows every open thread, those between agents too", Act: ActFilter, match: runeIs('f')},
		{Keys: "u", Help: "the chat at the oldest unread message for you (" + GlyphUnread + "); again, the next one, wrapping", Act: ActNextUnread, match: runeIs('u')},
		{Keys: "N", Help: "Activity: mark all read, every unread line no card in master's chat holds (asks first; z undoes it)", Act: ActMarkAllRead, Panels: activityOnly, match: runeIs('N')},
		{Keys: "m", Help: "Activity: the selected line read or unread (a line a card in master's chat holds: open its card, T)", Act: ActMarkToggle, Panels: activityOnly, match: runeIs('m')},
		{Keys: "z", Help: "Activity: undo the last N or m, once", Act: ActMarkUndo, Panels: activityOnly, match: runeIs('z')},
		{Keys: "Y", Help: "Activity: copy the lines it shows, as filtered, as text", Act: ActCopyList, Panels: activityOnly, match: runeIs('Y')},
		{Keys: "T", Hint: "for you", Help: "the next thing that waits for you, oldest first, from any tab: its card selected, or with none its question's window or the chat at it; it sends nothing; not t, the tour", Act: ActTriage, match: runeIs('T')},
		{Keys: "!", Hint: "answer", Alt: "F4", Act: ActAsk, match: either(keyIs(keyF4), runeIs('!'))},
		{Keys: "w", Help: "on a Board card: write to its owner in the chat, with \"nudge: <the warning>\" written in for a card with a warning or in Blocked, an unclosed review's suggested act for that one (close it if merged, else challenge a reviewer), sent only when you send; elsewhere answer the open question, or with none open write to master", Act: ActAskOrWrite, match: runeIs('w')},
		{Keys: "Z", Help: "put the project to sleep (agentbus suspend), or, when it is suspended, bring it back (agentbus resume); asks first", Act: ActSleep, match: runeIs('Z')},
		{Keys: "E", Help: "the agents, over every tab: one line (the counts, who is held and why), those held or at work, all; the next view, kept when busmon starts again (a click on its word picks one)", Act: ActAgentsView, match: runeIs('E')},
		{Keys: "X", Help: "the agents' rows: add their client, messages waiting, memory, processor and flags, or hide them", Act: ActAgentsMore, match: runeIs('X')},
		{Keys: "v", Help: "Agents: the selected agent's page, its every fact, its last report and its terminal (enter opens it under its row while the keyboard is there; the page itself on a narrow screen)", Act: ActNowPage, Panels: []PanelID{PanelAgents}, match: runeIs('v')},
		{Keys: "d del", Hint: "remove", Act: ActDelete, Panels: []PanelID{PanelAgents}, match: either(runeIs('d'), keyIs(keyDelete))},
		{Keys: "a", Help: "show or hide the agents silent for more than a day", Act: ActShowAll, Panels: []PanelID{PanelAgents}, match: runeIs('a')},
		{Keys: "t", Help: "Agents, and a Board card waiting in an agent's terminal: attach to that terminal on a holder (agentbus attach; the prefix then d returns here)", Act: ActAttach, Panels: []PanelID{PanelAgents, PanelNow}, match: runeIs('t')},
		// request-priority §6: on one tracked request, written at once (the opposite key undoes it).
		{Keys: "+ -", Hint: "priority", Help: "Board and Plan: raise or lower a tracked request's or a plan task's priority (low, normal, high); agents take the high ones first, and a request sent for a plan task starts at its level", Act: ActPriorityUp, Panels: []PanelID{PanelPlan, PanelNow}, OnPage: true, match: runeIs('+')},
		{Keys: "-", Act: ActPriorityDown, Panels: []PanelID{PanelPlan, PanelNow}, OnPage: true, match: runeIs('-')},
		{Keys: "i", Hint: "write", Alt: ":", Help: "write in the chat beside the page when it is open, else in the input line", Act: ActCompose, match: runeIs('i', ':')},
		{Keys: "@", Act: ActComposeAt, match: runeIs('@')},
		{Keys: "I", Help: "write in the compose window (several lines, Ctrl+S sends)", Act: ActComposeOpen, match: runeIs('I')},
		{Keys: "esc", Hint: "back", Act: ActEscape, match: keyIs(keyEscape)},
		{Keys: "F3", Hint: "services", Alt: "s", Act: ActServices, match: either(keyIs(keyF3), runeIs('s'))},
		{Keys: "p P", Hint: "plan", Help: "the Plan tab full screen: the same header, matrix and strip, taller; esc (or p again) returns to the tab you were on", Act: ActPlan, match: runeIs('p', 'P')},
		{Keys: "d", Hint: "done", Help: "Board and Plan: show or hide their done tasks (the Board's Done column)", Act: ActShowDone, Panels: []PanelID{PanelPlan, PanelNow}, match: runeIs('d')},
		{Keys: "c", Hint: "chat", Help: "open or close the chat with master: from 151 columns beside the page, which keeps the keyboard (i, or a click in its input, writes there; esc gives the keyboard back, the draft kept), under that over the page; the "+GlyphRemove+" in its corner, esc esc and the "+GlyphChoiceL+" or "+GlyphChoiceR+" at the end of the header do it too; it stays open or closed when busmon starts again", Act: ActChat, match: runeIs('c')},
		{Keys: "a", Hint: "attach", Help: "Plan: attach the selected UNPLANNED item to a task: pick the task in the list, enter attaches, esc cancels (agentbus plan attach)", Act: ActPlanAttach, Panels: []PanelID{PanelPlan}, match: runeIs('a')},
		{Keys: "n", Hint: "next plan", Help: "Plan: add the selected UNPLANNED item to the next plan; the release draft reads it, the active plan never changes (agentbus plan next add)", Act: ActPlanNext, Panels: []PanelID{PanelPlan}, match: runeIs('n')},
		{Keys: "x", Hint: "not plan work", Help: "Plan: mark the selected UNPLANNED item not plan work (agentbus plan ignore)", Act: ActPlanIgnore, Panels: []PanelID{PanelPlan}, match: runeIs('x')},
		{Keys: "z", Hint: "undo", Help: "Plan: undo the selected UNPLANNED item's sort (d shows the sorted items); master never changes what you sorted", Act: ActPlanUndo, Panels: []PanelID{PanelPlan}, match: runeIs('z')},
		{Keys: "L", Hint: "inspector", Help: "Plan: hide or show the inspector (at the right from 149 columns, under the tree below that or with the chat beside the page); the choice lasts until busmon quits", Act: ActPlanInspector, Panels: []PanelID{PanelPlan}, match: runeIs('L')},
		{Keys: "D", Hint: "draft", Help: "Plan: switch between the active plan and the draft that awaits your yes, when both exist (the draft alone is shown directly)", Act: ActPlanDraft, Panels: []PanelID{PanelPlan}, match: runeIs('D')},
		{Keys: "F", Hint: "groups", Help: "Plan: open every group when one at least is folded, else fold them all; enter or a click on a group's row opens or folds that one", Act: ActPlanGroups, Panels: []PanelID{PanelPlan}, match: runeIs('F')},
		{Keys: "W", Hint: "by what waits", Help: "Plan: the same tasks under what each waits for (you, blocked, in progress, in review, can start now, another task) in place of the groups; again, the groups", Act: ActPlanWaits, Panels: []PanelID{PanelPlan}, match: runeIs('W')},
		{Keys: "V", Hint: "releases", Help: "Plan: the release list in an overlay (the next release with its decided ideas, the current plan, the 5 latest, older ones by month); enter opens a release's plan, read only, esc or V again closes", Act: ActReleases, Panels: []PanelID{PanelPlan, PanelReleases}, match: runeIs('V')},
		{Keys: "U", Help: "tokens: account limits, the 24h chart and seven days, this project's agents", Act: ActTokens, match: runeIs('U')},
		{Keys: "C", Help: "settings: display, attention and your name, changed in config.toml", Act: ActSettings, match: runeIs('C')},
		{Keys: "M", Help: "projects: every project of this host, its state, agents, keys, services and holder; sleep, stop or back one up", Act: ActProjects, match: runeIs('M')},
		{Keys: "B", Help: "back to the project you switched from (M, o): one key, the same checked switch", Act: ActBack, match: runeIs('B')},
		{Keys: "S", Help: "start a stopped project's services (agentbus service start: dispatch, then missions; the agents stay down), after y; the person's act, never an agent's", Act: ActStartServices, match: runeIs('S')},
		{Keys: "O", Help: "open the other project with the most for you, as the header's other: counter shows (read every 2 min, running projects only)", Act: ActOtherProject, match: runeIs('O')},
		{Keys: "H", Help: "history: re-read the past, the archive on this host then the live streams (enter opens an entry)", Act: ActHistory, match: runeIs('H')},
		{Keys: "F", Help: "Board: the selected task's worktree over the view: its path, branch, ahead and behind the delivery base, the changed files (enter: a file's diff, read only; esc back, then close)", Act: ActWorktree, Panels: []PanelID{PanelNow}, match: runeIs('F')},
		{Keys: "A", Help: "about: busmon's, agentbus's, the protocol's, Go's and Redis's versions over the view (y copies them, esc or q closes); updates, Codex and the holder are on Health (F5)", Act: ActAbout, match: runeIs('A')},
		{Keys: "F1", Hint: "help", Alt: "?", Act: ActHelp, match: either(keyIs(keyF1), runeIs('?'))},
		{Keys: "q", Hint: "quit", Act: ActQuit, match: runeIs('q')},
	}
	// shellTabs: in the shell, 1-3 pick the tabbed panel's tab, Now, Plan and
	// Activity, at every tier; the narrow tier's 4 is Agents (busmon-three-tabs
	// §3; For you's view is gone, board-redesign §6).
	shellTabs = []binding{
		{Keys: "1-3", Hint: "tabs", Help: "the tabs: 1 Board (one card per task, in its stage's column), 2 Plan, 3 Activity", Act: ActTab1, Tiers: []Tier{TierWide, TierMedium}, match: runeIs('1')},
		{Keys: "1-4", Hint: "view", Help: "the views: 1 Board, 2 Plan, 3 Activity, 4 Agents", Act: ActTab1, Tiers: []Tier{TierNarrow}, match: runeIs('1')},
		{Keys: "2", Act: ActTab2, match: runeIs('2')},
		{Keys: "3", Act: ActTab3, match: runeIs('3')},
		{Keys: "4", Act: ActTab4, Tiers: []Tier{TierNarrow}, match: runeIs('4')},
	}
	shellBindings = shellPanelBindings()
	// shellAskBindings: in the shell's reader a digit answers with that option,
	// as a click on it does (busmon Charm spec, "For you"), and o is "Other".
	shellAskBindings = shellAskTable()
	inputBindings    = []binding{
		{Keys: "^O", Hint: "several lines", Alt: "alt-enter", Act: ActComposeOpen, match: either(keyIs(keyCtrlO), altEnter)},
		{Keys: "enter", Hint: "send", Act: ActSend, match: keyIs(keyEnter)},
		{Keys: "tab", Hint: "complete @agent", Act: ActComplete, match: keyIs(keyTab)},
		{Keys: "esc", Hint: "back (draft kept)", Act: ActEscape, match: keyIs(keyEscape)},
		lineClearBinding,
		lineEditBinding,
	}
	filterBindings = []binding{
		{Keys: "enter", Hint: "apply", Act: ActSend, match: keyIs(keyEnter)},
		{Keys: "esc", Hint: "cancel", Act: ActEscape, match: keyIs(keyEscape)},
		lineClearBinding,
		lineEditBinding,
	}
	// lineEditBinding: both lines edit at their cursor (busmon-input-cursor);
	// the help lists it, the footer does not.
	lineEditBinding = binding{Keys: GlyphArrowL + GlyphArrowR + " home end",
		Help: "move the cursor by character or to either end (^A ^E too; in the chat, end also brings the thread to its newest message); del deletes at it, ^W back to a word, ^U to the start",
		Act:  ActLineEdit, match: keyIs(keyLeft, keyRight, keyHome, keyEnd, keyCtrlA, keyCtrlE, keyDelete, keyCtrlW, keyCtrlU)}
	lineClearBinding = binding{Keys: "^L", Hint: "clear", Help: "empty the line, wherever the cursor is; nothing is sent",
		Act: ActClearText, match: keyIs(keyCtrlL)}
	askBindings = []binding{
		{Keys: arrows + " j k", Hint: "choose", Act: ActUp, match: either(keyIs(keyUp), runeIs('k'))},
		{Keys: "j", Act: ActDown, match: either(keyIs(keyDown), runeIs('j'))},
		{Keys: "pgup pgdn", Help: "a page of options", Act: ActPageUp, match: keyIs(keyPgUp)},
		{Keys: "pgdn", Act: ActPageDown, match: keyIs(keyPgDn)},
		{Keys: "home end", Help: "the first option, the last (Other)", Act: ActFirst, match: keyIs(keyHome)},
		{Keys: "end", Act: ActLast, match: keyIs(keyEnd)},
		{Keys: "1-9", Help: "choose an option by its number", Act: ActAskPick, match: runeIs('1', '2', '3', '4', '5', '6', '7', '8', '9')},
		{Keys: "enter", Hint: "answer", Act: ActSend, match: keyIs(keyEnter)},
		{Keys: GlyphArrowL + GlyphArrowR + " tab", Hint: "question", Act: ActAskNext, match: either(keyIs(keyRight), keyIs(keyTab))},
		{Keys: GlyphArrowL, Act: ActAskPrev, match: either(keyIs(keyLeft), keyIs(keyBacktab))},
		{Keys: "y", Hint: "copy", Act: ActCopy, match: runeIs('y')},
		{Keys: "?", Help: "help", Act: ActHelp, match: runeIs('?')},
		{Keys: "esc", Hint: "close", Act: ActClose, match: keyIs(keyEscape)},
	}
	composeBindings = []binding{
		{Keys: "Ctrl+S", Hint: "send", Act: ActSend, match: keyIs(keyCtrlS)},
		// chat-ui-v2-plan C4 (T§9): the new line's key in the footer, Enter or
		// Alt+Enter as input.enter_sends has it (setEnterSends); the text
		// area handles it, never the table.
		{Keys: "Enter", Hint: "new line", Help: "a new line: Alt+Enter and Ctrl+J always, Enter too while input.enter_sends is off", Act: ActNone, match: never},
		{Keys: "Ctrl+A", Hint: "agent", Help: "the agent selector: the team with each agent's state and unread, then @all; type to filter, Enter switches to that agent's own draft, Esc keeps this one (a click on the header's agent name opens it too); a text that is only @prefix is its filter", Act: ActChatPick, match: keyIs(keyCtrlA)},
		{Keys: "tab", Hint: "focus", Help: "the chat's next state: Compose, History (the newest message selected), the focused pending card (a report unfolds, a question's panel takes the keyboard), Compose; never another agent", Act: ActChatNext, match: keyIs(keyTab)},
		{Keys: "shift-tab", Help: "the chat's state before (tab the next)", Act: ActChatPrev, match: keyIs(keyBacktab)},
		{Keys: "Ctrl+R", Hint: "review", Help: "review the focused pending item in the chat: a report unfolds, a question's panel takes the keyboard (Decision; down on an empty input too), any other card opens its page (the chat comes back after)", Act: ActChatReview, match: keyIs(keyCtrlR)},
		{Keys: "Ctrl+T", Help: "the next pending item, its question shown above the input; after the open-question hint: answer in its question panel", Act: ActComposeAsk, match: keyIs(keyCtrlT)},
		{Keys: "Ctrl+V", Help: "paste the clipboard's image (saved 0600 under the cache's agentbus/attachments, its path inserted once; nothing uploaded), else its text (speech-to-text tools paste this way)", Act: ActPasteImage, match: keyIs(keyCtrlV)},
		{Keys: "Ctrl+Z", Help: "undo the last edit: a paste whole, a run of typing or of deleting (until the window closes)", Act: ActUndo, match: keyIs(keyCtrlZ)},
		{Keys: "Ctrl+Y", Help: "redo what undo took back (also ctrl+shift+z where the terminal tells it apart)", Act: ActRedo, match: keyIs(keyCtrlY)},
		{Keys: "Ctrl+L", Help: "empty the text you are writing, a pasted block or an image's path included (ctrl+z brings it back); the thread, the recipient, the mode and an attached row stay, nothing is sent", Act: ActClearText, match: keyIs(keyCtrlL)},
		{Keys: "esc", Hint: "draft", Help: "put off the question shown above the input; with none, close the window, the draft kept (beside the page the chat stays: the keyboard goes to the page)", Act: ActClose, match: keyIs(keyEscape)},
		escEscBinding,
		// status-summary §4.1, §4.2: the context chip on the person's key
		// (compose.context_key, setContextKey), the mode on Ctrl+N; after esc, so a narrow
		// row cuts them first (the frame shows the mode).
		{Keys: "Ctrl+O", Hint: "context", Help: "attach the row selected under the window as a chip; only its id is sent (compose.context_key; backspace at the text's start removes it)", Act: ActComposeContext, match: func(k Key) bool { return k.Code == contextKey }},
		{Keys: "Ctrl+N", Hint: "mode", Help: "the message's mode: directive, question (an answer only, no work), or note (read at the next wake, no task)", Act: ActComposeMode, match: keyIs(keyCtrlN)},
		// Help only: the window's own keys move and select (tea_compose.go), never through the table.
		{Keys: "shift+" + arrows + GlyphArrowL + GlyphArrowR + " home end", Help: "select text: del or backspace removes it, typing replaces it, esc or a plain move clears it", match: never},
		{Keys: "pgup pgdn", Help: "a page up or down (with shift: extend the selection)", match: never},
	}
	// composeFileBindings: the @ popup over the compose window's text
	// (compose-at-file §4.4). A key it does not bind goes to the window's
	// table and the text, and the query follows it.
	composeFileBindings = []binding{
		{Keys: arrows, Hint: "choose", Act: ActUp, match: keyIs(keyUp)},
		{Keys: GlyphDownArrow, Act: ActDown, match: keyIs(keyDown)},
		{Keys: "pgup pgdn", Help: "a page of the file list", Act: ActPageUp, match: keyIs(keyPgUp)},
		{Keys: "pgdn", Act: ActPageDown, match: keyIs(keyPgDn)},
		{Keys: "enter", Hint: "insert", Help: "insert the selected path, a file or a folder, in place of the @ and its query (no new line)", Act: ActOpen, match: keyIs(keyEnter)},
		{Keys: "tab", Hint: "open folder", Help: "on a folder: list its files (the query becomes the folder); on a file: insert it; in a message that holds only @ and the start of an agent's name, the recipient instead (the hint says recipient)", Act: ActFieldNext, match: keyIs(keyTab)},
		{Keys: "esc", Hint: "keep text", Help: "close the list only, the typed @query kept; esc again closes the window", Act: ActEscape, match: keyIs(keyEscape)},
	}
	pickBindings = []binding{
		{Keys: "type", Hint: "to filter", Act: ActPickType, match: keyIs(keyRune, keyBackspace, keyBackspace)},
		{Keys: arrows, Hint: "select", Act: ActUp, match: keyIs(keyUp)},
		{Keys: GlyphDownArrow, Act: ActDown, match: keyIs(keyDown)},
		{Keys: "pgup", Help: "page up", Act: ActPageUp, match: keyIs(keyPgUp)},
		{Keys: "pgdn", Help: "page down", Act: ActPageDown, match: keyIs(keyPgDn)},
		{Keys: "enter", Hint: "open", Act: ActOpen, match: keyIs(keyEnter)},
		{Keys: "esc", Hint: "close", Act: ActClose, match: keyIs(keyEscape)},
	}
	overlayBindings = []binding{
		{Keys: "F5", Hint: "health", Act: ActHealth, match: keyIs(keyF5)},
		{Keys: "F6", Hint: "ideas", Act: ActIdeas, match: keyIs(keyF6)},
		{Keys: "F7", Help: "memory: the person's facts kept on this host (agentbus mem person), a topic per row; enter opens one, a remembers your words, e edits a topic's file, x forgets (on a topic's page)", Act: ActMemory, match: keyIs(keyF7)},
		{Keys: "/ ^P", Help: "the command palette, from any page", Act: ActPalette, match: either(runeIs('/'), keyIs(keyCtrlP))},
		{Keys: arrows + " j k", Hint: "scroll", Act: ActUp, match: either(keyIs(keyUp), runeIs('k'))},
		{Keys: "j", Act: ActDown, match: either(keyIs(keyDown), runeIs('j'))},
		{Keys: "pgup", Help: "page up", Act: ActPageUp, match: keyIs(keyPgUp)},
		{Keys: "pgdn", Help: "page down", Act: ActPageDown, match: keyIs(keyPgDn)},
		{Keys: "home g", Help: "first row", Act: ActFirst, match: either(keyIs(keyHome), runeIs('g'))},
		{Keys: "end G", Help: "last row", Act: ActLast, match: either(keyIs(keyEnd), runeIs('G'))},
		// Before y (copy) and l (a service's log): on the Ideas pages these
		// keys set a state (ideas-triage, the person's y = decided); every
		// other page keeps copy and the log, and Y copies the whole idea.
		{Keys: "y l d x", Hint: "decided later doing dropped", Help: "Ideas (F6) or an idea's page: set the selected idea's state at once, as you: y decided, l later, d doing, x dropped (s opens the picker; Y copies the idea)", Act: ActIdeaSet, OnPage: true, match: runeIs('y', 'l', 'd', 'x')},
		{Keys: "u", Hint: "undo", Help: "Ideas (F6) or an idea's page: undo this busmon's last state change (once)", Act: ActIdeaUndo, OnPage: true, match: runeIs('u')},
		{Keys: "y", Hint: "copy", Act: ActCopy, OnPage: true, match: runeIs('y')}, // every page but the Ideas ones (pageOffers)
		{Keys: "Y", Hint: "copy thread", Help: "copy the whole thread (a message's page) or the whole report (an agent's page)", Act: ActCopyThread, OnPage: true, match: runeIs('Y')},
		// Before n p: on a merge page p is a problem (merge-ready §6).
		{Keys: "m", Hint: "merge", Help: "a merge page (its card in master's chat, enter): merge the PR: y, enter or a click on Merge in its box says yes (← → choose Cancel), a guardrail change asks for a typed word; master checks your yes (agentbus merge approved) and merges. On a row that is not ready, the footer says why", Act: ActMergeYes, OnPage: true, match: runeIs('m')},
		{Keys: "p", Hint: "problem", Help: "a merge page: say what is wrong (conflict, CI red, request changes, other), then write it in the compose window: to the PR's author with master's copy, or to master", Act: ActMergeProblem, OnPage: true, match: runeIs('p')},
		{Keys: GlyphArrowL + GlyphArrowR, Hint: "bucket", Help: "tokens (U), inspecting the 24h chart: the 15-minute bucket before or after, its exact input and output and its start and end (esc leaves the inspection, then closes the page)", Act: ActInspectStep, OnPage: true, match: either(keyIs(keyLeft), keyIs(keyRight))},
		{Keys: "n p " + GlyphArrowL + GlyphArrowR, Hint: "next/prev", Help: "the next or previous item of the list the page was opened from, as it was then (reopen to see newer lines)", Act: ActNextItem, OnPage: true, match: either(runeIs('n'), keyIs(keyRight))}, // every page but a merge page, whose footer keeps room for m and p (pageOffers)
		// OnPage, offered by no page: lookupOn falls back to it wherever the
		// merge page's p (above) is not offered.
		{Keys: "p", Act: ActPrevItem, OnPage: true, match: either(runeIs('p'), keyIs(keyLeft))},
		{Keys: "enter ! w", Help: "answer the agent's open questions (w with none open: write to master)", Act: ActAsk, match: either(keyIs(keyEnter), keyIs(keyF4), runeIs('!', 'w'))},
		{Keys: "t", Help: "in the help: the first-launch tour again; in History (H): the selected entry's thread; on an agent's page: attach to its terminal", Act: ActTour, match: runeIs('t')},
		{Keys: "f", Hint: "filter", Help: "History (H): filter by @agent, a thread id or words; the Audit list (H, a): show one action, then the next, then all; a service log (F3, enter): its lines holding a word (esc clears it); an agent's page with its terminal: the focus to the other frame (its terminal or Info), whose j k and ←→ then move it", Act: ActFilter, OnPage: true, match: runeIs('f')},
		{Keys: "enter s", Hint: "start", Help: "on a plan task waiting for you: start the discussion with master (the compose window, prefilled)", Act: ActPlanStart, OnPage: true, match: runeIs('s')}, // enter: through ActAsk's row, on that page
		{Keys: "F", Hint: "worktree", Help: "a task's, a request's or a plan task's page: its worktree over the page: path, branch, ahead and behind the delivery base, the changed files (enter: a file's diff, read only)", Act: ActWorktree, OnPage: true, match: runeIs('F')},
		{Keys: "o", Hint: "older", Help: "History (H): load the three days before", Act: ActOlder, OnPage: true, match: runeIs('o')},
		{Keys: "a", Hint: "all", Help: "Health (F5): show or hide the fine checks (enter opens a check in place, y copies the command of a check the alert line names); a service log: show or fold the routine none decisions", Act: ActShowAll, OnPage: true, match: runeIs('a')},
		{Keys: "a", Hint: "audit", Help: "History (H): the Audit list, the project's last 200 audit entries (who approved, merged, pushed or forced what), read only; f shows one action, then the next, then all; enter opens an entry in place, its ref first", Act: ActAudit, OnPage: true, match: runeIs('a')},
		{Keys: "a", Hint: "add", Help: "Ideas (F6): add an idea in the compose window, its first line the title (it starts at to discuss)", Act: ActIdeaAdd, OnPage: true, match: runeIs('a')},
		{Keys: "N", Hint: "mark read", Help: "an agent's page: mark that agent's unread lines read, none a card in master's chat holds (asks first; z in Activity undoes it)", Act: ActMarkAllRead, OnPage: true, match: runeIs('N')},
		{Keys: "a", Hint: "remember", Help: "Memory (F7) or a topic's page: remember your own words, in the compose window: its first line topic type importance (keep-both or supersedes=<id> for a second decision), the rest your words", Act: ActMemoryAdd, OnPage: true, match: runeIs('a')},
		{Keys: "e", Hint: "edit", Help: "Memory (F7) or a topic's page: open the topic's file in $VISUAL or $EDITOR; on save it is checked (agentbus mem person check) and committed when clean, else left as saved with what is wrong", Act: ActMemoryEdit, OnPage: true, match: runeIs('e')},
		{Keys: "x", Hint: "forget", Help: "a topic's page (F7, enter): forget the selected observation, after y (git history keeps it until agentbus mem person purge)", Act: ActMemoryForget, OnPage: true, match: runeIs('x')},
		{Keys: "s", Hint: "state", Help: "Ideas (F6) or an idea's page: the state picker under the idea (" + GlyphArrowL + GlyphArrowR + " choose, enter sets it as you, esc cancels)", Act: ActIdeaState, OnPage: true, match: runeIs('s')},
		{Keys: "tab", Hint: "filter", Help: "Ideas (F6): show one state, then the next, then all", Act: ActIdeaFilter, OnPage: true, match: keyIs(keyTab)},
		{Keys: "tab", Hint: "link", Help: "a report's page, or an agent's with its last report: choose the next link, a PR (#841), a board task, a question or an entry (shift-tab the one before); enter or a click opens its page", Act: ActLinkNext, OnPage: true, match: keyIs(keyTab)},
		{Keys: "shift-tab", Help: "a report's page, or an agent's with its last report: the link before (tab the next)", Act: ActLinkPrev, OnPage: true, match: keyIs(keyBacktab)},
		{Keys: "z", Hint: "info", Help: "an agent's page in a terminal under 30 rows: open its Info frame, folded to one line (the state, its flags, the status), or fold it again", Act: ActInfoFold, OnPage: true, match: runeIs('z')},
		{Keys: "s", Hint: "sources", Help: "a report's page: unfold or fold its sources line (" + sourcesMark + "N sources), one source a line, its ids links", Act: ActSources, OnPage: true, match: runeIs('s')},
		{Keys: "1-3", Hint: "action", Help: "a report's page with suggested actions (the bar under it): run the n-th; open opens its page, reply shows the text the sender drafted and sends it as your press after y, never as your typed words (enter never runs one)", Act: ActRunAction, OnPage: true, match: runeIs('1', '2', '3')},
		{Keys: "1-3", Hint: "context", Help: "an item's page: open its n-th Context line, a message attached to it, in full (a click too; on a question's page, or a report's with actions, where the digits choose an option or an action, a click)", Act: ActContext, OnPage: true, match: runeIs('1', '2', '3')},
		{Keys: "X", Hint: "restart", Help: "Services (F3): restart the selected service (dispatch, missions) with agentbus service restart, after you confirm; the person's act, never an agent's; holders and Redis are not restarted here", Act: ActServiceRestart, OnPage: true, match: runeIs('X')},
		{Keys: "l", Help: "Services (F3): the selected service's log (enter too; " + arrows + " choose the card, " + GlyphArrowL + GlyphArrowR + " too when side by side)", Act: ActServiceLog, OnPage: true, match: runeIs('l')},
		{Keys: "esc q", Hint: "close", Act: ActClose, match: either(keyIs(keyEscape), runeIs('q'))},
		{Keys: "enter", Hint: "inspect", Help: "tokens (U): inspect the 24h chart, from its newest bucket; " + GlyphArrowL + GlyphArrowR + " then step a bucket", Act: ActInspect, OnPage: true, match: keyIs(keyEnter)}, // after ActAsk's row, which takes enter (readerKey inspects through it), and after close, whose hint comes first: the help and the hint (pageOffers)
		// After close: on a narrow footer the way out stays (message-reply-key).
		{Keys: "+ -", Hint: "priority", Help: "a tracked request's page or a plan task's page: raise or lower its priority (low, normal, high)", Act: ActPriorityUp, OnPage: true, match: runeIs('+')},
		{Keys: "-", Act: ActPriorityDown, OnPage: true, match: runeIs('-')},
		{Keys: "r", Hint: "reply", Alt: "i I", Help: "reply in the compose window: on an agent's page to that agent; on a message, report or note page to its sender, an agent, prefilled with re: and its first line", Act: ActComposeOpen, OnPage: true, match: runeIs('r', 'i', 'I')},
	}
	// settingsBindings: the C page (settings-panels, settings-focus). The focus
	// is on the groups or on the keys: on the groups ↑↓ choose one (the keys
	// follow), → or enter go to its keys; on the keys ↑↓ move, ← goes back,
	// enter edits. On a narrow page the groups are a tab bar: ←→ step it, ↓ or
	// enter go to the keys, ↑ on the first key comes back. tab toggles the
	// focus. An open choice takes ←→ for its value first (settings_ui.go).
	settingsBindings = []binding{
		{Keys: "^P", Help: "the command palette (not while a value is being edited)", Act: ActPalette, match: keyIs(keyCtrlP)},
		{Keys: arrows + " j k", Hint: "move", Help: "the groups (or the keys, with the focus there); on a narrow page " + GlyphDownArrow + " from the tabs goes to the keys, " + GlyphUp + " on the first key back", Act: ActUp, match: either(keyIs(keyUp), runeIs('k'))},
		{Keys: "j", Act: ActDown, match: either(keyIs(keyDown), runeIs('j'))},
		{Keys: "pgup pgdn", Help: "a page of keys, or of groups with the focus there", Act: ActPageUp, match: keyIs(keyPgUp)},
		{Keys: "pgdn", Act: ActPageDown, match: keyIs(keyPgDn)},
		{Keys: "home end", Help: "the first key or group, the last", Act: ActFirst, match: keyIs(keyHome)},
		{Keys: "end", Act: ActLast, match: keyIs(keyEnd)},
		{Keys: GlyphArrowL + GlyphArrowR, Hint: "panel", Help: GlyphArrowR + " into the keys, " + GlyphArrowL + " back to the groups (a narrow page: they step the tabs); on an open choice they change its value", Act: ActGroupNext, match: keyIs(keyRight)},
		{Keys: GlyphArrowL, Act: ActGroupPrev, match: keyIs(keyLeft)},
		{Keys: "tab", Hint: "focus", Help: "move the focus between the groups and the keys", Act: ActFocusToggle, match: either(keyIs(keyTab), keyIs(keyBacktab))},
		{Keys: "enter", Hint: "edit", Help: "on a group: go to its keys; on a key: flip an on/off or a two-value setting, open a choice (←→ or space change it), a checklist (↑↓ move, space checks one) or the line editor; enter writes, esc leaves the file as it is; a number or a duration takes only its digits and units, + and - step it", Act: ActOpen, match: either(keyIs(keyEnter), runeIs(' '))},
		{Keys: "d", Hint: "reset", Help: "remove the selected key from config.toml (y confirms): what applies next is named", Act: ActReset, match: runeIs('d')},
		{Keys: "D", Hint: "reset group", Help: "remove every key of the group set in config.toml (y confirms); your own backup.after_* stay", Act: ActResetGroup, match: runeIs('D')},
		{Keys: "H", Help: "history, as everywhere (not while a value is being edited)", Act: ActHistory, match: runeIs('H')},
		{Keys: "p", Hint: "play", Help: "on a sound of the Attention group: play the one set now (enter opens the list, which plays each sound as the cursor reaches it)", Act: ActPlaySound, match: runeIs('p')},
		{Keys: "esc q", Hint: "back", Act: ActClose, match: either(keyIs(keyEscape), runeIs('q'))},
	}
	// notifySetupBindings: the guided setup (notify-guided-setup §5.2). A field
	// being edited takes every key but tab, enter and esc (notifyFieldKey).
	notifySetupBindings = []binding{
		{Keys: "enter", Hint: "next", Help: "the next step, or confirm the choice; on a field: edit it", Act: ActOpen, match: keyIs(keyEnter)},
		{Keys: "esc", Hint: "back", Help: "back one step; on step 1 or a target's page, close (nothing is written before the write step)", Act: ActClose, match: keyIs(keyEscape)},
		{Keys: arrows, Hint: "choose", Help: "between choices, or between fields", Act: ActUp, match: keyIs(keyUp)},
		{Keys: GlyphDownArrow, Act: ActDown, match: keyIs(keyDown)},
		{Keys: "tab", Hint: "field", Help: "the next field (shift-tab the one before), edited at once", Act: ActFieldNext, match: keyIs(keyTab)},
		{Keys: "shift-tab", Act: ActFieldPrev, match: keyIs(keyBacktab)},
		{Keys: "y", Hint: "copy topic", Help: "ntfy: copy the topic (the subscribe step, a target's page)", Act: ActCopy, match: runeIs('y')},
		{Keys: "Y", Help: "ntfy: copy the subscribe link", Act: ActCopyThread, match: runeIs('Y')},
		{Keys: "c", Hint: "code", Help: "ntfy: the code alone, full screen, until any key", Act: ActShowCode, match: runeIs('c')},
		{Keys: "t", Hint: "test", Help: "send the test again (after the write, a target's page)", Act: ActTestAgain, match: runeIs('t')},
		{Keys: "e", Hint: "edit", Help: "back to the first step, values kept", Act: ActEditSetup, match: runeIs('e')},
		{Keys: "x", Hint: "remove", Help: "a target's page: remove it (y/n; no other key while it asks)", Act: ActRemoveTarget, match: runeIs('x')},
		{Keys: "n", Hint: "rename", Help: "a target's page: rename it (enter writes)", Act: ActRenameTarget, match: runeIs('n')},
		{Keys: "s", Hint: "topic", Help: "an ntfy target's page: its topic and code, until any key", Act: ActShowTopic, match: runeIs('s')},
		{Keys: "?", Hint: "format", Help: "the first step: notify.toml's format and a table to copy, to write the file by hand", Act: ActShowFormat, match: runeIs('?')},
		{Keys: "F1", Hint: "help", Act: ActHelp, match: keyIs(keyF1)},
	}
	// projectsBindings: the Projects page (M, projects-admin §7).
	projectsBindings = []binding{
		{Keys: arrows + " j k", Hint: "move", Act: ActUp, match: either(keyIs(keyUp), runeIs('k'))},
		{Keys: "j", Act: ActDown, match: either(keyIs(keyDown), runeIs('j'))},
		{Keys: "pgup pgdn", Help: "a page up or down", Act: ActPageUp, match: keyIs(keyPgUp)},
		{Keys: "pgdn", Act: ActPageDown, match: keyIs(keyPgDn)},
		{Keys: "home end", Help: "the first or the last project", Act: ActFirst, match: keyIs(keyHome)},
		{Keys: "end", Act: ActLast, match: keyIs(keyEnd)},
		{Keys: "enter", Hint: "detail", Help: "the selected project: every column, its streams, its pause or suspend record, its template and workspace", Act: ActOpen, match: keyIs(keyEnter)},
		{Keys: "Z", Hint: "sleep", Help: "put the selected project to sleep (agentbus suspend), or wake it when it is suspended (resume); asks first", Act: ActSleep, match: runeIs('Z')},
		{Keys: "o", Hint: "open here", Help: "open the selected project in this busmon: it starts again on it (refused while a draft is open)", Act: ActSwitchProject, match: runeIs('o')},
		{Keys: "x", Hint: "stop", Help: "stop the selected project's services on this machine (agentbus down; deletes nothing); asks first", Act: ActStopServices, match: runeIs('x')},
		{Keys: "b", Hint: "back up", Help: "back the selected project up now (agentbus backup --project); the archive is the notice", Act: ActBackupNow, match: runeIs('b')},
		{Keys: "d del", Hint: "delete", Help: "delete the selected project's keys (refused while it is live; a backup offered first, its name typed)", Act: ActDelete, match: either(runeIs('d'), keyIs(keyDelete))},
		{Keys: "R", Hint: "read again", Help: "read every project again (the page is never polled)", Act: ActRecap, match: runeIs('R')},
		{Keys: "esc", Hint: "back", Act: ActClose, match: keyIs(keyEscape)},
		{Keys: "F1", Hint: "help", Alt: "?", Act: ActHelp, match: either(keyIs(keyF1), runeIs('?'))},
		{Keys: "q", Hint: "quit", Act: ActQuit, match: runeIs('q')},
	}
	// deleteBindings: the delete confirmation (projects-admin §5.2, §7). The
	// name step takes every printable key into its field (deleteKey), so a d
	// typed there is a letter.
	deleteBindings = []binding{
		{Keys: "b", Hint: "back up", Help: "the first step: back the project up, then go on (only when it succeeds)", Act: ActBackupNow, match: runeIs('b')},
		{Keys: "n", Hint: "no backup", Help: "the first step: go on without a backup", Act: ActNone, match: runeIs('n')},
		{Keys: "enter", Hint: "confirm", Help: "the name step: delete when the field is the project's name, byte for byte", Act: ActOpen, match: keyIs(keyEnter)},
		{Keys: "y", Hint: "delete", Help: "the open project: the second confirmation; busmon exits after the delete", Act: ActConfirm, match: runeIs('y')},
		{Keys: "esc", Hint: "cancel", Help: "cancel at every step; nothing is written", Act: ActClose, match: keyIs(keyEscape)},
	}
	cleanupBindings = []binding{ // y n e A: the overlay's own, as About's A and copy's y are out of reach under it (board-plan-chat-r3 §3 C12)
		{Keys: "enter", Hint: "ask master", Help: "with no table yet: ask master for one", Act: ActCleanupAsk, OnPage: true, match: keyIs(keyEnter)},
		{Keys: "↑↓", Hint: "choose", Alt: "j k", Act: ActUp, OnPage: true, match: either(keyIs(keyUp), runeIs('k'))},
		{Keys: "↓", Act: ActDown, match: either(keyIs(keyDown), runeIs('j'))},
		{Keys: "y", Hint: "apply", Help: "apply master's proposal for the row", Act: ActCleanupApply, OnPage: true, match: runeIs('y')},
		{Keys: "n", Hint: "keep", Help: "keep the row as it is", Act: ActCleanupKeep, OnPage: true, match: runeIs('n')},
		{Keys: "e", Hint: "edit", Help: "answer the row in your own words", Act: ActCleanupEdit, OnPage: true, match: runeIs('e')},
		{Keys: "A", Hint: "all seen", Help: "apply every row you have seen (asks first)", Act: ActCleanupAll, OnPage: true, match: runeIs('A')},
		{Keys: "esc", Hint: "close", Act: ActClose, match: keyIs(keyEscape)},
	}
	tourBindings = []binding{
		{Keys: "enter", Hint: "next", Alt: GlyphArrowR, Act: ActNextItem, match: either(keyIs(keyEnter), keyIs(keyRight))},
		{Keys: GlyphArrowL, Hint: "back", Act: ActPrevItem, match: keyIs(keyLeft)},
		{Keys: "esc", Hint: "skip", Act: ActClose, match: keyIs(keyEscape)},
	}
)

// shellPanelBindings is the panel table for the shell: the same rows, in the
// same order, with the shell's tabs in place of the panel table's, and the last-row key in For
// you as in the other lists.
func shellPanelBindings() []binding {
	var out []binding
	for _, b := range panelBindings {
		switch b.Act {
		case ActTab1, ActTab2, ActTab3, ActTab4:
			if b.Keys == "1-3" {
				out = append(out, shellTabs...)
			}
			continue
		}
		out = append(out, b)
	}
	return out
}

// shellAskTable is askBindings with the digits answering and o for "Other".
func shellAskTable() []binding {
	var out []binding
	for _, b := range askBindings {
		if b.Act == ActAskPick {
			b.Help = "answer with the option of that number"
			out = append(out, b, binding{Keys: "o", Help: "Other: a free answer in the compose window", Act: ActAskOther, match: runeIs('o')})
			continue
		}
		out = append(out, b)
	}
	return append(out, windowBindings...)
}

// windowBindings are a window's keys over the Board: a question's has them
// after its own (OnPage: an ask's whole page has none).
var windowBindings = []binding{
	{Keys: "T", Hint: "next for you", Help: "in a card's window: the next thing that waits for you", Act: ActTriage, OnPage: true, match: runeIs('T')},
}

// cardBindings are a card's window's: its actions are the Board's keys for
// that card (windowActs), drawn on its buttons.
var cardBindings = append([]binding{
	{Keys: "esc", Hint: "close", Act: ActClose, match: keyIs(keyEscape)},
	{Keys: arrows, Hint: "scroll", Act: ActUp, match: keyIs(keyUp)},
	{Keys: GlyphDownArrow, Act: ActDown, match: keyIs(keyDown)},
	{Keys: "enter", Help: "nothing: the window is open, its buttons name its actions", Act: ActOpen, match: keyIs(keyEnter)},
	{Keys: "F1", Hint: "help", Act: ActHelp, match: keyIs(keyF1)},
}, windowBindings...)

// bindings is the key table of a mode, Ctrl-C (quit everywhere) last.
func bindings(m Mode) []binding {
	var bs []binding
	switch m {
	case ModePanel:
		bs = panelBindings
	case ModeInput:
		bs = inputBindings
	case ModeFilter:
		bs = filterBindings
	case ModeOverlay:
		bs = overlayBindings
	case ModeAsk:
		bs = askBindings
	case ModeCompose:
		bs = composeBindings
	case ModeComposeFile:
		bs = composeFileBindings
	case ModeChatHistory:
		bs = chatHistoryBindings
	case ModeChatReview:
		bs = chatReviewBindings
	case ModeChatDecision:
		bs = chatDecisionBindings
	case ModeChatPick:
		bs = chatPickBindings
	case ModePick:
		bs = pickBindings
	case ModeShell:
		bs = shellBindings
	case ModeShellAsk:
		bs = shellAskBindings
	case ModeCard:
		bs = cardBindings
	case ModeTour:
		bs = tourBindings
	case ModeSettings:
		bs = settingsBindings
	case ModeNotifySetup:
		bs = notifySetupBindings
	case ModeProjects:
		bs = projectsBindings
	case ModeProjectDelete:
		bs = deleteBindings
	case ModeCleanup:
		bs = cleanupBindings
	}
	return append(append([]binding{}, bs...), quitBinding)
}

// lookup returns the action bound to ev; ActNone when unbound — in the text
// modes that means the field gets the key (printable keys, digits, q, Tab).
func lookup(m Mode, p PanelID, t Tier, ev Key) Action {
	for _, b := range bindings(m) {
		if b.applies(p, t) && b.match(ev) {
			return b.Act
		}
	}
	return ActNone
}

// lookupOn is lookup on a page: of the bindings that match ev, the first that
// is not OnPage or that the page offers (offers); when the page offers none of
// them, the last one, so a key shared by two pages' actions still reaches the
// handler that says why.
func lookupOn(m Mode, p PanelID, t Tier, ev Key, offers func(Action) bool) Action {
	last := ActNone
	for _, b := range bindings(m) {
		if !b.applies(p, t) || !b.match(ev) {
			continue
		}
		if !b.OnPage || offers == nil || offers(b.Act) {
			return b.Act
		}
		last = b.Act
	}
	return last
}

// footerHints renders the advertised bindings of the mode, in table order
// with the function keys grouped last in ascending order (A7), as whole
// "keys hint" pairs; a pair that does not fit is left out, never cut.
func footerHints(m Mode, p PanelID, t Tier, width int) Line {
	return footerHintsOn(m, p, t, width, nil, nil)
}

// footerHintsOn is footerHints on a page: a binding marked OnPage is
// advertised only when offers says the page offers its action (nil: none is),
// under the word hint gives for it on that page ("" or nil: its own). On the
// main screen (ModeShell) the enter pair comes first, then the priority
// keys, then the focused panel's own keys (busmon-agy-p2-8: the Plan tab's
// keys live here, not in its strip); a rowNoPair word leaves a pair out
// (a key the selected row does not take).
func footerHintsOn(m Mode, p PanelID, t Tier, width int, offers func(Action) bool, hint func(Action) string) Line {
	l, _ := footerFit(m, p, t, width, offers, hint)
	return l
}

// cardHinted are the Board card's keys with no footer word of their own:
// the footer advertises one only under the word the selected card gives it
// (boardKeyHint), and the inspector's What to do lists those it drew
// (board-plan-chat-r3 §1.2).
var cardHinted = map[Action]bool{ActAskOrWrite: true, ActNowReply: true, ActNowMerge: true, ActAttach: true, ActRetro: true, ActNowPage: true}

// cardRank is the card keys' order in the footer, the old drawer keys
// line's (nowKeysLine): the item's act, then w, r, v. ! is one of them
// when the card gives it a word (an ask on it).
var cardRank = map[Action]int{ActAsk: 1, ActNowMerge: 2, ActRetro: 3, ActAttach: 4, ActAskOrWrite: 5, ActNowReply: 6, ActNowPage: 7}

// footerFit is footerHintsOn's line and the bindings it drew, in order.
func footerFit(m Mode, p PanelID, t Tier, width int, offers func(Action) bool, hint func(Action) string) (Line, []binding) {
	var shown, fkeys []binding
	word := func(a Action) string {
		if hint == nil {
			return ""
		}
		return hint(a)
	}
	for _, b := range bindings(m) {
		if !b.applies(p, t) || b.OnPage && (offers == nil || !offers(b.Act)) {
			continue
		}
		if b.Hint == "" && (!cardHinted[b.Act] || word(b.Act) == "") {
			continue
		}
		if word(b.Act) == rowNoPair {
			continue // the row does not take this key: no pair (busmon-row-actions)
		}
		switch {
		case fkey(b.Keys):
			fkeys = append(fkeys, b)
		case b.Act == ActOpen && m == ModeShell:
			// The main screen: the selected row's own act comes first
			// (busmon-queue-triage §5.2), then T, the way into the walk (§4.1).
			shown = append([]binding{b}, shown...)
		case b.Act == ActTriage && m == ModeShell:
			at := 0
			if len(shown) > 0 && shown[0].Act == ActOpen {
				at = 1
			}
			shown = slices.Insert(shown, at, b)
		case b.Act == ActPlan && m == ModeShell: // after T (home-inbox-drawer §7)
			at := slices.IndexFunc(shown, func(x binding) bool { return x.Act == ActTriage }) + 1
			shown = slices.Insert(shown, at, b)
		default:
			shown = append(shown, b)
		}
	}
	if i := slices.IndexFunc(shown, func(x binding) bool { return x.Act == ActChat }); i >= 0 && m == ModeShell { // the chat after p: its count of new messages is read there (redesign plan §4.3)
		b := shown[i]
		shown = slices.Delete(shown, i, i+1)
		at := slices.IndexFunc(shown, func(x binding) bool { return x.Act == ActPlan }) + 1
		shown = slices.Insert(shown, at, b)
	}
	if m == ModeShell { // the priority keys right after the row's enter, as the Requests mock-ups place them
		if i := slices.IndexFunc(shown, func(x binding) bool { return x.Act == ActPriorityUp }); i > 0 {
			b, at := shown[i], 0
			if shown[0].Act == ActOpen {
				at = 1
			}
			shown = slices.Insert(slices.Delete(shown, i, i+1), at, b)
		}
		// The focused panel's own keys (bound on one or two panels) next, in
		// table order, so a narrow footer drops the general ones first; one
		// whose word names the selection (D's draft, d's sorted items) ahead
		// of the priority keys.
		// The selected Board card's keys first of them, in the drawer's order
		// (cardRank), so What to do reads like the old keys line.
		var head, card, named, prio, own, open, rest []binding
		for _, b := range shown {
			_, isCard := cardRank[b.Act]
			switch {
			case b.Act == ActOpen && p == PanelNow && word(ActOpen) == cardOpens: // every card opens: it says nothing of this one, so its own keys go first
				open = append(open, b)
			case b.Act == ActOpen:
				head = append(head, b)
			case b.Act == ActPriorityUp:
				prio = append(prio, b)
			case isCard && word(b.Act) != "":
				card = append(card, b)
			case len(b.Panels) > 0 && len(b.Panels) <= 2 && hint != nil && hint(b.Act) != "":
				named = append(named, b)
			case len(b.Panels) > 0 && len(b.Panels) <= 2:
				own = append(own, b)
			default:
				rest = append(rest, b)
			}
		}
		sort.SliceStable(card, func(i, j int) bool { return cardRank[card[i].Act] < cardRank[card[j].Act] })
		shown = slices.Concat(head, card, named, prio, own, open, rest)
	}
	sort.SliceStable(fkeys, func(i, j int) bool { return fkeyNumber(fkeys[i].Keys) < fkeyNumber(fkeys[j].Keys) })
	pair := func(b binding) Line {
		word := b.Hint
		if hint != nil {
			if w := hint(b.Act); w != "" {
				word = w
			}
		}
		return Line{{Text: "   "}, {Text: b.Keys, Role: RoleAccent, Bold: true}, {Text: " " + word, Role: RoleMuted}}
	}
	// Where the footer offers F1 help (the main screen), room is kept for it
	// and for F5 health (the header's health pill points to it), so a narrow
	// footer drops ordinary keys first; the other F-keys fill what is left.
	// A mode without F1 (an overlay) keeps its own keys, close among them.
	kept := func(b binding) bool { return false }
	if len(fkeys) > 0 && fkeyNumber(fkeys[0].Keys) == 1 {
		kept = func(b binding) bool { n := fkeyNumber(b.Keys); return n == 1 || n == 5 }
	}
	reserve := 0
	for _, b := range fkeys {
		if kept(b) {
			reserve += pair(b).Width()
		}
	}
	var drawn []binding
	l := Line{{Text: " "}}
	for _, b := range shown {
		if p := pair(b); l.Width()+p.Width()+reserve <= width {
			l, drawn = append(l, p...), append(drawn, b)
		}
	}
	room := width - l.Width() - reserve // what the other F-keys may take
	var group Line
	for _, b := range fkeys {
		p := pair(b)
		if !kept(b) {
			if p.Width() > room {
				continue
			}
			room -= p.Width()
		}
		if l.Width()+group.Width()+p.Width() <= width {
			group, drawn = append(group, p...), append(drawn, b)
		}
	}
	l = append(l, group...)
	if len(l) > 1 && l[1].Text == "   " {
		l = append(Line{{Text: " "}}, l[2:]...) // no gap before the first pair
	}
	return FitLine(l, width), drawn
}

// fkey reports a binding named by a function key alone ("F1".."F12").
func fkey(keys string) bool { return fkeyNumber(keys) > 0 }

// fkeyNumber is n for "Fn", else 0.
func fkeyNumber(keys string) int {
	if n, err := strconv.Atoi(strings.TrimPrefix(keys, "F")); err == nil && strings.HasPrefix(keys, "F") && n > 0 {
		return n
	}
	return 0
}

// altEnter is Alt+Enter (most terminals send it as Esc then Enter, which
// bubbletea reports as Enter with the Alt modifier).
func altEnter(k Key) bool { return k.Code == keyEnter && k.Alt }
