package bus

import (
	"context"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"
)

func TestProjectFromKey(t *testing.T) {
	cases := []struct {
		key  string
		want string // "" means: not a project key
	}{
		{"dev:status", "dev"},
		{"dev:report", "dev"},
		{"dev:notify", "dev"},
		{"dev:cmd", "dev"},
		{"dev:agents", "dev"},
		{"dev:usage", "dev"},
		{"dev:budget", "dev"},
		{"dev:verdicts", "dev"},
		{"dev:pilot", "dev"},
		{"dev:board", "dev"},
		{"dev:conductor", "dev"},
		{"dev:missionops", "dev"},
		{"dev:missions:chg", ""},
		{"dev:change:chg", ""},
		{"dev:missionops:results", ""},
		{"project-a:status", "project-a"},

		// two-colon keys: the "project" keeps a colon, so ValidName rejects them
		// and they need no special case in the scanner.
		{"dev:gate:coder", ""},
		{"dev:armed:coder", ""},

		// an agent literally named "agents" must not forge a project either
		{"dev:gate:agents", ""},

		// foreign keys on a shared broker
		{"dev:bogus", ""},
		{"sessions", ""},
		{"celery-task-meta-1", ""},
		{"Dev:status", ""}, // uppercase fails ValidName
		{":status", ""},
	}
	for _, c := range cases {
		got, ok := projectFromKey(c.key)
		if c.want == "" {
			if ok {
				t.Errorf("projectFromKey(%q) = %q, true; want not-a-project", c.key, got)
			}
			continue
		}
		if !ok || got != c.want {
			t.Errorf("projectFromKey(%q) = %q, %v; want %q, true", c.key, got, ok, c.want)
		}
	}
}

func TestSortProjectsNewestFirst(t *testing.T) {
	list := []ProjectSummary{
		{Project: "old", LastTS: 100},
		{Project: "newest", LastTS: 900},
		{Project: "b-tie", LastTS: 500},
		{Project: "a-tie", LastTS: 500},
		{Project: "never", LastTS: 0},
	}
	sortProjects(list)
	want := []string{"newest", "a-tie", "b-tie", "old", "never"}
	for i, w := range want {
		if list[i].Project != w {
			t.Fatalf("order[%d] = %q, want %q (full: %+v)", i, list[i].Project, w, list)
		}
	}
}

func TestProjectsFindsALiveProject(t *testing.T) {
	b := dialTest(t)
	ctx := context.Background()

	if _, err := b.Status(ctx, "coder", "working", "hello", AgentIdent{}); err != nil {
		t.Fatalf("Status: %v", err)
	}
	// An open challenge writes {p}:gate:coder — the key most likely to forge a
	// phantom project, so the discovery path is exercised with one present.
	if err := b.OpenChallenge(ctx, "coder", "ref1", "meta"); err != nil {
		t.Fatalf("OpenChallenge: %v", err)
	}
	t.Cleanup(func() { b.r.Del(ctx, GateKey(b.project, "coder")) })

	list, err := Projects(ctx, OnRedis(b.r))
	if err != nil {
		t.Fatalf("Projects: %v", err)
	}

	var got *ProjectSummary
	for i := range list {
		if strings.Contains(list[i].Project, ":") {
			t.Errorf("discovered a project with a colon in its name: %q", list[i].Project)
		}
		if list[i].Project == b.project {
			got = &list[i]
		}
	}
	if got == nil {
		t.Fatalf("Projects did not find %q (found %d projects)", b.project, len(list))
	}
	if got.Agents != 1 {
		t.Errorf("Agents = %d, want 1", got.Agents)
	}
	if got.LastTS <= 0 {
		t.Errorf("LastTS = %d, want a real stamp", got.LastTS)
	}
	if got.Master != "" {
		t.Errorf("Master = %q, want empty (no pilot lease taken)", got.Master)
	}
	if got.MasterState != "" {
		t.Errorf("MasterState = %q, want empty (no master registered)", got.MasterState)
	}

	// busmon -l's MASTER: the registered master agent's state (the person's
	// busmon-cli-flags item 1), not the pilot lease.
	if _, err := b.Status(ctx, "master", "waiting", "a question for you", AgentIdent{}); err != nil {
		t.Fatalf("Status master: %v", err)
	}
	if info, err := ProjectInfo(ctx, OnRedis(b.r), b.project); err != nil || info.MasterState != "waiting" || info.Agents != 2 {
		t.Fatalf("with master: %+v %v", info, err)
	}

	// the pilot lease is what busmon shows as MASTER
	if err := b.Pilot(ctx, "master", time.Minute); err != nil {
		t.Fatalf("Pilot: %v", err)
	}
	list, err = Projects(ctx, OnRedis(b.r))
	if err != nil {
		t.Fatalf("Projects after Pilot: %v", err)
	}
	for _, p := range list {
		if p.Project == b.project && p.Master != "master" {
			t.Errorf("Master = %q, want %q", p.Master, "master")
		}
	}
}

// A project purged by `busmon --reset` must still be dated: XTRIM empties the
// streams but leaves the :agents hash, which is why summary reads both.
func TestProjectsDatesAPurgedProject(t *testing.T) {
	b := dialTest(t)
	ctx := context.Background()

	if _, err := b.Status(ctx, "coder", "working", "hello", AgentIdent{}); err != nil {
		t.Fatalf("Status: %v", err)
	}
	if _, err := b.Purge(ctx, activityKinds); err != nil {
		t.Fatalf("Purge: %v", err)
	}
	if ts, err := b.lastStreamTS(ctx); err != nil || ts != 0 {
		t.Fatalf("lastStreamTS after purge = %d, %v; want 0, nil", ts, err)
	}

	s, err := b.summary(ctx)
	if err != nil {
		t.Fatalf("summary: %v", err)
	}
	if s.LastTS <= 0 {
		t.Errorf("LastTS = %d after purge, want the :agents hash stamp", s.LastTS)
	}
	if s.Agents != 1 {
		t.Errorf("Agents = %d after purge, want 1", s.Agents)
	}
}

// The glob in ProjectKeys is built from the caller's string, so ValidName is the
// only thing between `--delete '*'` and an erased broker. A nil client is
// deliberate: the guard must fire before anything is dialled, so a nil-pointer
// panic here would itself be the failure.
func TestProjectKeysRejectsGlobsBeforeDialing(t *testing.T) {
	for _, bad := range []string{"*", "", "a:b", "de*mo", "demo?", "[a-z]", "Demo", "*:status"} {
		if keys, err := ProjectKeys(context.Background(), nil, bad); err == nil {
			t.Errorf("ProjectKeys(%q) = %v, nil; want an error", bad, keys)
		}
	}
	for _, bad := range []string{"*", "", "a:b", "de*mo"} {
		if n, err := DeleteProject(context.Background(), nil, bad); err == nil || n != 0 {
			t.Errorf("DeleteProject(%q) = %d, %v; want 0, error", bad, n, err)
		}
	}
}

// "demo:*" must not reach "demo-2574:status" — the trailing colon makes the
// prefix exact, so deleting a project cannot take a same-prefixed sibling.
func TestProjectKeysIsAnExactPrefix(t *testing.T) {
	b := dialTest(t)
	ctx := context.Background()

	sibling := b.project + "-sib"
	if err := b.r.Set(ctx, sibling+":pilot", "master", time.Minute).Err(); err != nil {
		t.Fatalf("seed sibling: %v", err)
	}
	t.Cleanup(func() { b.r.Del(ctx, PilotKey(sibling)) })

	if _, err := b.Status(ctx, "coder", "working", "hi", AgentIdent{}); err != nil {
		t.Fatalf("Status: %v", err)
	}

	keys, err := ProjectKeys(ctx, OnRedis(b.r), b.project)
	if err != nil {
		t.Fatalf("ProjectKeys: %v", err)
	}
	if len(keys) == 0 {
		t.Fatal("ProjectKeys found nothing for a project that just published")
	}
	for _, k := range keys {
		if !strings.HasPrefix(k, b.project+":") {
			t.Errorf("key %q is not owned by %q", k, b.project)
		}
	}
	if n, _ := b.r.Exists(ctx, PilotKey(sibling)).Result(); n != 1 {
		t.Error("the sibling project's key vanished")
	}
}

func TestDeleteProjectRemovesEverything(t *testing.T) {
	b := dialTest(t)
	ctx := context.Background()

	// a consumer group is the documented difference from Bus.Purge: XTRIM keeps
	// it, DEL takes it with the stream.
	if err := b.r.XGroupCreateMkStream(ctx, StreamKey(b.project, "cmd"), "coder", "0").Err(); err != nil {
		t.Fatalf("XGroupCreateMkStream: %v", err)
	}
	if _, err := b.Status(ctx, "coder", "working", "hi", AgentIdent{}); err != nil {
		t.Fatalf("Status: %v", err)
	}
	if _, err := b.Report(ctx, "coder", "note", "hello"); err != nil {
		t.Fatalf("Report: %v", err)
	}
	if err := b.Pilot(ctx, "master", time.Minute); err != nil {
		t.Fatalf("Pilot: %v", err)
	}
	if err := b.OpenChallenge(ctx, "coder", "ref1", "meta"); err != nil {
		t.Fatalf("OpenChallenge: %v", err)
	}
	if err := b.Arm(ctx, "coder", "host", time.Minute); err != nil {
		t.Fatalf("Arm: %v", err)
	}
	if err := b.SetUsage(ctx, "coder", UsageSnapshot{Ctx: "1k ctx"}); err != nil {
		t.Fatalf("SetUsage: %v", err)
	}

	before, err := ProjectKeys(ctx, OnRedis(b.r), b.project)
	if err != nil {
		t.Fatalf("ProjectKeys: %v", err)
	}
	if len(before) < 6 {
		t.Fatalf("expected the full footprint, got %v", before)
	}

	n, err := DeleteProject(ctx, OnRedis(b.r), b.project)
	if err != nil {
		t.Fatalf("DeleteProject: %v", err)
	}
	if int(n) != len(before) {
		t.Errorf("deleted %d keys, want %d (%v)", n, len(before), before)
	}

	after, err := ProjectKeys(ctx, OnRedis(b.r), b.project)
	if err != nil {
		t.Fatalf("ProjectKeys after delete: %v", err)
	}
	if len(after) != 0 {
		t.Errorf("keys survived the delete: %v", after)
	}
	if groups, err := b.r.XInfoGroups(ctx, StreamKey(b.project, "cmd")).Result(); err == nil && len(groups) > 0 {
		t.Errorf("consumer group survived the delete: %v", groups)
	}

	list, err := Projects(ctx, OnRedis(b.r))
	if err != nil {
		t.Fatalf("Projects: %v", err)
	}
	for _, p := range list {
		if p.Project == b.project {
			t.Error("the deleted project is still discoverable by Projects")
		}
	}
}

// Deleting a project that is not there is a no-op success, so a repeated cleanup
// script does not fail on its second run.
func TestDeleteProjectOnAbsentProjectIsANoOp(t *testing.T) {
	b := dialTest(t)
	n, err := DeleteProject(context.Background(), OnRedis(b.r), b.project+"-nope")
	if err != nil || n != 0 {
		t.Errorf("DeleteProject(absent) = %d, %v; want 0, nil", n, err)
	}
}

// HasKeysBesidesDispatch answers "is this project still alive?" for a
// dispatcher that lost its lease: only the lease key itself does not count.
func TestHasKeysBesidesDispatch(t *testing.T) {
	b := dialTest(t)
	ctx := context.Background()
	t.Cleanup(func() { _, _ = DeleteProject(context.Background(), OnRedis(b.r), b.project) })
	if ok, err := b.HasKeysBesidesDispatch(ctx); err != nil || ok {
		t.Fatalf("empty project = %v %v, want false nil", ok, err)
	}
	if ok, _ := b.AcquireDispatch(ctx, "tok", 15*time.Second); !ok {
		t.Fatal("AcquireDispatch failed")
	}
	if ok, err := b.HasKeysBesidesDispatch(ctx); err != nil || ok {
		t.Fatalf("lease only = %v %v, want false nil", ok, err)
	}
	// The dispatcher's own observation, raced into a deleted project, does
	// not bring it back; nor does it list the project.
	if err := b.FencedPutObserved(ctx, "tok", map[string]Observation{"dev": {Busy: true, At: 1}}); err != nil {
		t.Fatal(err)
	}
	if ok, err := b.HasKeysBesidesDispatch(ctx); err != nil || ok {
		t.Fatalf("lease + observed = %v %v, want false nil", ok, err)
	}
	if _, ok := projectFromKey(ObservedKey(b.project)); ok {
		t.Fatalf("%s names a project", ObservedKey(b.project))
	}
	// Nor does its published context fill (context-alert).
	if err := b.FencedPutContext(ctx, "tok", map[string]ContextFill{"dev": {Pct: 81, ObservedAt: 1, Session: "s", At: 1}}); err != nil {
		t.Fatal(err)
	}
	if fills, err := b.Context(ctx); err != nil || fills["dev"].Pct != 81 {
		t.Fatalf("context read %v %v", fills, err)
	}
	if ttl, _ := b.r.PTTL(ctx, ContextKey(b.project)).Result(); ttl <= 0 || ttl > time.Duration(ContextTTL)*time.Millisecond {
		t.Fatalf("context ttl %v", ttl)
	}
	if ok, err := b.HasKeysBesidesDispatch(ctx); err != nil || ok {
		t.Fatalf("lease + context = %v %v, want false nil", ok, err)
	}
	if _, ok := projectFromKey(ContextKey(b.project)); ok {
		t.Fatalf("%s names a project", ContextKey(b.project))
	}
	if err := b.FencedPutContext(ctx, "not-the-holder", map[string]ContextFill{"dev": {Pct: 1}}); err != ErrNotHolder {
		t.Fatalf("a non-holder wrote: %v", err)
	}
	if _, err := b.Notify(ctx, "me", "hi"); err != nil {
		t.Fatal(err)
	}
	if ok, err := b.HasKeysBesidesDispatch(ctx); err != nil || !ok {
		t.Fatalf("lease + notify = %v %v, want true nil", ok, err)
	}
}

// reviewer-acl-template-guard: ProjectNames is the discovery alone, sorted,
// each project once; a key of another owner (or a phantom from a two-colon
// key) is not one.
func TestProjectNames(t *testing.T) {
	b := dialTest(t)
	ctx := context.Background()
	if _, err := b.Status(ctx, "coder", "working", "hello", AgentIdent{}); err != nil {
		t.Fatal(err)
	}
	if err := b.OpenChallenge(ctx, "coder", "ref1", "meta"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { b.r.Del(ctx, GateKey(b.project, "coder")) })
	b.r.Set(ctx, "someone-else:thing", "x", 0)
	t.Cleanup(func() { b.r.Del(ctx, "someone-else:thing") })
	names, err := ProjectNames(ctx, OnRedis(b.r))
	if err != nil {
		t.Fatal(err)
	}
	if !sort.StringsAreSorted(names) || slices.Contains(names, "someone-else") {
		t.Errorf("names %v", names)
	}
	n := 0
	for _, p := range names {
		if p == b.project {
			n++
		}
	}
	if n != 1 {
		t.Errorf("%s found %d times in %v", b.project, n, names)
	}
}
