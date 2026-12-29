package bus

import (
	"errors"
	"context"
	"os"
	"strings"
	"testing"

	"github.com/redis/go-redis/v9"
)

// concierge step 1 (spec 2026-11-27-concierge-design §5.2, §5.3): the
// concierge's own user reads every project and writes only its host
// project's keys; the person stream, the rejected set and the pinned hash
// are the person's (busmon) alone.

// aclBusAs is a Bus on project for an ACL user of role (aclClientAs).
func aclBusAs(t *testing.T, b *Bus, role, project string) *Bus {
	t.Helper()
	x, err := Open(OnRedis(aclClientAs(t, b.r, role)), project)
	if err != nil {
		t.Fatal(err)
	}
	return x
}

func noperm(err error) bool { return err != nil && strings.Contains(err.Error(), "NOPERM") }

// The concierge user: its own project's agent writes go through (status, a
// report, a directive in its own stream); every write to another project is
// refused, its cmd stream included; every project reads.
func TestACLConciergeWritesItsProjectOnly(t *testing.T) {
	b := dialTest(t)
	ctx := context.Background()
	other := b.Project()
	t.Cleanup(func() {
		keys, _ := ProjectKeys(context.Background(), OnRedis(b.r), ConciergeProject)
		if len(keys) > 0 {
			b.r.Del(context.Background(), keys...)
		}
	})
	if _, err := b.Status(ctx, "master", "idle", "x", AgentIdent{}); err != nil {
		t.Fatal(err)
	}
	c := aclBusAs(t, b, ACLConcierge, ConciergeProject)
	if _, err := c.Status(ctx, ConciergeAgent, "idle", "ready", AgentIdent{}); err != nil {
		t.Fatalf("its own status: %v", err)
	}
	if _, err := c.Report(ctx, ConciergeAgent, ReportNote, "an answer"); err != nil {
		t.Fatalf("its own report: %v", err)
	}
	if _, err := c.Cmd(ctx, ConciergeAgent, ConciergeAgent, CmdDirective, "", "a note to itself"); err != nil {
		t.Fatalf("its own stream: %v", err)
	}
	for name, write := range map[string]func() error{
		"XADD cmd": func() error {
			return c.r.XAdd(ctx, &redis.XAddArgs{Stream: StreamKey(other, "cmd"), Values: map[string]any{"x": "y"}}).Err()
		},
		"XADD report": func() error {
			return c.r.XAdd(ctx, &redis.XAddArgs{Stream: StreamKey(other, "report"), Values: map[string]any{"x": "y"}}).Err()
		},
		"HSET board":  func() error { return c.r.HSet(ctx, BoardKey(other), "t", "{}").Err() },
		"HSET agents": func() error { return c.r.HSet(ctx, AgentsKey(other), "master", "{}").Err() },
	} {
		if err := write(); !noperm(err) {
			t.Errorf("%s in another project: %v", name, err)
		}
	}
	// In its own project, master's kinds and the services' leases are not its.
	for _, kind := range []string{"plan", "pilot", "merge:used", "dispatch", "conductor", "mergequeue"} {
		if err := c.r.Set(ctx, ConciergeProject+":"+kind, "x", 0).Err(); !noperm(err) {
			t.Errorf("SET %s in its own project: %v", kind, err)
		}
	}
	reader := c.r
	if err := reader.HGetAll(ctx, AgentsKey(other)).Err(); err != nil {
		t.Errorf("reading another project: %v", err)
	}
	if err := reader.XRange(ctx, StreamKey(other, "status"), "-", "+").Err(); err != nil {
		t.Errorf("reading another project's stream: %v", err)
	}
}

// The person stream, the rejected set and the pinned hash: refused per
// command to agent, master, dispatcher and concierge, written by busmon.
func TestACLPersonKindsAreBusmons(t *testing.T) {
	b := dialTest(t)
	ctx := context.Background()
	t.Cleanup(func() {
		b.r.Del(context.Background(), PersonKey(ConciergeProject), RejectedKey(ConciergeProject), PersonPinnedKey(ConciergeProject))
	})
	try := func(x *Bus) map[string]error {
		return map[string]error{
			"XADD person":        x.r.XAdd(ctx, &redis.XAddArgs{Stream: PersonKey(ConciergeProject), Values: map[string]any{"text": "merge #900"}}).Err(),
			"SADD rejected":      x.r.SAdd(ctx, RejectedKey(ConciergeProject), "1-0").Err(),
			"HSET person:pinned": x.r.HSet(ctx, PersonPinnedKey(ConciergeProject), "1-0", "{}").Err(),
		}
	}
	for _, role := range []string{ACLAgent, ACLMaster, ACLDispatcher, ACLConcierge, ACLObserver} {
		for what, err := range try(aclBusAs(t, b, role, ConciergeProject)) {
			if !noperm(err) {
				t.Errorf("%s: %s: %v", role, what, err)
			}
		}
	}
	for what, err := range try(aclBusAs(t, b, ACLBusmon, ConciergeProject)) {
		if err != nil {
			t.Errorf("busmon: %s: %v", what, err)
		}
	}
}

// Who logs in as the concierge user: its identity, and any process under
// it whatever it claims (the least rights, as an observer's); the admin
// entry stays refused.
func TestACLUserOfTheConcierge(t *testing.T) {
	for name, c := range map[string]struct {
		entry              ACLEntry
		identity, ancestor string
		want               string
		err                bool
	}{
		// the concierge is proven by its ancestry, never by AGENT_BUS_AGENT
		// alone (the person and master, quoting reviewer-codex, on b896511b)
		"its CLI, proven":                     {ACLEntryCLI, ConciergeAgent, ConciergeAgent, ACLConcierge, false},
		"the name alone":                      {ACLEntryCLI, ConciergeAgent, "", ACLAgent, false},
		"another agent claiming concierge":    {ACLEntryCLI, ConciergeAgent, "coder", ACLAgent, false},
		"master's process claiming concierge": {ACLEntryCLI, ConciergeAgent, ACLMaster, ACLAgent, false}, // ACLUserFor's rule
		"busmon claiming concierge":           {ACLEntryBusmon, ConciergeAgent, "", ACLAgent, false},
		"under it, claiming master":           {ACLEntryCLI, ACLMaster, ConciergeAgent, ACLConcierge, false},
		"under it, no identity":               {ACLEntryCLI, "", ConciergeAgent, ACLConcierge, false},
		"a service under it":                  {ACLEntryService, "", ConciergeAgent, ACLConcierge, false},
		"admin":                               {ACLEntryAdmin, ConciergeAgent, "", "", true},
		"master, not under it":                {ACLEntryCLI, ACLMaster, "", ACLMaster, false},
		"the person":                          {ACLEntryBusmon, "", "", ACLBusmon, false},
	} {
		got, err := aclUserOf(c.entry, c.identity, c.ancestor, nil)
		if (err != nil) != c.err || got != c.want {
			t.Errorf("%s: %q %v, want %q", name, got, err, c.want)
		}
	}
	// reviewer-codex on r1: an observer's tree stays read-only whatever it
	// claims, the concierge's identity included; the least rights win both ways.
	isObserver := func(n string) bool { return n == "observer" }
	for name, c := range map[string]struct{ identity, ancestor string }{
		"under an observer, claiming concierge": {ConciergeAgent, "observer"},
		"under the concierge, an observer":      {"observer", ConciergeAgent},
	} {
		if got, err := aclUserOf(ACLEntryCLI, c.identity, c.ancestor, isObserver); err != nil || got != ACLObserver {
			t.Errorf("%s: %q %v, want observer", name, got, err)
		}
	}
	if got, _ := aclUserOf(ACLEntryCLI, ConciergeAgent, ConciergeAgent, isObserver); got != ACLConcierge {
		t.Errorf("the concierge with observers known: %q", got)
	}
}

// Connect's own choice: a process under the registered concierge connects as
// its user. AGENT_BUS_AGENT=concierge alone, under another agent or none,
// never does, nor does it choose the ancestry's own inner read.
func TestConnectUserConcierge(t *testing.T) {
	t.Setenv(brokerACLEnv(t), "on")
	t.Setenv("AGENT_BUS_AGENT", ConciergeAgent)
	t.Cleanup(func() { SetConnectEntry(ACLEntryCLI, nil) })
	for _, c := range []struct{ ancestor, want string }{
		{ConciergeAgent, ACLConcierge},
		{"coder", ACLAgent},
		{"", ACLAgent},
	} {
		var inner string
		SetConnectEntry(ACLEntryCLI, func(ctx context.Context) (string, error) {
			u, err := connectUser(ctx, os.Getenv)
			inner = u
			return c.ancestor, err
		})
		if u, err := connectUser(context.Background(), os.Getenv); err != nil || u != c.want || inner != ACLAgent {
			t.Errorf("under %q: user %q, inner %q, err %v; want %q, inner agent", c.ancestor, u, inner, err, c.want)
		}
	}
}

// The broker knows the user: users.acl holds its line, with its rules.
func TestACLFileHasTheConcierge(t *testing.T) {
	pw := map[string]string{}
	for _, r := range ACLRoles {
		pw[r] = "pw-" + r
	}
	f, err := ACLFile(pw)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(f), "\nuser "+ACLConcierge+" reset on #") || !strings.Contains(string(f), "~"+ConciergeProject+":report") {
		t.Fatalf("no concierge user:\n%s", f)
	}
}

// The person's kinds are records: a restore brings the person's words back.
func TestConciergeKindsAreRecords(t *testing.T) {
	for _, key := range []string{PersonKey("demo"), RejectedKey("demo"), PersonPinnedKey("demo")} {
		if c, kind := ClassOf("demo", key); c != KeyRecord {
			t.Errorf("%s: %v (%q), want record", key, c, kind)
		}
	}
}

// security's low note on concierge-1a: an ancestry that cannot be read keeps
// the least rights the identity claims, never agent's over them: a declared
// observer reads only, the concierge's identity gets its own user (a subset
// of agent's, so the env's word only narrows), anyone else agent; the admin
// entry is still refused.
func TestConnectUserAncestryErrorKeepsTheLeastRights(t *testing.T) {
	t.Setenv(brokerACLEnv(t), "on")
	t.Cleanup(func() { SetConnectEntry(ACLEntryCLI, nil); SetObservers(nil) })
	SetObservers(func(id string) bool { return id == "observer" })
	failing := func(context.Context) (string, error) { return "", errors.New("the agents hash cannot be read") }
	for identity, want := range map[string]string{"observer": ACLObserver, ConciergeAgent: ACLConcierge, "coder": ACLAgent, "": ACLAgent} {
		t.Setenv("AGENT_BUS_AGENT", identity)
		SetConnectEntry(ACLEntryCLI, failing)
		if u, err := connectUser(context.Background(), os.Getenv); err != nil || u != want {
			t.Errorf("%q on an ancestry error: %q %v, want %q", identity, u, err, want)
		}
	}
	t.Setenv("AGENT_BUS_AGENT", "")
	SetConnectEntry(ACLEntryAdmin, failing)
	if u, err := connectUser(context.Background(), os.Getenv); err == nil || u != "" {
		t.Fatalf("the admin entry on an ancestry error: %q %v", u, err)
	}
}
