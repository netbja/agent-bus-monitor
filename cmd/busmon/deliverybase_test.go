package main

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/netbja/agent-bus-monitor/baseoffer"
	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/config"
)

const baseTpl = "name = \"demo\"\nworking_dir = \"/w\"\n\n[[tabs]]\nname = \"coder\"\ncommand = \"x\"\n"

// baseEnv is an environment with config.toml cfg and, when tpl is set, the
// demo project's template; its paths.
func baseEnv(t *testing.T, cfg, tpl string, extra map[string]string) (func(string) string, string) {
	t.Helper()
	all := map[string]string{"HOME": t.TempDir(), "XDG_STATE_HOME": t.TempDir()}
	for k, v := range extra {
		all[k] = v
	}
	getenv := settingsEnv(t, cfg, "", all)
	dir := filepath.Join(getenv("XDG_CONFIG_HOME"), "agentbus", "projects")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "demo.toml")
	if tpl != "" {
		if err := os.WriteFile(path, []byte(tpl), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return getenv, path
}

func baseRows(getenv func(string) string, project string) (rows []settingRow) {
	for _, g := range projectBaseRows(settingsGroups(getenv, settingsFlags{}, []config.Group{config.GroupServices}), getenv, project) {
		for _, r := range g.Rows {
			if r.Key == "delivery.base" || r.Key == projectBaseKey {
				rows = append(rows, r)
			}
		}
	}
	return rows
}

// delivery-base-ui §2: with a project, its own row (its base and source)
// above the machine's, relabelled; the machine's notes a template that
// overrides it; without a project, the machine's alone.
func TestProjectBaseRows(t *testing.T) {
	getenv, tpl := baseEnv(t, "[delivery]\nbase = \"trunk\"\n", "", nil)
	if rows := baseRows(getenv, ""); len(rows) != 1 || rows[0].Key != "delivery.base" || rows[0].Label != "Delivery base, projects without their own" || rows[0].Value != "trunk" {
		t.Fatalf("no project: %+v", rows)
	}
	rows := baseRows(getenv, "demo")
	if len(rows) != 2 || rows[0].Key != projectBaseKey || rows[0].Value != "trunk" || rows[0].Source != "the machine's (config.toml)" || !strings.Contains(settingHelp(rows[0]), "no template") {
		t.Fatalf("no template: %+v", rows)
	}
	if err := os.WriteFile(tpl, []byte(baseTpl), 0o600); err != nil {
		t.Fatal(err)
	}
	rows = baseRows(getenv, "demo")
	if rows[0].Value != "trunk" || !strings.Contains(settingHelp(rows[0]), "enter writes a [delivery] base") || rows[1].Note != "" {
		t.Fatalf("a template with no base: %+v", rows)
	}
	if err := os.WriteFile(tpl, []byte(strings.Replace(baseTpl, "\n\n[[tabs]]", "\n\n[delivery]\nbase = \"dev\"\n\n[[tabs]]", 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	rows = baseRows(getenv, "demo")
	if rows[0].Value != "dev" || rows[0].Source != "template "+tpl || rows[1].Value != "trunk" || rows[1].Note != "this project uses its template's dev" {
		t.Fatalf("the template's base: %+v", rows)
	}
	if err := os.WriteFile(tpl, []byte("[delivery]\nbase = \"a..b\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if rows = baseRows(getenv, "demo"); rows[0].Value != "unknown" || !strings.Contains(settingHelp(rows[0]), "not a valid branch name") {
		t.Fatalf("a broken template: %+v", rows)
	}
}

// baseFake records the audit lines.
type baseFake struct {
	*fakeWriter
	mu     sync.Mutex
	audits []bus.AuditEntry
}

func (f *baseFake) AuditAfter(_ context.Context, e bus.AuditEntry) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.audits = append(f.audits, e)
}

func baseShell(t *testing.T, env func(string) string, ancestor string) (Model, *baseFake) {
	t.Helper()
	m := mreadyShell(t, 120, 40)
	f := &baseFake{fakeWriter: &fakeWriter{}}
	m.cfg.w, m.cfg.getenv, m.cfg.project, m.cfg.self = f, env, "demo", "charlie"
	m.cfg.ancestor = func(context.Context) (string, error) { return ancestor, nil }
	return m, f
}

func tplText(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

var (
	keyR = tea.Key{Code: tea.KeyRight}
	keyL = tea.Key{Code: tea.KeyLeft}
	keyE = tea.Key{Code: tea.KeyEscape}
)

// §4: several candidates, none chosen: y writes nothing; ←→ picks one and
// its diff shows; y writes only the branch picked, the audit line follows,
// and the offer goes.
func TestBaseOfferDialogSeveral(t *testing.T) {
	getenv, tpl := baseEnv(t, "", baseTpl, nil)
	m, f := baseShell(t, getenv, "")
	m.snap.baseOffer = &baseoffer.Offer{Project: "demo", Base: "main", Source: "default", Ahead: []baseoffer.Ahead{{Branch: "dev", Count: 38}, {Branch: "develop", Count: 4}}}
	m.refresh()
	if r, ok := m.nowRowByKey(nowBaseKey); !ok || r.Section != nowNeedsYou || !strings.Contains(r.Phrase, "origin/dev is 38 commits ahead of main, origin/develop 4: deliver to which?") { // Now's row (For you's before busmon-future §4.3)
		t.Fatalf("row %q", r.Phrase)
	}
	m = run(t, m, m.openBaseOffer())
	d := m.ui.base
	if d == nil || d.sel != -1 || d.plan != nil {
		t.Fatalf("none chosen: %+v", d)
	}
	m = keys(t, m, 'y')
	if m.ui.base == nil || tplText(t, tpl) != baseTpl {
		t.Fatal("y with nothing chosen wrote")
	}
	m = keys(t, m, keyR)
	if m.ui.base.sel != 0 || m.ui.base.plan == nil || m.ui.base.plan.New != "dev" {
		t.Fatalf("→ picks dev: %+v", m.ui.base)
	}
	if text := plainLines(m.baseDialogLines(84)); !strings.Contains(text, "+base = \"dev\"") {
		t.Fatalf("the diff:\n%s", text)
	}
	m = keys(t, m, keyR)
	if m.ui.base.plan.New != "develop" {
		t.Fatalf("→ again: %+v", m.ui.base.plan)
	}
	m, cmd := pressCmd(t, m, 'y')
	if m.ui.base == nil || !m.ui.base.busy || cmd == nil {
		t.Fatalf("y: writing: %+v", m.ui.base)
	}
	m = run(t, m, cmd)
	if m.ui.base != nil || !strings.Contains(tplText(t, tpl), "[delivery]\nbase = \"develop\"\n") || m.snap.baseOffer != nil {
		t.Fatalf("y: dialog %v\n%s", m.ui.base, tplText(t, tpl))
	}
	if len(f.audits) != 1 || f.audits[0].Detail != "none → develop" || f.audits[0].Actor != "charlie" || f.audits[0].Action != "delivery-base" {
		t.Fatalf("audit %+v", f.audits)
	}
}

// One candidate: planned at once; Esc writes nothing; n dismisses it for that
// set of branches only, kept in offers.json.
func TestBaseOfferDialogOneAndDismiss(t *testing.T) {
	getenv, tpl := baseEnv(t, "", baseTpl, nil)
	m, f := baseShell(t, getenv, "")
	one := &baseoffer.Offer{Project: "demo", Base: "main", Source: "default", Ahead: []baseoffer.Ahead{{Branch: "dev", Count: 3}}}
	m.snap.baseOffer = one
	m = run(t, m, m.openBaseOffer())
	if m.ui.base == nil || m.ui.base.plan == nil || m.ui.base.plan.New != "dev" {
		t.Fatalf("one candidate planned: %+v", m.ui.base)
	}
	m = keys(t, m, keyE)
	if m.ui.base != nil || tplText(t, tpl) != baseTpl {
		t.Fatal("esc wrote")
	}
	m = run(t, m, m.openBaseOffer())
	m = keys(t, m, 'n')
	if m.ui.base != nil || m.snap.baseOffer != nil || tplText(t, tpl) != baseTpl || len(f.audits) != 0 {
		t.Fatal("n wrote, or kept the row")
	}
	path := offersPath("demo", getenv)
	if d := loadDismissed(path); !d[`demo:["dev"]`] || len(d) != 1 {
		t.Fatalf("dismissed %v", d)
	}
	both := baseoffer.Offer{Project: "demo", Ahead: []baseoffer.Ahead{{Branch: "dev"}, {Branch: "develop"}}}
	if d := loadDismissed(path); d[both.Key()] {
		t.Fatal("a dismissal of {dev} hides {dev, develop}")
	}
	if err := dismissOffer(path, both.Key()); err != nil {
		t.Fatal(err)
	}
	if d := loadDismissed(path); !d[`demo:["dev","develop"]`] || !d[`demo:["dev"]`] {
		t.Fatalf("both kept: %v", d)
	}
}

// The person's act only: an agent's busmon opens no dialog and writes
// nothing.
func TestBaseOfferRefusesAnAgent(t *testing.T) {
	getenv, tpl := baseEnv(t, "", baseTpl, map[string]string{"AGENT_BUS_AGENT": "coder"})
	m, _ := baseShell(t, getenv, "")
	m.snap.baseOffer = &baseoffer.Offer{Project: "demo", Base: "main", Source: "default", Ahead: []baseoffer.Ahead{{Branch: "dev", Count: 3}}}
	m = run(t, m, m.openBaseOffer())
	if m.ui.base != nil || !m.ui.flashErr || !strings.Contains(m.ui.flash, "not coder's") {
		t.Fatalf("dialog %v flash %q", m.ui.base, m.ui.flash)
	}
	getenv, tpl = baseEnv(t, "", baseTpl, nil)
	m, _ = baseShell(t, getenv, "agent-bus-monitor/coder")
	m.snap.baseOffer = &baseoffer.Offer{Project: "demo", Base: "main", Source: "default", Ahead: []baseoffer.Ahead{{Branch: "dev", Count: 3}}}
	m = run(t, m, m.openBaseOffer())
	if m.ui.base != nil || tplText(t, tpl) != baseTpl {
		t.Fatal("under an agent")
	}
}

// offerFake is a bus reader with the broker's time.
type offerFake struct {
	busReader
	at  time.Time
	err error
}

func (f offerFake) ServerTime(context.Context) (time.Time, error) { return f.at, f.err }

// readBaseOffer judges the record just read at the broker's time; a record
// that could not be read, or no broker time, gives the reader none; a
// reader's error or none withdraws the row.
func TestReadBaseOffer(t *testing.T) {
	at := time.UnixMilli(5_000_000)
	var got *bus.MergeQueueRecord
	var when time.Time
	offer := &baseoffer.Offer{Project: "demo"}
	var ret *baseoffer.Offer
	var retErr error
	st := &shared{baseOfferOf: func(_ context.Context, rec *bus.MergeQueueRecord, now time.Time) (*baseoffer.Offer, error) {
		got, when = rec, now
		return ret, retErr
	}}
	st.mergeQ, st.mergeQRead = bus.MergeQueueRecord{ItemsAt: 7, AttemptedAt: 7}, true
	ret = offer
	readBaseOffer(context.Background(), offerFake{at: at}, st)
	if got == nil || got.ItemsAt != 7 || !when.Equal(at) || st.baseOffer != offer {
		t.Fatalf("read: %+v %v %v", got, when, st.baseOffer)
	}
	readBaseOffer(context.Background(), offerFake{err: errors.New("down")}, st)
	if got != nil {
		t.Fatal("no broker time: a record passed")
	}
	st.mergeQErr = "the merge queue could not be read"
	readBaseOffer(context.Background(), offerFake{at: at}, st)
	if got != nil {
		t.Fatal("an unread record passed")
	}
	ret = nil
	readBaseOffer(context.Background(), offerFake{at: at}, st)
	if st.baseOffer != nil {
		t.Fatal("none: the row stays")
	}
	ret, retErr = offer, errors.New("git failed")
	readBaseOffer(context.Background(), offerFake{at: at}, st)
	if st.baseOffer != nil {
		t.Fatal("an error: the row stays")
	}
}

// The page's two rows with their sources, the project's selected, and the
// dialog's diff: a golden each (delivery-base-ui §6), the temp dirs named.
func TestDeliveryBaseGoldens(t *testing.T) {
	getenv, tpl := baseEnv(t, "[delivery]\nbase = \"trunk\"\n", strings.Replace(baseTpl, "\n\n[[tabs]]", "\n\n[delivery]\nbase = \"dev\"\n\n[[tabs]]", 1), nil)
	set := &settingsPage{groups: projectBaseRows(settingsGroups(getenv, settingsFlags{}, settingsPageGroups), getenv, "demo"), loaded: true, keys: true}
	sel := -1
	for gi, g := range set.groups {
		for ri, r := range g.Rows {
			if r.Key == projectBaseKey {
				set.group, sel = gi, ri
			}
		}
	}
	if sel < 0 {
		t.Fatal("no project row")
	}
	name := func(s string) string { // the temp dir named, each line's padding (its length's) cut
		lines := strings.Split(strings.ReplaceAll(s, filepath.Dir(tpl), "<projects>"), "\n")
		for i := range lines {
			lines[i] = strings.TrimRight(lines[i], " ")
		}
		return strings.Join(lines, "\n")
	}
	lines := settingsBody(set, sel, 400) // wide: the temp path never wraps, so the golden does not depend on its length
	checkGolden(t, "delivery-base-settings.txt", name(plainLines(lines)))

	getenv, _ = baseEnv(t, "", baseTpl, nil)
	m, _ := baseShell(t, getenv, "")
	m.snap.baseOffer = &baseoffer.Offer{Project: "demo", Base: "main", Source: "default", Ahead: []baseoffer.Ahead{{Branch: "dev", Count: 38}, {Branch: "develop", Count: 4}}}
	m = run(t, m, m.openBaseOffer())
	m = keys(t, m, keyR)
	text := plainLines(m.baseDialogLines(84)) + "\n" + m.ui.base.hint() + "\n"
	checkGolden(t, "delivery-base-dialog.txt", strings.ReplaceAll(text, filepath.Join(getenv("XDG_CONFIG_HOME"), "agentbus", "projects"), "<projects>"))
}

// localBaseOfferOf leaves out an offer the person dismissed, for that set of
// branches only: one branch more brings it back.
func TestLocalBaseOfferLeavesOutTheDismissed(t *testing.T) {
	repo := t.TempDir()
	git := func(args ...string) {
		t.Helper()
		c := exec.Command("git", append([]string{"-C", repo}, args...)...)
		c.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
		if out, err := c.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	git("init", "-q")
	git("commit", "-q", "--allow-empty", "-m", "a")
	git("update-ref", "refs/remotes/origin/main", "HEAD")
	git("commit", "-q", "--allow-empty", "-m", "b")
	git("update-ref", "refs/remotes/origin/dev", "HEAD")
	getenv, _ := baseEnv(t, "", strings.Replace(baseTpl, `"/w"`, `"`+repo+`"`, 1), nil)
	read := localBaseOfferOf("demo", getenv)
	ctx := context.Background()
	o, err := read(ctx, nil, time.Now())
	if err != nil || o == nil || o.Key() != `demo:["dev"]` {
		t.Fatalf("offered: %+v %v", o, err)
	}
	if err := dismissOffer(offersPath("demo", getenv), o.Key()); err != nil {
		t.Fatal(err)
	}
	if o, err = read(ctx, nil, time.Now()); err != nil || o != nil {
		t.Fatalf("dismissed, still offered: %+v %v", o, err)
	}
	git("update-ref", "refs/remotes/origin/develop", "HEAD")
	if o, err = read(ctx, nil, time.Now()); err != nil || o == nil || o.Key() != `demo:["dev","develop"]` {
		t.Fatalf("a branch more: %+v %v", o, err)
	}
}

// foureyes on r1: y checks the refusal again, the dialog having been open a
// while: an agent's environment by then writes nothing, the dialog closed,
// the refusal said.
func TestBaseWriteChecksTheRefusalAgain(t *testing.T) {
	env := map[string]string{}
	getenv, tpl := baseEnv(t, "", baseTpl, nil)
	m, f := baseShell(t, func(k string) string {
		if v, ok := env[k]; ok {
			return v
		}
		return getenv(k)
	}, "")
	m.snap.baseOffer = &baseoffer.Offer{Project: "demo", Base: "main", Source: "default", Ahead: []baseoffer.Ahead{{Branch: "dev", Count: 3}}}
	m = run(t, m, m.openBaseOffer())
	if m.ui.base == nil || m.ui.base.plan == nil {
		t.Fatal("no dialog")
	}
	env["AGENT_BUS_AGENT"] = "coder"
	m, cmd := pressCmd(t, m, 'y')
	m = run(t, m, cmd)
	if m.ui.base != nil || !m.ui.flashErr || !strings.Contains(m.ui.flash, "not coder's") || tplText(t, tpl) != baseTpl || len(f.audits) != 0 {
		t.Fatalf("dialog %v flash %q audits %v\n%s", m.ui.base, m.ui.flash, f.audits, tplText(t, tpl))
	}
}
