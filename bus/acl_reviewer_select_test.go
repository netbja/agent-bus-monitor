package bus

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// reviewer-acl-user §4: which user a process gets once reviewers are named.

func revSet(roles ...string) map[string]bool {
	m := map[string]bool{}
	for _, r := range roles {
		m[r] = true
	}
	return m
}

// A reviewer identity gets its own user; a process under it gets it too,
// whatever it claims; an observer stays observer; another agent stays agent;
// the person's shell stays busmon; admin stays refused.
func TestACLUserOfAReviewer(t *testing.T) {
	obs := func(id string) bool { return id == "watcher" }
	rev := revSet("reviewer-codex")
	for name, c := range map[string]struct {
		entry              ACLEntry
		identity, ancestor string
		want               string
		err                bool
	}{
		"its CLI":                        {ACLEntryCLI, "reviewer-codex", "reviewer-codex", "rev:demo:reviewer-codex", false},
		"its name alone reads only":      {ACLEntryCLI, "reviewer-codex", "", "rev:demo:-", false}, // security on 3a: a claim proves nothing
		"under it, claiming master":      {ACLEntryCLI, ACLMaster, "reviewer-codex", "rev:demo:reviewer-codex", false},
		"under it, no identity":          {ACLEntryCLI, "", "reviewer-codex", "rev:demo:reviewer-codex", false},
		"under it, claiming coder":       {ACLEntryCLI, "coder", "reviewer-codex", "rev:demo:reviewer-codex", false},
		"busmon under it":                {ACLEntryBusmon, "", "reviewer-codex", "rev:demo:reviewer-codex", false},
		"service run under it":           {ACLEntryService, "", "reviewer-codex", "rev:demo:reviewer-codex", false},
		"another agent claiming it":      {ACLEntryCLI, "reviewer-codex", "coder", ACLAgent, false}, // security (c): never the reviewer's outbox
		"busmon under another, claiming": {ACLEntryBusmon, "reviewer-codex", "coder", ACLAgent, false},
		"admin under it":                 {ACLEntryAdmin, "", "reviewer-codex", "", true},
		"an observer":                    {ACLEntryCLI, "watcher", "watcher", ACLObserver, false},
		"under an observer, claiming it": {ACLEntryCLI, "reviewer-codex", "watcher", ACLObserver, false},
		"another agent":                  {ACLEntryCLI, "coder", "coder", ACLAgent, false},
		"foureyes, not named":            {ACLEntryCLI, "foureyes", "foureyes", ACLAgent, false},
		"master":                         {ACLEntryCLI, ACLMaster, ACLMaster, ACLMaster, false},
		"the person's shell":             {ACLEntryCLI, "", "", ACLBusmon, false},
		"the person's busmon":            {ACLEntryBusmon, "", "", ACLBusmon, false},
		"the services":                   {ACLEntryService, "", "", ACLDispatcher, false},
	} {
		got, err := aclUserIn(c.entry, c.identity, c.ancestor, "demo", obs, rev)
		if (err != nil) != c.err || got != c.want {
			t.Errorf("%s: %q %v, want %q", name, got, err, c.want)
		}
	}
	// No project: a reviewer's user cannot be named, refused rather than agent.
	if got, err := aclUserIn(ACLEntryCLI, "reviewer-codex", "reviewer-codex", "", nil, rev); err == nil {
		t.Errorf("no project: %q", got)
	}
	// No reviewer named: today's users.
	if got, _ := aclUserIn(ACLEntryCLI, "reviewer-codex", "reviewer-codex", "demo", nil, nil); got != ACLAgent {
		t.Errorf("none named: %q", got)
	}
}

// broker.reviewers as Connect reads it: master, the concierge, an observer
// and a delivering role are dropped, each named.
func TestReviewersDropsWhoCannotBeOne(t *testing.T) {
	keep, dropped := reviewersFrom([]string{"reviewer-codex", ACLMaster, ConciergeAgent, "watcher", "docs", "foureyes"},
		func(r string) bool { return r == "watcher" }, func(r string) bool { return r == "docs" })
	if !keep["reviewer-codex"] || !keep["foureyes"] || len(keep) != 2 {
		t.Errorf("kept %v", keep)
	}
	if len(dropped) != 4 || !strings.Contains(strings.Join(dropped, ";"), "docs") {
		t.Errorf("dropped %v", dropped)
	}
}

// connectUser with reviewers named (§4): an unreadable ancestry is rev:<p>:-
// (never agent), the admin entry stays refused on it; the ancestry's own
// read connects as the reviewer's user for a reviewer identity; with
// broker.acl off nothing changes.
func TestConnectUserWithReviewers(t *testing.T) {
	home := t.TempDir()
	os.MkdirAll(filepath.Join(home, ".config", "agentbus"), 0o700)
	cfg := filepath.Join(home, ".config", "agentbus", "config.toml")
	env := map[string]string{"HOME": home}
	getenv := func(k string) string { return env[k] }
	write := func(body string) {
		if err := os.WriteFile(cfg, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	defer func() { SetConnectEntry(ACLEntryCLI, nil); SetConnectProject(""); SetObservers(nil) }()
	SetConnectProject("demo")
	broken := func(context.Context) (string, error) { return "", errors.New("no /proc") }
	under := func(a string) func(context.Context) (string, error) {
		return func(context.Context) (string, error) { return a, nil }
	}
	try := func(entry ACLEntry, id string, anc func(context.Context) (string, error)) (string, error) {
		env["AGENT_BUS_AGENT"] = id
		SetConnectEntry(entry, anc)
		return connectUser(context.Background(), getenv)
	}

	write("[broker]\nacl = \"on\"\nreviewers = [\"reviewer-codex\"]\n")
	for name, c := range map[string]struct {
		entry ACLEntry
		id    string
		anc   func(context.Context) (string, error)
		want  string
		err   bool
	}{
		"unreadable ancestry, a coder":             {ACLEntryCLI, "coder", broken, "rev:demo:-", false},
		"unreadable ancestry, no identity":         {ACLEntryCLI, "", broken, "rev:demo:-", false},
		"unreadable ancestry, master":              {ACLEntryCLI, ACLMaster, broken, "rev:demo:-", false},
		"unreadable ancestry, admin":               {ACLEntryAdmin, "", broken, "", true},
		"under the reviewer":                       {ACLEntryCLI, "", under("reviewer-codex"), "rev:demo:reviewer-codex", false},
		"under it, in this project":                {ACLEntryCLI, "reviewer-codex", under("demo/reviewer-codex"), "rev:demo:reviewer-codex", false},
		"under it, in another project":             {ACLEntryCLI, "reviewer-codex", under("q/reviewer-codex"), "rev:demo:-", false},
		"under it elsewhere, no identity":          {ACLEntryCLI, "", under("q/reviewer-codex"), "rev:demo:-", false},
		"another project's agent claiming":         {ACLEntryCLI, "reviewer-codex", under("q/coder"), ACLAgent, false},
		"no ancestor, claiming it":                 {ACLEntryCLI, "reviewer-codex", under(""), "rev:demo:-", false},
		"admin under another project's reviewer":   {ACLEntryAdmin, "", under("q/reviewer-codex"), "", true}, // foureyes on 3a r2: refused first
		"service under another project's reviewer": {ACLEntryService, "", under("q/reviewer-codex"), "rev:demo:-", false},
		"under master, qualified":                  {ACLEntryCLI, "", under("demo/master"), ACLMaster, false},
		"the person":                               {ACLEntryCLI, "", under(""), ACLBusmon, false},
	} {
		got, err := try(c.entry, c.id, c.anc)
		if (err != nil) != c.err || got != c.want {
			t.Errorf("%s: %q %v, want %q", name, got, err, c.want)
		}
	}
	// The ancestry's own read: the reviewer's user for a reviewer identity.
	env["AGENT_BUS_AGENT"] = "reviewer-codex"
	if got, _ := connectUser(context.WithValue(context.Background(), resolvingAncestry{}, true), getenv); got != "rev:demo:reviewer-codex" {
		t.Errorf("the reviewer's ancestry read: %q", got)
	}
	env["AGENT_BUS_AGENT"] = "coder"
	if got, _ := connectUser(context.WithValue(context.Background(), resolvingAncestry{}, true), getenv); got != ACLAgent {
		t.Errorf("a coder's ancestry read: %q", got)
	}
	// No reviewer named: today's fallback.
	write("[broker]\nacl = \"on\"\n")
	if got, _ := try(ACLEntryCLI, "coder", broken); got != ACLAgent {
		t.Errorf("none named, unreadable ancestry: %q", got)
	}
	// broker.acl off: no user at all.
	write("[broker]\nacl = \"off\"\nreviewers = [\"reviewer-codex\"]\n")
	if got, _ := try(ACLEntryCLI, "reviewer-codex", under("reviewer-codex")); got != "" {
		t.Errorf("acl off: %q", got)
	}
	// A configured reviewer with no project known: refused, never agent.
	write("[broker]\nacl = \"on\"\nreviewers = [\"reviewer-codex\"]\n")
	SetConnectProject("")
	if got, err := try(ACLEntryCLI, "reviewer-codex", under("reviewer-codex")); err == nil {
		t.Errorf("no project: %q", got)
	}
	if got, err := try(ACLEntryCLI, "coder", broken); err == nil {
		t.Errorf("no project, unreadable ancestry: %q", got)
	}
}

// The wall at Connect (§5, §8): with only the reviewer's own file readable
// (the other users' absent from a faked home), a process selecting busmon,
// dispatcher or agent fails to connect, never as the default user, even
// with REDIS_PASSWORD set; a reviewer identity reads its own file only, and
// a redis-rev-*.env in ~/.config/agentbus is never read.
func TestConnectAsReviewerReadsItsOwnFileOnly(t *testing.T) {
	admin := dialTest(t) // the disposable broker only: every dial below goes to it
	user := ReviewerUser("demo", "reviewer-codex")
	if err := admin.r.Do(context.Background(), "ACL", "SETUSER", user, "reset", "on", ">rc-pw", "+ping").Err(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { admin.r.Do(context.Background(), "ACL", "DELUSER", user) })
	t.Setenv("REDIS_URL", os.Getenv("AGENTBUS_TEST_REDIS_URL"))
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_STATE_HOME", "")
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("REDIS_PASSWORD", "the-shared-one")
	ctx := context.Background()
	for _, user := range []string{ACLBusmon, ACLDispatcher, ACLAgent, ACLMaster} {
		if c, err := ConnectAsContext(ctx, "127.0.0.1", user); err == nil {
			c.Close()
			t.Errorf("%s connected with no password file of its own", user)
		}
	}
	if c, err := ConnectAsContext(ctx, "127.0.0.1", user); err == nil {
		c.Close()
		t.Error("a reviewer connected with no file at ReviewerPasswordFile")
	}
	// A legacy-place file is never read.
	os.MkdirAll(filepath.Join(home, ".config", "agentbus"), 0o700)
	WritePassword(filepath.Join(home, ".config", "agentbus", "redis-rev-demo-reviewer-codex.env"), "legacy")
	if c, err := ConnectAsContext(ctx, "127.0.0.1", user); err == nil {
		c.Close()
		t.Error("a reviewer connected from ~/.config/agentbus")
	}
	path := ReviewerPasswordFile(os.Getenv, "demo", "reviewer-codex")
	if err := WriteReviewerPassword(path, "rc-pw"); err != nil {
		t.Fatal(err)
	}
	c, err := ConnectAsContext(ctx, "127.0.0.1", user)
	if err != nil {
		t.Fatalf("its own file: %v", err)
	}
	defer c.Close()
	if o := c.r.Options(); o.Username != user || o.Password != "rc-pw" {
		t.Errorf("logged in as %q with %q", o.Username, o.Password)
	}
	os.Chmod(path, 0o644)
	if c2, err := ConnectAsContext(ctx, "127.0.0.1", user); err == nil {
		c2.Close()
		t.Error("a 0644 file read")
	}
}
