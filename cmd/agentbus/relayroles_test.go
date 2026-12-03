package main

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// reviewer-acl-user §3: the dispatch service relays the outboxes of
// broker.reviewers' roles, master and the concierge dropped, sorted; none
// while broker.acl is off (security r1 F2).
func TestRelayRolesFromReviewers(t *testing.T) {
	home := t.TempDir()
	dir := filepath.Join(home, ".config", "agentbus")
	os.MkdirAll(dir, 0o700)
	os.WriteFile(filepath.Join(dir, "config.toml"), []byte("[broker]\nacl = \"on\"\nreviewers = [\"security\", \"master\", \"reviewer-codex\", \"concierge\"]\n"), 0o600)
	getenv := func(k string) string { return map[string]string{"HOME": home}[k] }
	if got := reviewerRelay(getenv).Roles; !slices.Equal(got, []string{"reviewer-codex", "security"}) {
		t.Errorf("roles %v", got)
	}
	os.WriteFile(filepath.Join(dir, "config.toml"), []byte("[broker]\nreviewers = [\"security\"]\n"), 0o600)
	if got := reviewerRelay(getenv); len(got.Roles) != 0 {
		t.Errorf("broker.acl off: %v", got.Roles)
	}
	empty := func(k string) string { return map[string]string{"HOME": t.TempDir()}[k] }
	if got := reviewerRelay(empty); len(got.Roles) != 0 {
		t.Errorf("none configured: %v", got.Roles)
	}
}
