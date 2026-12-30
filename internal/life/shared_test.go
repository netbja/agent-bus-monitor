package life

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/redis/go-redis/v9"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/projfiles"
)

// security, S1: the folder of a project named as one of KeptNames holds every
// project's files. Whatever closes that project or takes its name moves none of
// them; what is its own by an id, or by its whole name, still goes.
func TestAProjectNamedAsASharedFolderMovesNobodysFiles(t *testing.T) {
	ctx := context.Background()
	older := func(t *testing.T, h Here, c *redis.Client) Seen {
		set(t, c, h, bus.Life{}, true) // a mistyped --project
		return look(t, h, c)
	}
	paths := map[string]func(t *testing.T, h Here, c *redis.Client) error{
		"a delete": func(t *testing.T, h Here, c *redis.Client) error {
			d := older(t, h, c).Deleting()
			if !d.Owns() {
				t.Error("not its owner: the case tests nothing")
			}
			return errors.Join(d.Begin(ctx), d.Gone(ctx))
		},
		"a restore in its place": func(t *testing.T, h Here, c *redis.Client) error {
			set(t, c, h, bus.Life{ID: idX, Copy: copyA}, true)
			marked(t, h, Mark{Copy: Copy{idX, copyA, "a:1"}})
			r, err := h.Restoring(ctx, busOf(t, c, h), idY, false, idle)
			if err != nil {
				return err
			}
			if err := r.Begin(ctx); err != nil {
				return err
			}
			set(t, c, h, bus.Life{ID: idY, Copy: copyB}, true)
			_, err = r.Taken(ctx, func() error { return nil })
			gone(t, h.dir("history", idX))
			return err
		},
		"past close": func(t *testing.T, h Here, c *redis.Client) error {
			marked(t, h, Mark{Copy: Copy{idX, copyA, "a:1"}})
			f, err := h.Find(idX)
			if err != nil {
				return err
			}
			_, err = h.Close(ctx, f)
			gone(t, h.dir("history", idX))
			return err
		},
		"a take": func(t *testing.T, h Here, c *redis.Client) error {
			set(t, c, h, bus.Life{ID: idX, Copy: copyA}, true)
			if err := os.RemoveAll(h.dir("history", idX)); err != nil { // never served here
				return err
			}
			s := look(t, h, c)
			if s.State != Free || s.Served() {
				t.Errorf("%s, served %v: nothing is set apart", s.State, s.Served())
			}
			return s.Go(ctx, true, idle)
		},
	}
	for _, name := range KeptNames {
		for what, act := range paths {
			t.Run(name+"/"+what, func(t *testing.T) {
				_, c, _ := world(t)
				h := machine(t, name)
				t.Cleanup(func() {
					if ks, err := bus.ProjectKeys(ctx, bus.OnRedis(c), name); err == nil && len(ks) > 0 {
						c.Del(ctx, ks...)
					}
				})
				others := map[string]string{
					h.dir("demo-dispatch.log"):           "demo's log",
					h.dir("demo.log"):                    "demo's rules log",
					h.dir("demo", "foureyes", "r.env"):   "demo's password",
					h.dir("staging", "v1", "agentbus"):   "an update",
					h.root("demo", "run.json"):           "demo's run",
					h.root("reviewer-auth", "demo", "x"): "demo's too",
					h.root("logs", "demo-missions.log"):  "demo's too",
					h.root("codex-rules", "demo.log"):    "demo's too",
					h.root("updates", "check.json"):      "agent-bus's",
				}
				tree, entry := h.dir("change", "integration"), filepath.Join(t.TempDir(), "repo", ".git", "worktrees", "integration")
				others[h.dir("history", "status-2026-12-01.jsonl")] = "an older build's"
				others[filepath.Join(tree, ".git")] = "gitdir: " + entry + "\n"
				others[filepath.Join(entry, "gitdir")] = filepath.Join(tree, ".git") + "\n"
				others[filepath.Join(entry, "HEAD")] = "ref: refs/heads/mission/change\n"
				for f, text := range others {
					put(t, f, text)
				}
				if w, why := projfiles.Linked(h.dir(), tree); why != "" {
					t.Fatalf("%+v is no worktree: %s", w, why)
				}
				put(t, h.dir("history", idX, "cmd.jsonl"), "talk")
				if what == "a delete" { // an archive would make it another's
					if err := os.RemoveAll(h.dir("history", idX)); err != nil {
						t.Fatal(err)
					}
				}
				own := h.root("logs", name+"-dispatch.log")
				put(t, own, "its own log")
				if err := act(t, h, c); err != nil {
					t.Fatal(err)
				}
				for f, text := range others {
					has(t, f, text)
				}
				gone(t, own)
				if moved, _ := filepath.Glob(h.dir("past", "*", "logs", name+"-dispatch.log")); len(moved) != 1 {
					t.Errorf("its own log went to %v", moved)
				}
			})
		}
	}
}

// security, S3: the question the person answers prints the mark's brokers.
func TestTheMarksBrokersArePlainText(t *testing.T) {
	h := machine(t, "demo")
	marked(t, h, Mark{Copy: Copy{idX, copyA, "a:1\n\x1b[2Jclosed"}, Earlier: []Copy{{idX, copyB, "b:1\r\x1b[A"}}})
	m := markOf(t, h)
	if m.Broker != "a:1 [2Jclosed" || m.Earlier[0].Broker != "b:1 [A" {
		t.Errorf("%q %q", m.Broker, m.Earlier[0].Broker)
	}
}
