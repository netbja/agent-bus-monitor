package main

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
)

// claude-bp-guardrails-plan §3.6: agentbus review class prints the current
// branch's class against its base and the approvals it needs, the rule files'
// one answer to "whom do I challenge?". It reads what deliver reads: the
// merge-base diff and the base's guardrail list (reviewClass), under the
// project's review.depth.

type reviewClassWorld struct {
	cmds  map[string]dlvOut
	base  string
	depth string
	derr  error
}

func newReviewClassWorld(diff string) *reviewClassWorld {
	return &reviewClassWorld{base: "dev", depth: "paths", cmds: map[string]dlvOut{
		"rev-parse --verify --quiet HEAD^{commit}":                    {out: dlvH + "\n"},
		"rev-parse --verify --quiet refs/remotes/origin/dev^{commit}": {out: dlvMB + "\n"},
		"merge-base refs/remotes/origin/dev " + dlvH:                  {out: dlvMB + "\n"},
		"diff --no-renames --numstat -z " + dlvMB + " " + dlvH:        {out: diff},
		"ls-tree refs/remotes/origin/dev -- .agentbus/guardrails":     {},
	}}
}

func (w *reviewClassWorld) run(t *testing.T, args ...string) (int, string, string) {
	t.Helper()
	d := reviewClassDeps{
		Git: func(a ...string) (string, error) {
			r, ok := w.cmds[strings.Join(a, " ")]
			if !ok {
				return "", errExit1
			}
			return r.out, r.err
		},
		Base:  func() (string, error) { return w.base, nil },
		Depth: func() (string, error) { return w.depth, w.derr },
	}
	var out, errw bytes.Buffer
	code := runReviewClass(context.Background(), d, args, &out, &errw)
	return code, out.String(), errw.String()
}

func TestReviewClass(t *testing.T) {
	for _, c := range []struct {
		name, diff, want string
	}{
		{"normal", codeChange, "normal: 1 approval: challenge one code reviewer\n"},
		{"docs-only", docsChange, "docs-only: 1 approval: challenge one code reviewer\n"},
		{"risky", "1\t0\tbus/stream.go\x00", "risky: 2 approvals, one of them foureyes: challenge foureyes and one other code reviewer\n"},
	} {
		t.Run(c.name, func(t *testing.T) {
			code, out, errw := newReviewClassWorld(c.diff).run(t, "class")
			if code != 0 || out != c.want {
				t.Fatalf("exit %d, out %q (%s), want %q", code, out, errw, c.want)
			}
		})
	}
}

// A read that fails is risky, said with why; review.depth off prints the two
// approvals of before; unreadable settings are risky too.
func TestReviewClassFailClosedAndOff(t *testing.T) {
	w := newReviewClassWorld(codeChange)
	w.cmds["ls-tree refs/remotes/origin/dev -- .agentbus/guardrails"] = dlvOut{err: errExit1}
	if code, out, _ := w.run(t, "class"); code != 0 || !strings.HasPrefix(out, "risky: 2 approvals, one of them foureyes") || !strings.Contains(out, "the guardrail list could not be read") {
		t.Fatalf("unreadable list: exit %d %q", code, out)
	}
	w = newReviewClassWorld(codeChange)
	w.depth = "off"
	if code, out, _ := w.run(t, "class"); code != 0 || out != "review.depth = off: 2 approvals: challenge two code reviewers\n" {
		t.Fatalf("off: exit %d %q", code, out)
	}
	w = newReviewClassWorld(codeChange)
	w.derr = errors.New("config.toml: bad")
	if code, out, _ := w.run(t, "class"); code != 0 || !strings.HasPrefix(out, "risky: 2 approvals, one of them foureyes") || !strings.Contains(out, "config.toml: bad") {
		t.Fatalf("settings unreadable: exit %d %q", code, out)
	}
}

// No origin/<base>: the local base branch; neither: exit 1. A usage error: 2.
func TestReviewClassBaseAndUsage(t *testing.T) {
	w := newReviewClassWorld(codeChange)
	delete(w.cmds, "rev-parse --verify --quiet refs/remotes/origin/dev^{commit}")
	w.cmds["rev-parse --verify --quiet refs/heads/dev^{commit}"] = dlvOut{out: dlvMB + "\n"}
	w.cmds["merge-base refs/heads/dev "+dlvH] = dlvOut{out: dlvMB + "\n"}
	w.cmds["ls-tree refs/heads/dev -- .agentbus/guardrails"] = dlvOut{}
	if code, out, errw := w.run(t, "class"); code != 0 || out != "normal: 1 approval: challenge one code reviewer\n" {
		t.Fatalf("local base: exit %d %q %s", code, out, errw)
	}
	delete(w.cmds, "rev-parse --verify --quiet refs/heads/dev^{commit}")
	if code, _, errw := w.run(t, "class"); code != 1 || !strings.Contains(errw, "no branch dev") {
		t.Fatalf("no base: exit %d %q", code, errw)
	}
	if code, _, _ := newReviewClassWorld(codeChange).run(t, "class", "extra"); code != 2 {
		t.Fatalf("usage: exit %d", code)
	}
}
