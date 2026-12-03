package main

import (
	"errors"
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/netbja/agent-bus-monitor/config"
	"github.com/netbja/agent-bus-monitor/dispatch"
	"github.com/netbja/agent-bus-monitor/internal/dispatchsvc"
	"github.com/netbja/agent-bus-monitor/service"
)

// The Quotas group (quota-settings §9, the person 2026-12-01): the default
// thresholds and every provider's own, drawn as one table, Default then each
// provider a usage reader reads, warn, drain and hold as columns. An
// inherited cell is a dim ·, never 0; what applies comes from the
// dispatcher's own resolution (dispatch.QuotaThresholds.For through
// dispatchsvc.ThresholdsFrom), and a change is checked against it before it
// is written. The table is built in a command (settingsCmd), never in View.

// quotaLevelsOrder are the table's columns.
var quotaLevelsOrder = [3]string{"warn", "drain", "hold"}

// quotaHelp is the group's one help line, the person's words.
const quotaHelp = "% of the provider's window. warn notifies, drain finishes the current run, hold pauses."

// quotaCellStyle is how a cell's text is drawn (§9.5).
type quotaCellStyle int

const (
	quotaPlain quotaCellStyle = iota // a number set here
	quotaDim                         // · inherited, or a Default at the registry's default
	quotaMuted                       // a value set elsewhere: the env, or the project's table
)

// quotaCell is one threshold of one row.
type quotaCell struct {
	Key      string // the registry key: dispatch.quota_<level> or quota.<p>.<level>
	Text     string // a number, or · when inherited
	Style    quotaCellStyle
	Editable bool   // the page may write it: config.toml's machine value applies
	InFile   bool   // config.toml holds its machine line: clearing removes it
	Source   string // where its value comes from, for the detail line
	Resolved string // what applies for this provider, and from where (an inherited cell)
	Machine  string // the machine value under a per-project one
}

// quotaRow is one line of the table: Default, or a provider.
type quotaRow struct {
	Name     string // "Default" or the provider
	Provider string // "" for Default
	Cells    [3]quotaCell
	Hint     string // the row's end hint, dim
}

// quotaTable is the Quotas group as drawn.
type quotaTable struct {
	Rows      []quotaRow // Default, then each provider a usage reader reads
	Folded    []quotaRow // the providers no usage reader reads
	FoldedSet int        // how many of them set a value
	Suggest   string     // the suggestion line (§9.4), "" none
	Project   string     // busmon's project, whose [project.<p>] values show
}

// quotaLine is one selectable line of the group.
type quotaLine struct {
	row   *quotaRow
	fold  bool // the "N without usage reader" line
	label bool // the unfolded label, enter folds again
}

// quotaLines are the group's selectable lines, open: the folded providers shown.
func quotaLines(t *quotaTable, open bool) []quotaLine {
	var out []quotaLine
	for i := range t.Rows {
		out = append(out, quotaLine{row: &t.Rows[i]})
	}
	if len(t.Folded) == 0 {
		return out
	}
	if !open {
		return append(out, quotaLine{fold: true})
	}
	out = append(out, quotaLine{label: true})
	for i := range t.Folded {
		out = append(out, quotaLine{row: &t.Folded[i]})
	}
	return out
}

// quotaEnvFile is project's service env file as the dispatcher reads it, nil
// when there is none (no project, no file).
func quotaEnvFile(getenv func(string) string, project string) map[string]string {
	if project == "" {
		return nil
	}
	paths, err := service.PathsFrom(getenv)
	if err != nil {
		return nil
	}
	ef, err := service.LoadEnvFile(paths.EnvFile(project))
	if err != nil {
		return nil // a missing or unreadable file: none, as the page has no error line for it
	}
	return ef
}

// quotaNumber is a threshold as the table writes it: 85, 87.5.
func quotaNumber(v float64) string { return config.Format(v) }

// quotaTableFor builds the table from the group's rows (resolved as the page
// resolves every key: flag, env, config.toml) and project's view of
// config.toml, as the dispatcher resolves it.
func quotaTableFor(getenv func(string) string, rows []settingRow, project string, readers map[string]bool) *quotaTable {
	cfg := config.Load(config.Path(getenv), "config.toml")
	th := dispatchsvc.ThresholdsFrom(cfg, quotaEnvFile(getenv, project), project)
	byKey := map[string]settingRow{}
	for _, r := range rows {
		byKey[r.Key] = r
	}
	t := &quotaTable{Project: project}
	d, _, defaultsOK := th.Defaults()
	resolvedD := [3]float64{d.Warn, d.Drain, d.Hold}
	// Default
	def := quotaRow{Name: "Default"}
	setHere := false
	var elsewhere []string
	for i, level := range quotaLevelsOrder {
		key := "dispatch.quota_" + level
		r := byKey[key]
		c := quotaCell{Key: key, Text: r.Value, Editable: r.Editable, InFile: r.InFile, Source: r.Source,
			Resolved: fmt.Sprintf("%s applies", quotaNumber(resolvedD[i]))}
		switch r.From {
		case fromFile:
			c.Style, setHere = quotaPlain, true
		case fromDefault:
			c.Style = quotaDim
			if level == "drain" { // an unset drain: the default between the warning and the hold shown (quota-default-thresholds)
				w, _ := strconv.ParseFloat(byKey["dispatch.quota_warn"].Value, 64)
				h, _ := strconv.ParseFloat(byKey["dispatch.quota_hold"].Value, 64)
				c.Text = quotaNumber(dispatch.UnsetDrain(w, h))
			}
		default:
			c.Style, c.Editable = quotaMuted, false
			elsewhere = append(elsewhere, "set elsewhere: "+r.Source)
		}
		if pv := config.ProjectValue(cfg, nil, project, key); project != "" && strings.Contains(pv.Source, "[project.") {
			c.Machine, c.Text, c.Style, c.Editable, c.Source = c.Text, quotaNumber(pv.Value.(float64)), quotaMuted, false, pv.Source
			elsewhere = append(elsewhere, "set elsewhere: [project."+project+"]")
		}
		def.Cells[i] = c
	}
	var hints []string
	switch {
	case !defaultsOK:
		hints = append(hints, "← order broken: the dispatcher uses the defaults")
	case setHere:
		hints = append(hints, "← set here")
	}
	for _, e := range elsewhere {
		if !slices.Contains(hints, e) {
			hints = append(hints, e)
		}
	}
	def.Hint = strings.Join(hints, " · ")
	t.Rows = append(t.Rows, def)
	// the suggestion (§9.4): two levels of the Default row as shown at the
	// same percent; nothing is ever written for it
	var shown [3]float64
	for i, c := range def.Cells {
		shown[i], _ = strconv.ParseFloat(c.Text, 64)
	}
	t.Suggest = quotaSuggest(dispatch.QuotaLevels{Warn: shown[0], Drain: shown[1], Hold: shown[2]})
	// providers: the five's order, then any other read, then the rest folded
	ids := dispatchsvc.QuotaProviderIDs(cfg)
	for p := range readers {
		if !slices.Contains(ids, p) && p != quotaLocal {
			ids = append(ids, p)
		}
	}
	sort.SliceStable(ids, func(i, j int) bool {
		a, b := slices.Index(config.QuotaProviders, ids[i]), slices.Index(config.QuotaProviders, ids[j])
		switch {
		case a >= 0 && b >= 0:
			return a < b
		case a >= 0 || b >= 0:
			return a >= 0
		}
		return ids[i] < ids[j]
	})
	for _, p := range ids {
		row := quotaProviderRow(cfg, th, p, project)
		if readers[p] {
			t.Rows = append(t.Rows, row)
			continue
		}
		t.Folded = append(t.Folded, row)
		if row.Hint != "" {
			t.FoldedSet++
		}
	}
	return t
}

// quotaProviderRow is provider p's row: its own values over · (inherited),
// project's own, read-only, over the machine's.
func quotaProviderRow(cfg *config.File, th dispatch.QuotaThresholds, p, project string) quotaRow {
	row := quotaRow{Name: p, Provider: p}
	resolved, from, _ := th.Resolve(p)
	lv := [3]float64{resolved.Warn, resolved.Drain, resolved.Hold}
	_, src := th.For(p)
	if src == dispatch.QuotaFromOrder { // what the dispatcher applies: the defaults
		d, _, _ := th.Defaults()
		lv, from = [3]float64{d.Warn, d.Drain, d.Hold}, [3]string{"Default", "Default", "Default"}
	}
	own := false
	for i, level := range quotaLevelsOrder {
		key := config.QuotaProviderKey(p, level)
		machine := config.ProjectValue(cfg, nil, "", key)
		c := quotaCell{Key: key, Text: "·", Style: quotaDim, Editable: true, InFile: cfg.Has(key), Source: machine.Source,
			Resolved: fmt.Sprintf("· = %s, from %s", quotaNumber(lv[i]), quotaOrigin(from[i]))}
		if v := machine.Value.(float64); v > 0 {
			c.Text, c.Style, own = quotaNumber(v), quotaPlain, true
		}
		if pv := config.ProjectValue(cfg, nil, project, key); project != "" && strings.Contains(pv.Source, "[project.") {
			c.Machine, c.Text, c.Style, c.Editable, c.Source = c.Text, quotaNumber(pv.Value.(float64)), quotaMuted, false, pv.Source
			own = true
		}
		row.Cells[i] = c
	}
	switch {
	case src == dispatch.QuotaFromOrder:
		row.Hint = "← order broken: the dispatcher uses the defaults"
	case own:
		row.Hint = "← overridden"
	}
	return row
}

// quotaLocal is the local-llm peer's reader (quota.Builtins): it bills
// nobody, so it has no window and no row.
const quotaLocal = "local"

// quotaOrigin is Resolve's origin in the table's words.
func quotaOrigin(from string) string {
	switch from {
	case "warn":
		return "the warning"
	case "hold":
		return "the hold"
	case "own":
		return "its own value"
	}
	return "Default"
}

// quotaSuggest is §9.4's line when two resolved default levels are equal.
func quotaSuggest(d dispatch.QuotaLevels) string {
	var same string
	switch {
	case d.Warn == d.Drain && d.Drain == d.Hold:
		same = "warn, drain and hold fire together"
	case d.Warn == d.Drain:
		same = "warn and drain fire together"
	case d.Drain == d.Hold:
		same = "drain and hold fire together"
	default:
		return ""
	}
	at := d.Drain
	return fmt.Sprintf("suggested: 80 / 90 / 95: today %s at %s", same, quotaNumber(at))
}

// quotaCheck refuses a change of key to v (nil: removed) that would break an
// order the dispatcher applies (§9.3): the defaults, or a provider that
// would fall back to them (QuotaFromOrder), machine-wide, for busmon's
// project, and for every project config.toml has a table for (foureyes on
// the spec: another project's overrides). A break already there before the
// change is not the change's: it is shown, never blocks an unrelated edit.
//
// It is the write's config.Guard: run under config.toml's lock on the file as
// read there (cfg) and as the edit makes it (after), so two busmon writing at
// once never pass two checks that only break together (reviewer-codex).
func quotaCheck(getenv func(string) string, project, key string, cfg, after *config.File, readers map[string]bool) error {
	projects := []string{project}
	for _, q := range after.ProjectNames() {
		if !slices.Contains(projects, q) {
			projects = append(projects, q)
		}
	}
	if !slices.Contains(projects, "") {
		projects = append(projects, "") // machine-wide: a project with no table
	}
	for _, q := range projects {
		ef := quotaEnvFile(getenv, q)
		was, now := dispatchsvc.ThresholdsFrom(cfg, ef, q), dispatchsvc.ThresholdsFrom(after, ef, q)
		where := ""
		if q != "" && q != project {
			where = " for project " + q
		}
		if _, _, ok := now.Defaults(); !ok {
			if _, _, before := was.Defaults(); before {
				l, from := dispatch.QuotaLevels{Warn: now.Warn, Drain: now.Drain, Hold: now.Hold}, [3]string{"Default", "Default", "Default"}
				if !now.DrainSet && now.Hold < now.Warn { // an unset drain lowered to the hold
					from[1] = "hold"
				}
				return &config.RefusedError{Key: key, Why: "refused" + where + ": " + quotaBreak("Default", l, from)}
			}
		}
		ids := dispatchsvc.QuotaProviderIDs(after)
		for p := range readers {
			if !slices.Contains(ids, p) && p != quotaLocal {
				ids = append(ids, p)
			}
		}
		sort.Strings(ids)
		for _, p := range ids {
			if _, src := now.For(p); src != dispatch.QuotaFromOrder {
				continue
			}
			if _, src := was.For(p); src == dispatch.QuotaFromOrder {
				continue
			}
			l, from, _ := now.Resolve(p)
			return &config.RefusedError{Key: key, Why: "refused" + where + ": " + quotaBreak(p, l, from)}
		}
	}
	return nil
}

// quotaBreak names the first broken pair of l, each level with its origin:
// "openai warn 92 (Default) > drain 90 (own)".
func quotaBreak(name string, l dispatch.QuotaLevels, from [3]string) string {
	o := func(i int) string {
		if from[i] == "warn" || from[i] == "hold" {
			return "follows " + from[i]
		}
		return from[i]
	}
	if l.Warn > l.Hold && from[1] == "hold" { // an unset drain lowered to the hold: the warning is over the hold
		return fmt.Sprintf("%s warn %s (%s) > hold %s (%s)", name, quotaNumber(l.Warn), o(0), quotaNumber(l.Hold), o(2))
	}
	if l.Warn > l.Drain {
		return fmt.Sprintf("%s warn %s (%s) > drain %s (%s)", name, quotaNumber(l.Warn), o(0), quotaNumber(l.Drain), o(1))
	}
	if l.Drain > l.Hold {
		return fmt.Sprintf("%s drain %s (%s) > hold %s (%s)", name, quotaNumber(l.Drain), o(1), quotaNumber(l.Hold), o(2))
	}
	return fmt.Sprintf("%s warn %s (%s) is not above 0", name, quotaNumber(l.Warn), o(0))
}

// errNotQuotas: the group has no table (none read yet).
var errNotQuotas = errors.New("no Quotas table")

// quotaSelected is the selected line of the open Quotas group.
func (s *settingsPage) quotaSelected(sel int) (quotaLine, error) {
	if s.group < 0 || s.group >= len(s.groups) || s.groups[s.group].Quota == nil {
		return quotaLine{}, errNotQuotas
	}
	lines := quotaLines(s.groups[s.group].Quota, s.quotaOpen)
	if sel < 0 || sel >= len(lines) {
		return quotaLine{}, errNotQuotas
	}
	return lines[sel], nil
}

// quotaWrite checks a change of key to v (nil: removed) and writes it, in a
// command: a refusal writes nothing and is said under the table.
func (m *Model) quotaWrite(key string, v any) tea.Cmd {
	return m.settingsCmd(quotaWriteFunc(m.settingsGetenv(), m.cfg.project, key, v), key)
}

// quotaWriteFunc is the write itself: config.toml's guarded write, its
// guard quotaCheck on the file under the lock.
func quotaWriteFunc(getenv func(string) string, project, key string, v any) func() error {
	path := config.Path(getenv)
	return func() error {
		readers := quotaReaders(getenv)
		guard := func(before, after *config.File) error {
			return quotaCheck(getenv, project, key, before, after, readers)
		}
		if v == nil {
			return config.UnsetAsPersonGuarded(path, key, guard)
		}
		return config.SetAsPersonGuarded(path, key, v, guard)
	}
}

// quotaKey is a key on the Quotas group while its keys have the focus: ←→
// move across the columns (← on the first back to the groups), enter edits
// a cell or folds and unfolds, backspace or d clears a cell (inherit), and
// the editor takes digits, backspace, enter and esc.
func (m *Model) quotaKey(act Action, k Key, p *page) (tea.Cmd, bool) {
	s := p.set
	line, err := s.quotaSelected(p.sel)
	if err != nil {
		return nil, false
	}
	if s.edit != "" { // the cell's editor
		switch {
		case k.Code == keyEscape:
			s.edit, s.err = "", ""
		case k.Code == keyBackspace:
			if r := []rune(s.text); len(r) > 0 {
				s.text = string(r[:len(r)-1])
			}
		case k.Code == keyRune && (k.Rune >= '0' && k.Rune <= '9' || k.Rune == '.'):
			s.text += string(k.Rune)
		case k.Code == keyEnter:
			text := strings.TrimSpace(s.text)
			if text == "" || text == "0" {
				return m.quotaWrite(s.edit, nil), true
			}
			key, _ := config.Lookup(s.edit)
			v, why := parseSetting(key, text)
			if why != "" {
				s.err = why
				return nil, true
			}
			return m.quotaWrite(s.edit, v), true
		}
		return nil, true
	}
	switch act {
	case ActGroupPrev:
		if s.quotaCol > 0 {
			s.quotaCol, s.err = s.quotaCol-1, ""
			return nil, true
		}
		return nil, false // the first column: back to the groups, as any group
	case ActGroupNext:
		s.quotaCol, s.err = min(s.quotaCol+1, 2), ""
		return nil, true
	}
	cell := func() *quotaCell {
		if line.row == nil {
			return nil
		}
		return &line.row.Cells[clamp(s.quotaCol, 0, 2)]
	}
	clear := act == ActReset || (k.Code == keyBackspace && act != ActOpen)
	switch {
	case act == ActOpen && (line.fold || line.label):
		s.quotaOpen = !s.quotaOpen
		if !s.quotaOpen {
			p.sel = len(s.groups[s.group].Quota.Rows) // the fold line
		}
		return nil, true
	case act == ActOpen && cell() != nil:
		c := cell()
		if !c.Editable {
			m.ui.flash, m.ui.flashErr = c.Key+" is set by "+c.Source+": it is not changed here", true
			return nil, true
		}
		s.edit, s.err, s.text = c.Key, "", ""
		if c.InFile && c.Text != "·" {
			s.text = c.Text
		}
		return nil, true
	case clear && cell() != nil:
		c := cell()
		switch {
		case !c.Editable:
			m.ui.flash, m.ui.flashErr = c.Key+" is set by "+c.Source+": it is not changed here", true
		case !c.InFile:
			m.ui.flash, m.ui.flashErr = c.Key+" is not set in config.toml: it already inherits", false
		default:
			return m.quotaWrite(c.Key, nil), true
		}
		return nil, true
	case clear, act == ActOpen, act == ActReset:
		return nil, true // never the generic row's action: this group's lines are not its rows
	}
	return nil, false
}

// quotaPanelLines draws the Quotas group (§9.2-§9.5) in width cells and
// gives the selected line's index among them.
func quotaPanelLines(s *settingsPage, t *quotaTable, sel, width int) ([]Line, int) {
	nameW := 18
	for _, r := range append(slices.Clip(t.Rows), t.Folded...) {
		nameW = max(nameW, Width(r.Name)+2)
	}
	const colW = 8
	var out []Line
	head := Line{S(RoleText, "   "), Seg{Text: Fit("Quotas", nameW), Role: RoleText, Bold: true}}
	for _, level := range quotaLevelsOrder {
		head = append(head, S(RoleMuted, Fit(level, colW)))
	}
	out = append(out, FitLine(head, width))
	lines := quotaLines(t, s.quotaOpen)
	selLine := 1
	for i, l := range lines {
		selected := i == sel
		if selected {
			selLine = len(out)
		}
		mark := planMark(false)
		switch {
		case selected && s.keys:
			mark = planMark(true)
		case selected:
			mark = Line{S(RoleMuted, GlyphSelect), S(RoleText, " ")}
		}
		row := append(Line{S(RoleText, " ")}, mark...)
		switch {
		case l.fold:
			text := fmt.Sprintf("%d without usage reader (enter shows them)", len(t.Folded))
			if t.FoldedSet > 0 {
				text = fmt.Sprintf("%d without usage reader (%d set)", len(t.Folded), t.FoldedSet)
			}
			row = append(row, S(RoleDim, text))
		case l.label:
			row = append(row, S(RoleDim, "no usage reader: kept, does nothing"))
		default:
			row = append(row, S(RoleText, Fit(l.row.Name, nameW)))
			for c, cell := range l.row.Cells {
				row = append(row, quotaCellSegs(s, cell, selected && s.keys && c == s.quotaCol, colW)...)
			}
			if l.row.Hint != "" {
				row = append(row, S(RoleDim, l.row.Hint))
			}
		}
		out = append(out, FitLine(row, width))
	}
	out = append(out, Line{})
	out = append(out, quotaWrap(S(RoleDim, quotaHelp), width)...)
	if t.Suggest != "" {
		out = append(out, quotaWrap(S(RoleDim, t.Suggest), width)...)
	}
	// the detail line, for the selected cell
	out = append(out, Line{}, Line{S(RoleText, " "), S(RoleLine, strings.Repeat(glyphHorizontal, max(0, width-2)))})
	if l := clamp(sel, 0, max(0, len(lines)-1)); len(lines) > 0 && lines[l].row != nil {
		c := lines[l].row.Cells[clamp(s.quotaCol, 0, 2)]
		detail := c.Key + " · " + c.Source
		switch {
		case c.Machine != "":
			detail += " · the machine value under it: " + c.Machine
		case c.Text == "·" || c.Style == quotaDim:
			detail += " · " + c.Resolved
		}
		out = append(out, quotaWrap(S(RoleText, detail), width)...)
	}
	if s.err != "" { // a refusal, in bold plain text (§9.5)
		out = append(out, quotaWrap(Seg{Text: s.err, Role: RoleText, Bold: true}, width)...)
	}
	return out, selLine
}

// quotaCellSegs is one cell, colW wide: the editor while it is edited, the
// selected one drawn as busmon draws a selected row (reverse without colour).
func quotaCellSegs(s *settingsPage, c quotaCell, selected bool, colW int) Line {
	text, role := c.Text, RoleText
	switch c.Style {
	case quotaDim:
		role = RoleDim
	case quotaMuted:
		role = RoleMuted
	}
	if s.edit != "" && s.edit == c.Key {
		text, role = s.text+"▏", RoleText
	}
	if selected {
		return Line{{Text: Fit(text, colW-2), Role: role, Sel: true}, S(RoleText, "  ")}
	}
	return Line{S(role, Fit(text, colW))}
}

// quotaWrap is seg wrapped to width, one space in.
func quotaWrap(seg Seg, width int) []Line {
	var b body
	b.join(wrapSpans([]mdSpan{{text: Preview(seg.Text), role: seg.Role, bold: seg.Bold}}, width-1, " ", " "))
	return b.Lines()
}
