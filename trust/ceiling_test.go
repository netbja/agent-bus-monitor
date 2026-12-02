package trust

import (
	"os"
	"path/filepath"
	"testing"
)

// TestMain keeps every test's folders out of a repository above the temp
// root: an empty /tmp/.git (a sandboxed command's leftover) once made /tmp
// the key of every folder under it (tests-tmp-git).
func TestMain(m *testing.M) {
	os.Setenv("GIT_CEILING_DIRECTORIES", os.TempDir())
	os.Exit(m.Run())
}

// Key honours GIT_CEILING_DIRECTORIES as git does: it never steps up into a
// listed folder, so a .git there or above is not the folder's repository.
// Relative entries are ignored, as git ignores them.
func TestTrustKeyStopsAtTheCeiling(t *testing.T) {
	outer := t.TempDir()
	mkdir(t, outer, ".git") // a repository above the folders
	plain := mkdir(t, outer, "plain", "deep")
	repo := mkdir(t, outer, "repo")
	mkdir(t, repo, ".git")
	sub := mkdir(t, repo, "cmd")
	cases := []struct {
		ceiling, dir, key string
		inRepo            bool
	}{
		{"", plain, outer, true},                                            // no ceiling: the outer repository
		{outer, plain, plain, false},                                        // never steps up into outer
		{filepath.Join(outer, "plain"), plain, plain, false},                // nor into plain
		{"rel" + string(os.PathListSeparator) + outer, plain, plain, false}, // a relative entry is skipped
		{"rel", plain, outer, true},                                         // and alone limits nothing
		{outer + "/", plain, plain, false},                                  // a trailing slash is the same folder
		{outer, sub, repo, true},                                            // a repository below the ceiling is found
		{repo, sub, sub, false},                                             // nor into the repository itself (git agrees)
		{outer, outer, outer, true},                                         // the folder itself is always checked
	}
	for _, c := range cases {
		t.Setenv("GIT_CEILING_DIRECTORIES", c.ceiling)
		if key, inRepo := Key(c.dir); key != c.key || inRepo != c.inRepo {
			t.Errorf("ceiling %q: Key(%s) = %s %v, want %s %v", c.ceiling, c.dir, key, inRepo, c.key, c.inRepo)
		}
	}

	// A relative entry limits nothing, even for a relative folder under it.
	t.Chdir(outer)
	mkdir(t, outer, "rel", "deep")
	mkdir(t, outer, "rel", ".git")
	t.Setenv("GIT_CEILING_DIRECTORIES", "rel")
	if key, inRepo := Key(filepath.Join("rel", "deep")); key != "rel" || !inRepo {
		t.Errorf("relative ceiling: Key(rel/deep) = %s %v, want rel true", key, inRepo)
	}
}
