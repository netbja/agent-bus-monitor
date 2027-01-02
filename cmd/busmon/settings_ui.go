package main

import (
	"cmp"
	"errors"
	"fmt"
	"math"
	"os"
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/netbja/agent-bus-monitor/config"
	"github.com/netbja/agent-bus-monitor/quota"
)

// The settings page's interaction (spec docs/superpowers/specs/2026-11-01-busmon-config-page-mockups.md,
// with the person's answers: busmon writes config.toml; Display, Attention
// and Identity first; busmon's display keys apply at once; key C). Its rows
// are read and written in commands, never in View.

// settingsPageGroups are the groups the page shows (the person's answer:
// these first, the services' thresholds staying in the file for now), and
// Backup for its person-only keys alone, read-only (backup spec: shown, never
// written by busmon; settingOnPage). Services shows one key, sentinel.reload
// ("Auto-restart on update", auto-reload): the other thresholds stay in the
// file.
var settingsPageGroups = []config.Group{config.GroupDisplay, config.GroupAttention, config.GroupIdentity, config.GroupNotifications, config.GroupServices, config.GroupQuotas, config.GroupBackup, config.GroupProjects}

// settingsPage is the page's state (settings-panels: the groups on the left,
// the selected group's keys on the right; page.sel is the row in that group).
type settingsPage struct {
	groups  []settingGroup
	group   int               // the selected group
	keys    bool              // the focus is on the keys (else on the groups: settings-focus)
	targets []string          // notify.toml's targets under the Notifications rows
	refs    []notifyTargetRef // the target each of those lines shows (selectable after the set-up lines)
	loaded  bool
	edit    string      // the key being edited ("" = none)
	list    *optionList // the edited key's fixed list, open (nil = none)
	text    string      // the editor's text
	capture bool        // the edited key waits for a key press (settings-key-capture (2))
	choice  int         // a key chosen with ←→ (rowChoices): the option under the cursor
	check   *checkList  // the edited list key's checklist, open (nil = none)
	confirm string      // the key a d waits a y for
	reset   []string    // the keys a D waits a y for (nil = none)
	err     string      // the last refusal, in the rule's own words
	busy    bool        // a write is in flight: keys wait for its rows
	selLine int         // the body line of the selected row, to keep it in view
	// backup is the Backup group's archives and last run (backup-page): its
	// selectable lines follow the group's keys (backupItems).
	backup    *backupFacts
	backupAsk bool   // Back up now waits for its y
	running   string // the backup running, as Back up now's line says it ("" = none)
	want      string // a key to select once the rows are read (/set <key>), then ""
	drawn     string // how busmon draws now and what decided it (renderingNote)

	// quotaCol is the Quotas table's selected column (warn, drain, hold),
	// quotaOpen whether its providers without a usage reader are unfolded
	// (per session, quota-settings §9.2).
	quotaCol  int
	quotaOpen bool

	// deliveryWarning is single-approval's 7-day provider warning (§4.8),
	// from the snapshot: a line under a selected delivery row.
	deliveryWarning string
}

// selectable is how many lines the selected group can select: its keys, then
// for Backup, Back up now and the archives.
func (s *settingsPage) selectable() int {
	n := len(s.rows())
	if s.group >= 0 && s.group < len(s.groups) {
		if t := s.groups[s.group].Quota; t != nil {
			return len(quotaLines(t, s.quotaOpen))
		}
		switch s.groups[s.group].Group {
		case config.GroupBackup:
			n += backupItems(s.backup)
		case config.GroupNotifications:
			n += len(notifyAssistKinds) + len(s.refs)
		}
	}
	return n
}

// settingsMsg is the rows read again, after an open or a write.
type settingsMsg struct {
	groups  []settingGroup
	targets []string // notify.toml's targets, one line each, never a URL
	refs    []notifyTargetRef
	backup  *backupFacts
	keys    []string // the keys written or unset (none = an open)
	note    string   // what a write that succeeded has to say besides
	err     error
}

// rows is the selected group's rows.
func (s *settingsPage) rows() []settingRow {
	if s.group < 0 || s.group >= len(s.groups) {
		return nil
	}
	return s.groups[s.group].Rows
}

// allRows is every group's rows in order, flat (the title's counts).
func (s *settingsPage) allRows() []settingRow {
	var out []settingRow
	for _, g := range s.groups {
		out = append(out, g.Rows...)
	}
	return out
}

func (m *Model) settingsGetenv() func(string) string {
	if m.cfg.getenv != nil {
		return m.cfg.getenv
	}
	return func(string) string { return "" } // a test reads no file
}

// openSettings opens the page and reads its rows.
func (m *Model) openSettings() tea.Cmd {
	m.push(page{kind: ovSettings, set: &settingsPage{}})
	return m.settingsCmd(func() error { return nil })
}

// settingsCmd runs write (a config.Set, Unsets, or nothing) for keys then
// reads the rows again once, in a command.
func (m *Model) settingsCmd(write func() error, keys ...string) tea.Cmd {
	if m.refuseReadOnly() {
		return nil
	}
	if p := m.settingsPageOpen(); p != nil && len(keys) > 0 {
		p.set.busy = true
	}
	getenv, flags, project := m.settingsGetenv(), m.cfg.flags, m.cfg.project
	return func() tea.Msg {
		err := write()
		host, _ := os.Hostname()
		f := readBackupFacts(getenv, host)
		lines, refs := notifyTargets(getenv)
		groups := projectDeliveryRows(settingsGroups(getenv, flags, settingsPageGroups), getenv, project) // single-approval step 3b
		groups = projectBaseRows(groups, getenv, project)                                                 // delivery-base-ui §2
		groups = projectCodeIntelRows(groups, getenv, project)                                            // code-intel-busmon-toggle
		for i, g := range groups {
			if g.Group == config.GroupQuotas { // one table (quota-settings §9.2)
				groups[i].Quota = quotaTableFor(getenv, g.Rows, project, quotaReaders(getenv))
			}
		}
		return settingsMsg{groups: groups, targets: lines, refs: refs, backup: &f, keys: keys, err: err}
	}
}

func (m *Model) settingsPageOpen() *page {
	for i := len(m.rd.pages) - 1; i >= 0; i-- {
		if m.rd.pages[i].kind == ovSettings {
			return &m.rd.pages[i]
		}
	}
	return nil
}

// gotSettings takes the rows read; after a write, busmon's own settings that
// apply at once are applied (the person's answer), and the flash says when
// the others do.
func (m *Model) gotSettings(msg settingsMsg) {
	p := m.settingsPageOpen()
	if p == nil {
		return
	}
	s := p.set
	s.groups, s.targets, s.refs, s.backup, s.loaded, s.busy, p.dirty = msg.groups, msg.targets, msg.refs, msg.backup, true, false, true
	if s.want != "" { // /set <key>: its group, the focus on its row
		for g, grp := range s.groups {
			for r, row := range grp.Rows {
				if row.Key == s.want {
					s.group, s.keys, p.sel = g, true, r
				}
			}
		}
		s.want = ""
	}
	var refused *config.RefusedError
	switch {
	case msg.err != nil && errors.As(msg.err, &refused):
		s.err = refused.Why // the editor stays open
	case msg.err != nil:
		s.err, s.edit, s.confirm, s.reset, s.list, s.check, s.capture = msg.err.Error(), "", "", nil, nil, nil, false
	case len(msg.keys) > 0:
		s.err, s.edit, s.confirm, s.reset, s.list, s.check, s.capture = "", "", "", nil, nil, nil, false
		var said []string
		for _, k := range msg.keys {
			if w := m.applySettings(k); indexOf(said, w) < 0 {
				said = append(said, w)
			}
		}
		m.ui.flash, m.ui.flashErr = strings.Join(said, "; "), false
		if len(msg.keys) > 1 {
			m.ui.flash = fmt.Sprintf("%d keys reset: %s", len(msg.keys), m.ui.flash)
		}
		if msg.note != "" {
			m.ui.flash = msg.note
		}
	}
	m.refresh()
}

// applySettings applies busmon's own settings read again (bell, fade, the
// reminder timings, the theme) and says when key applies.
func (m *Model) applySettings(key string) string {
	if base, ok := codeIntelProjectKey(key); ok { // a project's own value applies as the machine's
		key = base
	}
	ns := loadBusmonSettings(m.settingsGetenv(), m.cfg.flags)
	cur := &m.cfg.settings
	cur.Bell, cur.Fade, cur.PopupAfter, cur.Snooze = ns.Bell, ns.Fade, ns.PopupAfter, ns.Snooze
	cur.Sound = ns.Sound
	switch key {
	case "display.theme":
		if m.cfg.retheme == nil || ns.Theme == cur.Theme {
			return "theme saved: next start of busmon"
		}
		t, err := m.cfg.retheme(ns.Theme)
		if err != nil {
			return "theme saved: next start of busmon"
		}
		th, cur.Theme, m.paint = t, ns.Theme, newPainter(t)
		return "theme applied and saved"
	case "display.icons": // busmon-icons: drawn from the next frame on
		cur.Icons, iconMode = ns.Icons, ns.Icons
		return "icons applied and saved"
	case "board.no_accept_after", "board.no_reply_after": // views-redesign §3: the next frame's alerts use them
		cur.NoAcceptAfter, cur.NoReplyAfter = ns.NoAcceptAfter, ns.NoReplyAfter
		stampWip(m.snap.agents, m.snap.requests, cur.WipLimit, cur.NoReplyAfter)
		m.gen++ // the rows are drawn again from the stamped agents
		return "applied and saved"
	case "board.stall_after": // board-plan-refinements §5.1: the next frame's diagnosis uses it
		cur.StallAfter = ns.StallAfter
		m.gen++
		return "applied and saved"
	case "board.wip_limit": // wip-limit §3.5: the bus reads it at each first accept; busmon's rows at once
		cur.WipLimit = projectWipLimit(m.settingsGetenv(), m.cfg.project)
		stampWip(m.snap.agents, m.snap.requests, cur.WipLimit, cur.NoReplyAfter)
		m.gen++ // the rows are drawn again from the stamped agents
		if cur.WipLimit <= 0 {
			return "no wip limit: applies at each agent's next accept"
		}
		return fmt.Sprintf("wip limit %d: applies at each agent's next accept", cur.WipLimit)
	case "limits.warn_at": // agent-resource-limits step 3e: the mem cells' amber from the next frame
		memWarnAt = config.Machine(m.settingsGetenv()).Float("limits.warn_at")
		m.gen++
		return "applied and saved"
	case "display.idle_view_after": // idle view §2: counted from the next poll on
		cur.IdleView = ns.IdleView
		return "applied and saved"
	case "display.follow_resume_after": // follow-resume: counted at the next poll
		cur.FollowResume = ns.FollowResume
		return "applied and saved"
	case "compose.at_path": // compose-at-file §5: the next @ pick uses it
		cur.AtPath = ns.AtPath
		return "applied and saved"
	case "input.enter_sends": // board-plan-k K4: the next Enter in the compose window
		cur.EnterSends = ns.EnterSends
		setEnterSends(cur.EnterSends)
		return "applied and saved"
	case "compose.context_key": // status-summary §4.1: the next key in the compose window
		cur.ContextKey = ns.ContextKey
		setContextKey(cur.ContextKey)
		return "applied and saved"
	case "busmon.propose_team_start": // team-start-proposal: the next poll
		cur.ProposeTeamStart = ns.ProposeTeamStart
		return "applied and saved"
	case "display.confirm_quit": // busmon-quit-confirm: the next q
		cur.ConfirmQuit = ns.ConfirmQuit
		return "applied and saved"
	case "display.animations": // board-plan-refinements §8: off, every card at its end state at once
		cur.Animations = ns.Animations
		if !cur.Animations {
			m.motion.settle()
		}
		return "applied and saved"
	case "chat.width", "chat.timestamps", "chat.backgrounds": // chat-ui-v2-plan §10: the chat's next frame
		cur.ChatWidth, cur.ChatTimestamps, cur.ChatBackgrounds = ns.ChatWidth, ns.ChatTimestamps, ns.ChatBackgrounds
		return "applied and saved"
	case "chat.history_days": // chat-ui-v2-plan §10: the next thread opened
		cur.ChatHistoryDays = ns.ChatHistoryDays
		return "applied and saved"
	case "display.follow": // palette spec §8.3: Activity follows (or not) from now
		cur.NoFollow = ns.NoFollow
		m.lists.activity.SetFollow(!cur.NoFollow)
		m.syncPause()
		return "applied and saved"
	case "display.date_format": // quota settings §2.3: the next frame dates every reset with it
		cur.DateFormat, dateFormat = ns.DateFormat, ns.DateFormat
		return "applied and saved"
	case "display.graphs", "display.rendering": // tui-rendering §3: the next frame draws in it
		cur.Rendering, cur.RenderingBy, renderMode = ns.Rendering, ns.RenderingBy, ns.Rendering
		return strings.TrimPrefix(key, "display.") + " applied and saved"
	case "projects.delete_files", "projects.delete_backups": // the next delete panel reads them
		cur.DeleteFiles, cur.DeleteBackups = ns.DeleteFiles, ns.DeleteBackups
		return "applied and saved"
	case "waiting.bell", "waiting.fade", "waiting.popup_after", "waiting.snooze":
		return "applied and saved"
	}
	if strings.HasPrefix(key, "sound.") { // busmon-sounds: the next sound plays with it
		return "applied and saved"
	}
	switch key {
	case "services.start_at_login": // self-repair step 9: the service manager applies it, not busmon
		return "saved: applies at the next agentbus up, or now with agentbus service login"
	}
	if k, ok := config.Lookup(key); ok && k.Applies() != config.AppliesBusmon && k.Applies() != config.AppliesUnknown {
		return "saved: applies " + k.Applies().String() // settings-read-when: a key busmon does not read, or not only
	}
	return "saved: next start of busmon"
}

// settingsKey is a key on the settings page (ModeSettings): a pending y
// first, then the editor, which takes every key while open (so ←→ change a
// choice and a typed q is text), then the page's table.
func (m *Model) settingsKey(act Action, k Key) tea.Cmd {
	p := m.rd.top()
	s := p.set
	if act == ActPalette { // not while a value is edited or a y is awaited (palette §2)
		if s.edit == "" && s.confirm == "" && s.reset == nil && !s.backupAsk {
			m.openPalette()
		}
		return nil
	}
	if !s.loaded || s.busy || len(s.groups) == 0 { // a key waits for the rows a write reads again
		if k.Code == keyEscape {
			m.pop()
		}
		return nil
	}
	s.group = clamp(s.group, 0, len(s.groups)-1)
	rows := s.rows()
	p.sel = clamp(p.sel, 0, max(0, s.selectable()-1))
	p.dirty = true
	defer m.keepSettingInView(p)
	path := config.Path(m.settingsGetenv())
	if s.confirm != "" || s.reset != nil { // a d or D waits its y; anything else keeps the file as it is
		key, keys := s.confirm, s.reset
		s.confirm, s.reset = "", nil
		if k.Code != keyRune || k.Rune != 'y' {
			return nil
		}
		if base, ok := codeIntelProjectKey(key); ok { // a project's own line (code-intel-busmon-toggle)
			return m.codeIntelUnset(path, base, key)
		}
		if key != "" {
			if isCodeIntelKey(key) {
				if why := m.codeIntelRefusal(); why != "" {
					m.ui.flash, m.ui.flashErr = why, true
					return nil
				}
			}
			return m.settingsCmd(func() error { return config.UnsetAsPerson(path, key) }, key)
		}
		if why := m.groupResetRefusal(keys); why != "" { // checked again at y (foureyes r1 F1)
			m.ui.flash, m.ui.flashErr = why, true
			return nil
		}
		project := m.cfg.project
		return m.settingsCmd(func() error {
			for _, key := range keys {
				if err := unsetSettingAsPerson(path, project, key); err != nil {
					return err
				}
			}
			return nil
		}, keys...)
	}
	if s.backupAsk { // Back up now waits its y; anything else runs nothing
		s.backupAsk = false
		if k.Code != keyRune || k.Rune != 'y' {
			m.ui.flash, m.ui.flashErr = "nothing done", false
			return nil
		}
		return m.startBackup(s.backup)
	}
	if act == ActHistory && s.edit == "" { // H is busmon's History on this page too (quota-settings §9.2)
		return m.openHistory()
	}
	if s.keys && s.groups[s.group].Quota != nil { // the Quotas table's own keys
		if cmd, done := m.quotaKey(act, k, p); done {
			return cmd
		}
	}
	if s.edit != "" && len(rows) > 0 && p.sel < len(rows) {
		return m.settingsEditKey(k, rows[p.sel])
	}
	side := m.readerWidth() >= settingsSideMin
	step := func(d int) {
		n := len(s.groups)
		if side {
			s.group = clamp(s.group+d, 0, n-1)
		} else {
			s.group = (s.group + d + n) % n
		}
		p.sel, p.top, s.err = 0, 0, ""
	}
	switch act {
	case ActClose:
		m.pop()
		return nil
	case ActFocusToggle:
		s.keys, s.err = !s.keys, ""
		return nil
	case ActUp, ActDown:
		d := 1
		if act == ActUp {
			d = -1
		}
		switch {
		case !s.keys && side:
			step(d)
		case !s.keys && act == ActDown: // the tab bar: ↓ into its keys
			s.keys = true
		case !s.keys:
		case act == ActUp && p.sel == 0 && !side: // ↑ on the first key: back to the tabs
			s.keys = false
		default:
			p.sel, s.err = clamp(p.sel+d, 0, max(0, s.selectable()-1)), ""
		}
		return nil
	case ActPageUp, ActPageDown, ActFirst, ActLast: // §8.2: a page of keys, or of groups with the focus there
		page := max(1, m.readerRows())
		to := func(cur, n int) int {
			switch act {
			case ActPageUp:
				return clamp(cur-page, 0, max(0, n-1))
			case ActPageDown:
				return clamp(cur+page, 0, max(0, n-1))
			case ActFirst:
				return 0
			}
			return max(0, n-1)
		}
		switch {
		case !s.keys && side:
			step(to(s.group, len(s.groups)) - s.group)
		case !s.keys: // the tab bar: nothing to page
		default:
			p.sel, s.err = to(p.sel, s.selectable()), ""
		}
		return nil
	case ActGroupNext, ActGroupPrev:
		switch {
		case s.keys && act == ActGroupPrev:
			s.keys, s.err = false, ""
		case s.keys:
		case side && act == ActGroupNext:
			s.keys = true
		case side:
		case act == ActGroupNext:
			step(1)
		default:
			step(-1)
		}
		return nil
	case ActResetGroup:
		keys, kept := settingsResettable(s.groups[s.group])
		if len(keys) == 0 {
			m.ui.flash, m.ui.flashErr = settingsNothingToReset(s.groups[s.group], kept), true
			return nil
		}
		if why := m.groupResetRefusal(keys); why != "" { // a code_intel line: the person's act (foureyes r1 F1)
			m.ui.flash, m.ui.flashErr = why, true
			return nil
		}
		s.reset = keys
		return nil
	}
	if !s.keys { // enter on a group goes to its keys; d waits for a key
		if act == ActOpen {
			s.keys = true
		}
		return nil
	}
	if p.sel >= len(rows) && act == ActOpen && s.groups[s.group].Group == config.GroupNotifications {
		i := p.sel - len(rows)
		if i < len(notifyAssistKinds) { // the guided setup (notify-guided-setup §5.1)
			return m.notifySetupOpen(notifyAssistKinds[i].kind, "")
		}
		if j := i - len(notifyAssistKinds); j < len(s.refs) { // a target's own page
			return m.notifySetupOpen(s.refs[j].kind, s.refs[j].name)
		}
		return nil
	}
	if p.sel >= len(rows) { // the Backup group's lines after its keys
		if act != ActOpen || s.backup == nil {
			return nil
		}
		if i := p.sel - len(rows); i == 0 {
			return m.backupNowKey(s)
		} else if i-1 < len(s.backup.Archives) {
			return m.push(backupArchivePage(s.backup.Archives[i-1]))
		}
		return nil
	}
	if len(rows) == 0 {
		return nil
	}
	row := rows[p.sel]
	if row.Key == projectBaseKey { // the project's delivery base: the template's, through its dialog
		return m.projectBaseKeyPress(act, s, row)
	}
	if base, ok := codeIntelProjectKey(row.Key); ok { // a project's own code_intel value
		return m.codeIntelProjectKeyPress(act, s, row, base)
	}
	if isCodeIntelKey(row.Key) && (act == ActOpen || act == ActReset) { // the person's act, never an agent's
		if why := m.codeIntelRefusal(); why != "" {
			m.ui.flash, m.ui.flashErr = why, true
			return nil
		}
	}
	if act == ActPlaySound {
		if event, ok := strings.CutPrefix(row.Key, "sound.file."); ok {
			s.err = m.previewSound(event, m.cfg.settings.Sound.Files[event])
		}
		return nil
	}
	switch {
	case act == ActReset && row.Editable && row.InFile:
		s.confirm = row.Key
	case act == ActOpen && row.Editable:
		key, _ := config.Lookup(row.Key)
		switch {
		case key.Kind == config.Bool: // one key, one meaning: written at once
			v := row.Value != "on"
			return m.settingsCmd(func() error { return config.SetAsPerson(path, row.Key, v) }, row.Key)
		case strings.HasPrefix(row.Key, "sound.file."): // a list that plays as it moves (sound-settings-fix)
			event := strings.TrimPrefix(row.Key, "sound.file.")
			cur := m.cfg.settings.Sound.Files[event]
			s.edit, s.list, s.err = row.Key, newOptionList(soundOptions(event, cur), choiceValue(row)), ""
			s.list.hint = "each sound plays as the cursor reaches it"
		case key.List && (key.Choices() != nil || row.Key == "notify.targets"): // a checklist (config-closed-sets §3.4)
			s.edit, s.check, s.err = row.Key, m.settingsCheckList(s, key, row), ""
		case len(rowChoices(row)) == 2 && !key.Guarded: // two values, no stake: flipped and written like a Bool
			c := rowChoices(row)
			v := c[0]
			if choiceValue(row) == c[0] {
				v = c[1]
			}
			return m.settingsCmd(func() error { return config.SetAsPerson(path, row.Key, v) }, row.Key)
		case rowChoices(row) != nil: // a guarded key, or 3 to 6 values: Enter writes the one shown
			s.edit, s.choice = row.Key, max(0, indexOf(rowChoices(row), choiceValue(row)))
		case key.Choices() != nil && !key.List: // a long fixed list: chosen from it, never typed (language-picker)
			s.edit, s.list = row.Key, newOptionList(key.Choices(), row.Value)
		case captureKeys[row.Key]: // a key name: the next key press, the text entry on e
			s.edit, s.capture, s.err = row.Key, true, ""
		default:
			s.edit, s.text = row.Key, editText(key, row.Value)
		}
	case act == ActOpen && row.PersonOnly:
		m.ui.flash, m.ui.flashErr = row.Label+" is your own setting: edit config.toml yourself", true
	case act == ActOpen:
		m.ui.flash, m.ui.flashErr = row.Label+" is set by "+row.Source+": unset it there for the file to apply", true
	}
	return nil
}

// settingsResettable is what D removes from config.toml in g: every key the
// file holds a line for (a refused line, one a flag or the env shadows), in
// order; kept
// names the person's own keys the file holds, which stay (backup spec).
func settingsResettable(g settingGroup) (keys, kept []string) {
	for _, r := range g.Rows {
		switch {
		case !r.FileHeld:
		case r.PersonOnly:
			kept = append(kept, r.Key)
		default: // shadowed by a flag or the env, its line is still the file's
			keys = append(keys, r.Key)
		}
	}
	return keys, kept
}

// settingsNothingToReset is the flash of a D with nothing to remove.
func settingsNothingToReset(g settingGroup, kept []string) string {
	if len(kept) > 0 {
		return string(g.Group) + ": nothing to reset; your own " + settingShortKeys(kept) + " stay: edit config.toml yourself"
	}
	return string(g.Group) + ": nothing set in config.toml"
}

// settingShortKeys is keys without their table, comma-separated.
func settingShortKeys(keys []string) string {
	out := make([]string, len(keys))
	for i, k := range keys {
		_, out[i], _ = strings.Cut(k, ".")
	}
	return strings.Join(out, ", ")
}

// keepSettingInView rebuilds the page and scrolls it so the selected row
// shows.
func (m *Model) keepSettingInView(p *page) {
	m.refresh()
	if p.set == nil {
		return
	}
	// The focus line is row 0: on screen whenever the groups (or tabs) have
	// the focus or the first key is selected (settings-focus-line).
	if !p.set.keys || p.sel == 0 {
		p.top = 0
		return
	}
	if rows := m.readerRows(); rows > 0 && (p.set.selLine < p.top || p.set.selLine >= p.top+rows) {
		p.top = max(0, p.set.selLine-3)
		m.clampPage(p)
	}
	// An open list under the row shows whole: its entries and its two lines
	// (sound-settings-fix: the sound list opened below the window).
	if l := p.set.check; l != nil && p.set.edit != "" { // a checklist shows whole too
		end := p.set.selLine + len(l.items) + 1
		if rows := m.readerRows(); rows > 0 && end >= p.top+rows {
			p.top = min(p.set.selLine, end-rows+1)
			m.clampPage(p)
		}
	}
	if l := p.set.list; l != nil && p.set.edit != "" {
		end := p.set.selLine + min(len(l.visible()), optionListRows) + 2
		if l.hint != "" {
			end++
		}
		if rows := m.readerRows(); rows > 0 && end >= p.top+rows {
			p.top = min(p.set.selLine, end-rows+1)
			m.clampPage(p)
		}
	}
}

// settingsEditKey is a key while a row is being changed: the theme's choice
// (←→), or the line editor; Enter writes through the key's own rule, Esc
// leaves the file untouched.
func (m *Model) settingsEditKey(k Key, row settingRow) tea.Cmd {
	s := m.rd.top().set
	path := config.Path(m.settingsGetenv())
	if k.Code == keyEscape {
		s.edit, s.err, s.list, s.check, s.capture = "", "", nil, nil, false
		return nil
	}
	if s.edit == projectBaseKey {
		return m.projectBaseEditKey(k, s)
	}
	if base, ok := codeIntelProjectKey(s.edit); ok {
		return m.codeIntelProjectEditKey(k, s, base)
	}
	if s.list != nil && s.edit == row.Key { // a key with a fixed list (language-picker)
		return m.optionListKey(s, k, row.Key, path)
	}
	if s.check != nil && s.edit == row.Key {
		return m.checkListKey(s, k, row.Key, path)
	}
	if choices := rowChoices(row); s.edit == row.Key && choices != nil {
		switch k.Code {
		case keyLeft:
			s.choice = (s.choice + len(choices) - 1) % len(choices)
		case keyRight:
			s.choice = (s.choice + 1) % len(choices)
		case keyRune: // Space moves too, nothing written (config-closed-sets §3.6)
			if k.Rune == ' ' {
				s.choice = (s.choice + 1) % len(choices)
			}
		case keyEnter:
			v, getenv := choices[s.choice], m.settingsGetenv()
			note := ""
			write := m.settingsCmd(func() (err error) {
				if row.Key == "broker.redis" && v == "off" {
					if note, err = redisLeft(getenv); err != nil {
						return err
					}
				}
				return config.SetAsPerson(path, row.Key, v)
			}, row.Key)
			if write == nil {
				return nil
			}
			return func() tea.Msg {
				msg := write()
				if sm, ok := msg.(settingsMsg); ok {
					sm.note = note
					return sm
				}
				return msg
			}
		}
		return nil
	}
	switch {
	case k.Code == keyBackspace:
		if r := []rune(s.text); len(r) > 0 {
			s.text = string(r[:len(r)-1])
		}
	case k.Code == keyRune:
		key, _ := config.Lookup(s.edit)
		next, stepped := settingFieldRune(key, s.text, k.Rune)
		s.err = ""
		if next == s.text && !stepped {
			s.err = settingRuneRefusal(key, s.text, k.Rune)
		}
		s.text = next
	case k.Code == keyEnter:
		key, _ := config.Lookup(s.edit)
		v, why := parseSetting(key, s.text)
		if why == "" {
			why = settingRefusal(m.settingsGetenv(), s.edit, v)
		}
		if p, ok := v.(string); why == "" && ok && strings.HasPrefix(s.edit, "sound.file.") {
			why = m.ownSoundRefusal(p) // the path of a file of your own (sound-settings-fix)
		}
		if why != "" {
			s.err = why
			return nil
		}
		name := s.edit
		if isCodeIntelKey(name) { // the person's act, checked again at the write
			if why := m.codeIntelRefusal(); why != "" {
				s.edit, s.err = "", ""
				m.ui.flash, m.ui.flashErr = why, true
				return nil
			}
		}
		if name == "backup.dir" {
			return m.backupDirEnter(s, path, v)
		}
		return m.settingsCmd(func() error { return config.SetAsPerson(path, name, v) }, name)
	}
	return nil
}

// editText is a value as the editor starts with it: the file's own form.
func editText(k *config.Key, shown string) string {
	switch {
	case k.Name == "display.limit" && shown == "all":
		return "0"
	case shown == "off" && k.Kind == config.Duration:
		return "0"
	case shown == "none":
		return ""
	}
	return shown
}

// parseSetting reads the editor's text as k's kind; the key's own rule then
// judges it in config.Set. display.limit's every value at or below 0 reads
// all, and the page writes 0 for it (spec).
func parseSetting(k *config.Key, text string) (any, string) {
	text = strings.TrimSpace(text)
	if k.List { // typed comma-separated, written as a TOML list
		items := []string{}
		for _, s := range strings.Split(text, ",") {
			if s = strings.TrimSpace(s); s != "" {
				items = append(items, s)
			}
		}
		return items, ""
	}
	switch k.Kind {
	case config.Int:
		if k.Name == "display.limit" && text == "all" {
			return 0, ""
		}
		n, err := strconv.Atoi(text)
		if err != nil {
			return nil, "want a whole number"
		}
		if k.Name == "display.limit" && n < 0 {
			n = 0
		}
		return n, ""
	case config.Float:
		f, err := strconv.ParseFloat(text, 64)
		if err != nil {
			return nil, "want a number"
		}
		return f, ""
	case config.Duration:
		if text == "off" || text == "0" {
			return time.Duration(0), ""
		}
		d, err := time.ParseDuration(text)
		if err != nil {
			return nil, "want a duration, such as \"30m\""
		}
		return d, ""
	}
	return text, ""
}

func indexOf(xs []string, x string) int {
	for i, v := range xs {
		if v == x {
			return i
		}
	}
	return -1
}

// settingsTitle is the page's counter summary, over every group.
func settingsTitle(s *settingsPage) string {
	var here, elsewhere, refused, def int
	for _, r := range s.allRows() {
		switch r.From {
		case fromFile:
			here++
		case fromElsewhere:
			elsewhere++
		case fromRefused:
			refused++
		default:
			def++
		}
	}
	sum := listSummary(listCount{here, "set here"}, listCount{elsewhere, "elsewhere"}, listCount{refused, "refused"}, listCount{def, "default"})
	if sum == "" {
		return "Settings"
	}
	return "Settings " + GlyphNone + " " + sum
}

// settingsSideW is the groups' sidebar; at a page narrower than
// settingsSideMin (a terminal under 96 cells) the groups are a tab bar above
// the keys instead.
const (
	settingsSideW   = 18
	settingsSideMin = 92
	settingsLabelW  = 30
	settingsValueW  = 28 // a longer value is cut, with its ellipsis
)

// settingsGroupNotes are a group's line beside its name.
var settingsGroupNotes = map[config.Group]string{
	config.GroupDisplay:       "how busmon looks; theme, icons and fade apply at once",
	config.GroupAttention:     "how busmon calls you; bell and reminder timings apply at once",
	config.GroupIdentity:      "your name as a person on the bus",
	config.GroupNotifications: "what reaches your phone or desktop; targets in notify.toml",
	config.GroupBackup:        "this host's archives; your own after_* keys: edit config.toml yourself",
	config.GroupProjects:      "what a project's delete (M, d) also removes from disk; roles.toml never",
}

// settingsBody lays the page out in width cells: the groups on the left (or
// a tab bar above, on a narrow page), the selected group's keys on the right,
// each value drawn as a control, then the selected key's detail zone.
func settingsBody(s *settingsPage, sel, width int) []Line {
	var b body
	if !s.loaded {
		b.seg(RoleMuted, "  reading the settings").text("\n")
		return b.Lines()
	}
	if len(s.groups) == 0 {
		return nil
	}
	s.group = clamp(s.group, 0, len(s.groups)-1)
	side := width >= settingsSideMin
	panelW := width
	if side {
		panelW = width - settingsSideW - 1
	}
	right, selLine := settingsPanel(s, sel, panelW)
	// One row of top margin (about-trim): the groups and keys start below the
	// frame's title, not against it; the sidebar's rule runs through it. It
	// carries the focus line (settings-focus-line).
	var lines []Line
	selLine++
	if side {
		// settings-focus-bar: the bar on the focused panel's top edge, the
		// sidebar's part of this row or the keys' column.
		margin := Line{S(RoleText, strings.Repeat(" ", settingsSideW))}
		if !s.keys {
			margin = Line{S(RoleText, " "), focusBar(settingsSideW - 2), S(RoleText, " ")}
		}
		margin = append(margin, S(RoleLine, glyphVertical))
		lines = append(lines, FitLine(append(margin, settingsFocusLine(s.keys, true, s.keys, panelW)...), width))
		for i := 0; i < max(len(right), len(s.groups)); i++ {
			l := Line{}
			if i < len(s.groups) {
				l = append(l, settingsSideRow(s.groups[i].Group, i == s.group, !s.keys)...)
			}
			l = FitLine(l, settingsSideW)
			l = append(l, S(RoleText, strings.Repeat(" ", settingsSideW-l.Width())), S(RoleLine, glyphVertical))
			if i < len(right) {
				l = append(l, right[i]...)
			}
			lines = append(lines, FitLine(l, width))
		}
	} else {
		// settings-focus-bar: above the tabs (row 0, behind the text) or
		// above the keys (row 2, the full width).
		below := Line{}
		if s.keys {
			below = Line{focusBar(width)}
		}
		lines = append(lines, settingsFocusLine(s.keys, false, !s.keys, width), FitLine(settingsTabs(s.groups, s.group, width, !s.keys), width), below)
		selLine += 2
		for _, l := range right {
			lines = append(lines, FitLine(l, width))
		}
	}
	s.selLine = selLine
	return lines
}

// settingsFocusLine says in words where the focus is and which key moves it
// (settings-focus-line), in width cells, one cell in: muted, the focused
// panel's word plain and bold, so it reads the same without colour. On a
// narrow column the hint goes first, then "focus:"; the word stays. With
// bar, the text fits in what leaves the bar 2 cells, and the bar fills the
// rest of the width (settings-focus-bar); at a tight width the word and a
// 2-cell bar go without margin or separator, and the word alone wins last.
func settingsFocusLine(keys, side, bar bool, width int) Line {
	word, hint := "groups", GlyphArrowR+" or tab: the keys"
	switch {
	case keys && side:
		word, hint = "keys", GlyphArrowL+" or tab: the groups"
	case keys:
		word, hint = "keys", GlyphArrowL+" or tab: the tabs"
	case !side:
		word, hint = "tabs", GlyphDownArrow+" or tab: the keys"
	}
	focused := Seg{Text: word, Role: RoleText, Bold: true}
	if !bar {
		return fitFocusText(focused, hint, width)
	}
	if text, ok := tryFocusText(focused, hint, width-3); ok { // " " and a bar of at least 2
		return FitLine(append(text, S(RoleText, " "), focusBar(width-text.Width()-1)), width)
	}
	// Tight: the word against the bar, no margin nor separator (reviewer-codex);
	// narrower still, the word alone: it stays, the bar gives way.
	if Width(word)+2 <= width {
		return Line{focused, focusBar(width - Width(word))}
	}
	return FitLine(Line{focused}, width)
}

// tryFocusText is the longest form of the focus text that fits room cells:
// the hint goes first, then "focus:".
func tryFocusText(focused Seg, hint string, room int) (Line, bool) {
	for _, l := range []Line{
		{S(RoleMuted, " focus: "), focused, S(RoleMuted, " "+GlyphNone+" "+hint)},
		{S(RoleMuted, " focus: "), focused},
		{S(RoleMuted, " "), focused},
	} {
		if l.Width() <= room {
			return l, true
		}
	}
	return nil, false
}

// fitFocusText is the focus text alone in width cells; the word is the last
// thing kept.
func fitFocusText(focused Seg, hint string, width int) Line {
	if l, ok := tryFocusText(focused, hint, width); ok {
		return l
	}
	return FitLine(Line{focused}, width)
}

// focusBar is the settings page's focus bar, n cells: heavy, accent, bold,
// so it shows without colour by its stroke and its place.
func focusBar(n int) Seg {
	return Seg{Text: strings.Repeat(GlyphFocusBar, max(n, 0)), Role: RoleAccent, Bold: true}
}

// settingsSideRow is a group in the sidebar: the selected one marked, in the
// accent and bold while the groups have the focus, plain text when the keys
// have it (still seen, no longer lit); the others muted.
func settingsSideRow(g config.Group, selected, focused bool) Line {
	switch {
	case selected && focused:
		return Line{S(RoleAccent, " "+GlyphPrompt+" "), {Text: string(g), Role: RoleAccent, Bold: true}}
	case selected:
		return Line{S(RoleMuted, " "+GlyphPrompt+" "), S(RoleText, string(g))}
	}
	return Line{S(RoleMuted, "   "+string(g))}
}

// settingsTabs is the groups as the lower panel's tab bar draws its tabs
// (tabBar's blocks): the selected one a pill, dimmed with the frame's fade
// while the keys have the focus, as an unfocused panel's tab is; the others
// grey; on a page too narrow for them all, those farthest from the selected
// one give way to an ellipsis on their side.
func settingsTabs(groups []settingGroup, active, width int, focused bool) Line {
	block := func(i int) Seg {
		if i == active {
			fade := 0
			if !focused {
				fade = frameFade
			}
			return Seg{Text: " " + string(groups[i].Group) + " ", Role: RoleAccent, Bold: true, Pill: true, Fade: fade, Tab: true}
		}
		return Seg{Text: " " + string(groups[i].Group) + " ", Role: RoleMuted, Off: true, Tab: true}
	}
	w := func(i int) int { return Width(block(i).Text) + 1 }
	lo, hi, used := active, active, w(active)
	for grew := true; grew; {
		grew = false
		mark := func(lo, hi int) int { // the ellipses the window still needs
			n := 0
			if lo > 0 {
				n += 2
			}
			if hi < len(groups)-1 {
				n += 2
			}
			return n
		}
		if hi+1 < len(groups) && used+w(hi+1)+mark(lo, hi+1) <= width {
			hi, used, grew = hi+1, used+w(hi+1), true
		}
		if lo > 0 && used+w(lo-1)+mark(lo-1, hi) <= width {
			lo, used, grew = lo-1, used+w(lo-1), true
		}
	}
	var l Line
	if lo > 0 {
		l = append(l, S(RoleMuted, GlyphEllipsis+" "))
	}
	for i := lo; i <= hi; i++ {
		l = append(l, block(i), Seg{Text: " ", Role: RoleText, Tab: true})
	}
	if hi < len(groups)-1 {
		l = append(l, S(RoleMuted, GlyphEllipsis+" "))
	}
	return l
}

// settingsPanel is the selected group's side of the page in width cells: its
// name and note, its keys as controls, then the detail zone of the selected
// one; selLine is that row's line.
func settingsPanel(s *settingsPage, sel, width int) ([]Line, int) {
	g := s.groups[s.group]
	if g.Quota != nil {
		return quotaPanelLines(s, g.Quota, sel, width)
	}
	var b body
	b.text(" ").segs(Seg{Text: string(g.Group), Role: RoleText, Bold: true}).
		seg(RoleMuted, "  "+settingsGroupNotes[g.Group]).text("\n\n")
	n, selLine := 2, 2
	labelW := settingsLabelCol(g)
	for i, r := range g.Rows {
		if i == sel {
			selLine = n
		}
		b.segs(settingsKeyRow(s, r, i == sel, labelW, width)...).text("\n")
		n++
		if s.edit == r.Key && s.list != nil {
			for _, l := range s.list.lines(width) {
				b.segs(l...).text("\n")
				n++
			}
		}
		if s.edit == r.Key && s.check != nil {
			for _, l := range s.check.lines(width) {
				b.segs(l...).text("\n")
				n++
			}
		}
		if r.Key == "display.icons" {
			b.segs(iconSample(width)...).text("\n")
			n++
		}
	}
	if g.Group == config.GroupNotifications {
		lines, at := notifyAssistLines(s, len(g.Rows), sel, width)
		if at >= 0 {
			selLine = n + at
		}
		for _, l := range lines {
			b.segs(l...).text("\n")
			n++
		}
		// One line per target, below the set-up lines, each opening its page
		// (notify-guided-setup §5.1): never a topic or a URL.
		first := len(g.Rows) + len(notifyAssistKinds)
		for i, l := range s.targets {
			if i < len(s.refs) {
				if first+i == sel {
					selLine = n
				}
				b.segs(FitLine(append(settingsItemMark(s, first+i, sel), S(RoleText, Preview(l))), width)...).text("\n")
			} else {
				b.seg(RoleMuted, "    "+Preview(l)).text("\n")
			}
			n++
		}
		if sel >= len(g.Rows) {
			b.text("\n").text(" ").seg(RoleLine, strings.Repeat(glyphHorizontal, max(0, width-2))).text("\n")
			b.join(wrapSpans([]mdSpan{{text: "enter: a set-up line asks what is needed and writes notify.toml for you; a target opens its page (test, rename, remove)", role: RoleMuted}}, width-1, " ", " ")).text("\n")
			return b.Lines(), selLine
		}
	}
	if g.Group == config.GroupBackup && s.backup != nil {
		lines, at := backupItemLines(s, s.backup, len(g.Rows), sel, width, s.running)
		if at >= 0 {
			selLine = n + at
		}
		for _, l := range lines {
			b.segs(l...).text("\n")
		}
		if sel >= len(g.Rows) {
			b.text("\n").text(" ").seg(RoleLine, strings.Repeat(glyphHorizontal, max(0, width-2))).text("\n")
			note := func(text string, role Role) {
				b.join(wrapSpans([]mdSpan{{text: Preview(text), role: role}}, width-1, " ", " ")).text("\n")
			}
			switch i := sel - len(g.Rows); {
			case s.backupAsk:
				note("Back up every project of this host now? agentbus "+strings.Join(backupNowArgs(*s.backup), " ")+" runs beside busmon, its output in "+s.backup.Log+" (y)", RoleAttention)
			case i == 0:
				note("enter: run agentbus backup now, as by hand; the schedule is backup.schedule in config.toml, the folder Destination folder above", RoleMuted)
			default:
				note("enter: this archive's coverage and the restore commands to copy; busmon restores nothing", RoleMuted)
			}
			return b.Lines(), selLine
		}
	}
	if len(g.Rows) > 0 {
		r := g.Rows[clamp(sel, 0, len(g.Rows)-1)]
		b.text("\n").text(" ").seg(RoleLine, strings.Repeat(glyphHorizontal, max(0, width-2))).text("\n")
		note := func(text string, role Role) {
			b.join(wrapSpans([]mdSpan{{text: Preview(text), role: role}}, width-1, " ", " ")).text("\n")
		}
		b.join(wrapSpans(settingsDetail(r), width-1, " ", " ")).text("\n")
		if h := settingHelp(r); h != "" {
			note(h, RoleMuted)
		}
		if s.deliveryWarning != "" && strings.HasPrefix(r.Key, "delivery.") {
			note(s.deliveryWarning, RoleAttention)
		}
		if (r.Key == "display.rendering" || r.Key == "display.graphs") && s.drawn != "" {
			note(s.drawn, RoleText)
		}
		switch {
		case s.err != "":
			note(s.err, RoleAttention)
		case s.confirm == r.Key:
			note("unset "+r.Label+" here? "+r.AfterUnset+" will apply (y)", RoleAttention)
		}
		if s.reset != nil {
			note(settingsResetQuestion(g, s.reset), RoleAttention)
		}
	}
	return b.Lines(), selLine
}

// settingsResetQuestion is D's confirmation: the keys config.toml loses, the
// ones a flag or the env still sets after it (master), and the person's own
// keys that stay.
func settingsResetQuestion(g settingGroup, keys []string) string {
	q := fmt.Sprintf("Reset %s? %d key", g.Group, len(keys))
	if len(keys) > 1 {
		q += "s"
	}
	q += " set in config.toml (" + settingShortKeys(keys) + ") will be removed"
	for _, r := range g.Rows { // a flag or the env still wins once its line is gone
		if r.FileHeld && !r.PersonOnly && (strings.HasPrefix(r.Source, "flag ") || strings.HasPrefix(r.Source, "env ")) {
			q += "; " + settingShortKeys([]string{r.Key}) + " still follows " + r.Source
		}
	}
	if _, kept := settingsResettable(g); len(kept) > 0 {
		q += "; your own " + settingShortKeys(kept) + " stay"
	}
	return q + " (y)"
}

// settingsLabelCol is the group's label column: its longest label, at most
// settingsLabelW, so the values start in one column after it
// (busmon-detail-labels' rule, settings-focus).
func settingsLabelCol(g settingGroup) int {
	w := 0
	for _, r := range g.Rows {
		w = max(w, Width(Preview(r.Label)))
	}
	return min(w, settingsLabelW)
}

// settingsGutter is the cells between the label column and the values.
const settingsGutter = 3

// settingsKeyRow is one key: the selection mark (the accent while the keys
// have the focus, muted when the groups have it), • when config.toml sets it
// to other than its default, its label in the group's label column, then its
// value as a control after the gutter.
func settingsKeyRow(s *settingsPage, r settingRow, selected bool, labelW, width int) Line {
	l := Line{S(RoleText, " ")}
	switch {
	case selected && s.keys:
		l = append(l, planMark(true)...)
	case selected:
		l = append(l, S(RoleMuted, GlyphSelect), S(RoleText, " "))
	default:
		l = append(l, planMark(false)...)
	}
	if r.Set {
		l = append(l, S(RoleAccent, GlyphSet+" "))
	} else {
		l = append(l, S(RoleText, "  "))
	}
	l = append(l, S(RoleText, Fit(Preview(r.Label), labelW)), S(RoleText, strings.Repeat(" ", settingsGutter)))
	return FitLine(append(l, settingControl(s, r)...), width)
}

// durationUnitsHint is what a duration field takes, with examples, shown
// while it is being edited (settings-duration-hint, the person): d only where
// the key's rule takes days; "" for a key that is no duration.
func durationUnitsHint(key string) string {
	k, ok := config.Lookup(key)
	if !ok || k.Kind != config.Duration {
		return ""
	}
	if k.Valid("1d") {
		return "s, m, h or d: 45s, 10m, 2h, 7d"
	}
	return "s, m or h: 45s, 10m, 2h"
}

// settingControl is a row's value as a control: on/off a dot (on in the ok
// colour), a choice ‹ value ›, the rest plain; the value being edited its
// editor; a value from a flag, the env or busmon.toml muted, a refused one in
// the attention colour.
func settingControl(s *settingsPage, r settingRow) Line {
	if s.edit == r.Key && s.list != nil {
		return Line{S(RoleAccent, "[ "+Preview(s.list.filter)+" ]"), S(RoleMuted, "  type to filter")}
	}
	if s.edit == r.Key && s.check != nil {
		if s.err != "" {
			return Line{S(RoleAccent, "[ checklist below ]"), S(RoleAttention, "  "+Preview(s.err))}
		}
		return Line{S(RoleAccent, "[ checklist below ]")}
	}
	if s.edit == r.Key && s.capture {
		return Line{S(RoleAccent, "[ press a key… ]"), S(RoleMuted, "  Esc cancels · e types it · never ctrl+c/z/s/q")}
	}
	if s.edit == r.Key {
		if choices := rowChoices(r); choices != nil {
			return Line{S(RoleMuted, GlyphArrowL+" "), {Text: choices[s.choice], Role: RoleAccent, Bold: true}, S(RoleMuted, " "+GlyphArrowR)}
		}
		if s.err != "" { // beside the field too: the detail below may be scrolled out (sound-settings-fix)
			return Line{S(RoleAccent, "[ "+Preview(s.text)+" ]"), S(RoleAttention, "  "+Preview(s.err))}
		}
		if strings.HasPrefix(r.Key, "sound.file.") {
			return Line{S(RoleAccent, "[ "+Preview(s.text)+" ]"), S(RoleMuted, "  the absolute path of a .wav, .ogg or .mp3")}
		}
		if h := durationUnitsHint(r.Key); h != "" { // settings-duration-hint: the units before any refusal
			return Line{S(RoleAccent, "[ "+Preview(s.text)+" ]"), S(RoleMuted, "  "+h)}
		}
		return Line{S(RoleAccent, "[ "+Preview(s.text)+" ]")}
	}
	text, role := Preview(r.Value), RoleText
	if Width(text) > settingsValueW {
		text = Fit(text, settingsValueW)
	}
	var l Line
	switch {
	case r.Kind == config.Bool && r.Value == "on":
		l = Line{S(RoleOK, GlyphWorking+" on")}
	case r.Kind == config.Bool:
		l = Line{S(RoleMuted, GlyphIdle+" off")}
	case rowChoices(r) != nil && r.Editable: // a row not edited here (PersonOnly, or set by the env or a flag) is drawn plain; its options are in its help
		l = Line{S(RoleMuted, GlyphChoiceL+" "), S(RoleAccent, text), S(RoleMuted, " "+GlyphChoiceR)}
	default:
		l = Line{S(role, text)}
	}
	switch r.From {
	case fromElsewhere:
		for i := range l {
			l[i].Role = RoleMuted
		}
	case fromRefused:
		for i := range l {
			l[i].Role = RoleAttention
		}
	}
	return l
}

// settingsDetail is the selected key's line: its label, file key, source in
// agentbus config's words, default, who reads it and when a change applies
// (wrapped by the page).
func settingsDetail(r settingRow) []mdSpan {
	from := r.Source
	if from == "default" {
		from = "the default"
	}
	spans := []mdSpan{{text: Preview(r.Label) + " " + GlyphNone + " ", role: RoleMuted}, {text: r.Key, role: RoleText},
		{text: " " + GlyphNone + " from ", role: RoleMuted}, {text: Preview(from), role: RoleAccent}}
	if r.From != fromDefault {
		spans = append(spans, mdSpan{text: " (default: " + Preview(r.Default) + ")", role: RoleMuted})
	}
	if r.ReadBy != "" {
		spans = append(spans, mdSpan{text: " " + GlyphNone + " read by " + Preview(r.ReadBy), role: RoleMuted})
	}
	if r.Applies != "" {
		spans = append(spans, mdSpan{text: " " + GlyphNone + " applies " + r.Applies, role: RoleMuted})
	}
	return spans
}

// settingHelps are the page's keys' help lines; a key without one is helped
// by its kind (settingHelp).
var settingHelps = map[string]string{
	"display.theme":                "auto follows the terminal's background; dark or light forces one",
	"backup.dir":                   "where archives go: an absolute folder, ~/ for your home; one that does not exist is created on your yes; empty: the default folder",
	"board.wip_limit":              "requests each agent may hold accepted when it starts a new one; at it a new accept is refused until one is done, in review or blocked; your high priority passes; 0: no limit; agents cannot change it",
	"display.icons":                "off: none " + GlyphNone + " nerd: a lettered box per provider " + GlyphNone + " agent-font: the maker's logo",
	"display.limit":                "Activity lines replayed when busmon starts; 0 or below: all history",
	"compose.at_path":              "the path @ inserts in the compose window: absolute, or relative to the project; a home path is always absolute",
	"compose.context_key":          "the compose window's key that attaches the selected row as a context chip: ctrl+o, or ctrl+g or ctrl+k where a terminal swallows ctrl+o",
	"display.confirm_quit":         "q asks before busmon quits (y quits; n, enter or esc stay); off, q quits at once. Ctrl-C always quits at once",
	"display.animations":           "the Board's motion: a card that changes column fades its background in 2 s. Off, the end state at once; off too under NO_COLOR and 16 colours",
	"chat.width":                   "the chat's width, in percent of the screen: 40 cells at least, and from 151 columns, where it is beside the page, 111 are left to the page",
	"chat.timestamps":              "a chat message's time: clock (15:04), relative (as display.date_format writes it), or off for the room",
	"chat.backgrounds":             "your messages and the input in the chat on a background of their own; off: no band",
	"chat.history_days":            "how many days back a chat thread is read when it opens, 1 to 7 (an ask is kept 7 days)",
	"display.follow":               "Activity scrolls with new lines (a wheel up or a selection above the newest lines pauses it); off, it never scrolls by itself and end or G jumps to the newest line once",
	"attach.bar":                   "agentbus attach keeps the terminal's last row to say how to leave; off: a 2 s banner and the window's title say it",
	"attach.prefix":                "agentbus attach's way out: prefix then d detaches, prefix twice sends it to the agent; f1-f12 or ctrl+<letter>; refused unless verified free for every client the project's roles run on. Enter, then press the key (Esc cancels; e types its name, for SSH or tmux)",
	"display.date_format":          dateFormatHelp(),
	"display.graphs":               "replaced by display.rendering, kept this release: when display.rendering is not set, block is basic, braille fine, ascii ascii",
	"display.rendering":            "how fine bars, gauges and sparklines draw: fine (eighths and braille), basic (whole cells and blocks); auto is fine; a locale without UTF-8 draws ascii whatever is set",
	"display.idle_hint_after":      "flags idle? on a working agent whose pane looks ready this long; 0 is off",
	"display.bg_warn_after":        "the Agents row's bgN badge turns to the warning colour once a background task is older than this; 0 keeps it dim",
	"display.idle_view_after":      "the screensaver: a calm screen after this long without input; 0 = off",
	"display.follow_resume_after":  "Activity scrolled away from its newest lines goes back to auto-scroll after this long without input; 0 = off; nothing moves while auto-scroll is off",
	"board.no_accept_after":        "the Board marks a tracked request not accepted this long after it was sent (a warning on its card); 0 = off",
	"board.no_reply_after":         "the Board marks an accepted request with no reply this long (a warning on its card); 0 = off",
	"board.stall_after":            "the Board's and the Plan's line call a task stalled when it has had no progress this long (a state change, a gate opened, a verdict, read while a plan is loaded; an agent's own activity does not count); 0 = off",
	"waiting.fade":                 "fades a waiting agent in and out and slides the gauges (true colour only)",
	"waiting.popup_after":          "the reminder opens once a decision has waited this long; 0 turns it off",
	"waiting.snooze":               "how long a dismissed reminder stays away",
	"waiting.bell":                 "rings the terminal's bell on a new decision for you",
	"busmon.propose_team_start":    "when the holder runs but no agent has a terminal (after a reboot), busmon asks once to run agentbus up <project> --resume; never without your yes",
	"sound.mode":                   "player plays a sound through this machine's player (the bell over SSH or with none), bell rings the terminal, off is silent; AGENT_BUS_SOUND=off mutes whatever this says",
	"sound.volume":                 "the sounds' volume, 0 to 100",
	"sound.events":                 "the events that sound: decision (a new decision for you) and prompt (a pane on its client's prompt)",
	"sound.quiet":                  "no sound in these hours (HH:MM-HH:MM); empty: notify.quiet's",
	"dispatch.focus_notice":        "a wake never types into the pane you are in: after this long the desktop says so; leave the pane and it is woken; 0 is off (the dispatch service reads it at its start)",
	"updates.check":                "asks GitHub (a newer release) and npm (a newer Codex than its agents run) once a day",
	"updates.window":               "when updates.auto = install may install a release, local time HH:MM-HH:MM (03:00-05:00 by default; it may cross midnight); agents cannot change it. The updater's loop reads it: agentbus up starts it on a managed build (systemd or launchd)",
	"identity.as":                  "your name on the bus, as a person",
	"delivery.base":                "the branch a project delivers to when its template names none: agentbus deliver, missions, requests and the merge queue read it at each run",
	"person.name":                  "your own name, a bus name (charlie): busmon writes as it when \"Your name on the bus\" is empty",
	"person.language":              "the language master writes to you in, chosen from the ISO 639-1 list (enter opens it, type to filter: fr, fran, french); the bus stays English",
	"start.team":                   "the roles agentbus start opens for a new project, separated by commas",
	"notify.on":                    "sends notifications to the targets of notify.toml",
	"notify.targets":               "the targets of notify.toml to send to: enter opens a checklist of them, space checks one, enter writes",
	"notify.events":                "the events sent: decision, stall, fail, blocked, prompt, for-you; enter opens a checklist, space checks one, enter writes (none checked: nothing is sent)",
	"notify.detail":                "summary sends no agent text; full sends it to a private target only",
	"notify.delay":                 "how long an event waits before it is sent",
	"notify.max_per_hour":          "messages an hour at most; a fail or a stall always goes",
	"notify.quiet":                 "HH:MM-HH:MM; only the exempt events are sent then",
	"notify.quiet_exempt":          "the events still sent in quiet hours: enter opens a checklist, space checks one, enter writes",
	"dispatch.self_repair":         "relaunches a dead agent in a new pane, resumed, master first. on or off; shadow (development mode only) decides what it would do and acts on nothing: on relaunches (R1; a missing required tab recreated, R2) and tells master; shadow records what it would do (health self-repair, agentbus swaps). The dispatch service reads it at its start",
	"dispatch.pop_retire":          "a pop (security, docs...) that has finished, with nothing left for it, is ended by the dispatcher itself: its pane closed, unregistered, master told without waking; off: nobody does",
	"dispatch.pop_retire_after":    "how long a pop stays idle or done, nothing left for it, before the dispatcher ends it; 0 is off",
	"dispatch.self_repair_every":   "per agent: no second relaunch before this long; a duration above 0, such as 30m; counted from the relaunches on records",
	"dispatch.auto_pop_live_max":   "the most pop roles running at once that the dispatcher may reach by starting one for waiting work; 0 turns that start off",
	"dispatch.self_repair_per_day": "per agent: past this many relaunches in 24 h it is a crash loop, escalated, not relaunched until agentbus self-repair reset; counted from the relaunches on records",
	"services.start_at_login":      "starts each project's services when you log in (systemd or launchd; no linger); applies at the next agentbus up, or at once with agentbus service login",
	"broker.redis":                 "off once every project is on the native broker: nothing reads Redis any more; refused while a project is still on Redis, or when Redis does not say; restart the services after it",
	"dev":                          "development mode: unlocks extra values such as self-repair's shadow, never weakens a check; busmon's header says dev",
	"sentinel.reload": "a new version of an agent's client is installed. on: sentinel restarts each idle agent on it, resuming its conversation, master last (needs a registered sentinel; without one, you are asked) " +
		GlyphNone + " propose: you approve each restart " + GlyphNone + " off: nothing restarts. A project's agentbus up --reload overrides it",
}

// settingHelp is r's help line: its own, else what its kind takes.
func settingHelp(r settingRow) string {
	if strings.HasPrefix(r.Key, "sound.file.") { // busmon-sounds: one help for the eight
		return "the sound this event plays: enter opens the list, each sound plays as the cursor reaches it, enter sets it; its last entry takes the absolute path of a .wav, .ogg or .mp3 of your own; p plays the one set"
	}
	if r.Note != "" {
		return r.Note
	}
	if r.PersonOnly {
		if c := rowChoices(r); len(c) > 1 { // a closed set: its values, for the hand edit (config-closed-sets §3.4)
			return "your own setting: edit config.toml yourself; " + strings.Join(c[:len(c)-1], ", ") + " or " + c[len(c)-1]
		}
		return "your own setting: edit config.toml yourself"
	}
	if h := quotaSettingHelp(r.Key); h != "" { // quota-per-provider, any provider
		return h
	}
	if h, ok := settingHelps[r.Key]; ok {
		return h
	}
	switch {
	case rowChoices(r) != nil:
		return strings.Join(rowChoices(r), ", ")
	case r.List:
		return "names separated by commas"
	case r.Kind == config.Bool:
		return "on or off"
	case r.Kind == config.Duration:
		return "a duration, such as 30m or 2h"
	case r.Kind == config.Int, r.Kind == config.Float:
		return "a number"
	}
	return ""
}

// iconSampleProviders are the sample's providers, in the spec's order.
var iconSampleProviders = []string{"anthropic", "openai", "moonshot", "xai", "google"}

// iconSample is the Icons row's help line (busmon-icons §6) in width cells:
// each mode's glyphs drawn in that mode, each with its blank cell, so the
// person sees whether the terminal draws them; boxes or tofu there say keep
// off. Fitted by whole pieces, in order, up to the first that does not fit:
// an icon is never cut from its blank nor left against the frame (foureyes).
func iconSample(width int) Line {
	pieces := []Seg{{Text: "    off " + GlyphNone + " nerd ", Role: RoleMuted}}
	for _, mode := range []string{iconsNerd, iconsFont} {
		if mode == iconsFont {
			pieces = append(pieces, Seg{Text: GlyphNone + " agent-font ", Role: RoleMuted})
		}
		for _, p := range iconSampleProviders {
			pieces = append(pieces, iconPair(providerIcon(mode, p), p))
		}
	}
	pieces = append(pieces, Seg{Text: "   (what your terminal draws is what you get)", Role: RoleMuted})
	var l Line
	for _, p := range pieces {
		if l.Width()+Width(p.Text) > width {
			break
		}
		l = append(l, p)
	}
	return l
}

// settingNegative: k's own rule takes a value below zero.
func settingNegative(k *config.Key) bool {
	switch k.Kind {
	case config.Int:
		return k.Valid(int64(-1))
	case config.Float:
		return k.Valid(-1.0)
	case config.Duration:
		return k.Valid("-1m")
	}
	return false
}

// settingFieldRune is a typed key on the line editor of k (the person,
// settings-duration-input): a number or a duration takes only what can form
// its value (digits; '.' for a decimal or a duration; h m s, and d where the
// rule takes days; '-' first where it takes a negative); + and - step it
// by its own unit; any other key is not typed. Other kinds take every key.
// stepped says the key stepped the value.
func settingFieldRune(k *config.Key, text string, r rune) (string, bool) {
	numeric := k.Kind == config.Int || k.Kind == config.Float || k.Kind == config.Duration
	if !numeric || k.List {
		return text + string(r), false
	}
	var last rune
	if rs := []rune(text); len(rs) > 0 {
		last = rs[len(rs)-1]
	}
	digit := func(c rune) bool { return c >= '0' && c <= '9' }
	// the number being typed: the text after the last unit letter
	number := text[strings.LastIndexAny(text, "hmsd")+1:]
	switch {
	case r == '-' && text == "" && settingNegative(k):
		return "-", false
	case r == '-' && text == "": // nothing to step down from
		return text, false
	case r == '+' || r == '-':
		next := stepSetting(k, text, r == '+')
		if n, err := strconv.ParseInt(next, 10, 64); k.Kind == config.Int && next != text && (err != nil || !k.Valid(n)) {
			return text, false // a step past the rule's bound stays at it
		}
		return next, true
	case digit(r) && k.Kind == config.Int && !intMayFit(k, text+string(r)):
		return text, false
	case digit(r):
		return text + string(r), false
	case r == '.' && k.Kind != config.Int && digit(last) && !strings.Contains(number, "."):
		return text + string(r), false
	case k.Kind == config.Duration && strings.ContainsRune("hms", r) && (digit(last) || r == 's' && last == 'm'):
		return text + string(r), false
	case k.Kind == config.Duration && r == 'd' && digit(last) && k.Valid("1d"):
		return text + string(r), false
	}
	return text, false
}

// stepSetting moves text by one of its own unit (a duration's last unit, a
// minute from 0), never below 0 where k takes no negative; text that does
// not read is left as it is.
// intMayFit reports whether text, a whole number being typed, is in k's
// range or may still come into it with up to three more digits: a digit
// that puts it out for good is not typed (sound-settings-fix: the person
// typed 9023434324 as Sound volume, 0 to 100). A negative one always may.
func intMayFit(k *config.Key, text string) bool {
	n, err := strconv.ParseInt(text, 10, 64)
	switch {
	case err != nil || n >= math.MaxInt64/10000:
		return false
	case n < 0 || k.Valid(n):
		return true
	}
	for p := int64(10); p <= 1000; p *= 10 { // the least and the most a longer number reaches
		if k.Valid(n*p) || k.Valid(n*p+p-1) {
			return true
		}
	}
	return false
}

// settingRuneRefusal is the line shown when r is not typed into k's field
// at text: the rule's own words for a whole number, else what the field
// takes.
func settingRuneRefusal(k *config.Key, text string, r rune) string {
	if k.Kind == config.Int {
		if why := k.Refusal(int64(math.MinInt64)); why != "" && !settingNegative(k) {
			return why
		}
		if r >= '0' && r <= '9' {
			n, _ := strconv.ParseInt(text+string(r), 10, 64)
			if why := k.Refusal(n); why != "" {
				return why
			}
			return "the number is too large"
		}
		return "want a whole number"
	}
	switch k.Kind {
	case config.Float:
		return "want a number"
	case config.Duration:
		return "want a duration: digits and h, m or s"
	}
	return ""
}

func stepSetting(k *config.Key, text string, up bool) string {
	sign := 1
	if !up {
		sign = -1
	}
	floor := !settingNegative(k)
	switch k.Kind {
	case config.Int:
		n, err := strconv.Atoi(strings.TrimSpace(cmp.Or(text, "0")))
		if err != nil {
			return text
		}
		n += sign
		if floor && n < 0 {
			n = 0
		}
		return strconv.Itoa(n)
	case config.Float:
		f, err := strconv.ParseFloat(strings.TrimSpace(cmp.Or(text, "0")), 64)
		if err != nil {
			return text
		}
		f += float64(sign)
		if floor && f < 0 {
			f = 0
		}
		return strconv.FormatFloat(f, 'f', -1, 64)
	case config.Duration:
		t := strings.TrimSpace(cmp.Or(text, "0"))
		var d time.Duration
		unit := time.Minute
		switch {
		case t == "0":
		case strings.HasSuffix(t, "d"):
			n, err := strconv.Atoi(strings.TrimSuffix(t, "d"))
			if err != nil {
				return text
			}
			d, unit = time.Duration(n)*24*time.Hour, 24*time.Hour
		default:
			var err error
			if d, err = time.ParseDuration(t); err != nil {
				return text
			}
			// The longest suffix first: "ms" (typed), "us" and "ns" (a stored value)
			// also end in s.
			switch {
			case strings.HasSuffix(t, "ms"):
				unit = time.Millisecond
			case strings.HasSuffix(t, "us"):
				unit = time.Microsecond
			case strings.HasSuffix(t, "ns"):
				unit = time.Nanosecond
			case strings.HasSuffix(t, "h"):
				unit = time.Hour
			case strings.HasSuffix(t, "s"):
				unit = time.Second
			}
		}
		d += time.Duration(sign) * unit
		if floor && d < 0 {
			d = 0
		}
		return formatStep(d, unit)
	}
	return text
}

// formatStep writes d in the unit it was stepped by: "8d", "11m", "91s", "2ms".
func formatStep(d, unit time.Duration) string {
	switch {
	case d == 0:
		return "0"
	case unit == 24*time.Hour && d%unit == 0:
		return strconv.FormatInt(int64(d/unit), 10) + "d"
	case d%time.Hour == 0:
		return strconv.FormatInt(int64(d/time.Hour), 10) + "h"
	case d%time.Minute == 0:
		return strconv.FormatInt(int64(d/time.Minute), 10) + "m"
	case d%time.Second == 0:
		return strconv.FormatInt(int64(d/time.Second), 10) + "s"
	case d%time.Millisecond == 0:
		return strconv.FormatInt(int64(d/time.Millisecond), 10) + "ms"
	case d%time.Microsecond == 0:
		return strconv.FormatInt(int64(d/time.Microsecond), 10) + "us"
	}
	return d.String()
}

// dateFormatHelp shows each format on one fixed time, so the person sees
// what they pick (quota settings §2.3).
func dateFormatHelp() string {
	now := time.Date(2026, 11, 16, 14, 30, 0, 0, time.UTC)
	at := time.Date(2026, 11, 17, 13, 59, 0, 0, time.UTC)
	var parts []string
	for _, f := range quota.DateFormats {
		parts = append(parts, f+": "+quota.ResetLabel(at, now, f))
	}
	return "how resets and other times to come are written, here and in the dispatcher's messages: " + strings.Join(parts, " "+GlyphNone+" ")
}
