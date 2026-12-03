package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/netbja/agent-bus-monitor/config"
	"github.com/netbja/agent-bus-monitor/dispatch"
	"github.com/netbja/agent-bus-monitor/internal/dispatchsvc"
	"github.com/netbja/agent-bus-monitor/internal/finedraw"
)

// quota-settings §9 (the Quotas table). The fixture: a Default hold set
// here, warn and drain at their defaults; openai with its own warn; anthropic
// with a drain of busmon's project's own; moonshot with none; google and xai
// with no usage reader, and deepseek with none and a hold set; an env-set
// Default warn only in quotaEnvFixture.
const quotaFixture = "[dispatch]\nquota_hold = 85\n\n[quota.openai]\nwarn = 80\n\n[quota.deepseek]\nhold = 90\n\n[project.agent-bus-monitor.quota.anthropic]\nhold = 92\n"

// quotaReadersFixture: the usage readers the table sees (quota.toml's), the
// host's own built-ins kept out (an empty PATH and HOME).
var quotaReadersFixture = map[string]bool{"anthropic": true, "openai": true, "moonshot": true, "local": true}

// quotaEnv is settingsEnv with a quota.toml naming quotaReadersFixture, and
// no built-in reader of the host found.
func quotaEnv(t *testing.T, cfg string, env map[string]string) func(string) string {
	t.Helper()
	empty := t.TempDir()
	t.Setenv("PATH", empty)
	t.Setenv("HOME", empty)
	if env == nil {
		env = map[string]string{}
	}
	env["AGENT_BUS_NO_UPDATE_CHECK"], env["HOME"] = "1", empty
	getenv := settingsEnv(t, cfg, "", env)
	toml := "[providers.anthropic]\nkind = \"claude\"\n\n[providers.openai]\nkind = \"codex\"\n\n[providers.moonshot]\nkind = \"kimi\"\n"
	if err := os.WriteFile(filepath.Join(getenv("XDG_CONFIG_HOME"), "agentbus", "quota.toml"), []byte(toml), 0o600); err != nil {
		t.Fatal(err)
	}
	return getenv
}

// quotaShell is the settings page open on the Quotas group, its keys focused.
func quotaShell(t *testing.T, getenv func(string) string) Model {
	t.Helper()
	var themed string
	m := press(t, settingsShell(t, getenv, &themed), 'C')
	for range slices.Index(settingsPageGroups, config.GroupQuotas) {
		m = press(t, m, tea.Key{Code: tea.KeyDown})
	}
	m = press(t, m, tea.Key{Code: tea.KeyRight})
	s := m.rd.top().set
	if s.groups[s.group].Group != config.GroupQuotas || !s.keys || s.groups[s.group].Quota == nil {
		t.Fatalf("not on the Quotas table: group %s keys %v", s.groups[s.group].Group, s.keys)
	}
	return m
}

func quotaTableOf(m Model) *quotaTable {
	s := m.rd.top().set
	return s.groups[s.group].Quota
}

func quotaRowNamed(t *testing.T, tb *quotaTable, name string) quotaRow {
	t.Helper()
	for _, r := range append(slices.Clip(tb.Rows), tb.Folded...) {
		if r.Name == name {
			return r
		}
	}
	t.Fatalf("no row %s", name)
	return quotaRow{}
}

func cellTexts(r quotaRow) string {
	return r.Cells[0].Text + " " + r.Cells[1].Text + " " + r.Cells[2].Text
}

// §9.2: the rows, the cells' text and style, the hints, the fold.
func TestQuotaTableModel(t *testing.T) {
	warnEnv, _ := config.Lookup("dispatch.quota_warn")
	getenv := quotaEnv(t, quotaFixture, map[string]string{warnEnv.Env: "80"})
	tb := quotaTableFor(getenv, settingRowsOf(getenv, config.GroupQuotas), "agent-bus-monitor", quotaReadersFixture)
	var names []string
	for _, r := range tb.Rows {
		names = append(names, r.Name)
	}
	if strings.Join(names, ",") != "Default,anthropic,moonshot,openai" {
		t.Fatalf("rows %v", names)
	}
	var folded []string
	for _, r := range tb.Folded {
		folded = append(folded, r.Name)
	}
	if strings.Join(folded, ",") != "google,xai,deepseek" || tb.FoldedSet != 1 {
		t.Fatalf("folded %v, %d set", folded, tb.FoldedSet)
	}
	def := quotaRowNamed(t, tb, "Default")
	if cellTexts(def) != "80 85 85" || def.Cells[0].Style != quotaMuted || def.Cells[0].Editable || def.Cells[1].Style != quotaDim || def.Cells[2].Style != quotaPlain {
		t.Fatalf("Default %+v", def.Cells)
	}
	if !strings.Contains(def.Hint, "← set here") || !strings.Contains(def.Hint, "set elsewhere: env") {
		t.Fatalf("Default hint %q", def.Hint)
	}
	openai := quotaRowNamed(t, tb, "openai")
	if cellTexts(openai) != "80 · ·" || openai.Cells[0].Style != quotaPlain || openai.Cells[1].Style != quotaDim || openai.Hint != "← overridden" {
		t.Fatalf("openai %+v %q", openai.Cells, openai.Hint)
	}
	if !strings.Contains(openai.Cells[2].Resolved, "· = 85, from Default") {
		t.Fatalf("openai hold resolved %q", openai.Cells[2].Resolved)
	}
	anth := quotaRowNamed(t, tb, "anthropic")
	if cellTexts(anth) != "· · 92" || anth.Cells[2].Style != quotaMuted || anth.Cells[2].Editable || anth.Cells[2].Machine != "·" || anth.Hint != "← overridden" {
		t.Fatalf("anthropic %+v %q", anth.Cells, anth.Hint)
	}
	if moon := quotaRowNamed(t, tb, "moonshot"); cellTexts(moon) != "· · ·" || moon.Hint != "" {
		t.Fatalf("moonshot %+v", moon)
	}
	if ds := quotaRowNamed(t, tb, "deepseek"); cellTexts(ds) != "· · 90" {
		t.Fatalf("deepseek %+v", ds)
	}
	for _, r := range append(slices.Clip(tb.Rows), tb.Folded...) {
		for _, c := range r.Cells {
			if c.Text == "0" {
				t.Fatalf("%s shows 0", c.Key)
			}
		}
	}
	if tb.Suggest != "" { // 80 / 85 / 85 here: the unset drain lowered to the hold
		if !strings.Contains(tb.Suggest, "drain and hold fire together at 85") {
			t.Fatalf("suggest %q", tb.Suggest)
		}
	} else {
		t.Fatal("no suggestion with drain and hold at 85")
	}
}

// settingRowsOf is the page's rows of group g.
func settingRowsOf(getenv func(string) string, g config.Group) []settingRow {
	for _, sg := range settingsGroups(getenv, settingsFlags{}, settingsPageGroups) {
		if sg.Group == g {
			return sg.Rows
		}
	}
	return nil
}

// §9.2: the Quotas group holds exactly the threshold keys, and Services none
// of them on the page.
func TestQuotasGroupOnThePage(t *testing.T) {
	getenv := quotaEnv(t, quotaFixture, nil)
	for _, r := range settingRowsOf(getenv, config.GroupServices) {
		if strings.HasPrefix(r.Key, "dispatch.quota_") || strings.HasPrefix(r.Key, "quota.") {
			t.Errorf("Services still lists %s", r.Key)
		}
	}
	var keys []string
	for _, r := range settingRowsOf(getenv, config.GroupQuotas) {
		keys = append(keys, r.Key)
	}
	for _, want := range []string{"dispatch.quota_warn", "dispatch.quota_drain", "dispatch.quota_hold", "quota.openai.warn", "quota.deepseek.hold"} {
		if !slices.Contains(keys, want) {
			t.Errorf("Quotas lacks %s: %v", want, keys)
		}
	}
	for _, k := range keys {
		if !strings.HasPrefix(k, "dispatch.quota_") && !strings.HasPrefix(k, "quota.") || k == "dispatch.quota_max_age" || k == "dispatch.quota_long_hold" {
			t.Errorf("Quotas holds %s", k)
		}
	}
}

// §9.6: the goldens, at 80 and 120 columns, dark and NO_COLOR, folded and
// unfolded, the openai warn cell selected.
func TestQuotaTableGoldens(t *testing.T) {
	pinLocal(t)
	for _, c := range []struct {
		name    string
		noColor bool
		w, h    int
		open    bool
	}{{"dark", false, 80, 30, false}, {"dark", false, 120, 34, false}, {"nocolor", true, 120, 34, false}, {"dark-unfolded", false, 120, 40, true}} {
		name := fmt.Sprintf("quota-table-%s-%dx%d.ansi", c.name, c.w, c.h)
		t.Run(name, func(t *testing.T) {
			withRendering(t, finedraw.ModeFine)
			withPalette(t, "dark", c.noColor, 1<<24)
			warnEnv, _ := config.Lookup("dispatch.quota_warn")
			m := quotaShell(t, quotaEnv(t, quotaFixture, map[string]string{warnEnv.Env: "80"}))
			m = step(t, m, tea.WindowSizeMsg{Width: c.w, Height: c.h})
			m = keys(t, m, kDown, kDown, kDown) // openai, the warn column
			if c.open {
				m = keys(t, m, kDown, kEnter, kUp)
			}
			m.paint = newPainter(th)
			checkGolden(t, name, m.View().Content+"\n")
		})
	}
}

// selectCell moves to row (0 Default) and column (0 warn).
func selectCell(t *testing.T, m Model, row, col int) Model {
	t.Helper()
	p := m.rd.top()
	p.sel, p.set.quotaCol = row, col
	return m
}

func pressAll(t *testing.T, m Model, ks ...any) Model {
	t.Helper()
	for _, k := range ks {
		m = press(t, m, k)
	}
	return m
}

var (
	kBack = tea.Key{Code: tea.KeyBackspace}
	kEsc_ = tea.Key{Code: tea.KeyEscape}
	kEnt  = tea.Key{Code: tea.KeyEnter}
)

// §9.3: a number written, then cleared by an empty input, by 0, by
// backspace and by d: each clear removes the key and shows ·.
func TestQuotaTableEditAndClear(t *testing.T) {
	getenv := quotaEnv(t, quotaFixture, nil)
	m := quotaShell(t, getenv)
	set := func() Model { // moonshot (row 2) hold := 91
		m = selectCell(t, m, 2, 2)
		return pressAll(t, m, kEnt, kBack, kBack, '9', '1', kEnt) // the editor starts with the cell's own value
	}
	m = set()
	if c := quotaRowNamed(t, quotaTableOf(m), "moonshot").Cells[2]; c.Text != "91" || !strings.Contains(configText(t, getenv), "hold = 91") {
		t.Fatalf("written: %+v\n%s", c, configText(t, getenv))
	}
	for name, clear := range map[string][]any{
		"empty input": {kEnt, kBack, kBack, kEnt},
		"0":           {kEnt, kBack, kBack, '0', kEnt},
		"backspace":   {kBack},
		"d":           {'d'},
	} {
		m = set()
		m = selectCell(t, m, 2, 2)
		m = pressAll(t, m, clear...)
		if c := quotaRowNamed(t, quotaTableOf(m), "moonshot").Cells[2]; c.Text != "·" || strings.Contains(configText(t, getenv), "hold = 91") {
			t.Fatalf("%s: %+v\n%s", name, c, configText(t, getenv))
		}
	}
	// a Default cell cleared returns to the registry's default
	m = selectCell(t, m, 0, 2)
	m = pressAll(t, m, 'd')
	if c := quotaRowNamed(t, quotaTableOf(m), "Default").Cells[2]; c.Text != "95" || c.Style != quotaDim {
		t.Fatalf("Default hold cleared: %+v", c)
	}
	// esc leaves the file as it was
	before := configText(t, getenv)
	m = selectCell(t, m, 2, 0)
	m = pressAll(t, m, kEnt, '7', kEsc_)
	if configText(t, getenv) != before || m.rd.top().set.edit != "" {
		t.Fatal("esc wrote, or left the editor open")
	}
}

// §9.3: a per-project cell and an env-set cell are not edited here.
func TestQuotaTableReadOnlyCells(t *testing.T) {
	warnEnv, _ := config.Lookup("dispatch.quota_warn")
	// busmon's project's own Default drain, besides the fixture's
	getenv := quotaEnv(t, quotaFixture+"\n[project.agent-bus-monitor]\ndispatch.quota_drain = 85\n", map[string]string{warnEnv.Env: "80"})
	m := quotaShell(t, getenv)
	before := configText(t, getenv)
	if c := quotaRowNamed(t, quotaTableOf(m), "Default").Cells[1]; c.Style != quotaMuted || c.Editable || c.Text != "85" {
		t.Fatalf("the project's Default drain: %+v", c)
	}
	for _, at := range [][2]int{{1, 2}, {0, 0}, {0, 1}} { // anthropic's project hold; the env's Default warn; the project's Default drain
		m = selectCell(t, m, at[0], at[1])
		m = pressAll(t, m, kEnt)
		if m.rd.top().set.edit != "" || !strings.Contains(m.ui.flash, "is set by") {
			t.Fatalf("cell %v opened an editor: flash %q", at, m.ui.flash)
		}
		m = pressAll(t, m, 'd')
		if configText(t, getenv) != before {
			t.Fatalf("cell %v cleared", at)
		}
	}
}

// §9.3 and foureyes on the spec: the checks before a write, each refusal one
// line naming the provider and each level's origin, the file unchanged.
func TestQuotaTableValidation(t *testing.T) {
	for _, c := range []struct {
		name, cfg string
		row, col  int
		typed     []any
		want      string
	}{
		{"its own row", "[quota.openai]\nwarn = 80\n", 3, 2, []any{'7', '0'}, "refused: openai warn 80 (own) > hold 70 (own)"},
		{"an inheriting provider", "[quota.openai]\nwarn = 92\n", 0, 2, []any{'9', '0'}, "refused: openai warn 92 (own) > hold 90 (Default)"},
		{"the project only", "[project.agent-bus-monitor]\ndispatch.quota_hold = 86\n", 0, 0, []any{'8', '8'}, "refused: Default warn 88 (Default) > hold 86 (Default)"},
		{"another project", "[project.other]\ndispatch.quota_hold = 86\n", 0, 0, []any{'8', '8'}, "refused for project other: Default warn 88"},
	} {
		t.Run(c.name, func(t *testing.T) {
			getenv := quotaEnv(t, c.cfg, nil)
			m := quotaShell(t, getenv)
			before := configText(t, getenv)
			m = selectCell(t, m, c.row, c.col)
			m = pressAll(t, m, kEnt)
			m.rd.top().set.text = ""
			m = pressAll(t, m, append(c.typed, kEnt)...)
			s := m.rd.top().set
			if !strings.Contains(s.err, c.want) {
				t.Fatalf("err %q, want %q", s.err, c.want)
			}
			if configText(t, getenv) != before {
				t.Fatal("a refused write changed config.toml")
			}
			if s.edit == "" {
				t.Fatal("the editor closed on a refusal")
			}
		})
	}
}

// §9.3: a break already on disk is shown with its hint, and does not block
// an unrelated edit.
func TestQuotaTableBrokenOnDisk(t *testing.T) {
	getenv := quotaEnv(t, "[quota.openai]\nwarn = 96\n", nil)
	m := quotaShell(t, getenv)
	if h := quotaRowNamed(t, quotaTableOf(m), "openai").Hint; h != "← order broken: the dispatcher uses the defaults" {
		t.Fatalf("hint %q", h)
	}
	m = selectCell(t, m, 2, 0) // moonshot warn
	m = pressAll(t, m, kEnt, '7', '0', kEnt)
	if s := m.rd.top().set; s.err != "" || !strings.Contains(configText(t, getenv), "[quota.moonshot]") {
		t.Fatalf("an unrelated edit refused: %q", s.err)
	}
}

// §9.3, §9.6: ←→ across the columns (← on the first back to the groups),
// ↑↓ across the rows and the fold line, enter on the fold line unfolds and
// on its label folds again; H on this page opens History.
func TestQuotaTableNavigation(t *testing.T) {
	m := quotaShell(t, quotaEnv(t, quotaFixture, nil))
	s := m.rd.top().set
	m = pressAll(t, m, tea.Key{Code: tea.KeyRight}, tea.Key{Code: tea.KeyRight}, tea.Key{Code: tea.KeyRight})
	if s = m.rd.top().set; s.quotaCol != 2 || !s.keys {
		t.Fatalf("→ col %d", s.quotaCol)
	}
	m = pressAll(t, m, tea.Key{Code: tea.KeyLeft}, tea.Key{Code: tea.KeyLeft})
	if s = m.rd.top().set; s.quotaCol != 0 || !s.keys {
		t.Fatalf("← col %d", s.quotaCol)
	}
	m = pressAll(t, m, tea.Key{Code: tea.KeyLeft})
	if s = m.rd.top().set; s.keys {
		t.Fatal("← on the first column did not go back to the groups")
	}
	m = pressAll(t, m, tea.Key{Code: tea.KeyRight})
	for range 10 {
		m = pressAll(t, m, tea.Key{Code: tea.KeyDown})
	}
	n := len(quotaTableOf(m).Rows)
	if p := m.rd.top(); p.sel != n { // the fold line, the last while folded
		t.Fatalf("sel %d, the fold line is %d", p.sel, n)
	}
	m = pressAll(t, m, kEnt)
	if s = m.rd.top().set; !s.quotaOpen {
		t.Fatal("enter on the fold line did not unfold")
	}
	if got := len(quotaLines(quotaTableOf(m), true)); got != n+1+3 {
		t.Fatalf("unfolded lines %d", got)
	}
	m = pressAll(t, m, kEnt) // on the label now
	if s = m.rd.top().set; s.quotaOpen {
		t.Fatal("enter on the label did not fold")
	}
	m = pressAll(t, m, 'H')
	if m.rd.top().kind == ovSettings {
		t.Fatal("H did not leave for History")
	}
}

// §9.4: the suggestion only when two Default levels are equal; never a write.
func TestQuotaTableSuggestion(t *testing.T) {
	for cfg, want := range map[string]string{
		"":                              "", // the defaults are 80/90/95 now (quota-default-thresholds)
		"[dispatch]\nquota_hold = 85\n": "drain and hold fire together at 85",
		"[dispatch]\nquota_warn = 85\nquota_drain = 85\n": "warn and drain fire together at 85",
		"[dispatch]\nquota_warn = 80\nquota_drain = 90\n": "",
	} {
		getenv := quotaEnv(t, cfg, nil)
		tb := quotaTableFor(getenv, settingRowsOf(getenv, config.GroupQuotas), "agent-bus-monitor", quotaReadersFixture)
		if want == "" && tb.Suggest != "" || want != "" && !strings.Contains(tb.Suggest, want) {
			t.Errorf("%q: suggest %q, want %q", cfg, tb.Suggest, want)
		}
		if cfg == "" {
			if _, err := os.Stat(config.Path(getenv)); err == nil {
				t.Error("the suggestion wrote config.toml")
			}
		}
	}
}

// §9.5: the table's roles: the accent only on the selected row's mark; dim
// for ·, the hints, the help, the suggestion and the fold line; muted for
// values set elsewhere; the refusal bold plain text, never RoleError.
func TestQuotaTablePalette(t *testing.T) {
	warnEnv, _ := config.Lookup("dispatch.quota_warn")
	m := quotaShell(t, quotaEnv(t, quotaFixture, map[string]string{warnEnv.Env: "80"}))
	s := m.rd.top().set
	s.err = "refused: x"
	lines, _ := quotaPanelLines(s, quotaTableOf(m), 3, 120)
	accents := 0
	for _, l := range lines {
		for _, seg := range l {
			text := strings.TrimSpace(seg.Text)
			switch {
			case seg.Role == RoleAccent:
				accents++
				if text != GlyphSelect {
					t.Errorf("accent on %q", seg.Text)
				}
			case seg.Role == RoleError || seg.Role == RoleAttention:
				t.Errorf("%v on %q", seg.Role, seg.Text)
			case text == "·" || strings.HasPrefix(text, "←") || strings.HasPrefix(text, "% of") || strings.HasPrefix(text, "suggested") || strings.Contains(text, "without usage reader"):
				if seg.Role != RoleDim {
					t.Errorf("%q in %v, want dim", seg.Text, seg.Role)
				}
			case text == "refused: x":
				if seg.Role != RoleText || !seg.Bold {
					t.Errorf("refusal %+v", seg)
				}
			}
		}
	}
	if accents != 1 {
		t.Fatalf("%d accents", accents)
	}
}

// reviewer-codex on quota-table-build: two busmon writing at once. With warn
// 80, drain following it and hold 100, one sets warn 95 and the other hold 90:
// each passes alone, both together break the order. The check runs under
// config.toml's lock on the file as it is then, so the second refuses and the
// file stays in order, whichever goes first.
func TestQuotaTableConcurrentWrites(t *testing.T) {
	for range 10 {
		getenv := quotaEnv(t, "[dispatch]\nquota_warn = 80\nquota_hold = 100\n", nil)
		writes := []func() error{
			quotaWriteFunc(getenv, "agent-bus-monitor", "dispatch.quota_warn", 95.0),
			quotaWriteFunc(getenv, "agent-bus-monitor", "dispatch.quota_hold", 90.0),
		}
		errs := make([]error, 2)
		var wg sync.WaitGroup
		for i, w := range writes {
			wg.Add(1)
			go func() { defer wg.Done(); errs[i] = w() }()
		}
		wg.Wait()
		refused := 0
		for _, err := range errs {
			var r *config.RefusedError
			switch {
			case err == nil:
			case errors.As(err, &r) && strings.HasPrefix(r.Why, "refused"):
				refused++
			default:
				t.Fatalf("an error not a refusal: %v", err)
			}
		}
		f := config.Load(config.Path(getenv), "config.toml")
		th := dispatchsvc.ThresholdsFrom(f, nil, "agent-bus-monitor")
		if _, _, ok := th.Defaults(); !ok || refused != 1 {
			t.Fatalf("refused %d, defaults in order %v:\n%s", refused, ok, configText(t, getenv))
		}
	}
}

// reviewer-codex on quota-default-thresholds r1: the drain's help says what
// an unset drain is, with examples that hold against dispatch.UnsetDrain.
func TestQuotaDrainHelpSaysTheUnsetDrain(t *testing.T) {
	h := settingHelps["dispatch.quota_drain"]
	if strings.Contains(h, "follows the warning") || !strings.Contains(h, "unset, it is 90, raised to the warning and lowered to the hold") {
		t.Fatalf("help %q", h)
	}
	for ex, want := range map[string]float64{"warn 80, hold 95: 90": dispatch.UnsetDrain(80, 95), "warn 95 alone: 95": dispatch.UnsetDrain(95, 95), "hold 85 alone: 85": dispatch.UnsetDrain(80, 85)} {
		if !strings.Contains(h, ex) || !strings.HasSuffix(ex, ": "+quotaNumber(want)) {
			t.Errorf("example %q: UnsetDrain gives %v", ex, want)
		}
	}
	if p := quotaSettingHelp(config.QuotaProviderKey("openai", "drain")); !strings.Contains(p, "0: 90, raised to its warning and lowered to its hold") || strings.Contains(p, "0 uses the default") {
		t.Fatalf("provider drain help %q", p)
	}
	if p := quotaSettingHelp(config.QuotaProviderKey("openai", "warn")); !strings.Contains(p, "0 uses the default (dispatch.quota_warn)") {
		t.Fatalf("provider warn help %q", p)
	}
}
