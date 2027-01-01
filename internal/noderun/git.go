package noderun

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
)

// gitAt runs git in one folder, with no hook and no file-system monitor.
type gitAt struct {
	dir string
	env []string
}

func (g gitAt) cmd(ctx context.Context, args ...string) *exec.Cmd {
	c := exec.CommandContext(ctx, "git", append([]string{"-c", "core.hooksPath=/dev/null", "-c", "core.fsmonitor=false",
		"-c", "advice.addEmbeddedRepo=false"}, args...)...)
	c.Dir, c.Env = g.dir, g.env
	return c
}

// out is the command's output; its error carries git's own words.
func (g gitAt) out(ctx context.Context, stdin io.Reader, args ...string) (string, error) {
	c := g.cmd(ctx, args...)
	var out, errw bytes.Buffer
	c.Stdin, c.Stdout, c.Stderr = stdin, &out, &errw
	err := c.Run()
	return out.String(), gitErr(args[0], err, errw.String())
}

func gitErr(what string, err error, said string) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, exec.ErrNotFound) {
		return errors.New("git is not on PATH")
	}
	if said = strings.TrimSpace(said); said != "" {
		return fmt.Errorf("git %s: %s", what, said)
	}
	return fmt.Errorf("git %s: %w", what, err)
}

// repoEnv is this process's environment without what would point git at
// another repository than the folder's own (git's local environment
// variables: git rev-parse --local-env-vars).
func repoEnv(add ...string) []string {
	var out []string
	for _, kv := range os.Environ() {
		k, _, _ := strings.Cut(kv, "=")
		switch k {
		case "GIT_DIR", "GIT_WORK_TREE", "GIT_COMMON_DIR", "GIT_INDEX_FILE", "GIT_PREFIX", "GIT_OBJECT_DIRECTORY",
			"GIT_ALTERNATE_OBJECT_DIRECTORIES", "GIT_NAMESPACE", "GIT_SHALLOW_FILE", "GIT_GRAFT_FILE", "GIT_CONFIG",
			"GIT_CONFIG_PARAMETERS", "GIT_CONFIG_COUNT", "GIT_IMPLICIT_WORK_TREE", "GIT_INTERNAL_SUPER_PREFIX",
			"GIT_NO_REPLACE_OBJECTS", "GIT_REPLACE_REF_BASE":
			continue
		}
		out = append(out, kv)
	}
	return append(out, add...)
}

// entry is one line of git ls-tree -r.
type entry struct{ mode, oid, path string }

func entries(ctx context.Context, g gitAt, tree string) ([]entry, error) {
	out, err := g.out(ctx, nil, "ls-tree", "-r", "-z", tree)
	if err != nil {
		return nil, err
	}
	var es []entry
	for l := range strings.SplitSeq(out, "\x00") {
		meta, path, ok := strings.Cut(l, "\t")
		f := strings.Fields(meta)
		if !ok || len(f) != 3 {
			continue
		}
		es = append(es, entry{f[0], f[2], path})
	}
	return es, nil
}
