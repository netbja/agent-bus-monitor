package mergequeue

import (
	"context"
	"testing"
)

// plan-lifecycle §A2 (G8): a request's recorded commit may be short (request
// done --commit takes 7 to 40 hex digits). ResolveCommit gives its full sha
// when it names exactly one commit here; unknown is not found; a full sha
// resolves to itself; anything else is refused before git runs.
func TestResolveCommit(t *testing.T) {
	w := newGitWorld(t)
	ctx := context.Background()
	full := w.featA
	if got, ok, err := ResolveCommit(ctx, w.work, w.env, full[:8]); err != nil || !ok || got != full {
		t.Errorf("short: %q %v %v, want %s", got, ok, err, full)
	}
	if got, ok, err := ResolveCommit(ctx, w.work, w.env, full); err != nil || !ok || got != full {
		t.Errorf("full: %q %v %v", got, ok, err)
	}
	unknown := "0000000"
	if full[:7] == unknown {
		unknown = "1111111"
	}
	if got, ok, err := ResolveCommit(ctx, w.work, w.env, unknown); err != nil || ok || got != "" {
		t.Errorf("unknown: %q %v %v", got, ok, err)
	}
	for _, bad := range []string{"", "abc123", "ABCDEF12", "-q", "abcdef1^", full + "0", "HEAD", "main"} {
		if _, ok, err := ResolveCommit(ctx, w.work, w.env, bad); err == nil || ok {
			t.Errorf("%q: ok %v err %v, want refused", bad, ok, err)
		}
	}
}

// git that cannot say (not a repository here, exit 128; an ambiguous prefix
// is the same failure) is an error, never "not found".
func TestResolveCommitGitFails(t *testing.T) {
	w := newGitWorld(t)
	if _, ok, err := ResolveCommit(context.Background(), t.TempDir(), w.env, "abcdef12"); err == nil || ok {
		t.Errorf("outside a repository: ok %v err %v, want an error", ok, err)
	}
}
