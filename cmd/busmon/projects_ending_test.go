package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/internal/bustest"
	"github.com/netbja/agent-bus-monitor/internal/life"
	"github.com/netbja/agent-bus-monitor/internal/testredis"
)

// project-admin §2.3, the delete's row: in each state of this machine the panel
// says, before the name is typed, what the delete then does with the files, in
// the words of busmon --delete, whatever the two options; it lists files only
// when they go (foureyes, F1).
func TestTheDeletePanelSaysWhatTheDeleteDoes(t *testing.T) {
	const idX, idY = "0123456789abcdef0123456789abcde1", "f123456789abcdef0123456789abcde2"
	const here, there = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	ours := life.Copy{ID: idX, Copy: here, Broker: "here:1"}
	for name, st := range map[string]struct {
		mark   *life.Mark
		served bool
		says   string // "" for nothing
		goes   bool
	}{
		"ours":                      {mark: &life.Mark{Copy: ours}, goes: true},
		"ours, with a copy earlier": {mark: &life.Mark{Copy: ours, Earlier: []life.Copy{{ID: idX, Copy: there, Broker: "other:1"}}}, says: "old may still be alive on other:1"},
		"moved":                     {mark: &life.Mark{Copy: life.Copy{ID: idX, Copy: there, Broker: "other:1"}}, says: "of the copy of old on other:1: they stay"},
		"another's":                 {mark: &life.Mark{Copy: life.Copy{ID: idY, Copy: there, Broker: "other:1"}}, says: "of another life of old, " + idY + ": they stay"},
		"free, served":              {served: true, says: "no mark proves that this machine's files under the name old are this life's", goes: true},
		"free, not served":          {says: "this machine has not served this life of old"},
	} {
		for _, options := range []bool{true, false} {
			t.Run(name+map[bool]string{true: "", false: ", options off"}[options], func(t *testing.T) {
				testredis.Configure(t)
				c, err := bustest.Connect("")
				if err != nil {
					t.Fatal(err)
				}
				ctx := context.Background()
				clean := func() {
					if ks, err := bus.ProjectKeys(ctx, bus.OnRedis(c), "old"); err == nil && len(ks) > 0 {
						c.Del(ctx, ks...)
					}
				}
				clean()
				t.Cleanup(func() { clean(); c.Close() })
				state := t.TempDir()
				t.Setenv("XDG_STATE_HOME", state)
				t.Setenv("XDG_CONFIG_HOME", t.TempDir())
				t.Setenv("XDG_CACHE_HOME", t.TempDir())
				if err := errors.Join(c.Set(ctx, bus.ProjectIDKey("old"), idX, 0).Err(), c.Set(ctx, bus.ProjectCopyKey("old"), here, 0).Err(),
					c.HSet(ctx, "old:board", "t", "{}").Err()); err != nil {
					t.Fatal(err)
				}
				dir := filepath.Join(state, "agentbus", "old")
				if err := os.MkdirAll(dir, 0o700); err != nil {
					t.Fatal(err)
				}
				if st.mark != nil {
					b, _ := json.Marshal(st.mark)
					if err := os.WriteFile(filepath.Join(dir, "life"), b, 0o600); err != nil {
						t.Fatal(err)
					}
				}
				if st.served {
					if err := os.MkdirAll(filepath.Join(dir, "history", idX), 0o700); err != nil {
						t.Fatal(err)
					}
				}
				f := newFilesWorld(t)
				f.m.cfg.settings.DeleteFiles, f.m.cfg.settings.DeleteBackups = options, options
				src := *f.m.cfg.admin
				src.ending = realAdminSource(bus.OnRedis(c), os.Getenv).ending
				src.remove = func(ctx context.Context, p string) deleteResult {
					r, err := deleteProjectNow(ctx, bus.OnRedis(c), p, func(string) ([]string, error) { return nil, nil })
					return deleteResult{project: p, keys: r.keys, left: r.left, stays: r.stays, says: r.says, name: r.name, err: err}
				}
				f.m.cfg.admin = &src
				f.selectRow(t, "old")
				f.press(t, 'd')
				if f.m.ui.del == nil {
					t.Fatalf("no panel: %s", f.m.ui.flash)
				}
				panel := linesPlain(f.m.deletePanelLines(1000))
				if d := f.m.ui.del; (d.says == "") != (st.says == "") {
					t.Errorf("it says %q", d.says)
				}
				if !strings.Contains(panel, st.says) {
					t.Errorf("the panel does not say %q:\n%s", st.says, panel)
				}
				if lists := strings.Contains(panel, "also deleted (settings)"); lists != (st.goes && options) {
					t.Errorf("the panel lists files: %v\n%s", lists, panel)
				}
				f.press(t, 'n')
				for _, r := range "old" {
					f.press(t, r)
				}
				f.press(t, tea.Key{Code: tea.KeyEnter})
				if left, err := bus.ProjectKeys(ctx, bus.OnRedis(c), "old"); err != nil || len(left) != 0 {
					t.Fatalf("the keys: %v %v", left, err)
				}
				if gone(f.tmpl) != (st.goes && options) || gone(f.wt) != (st.goes && options) || gone(f.old) != (st.goes && options) {
					t.Errorf("template gone %v, worktree gone %v, backup gone %v", gone(f.tmpl), gone(f.wt), gone(f.old))
				}
			})
		}
	}
}

// Whose files they are cannot be told: the delete would refuse, so no panel
// opens and nothing is listed.
func TestTheDeletePanelNeedsTheLook(t *testing.T) {
	f := newFilesWorld(t)
	src := *f.m.cfg.admin
	src.ending = func(context.Context, string) (string, bool, error) {
		return "", false, errors.New("the mark cannot be read")
	}
	f.m.cfg.admin = &src
	f.selectRow(t, "old")
	f.press(t, 'd')
	if f.m.ui.del != nil || f.m.ui.flash != "the mark cannot be read: nothing deleted" || !f.m.ui.flashErr {
		t.Fatalf("%+v %q", f.m.ui.del, f.m.ui.flash)
	}
}
