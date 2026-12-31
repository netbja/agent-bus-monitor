package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/internal/bustest"
	"github.com/netbja/agent-bus-monitor/internal/testredis"
	"github.com/netbja/agent-bus-monitor/projfiles"
	"github.com/redis/go-redis/v9"
)

// projects-admin §5.3: deleteProjectNow is --delete's core with no terminal
// I/O: the services first, then every {p}:* key, never a sibling's; a removal
// that fails deletes nothing.
func TestDeleteProjectNow(t *testing.T) {
	testredis.Configure(t)
	c, err := bustest.Connect("")
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	ctx := context.Background()
	project := "dn" + strconv.FormatInt(time.Now().UnixNano(), 36)
	sibling := project + "-2"
	for _, p := range []string{project, sibling} {
		b, _ := bus.Open(bus.OnRedis(c), p)
		b.MarkServicesInstalled(ctx, bus.ServicesInstall{Kinds: []string{"dispatch"}})
	}
	t.Cleanup(func() { c.Del(ctx, bus.ServicesKey(project), bus.ServicesKey(sibling)) })

	if r, err := deleteProjectNow(ctx, bus.OnRedis(c), project, func(string) ([]string, error) {
		return nil, errors.New("systemctl refused")
	}); err == nil || !strings.Contains(err.Error(), "nothing deleted") || r.keys != 0 || r.kinds != nil {
		t.Fatalf("failed removal: %d %v %v", r.keys, r.kinds, err)
	}
	if keys, _ := bus.ProjectKeys(ctx, bus.OnRedis(c), project); len(keys) == 0 {
		t.Fatal("keys deleted although the services were not removed")
	}
	var at int
	r, err := deleteProjectNow(ctx, bus.OnRedis(c), project, func(p string) ([]string, error) {
		keys, _ := bus.ProjectKeys(ctx, bus.OnRedis(c), p)
		at = len(keys)
		return []string{"dispatch", "missions"}, nil
	})
	if err != nil || r.keys == 0 || !slices.Equal(r.kinds, []string{"dispatch", "missions"}) || at == 0 || len(r.left) != 0 {
		t.Fatalf("delete: %d %v %v (keys at removal %d)", r.keys, r.kinds, err, at)
	}
	if keys, _ := bus.ProjectKeys(ctx, bus.OnRedis(c), project); len(keys) != 0 {
		t.Fatalf("left %v", keys)
	}
	if keys, _ := bus.ProjectKeys(ctx, bus.OnRedis(c), sibling); len(keys) == 0 {
		t.Fatal("the sibling project lost its keys")
	}
	// reviewer-codex: an invalid name reaches no callback (the services' env
	// file is a path built from the name) and no key.
	for _, bad := range []string{"Bad*", "../../victim", "", "demo/x"} {
		called := false
		if _, err := deleteProjectNow(ctx, bus.OnRedis(c), bad, func(string) ([]string, error) { called = true; return nil, nil }); err == nil || called {
			t.Fatalf("%q: err %v, removal called %v", bad, err, called)
		}
	}
}

// projects-admin §5.3: a lease refuses the delete (nothing deleted), on any
// host; busmon --delete reports keys that came back and fails.
func TestDeleteProjectNowRefusesALiveProject(t *testing.T) {
	testredis.Configure(t)
	c, err := bustest.Connect("")
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	ctx := context.Background()
	project := "dl" + strconv.FormatInt(time.Now().UnixNano(), 36)
	b, _ := bus.Open(bus.OnRedis(c), project)
	b.MarkServicesInstalled(ctx, bus.ServicesInstall{Kinds: []string{"dispatch"}})
	c.Set(ctx, bus.DispatchKey(project), "tok", time.Minute)
	t.Cleanup(func() { c.Del(ctx, bus.ServicesKey(project), bus.DispatchKey(project)) })
	var r *bus.DeleteRefusal
	if got, err := deleteProjectNow(ctx, bus.OnRedis(c), project, nil); !errors.As(err, &r) || got.keys != 0 {
		t.Fatalf("live: %d %v", got.keys, err)
	}
	// foureyes: a refusal after the units were removed says so.
	got, err := deleteProjectNow(ctx, bus.OnRedis(c), project, func(string) ([]string, error) { return []string{"dispatch"}, nil })
	if err == nil || !strings.Contains(err.Error(), "nothing deleted") || !strings.Contains(err.Error(), "its dispatch service here was removed") || len(got.kinds) != 1 {
		t.Fatalf("refusal after removal: %v %v", got.kinds, err)
	}
	if ok, _ := b.ServicesInstalled(ctx); !ok {
		t.Fatal("a refused delete deleted keys")
	}
	if err := deleteProject("", project, true, strings.NewReader(""), time.Now(), testDeleteDeps(nil, nil)); err == nil || !strings.Contains(err.Error(), "dispatch holds its lease") {
		t.Fatalf("--delete on a live project: %v", err)
	}
}

// foureyes: each outcome in its own words; once the script deleted, never
// "nothing deleted".
func TestDeleteErr(t *testing.T) {
	gone := []string{"dispatch"}
	for _, c := range []struct {
		err       error
		n         int64
		has, hasn string
	}{
		{&bus.RescanError{Deleted: 12, Err: errors.New("i/o timeout")}, 12, "deleted 12 keys of demo, then could not scan again: i/o timeout", "nothing deleted"},
		{fmt.Errorf("%w: EOF", bus.ErrOutcomeUnknown), 0, "outcome is unknown: EOF; busmon --list shows what remains; its dispatch service here was removed", "nothing deleted"},
		{&bus.DeleteRefusal{What: "conductor"}, 0, "demo: a conductor holds its lease (nothing deleted; its dispatch service here was removed)", ""},
		{&bus.OldCopyGone{Err: &bus.DeleteRefusal{What: "dispatch"}}, 0, "demo: a dispatch holds its lease; what Redis had of it from before it moved is gone (nothing else deleted; its", "(nothing deleted"},
		{errors.New("connection refused"), 0, "demo: connection refused (nothing deleted; its dispatch service here was removed)", ""},
	} {
		got := deleteErr("demo", c.n, gone, c.err).Error()
		if !strings.Contains(got, c.has) || (c.hasn != "" && strings.Contains(got, c.hasn)) {
			t.Errorf("%v: %q", c.err, got)
		}
	}
	if deleteErr("demo", 3, nil, nil) != nil {
		t.Error("no error became one")
	}
}

// Quota settings step 2 (§2.2, foureyes on r2): a project deleted takes its
// [project.<p>] table of config.toml with it; a sibling's stays.
func TestDeleteProjectNowRemovesItsConfigTable(t *testing.T) {
	testredis.Configure(t)
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	c, err := bus.Connect("")
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	ctx := context.Background()
	project := "dt" + strconv.FormatInt(time.Now().UnixNano(), 36)
	b, _ := bus.Open(c, project)
	b.MarkServicesInstalled(ctx, bus.ServicesInstall{Kinds: []string{"dispatch"}})
	cfg := filepath.Join(dir, "agentbus", "config.toml")
	if err := os.MkdirAll(filepath.Dir(cfg), 0o700); err != nil {
		t.Fatal(err)
	}
	text := "[project." + project + ".dispatch]\nquota_warn = 80\n\n[project.sibling.dispatch]\nquota_warn = 70\n"
	if err := os.WriteFile(cfg, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := deleteProjectNow(ctx, c, project, func(string) ([]string, error) { return nil, nil }); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(cfg)
	if strings.Contains(string(got), project) || !strings.Contains(string(got), "[project.sibling.dispatch]") {
		t.Fatalf("config.toml after the delete:\n%s", got)
	}
}

// reviewer-codex on 358ef19c: keys that came back after the delete script
// (a writer racing it) are no clean delete: the project's [project.<p>]
// table stays.
func TestDeleteProjectNowKeepsTheTableWhenKeysCameBack(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	c, project, cfg, text := ownedProject(t, dir)
	orig := deleteQuiet
	t.Cleanup(func() { deleteQuiet = orig })
	deleteQuiet = func(context.Context, *bus.Conn, string) (int64, []string, error) {
		return 5, []string{project + ":status"}, nil
	}
	r, err := deleteProjectNow(context.Background(), bus.OnRedis(c), project, func(string) ([]string, error) { return nil, nil })
	if err != nil || r.keys != 5 || len(r.left) != 1 {
		t.Fatalf("delete: %d %v %v", r.keys, r.left, err)
	}
	if got, _ := os.ReadFile(cfg); string(got) != text {
		t.Fatalf("the table went with keys that came back:\n%s", got)
	}
}

// foureyes on 07f75a85: a delete the script refused (a live project, an
// error) deletes nothing, the project's table included.
func TestDeleteProjectNowKeepsTheTableWhenRefused(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	c, project, cfg, text := ownedProject(t, dir)
	orig := deleteQuiet
	t.Cleanup(func() { deleteQuiet = orig })
	deleteQuiet = func(context.Context, *bus.Conn, string) (int64, []string, error) {
		return 0, nil, &bus.DeleteRefusal{What: "dispatch"}
	}
	if _, err := deleteProjectNow(context.Background(), bus.OnRedis(c), project, func(string) ([]string, error) { return nil, nil }); err == nil {
		t.Fatal("a refused delete reported none")
	}
	if got, _ := os.ReadFile(cfg); string(got) != text {
		t.Fatalf("a refused delete removed the table:\n%s", got)
	}
}

// ownedProject is a project whose files here a delete takes: with a table in
// config.toml, which its delete removes and one that failed keeps.
func ownedProject(t *testing.T, dir string) (c *redis.Client, project, cfg, text string) {
	t.Helper()
	testredis.Configure(t)
	c, err := bustest.Connect("")
	if err != nil {
		t.Fatal(err)
	}
	project = "do" + strconv.FormatInt(time.Now().UnixNano(), 36)
	t.Cleanup(func() {
		if keys, err := bus.ProjectKeys(context.Background(), bus.OnRedis(c), project); err == nil && len(keys) > 0 {
			c.Del(context.Background(), keys...)
		}
		c.Close()
	})
	b, _ := bus.Open(bus.OnRedis(c), project)
	if err := b.MarkServicesInstalled(context.Background(), bus.ServicesInstall{Kinds: []string{"dispatch"}}); err != nil {
		t.Fatal(err)
	}
	seen, err := lookLife(context.Background(), bus.OnRedis(c), project)
	if err != nil || !seen.Owns() {
		t.Fatalf("the project is not this machine's: %+v %v", seen, err)
	}
	cfg = filepath.Join(dir, "agentbus", "config.toml")
	if err := os.MkdirAll(filepath.Dir(cfg), 0o700); err != nil {
		t.Fatal(err)
	}
	text = "[project." + project + ".dispatch]\nquota_warn = 80\n"
	if err := os.WriteFile(cfg, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	return c, project, cfg, text
}

// testDeleteDeps are --delete's seams for a test: the project quiet, a
// backup that names no archive, no remote hosts, output discarded.
func testDeleteDeps(remove func(string) ([]string, error), files func() (projfiles.Options, error)) deleteDeps {
	return deleteDeps{removeServices: remove, files: files, out: io.Discard,
		quiet:  func(context.Context, *bus.Conn, string) (string, error) { return "", nil },
		backup: func(string, string, string) (string, error) { return "", nil }}
}
