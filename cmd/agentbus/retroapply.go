package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"strings"

	"github.com/netbja/agent-bus-monitor/bus"
)

// agentbus retro apply <task> (retro-peer-approval §6.1, §10 step 2): docs'
// mechanical apply of a routed retro. It branches retro/<task> from
// origin/<base> and commits each row bus.RetroApplicable passes, its exact
// patch alone, with the trailers Retro, Retro-Digest and Approved-By. A row
// whose file moved on the base since propose is a conflict, reported, not
// applied. docs never edits a patch; the record and its journal line stay
// docs' (step 5 of its skill) until the peers' step renders them.

// retroRepo is the checkout retro apply works in.
type retroRepo interface {
	// Clean refuses a work tree with any change or untracked file.
	Clean() error
	// Branch creates name from the base and switches to it; it refuses a
	// branch that exists.
	Branch(name string) error
	// Apply applies patch to the work tree and the index.
	Apply(patch string) error
	// Commit commits the index with msg and returns the commit's id.
	Commit(msg string) (string, error)
}

// gitRetro is retroRepo on the current repository, base origin/<base>.
type gitRetro struct{ base string }

func gitRetroRepo(base string) retroRepo { return gitRetro{base} }

func (g gitRetro) run(stdin string, args ...string) (string, error) {
	cmd := exec.Command("git", args...)
	if stdin != "" {
		cmd.Stdin = strings.NewReader(stdin)
	}
	out, err := cmd.CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("git %s: %v: %s", args[0], err, strings.TrimSpace(string(out)))
	}
	return strings.TrimSpace(string(out)), nil
}

func (g gitRetro) Clean() error {
	st, err := g.run("", "status", "--porcelain")
	if err != nil {
		return err
	}
	if st != "" {
		return errors.New("the work tree is not clean: commit or remove its changes first")
	}
	return nil
}

func (g gitRetro) Branch(name string) error {
	if _, err := g.run("", "rev-parse", "--verify", "--quiet", "refs/heads/"+name); err == nil {
		return fmt.Errorf("branch %s exists: the retro was applied already, or remove it first", name)
	}
	_, err := g.run("", "switch", "-q", "-c", name, "origin/"+g.base)
	return err
}

func (g gitRetro) Apply(patch string) error {
	_, err := g.run(patch, "apply", "--index", "-")
	return err
}

func (g gitRetro) Commit(msg string) (string, error) {
	if _, err := g.run(msg, "commit", "-q", "-F", "-"); err != nil {
		return "", err
	}
	return g.run("", "rev-parse", "HEAD")
}

// retroApply is agentbus retro apply <task>: docs alone, a routed retro, a
// clean tree, a new branch retro/<task>; then each row in order.
func retroApply(ctx context.Context, d retroDeps, b retroPlusBus, p retroPlusDeps, task string, out io.Writer) error {
	if d.Self != bus.RetroDocs {
		return fmt.Errorf("retro apply is %s's act, not %q's", bus.RetroDocs, d.Self)
	}
	if p.Repo == nil || p.Git == nil {
		return errors.New("retro apply: no checkout to apply in")
	}
	rec, err := b.Retro(ctx, task)
	if err != nil {
		return err
	}
	if rec.State != bus.RetroRouted {
		return fmt.Errorf("retro apply: %s is %s, not routed: master routes it first", task, rec.State)
	}
	if err := p.Repo.Clean(); err != nil {
		return fmt.Errorf("retro apply: %w", err)
	}
	branch := "retro/" + task
	if err := p.Repo.Branch(branch); err != nil {
		return fmt.Errorf("retro apply: %w", err)
	}
	applied := 0
	for _, r := range rec.Rows {
		row, err := b.RetroApplicable(ctx, rec, r.N)
		if err != nil {
			fmt.Fprintf(out, "#%d not applied: %v\n", r.N, err)
			continue
		}
		if why := retroBaseMoved(p, row); why != "" {
			retroConflict(out, task, row.N, why)
			continue
		}
		if err := p.Repo.Apply(row.Patch); err != nil {
			retroConflict(out, task, row.N, fmt.Sprintf("%s: the patch does not apply (%v)", row.File, err))
			continue
		}
		var entry string
		for _, o := range rec.Outcomes {
			if o.N == row.N {
				entry = o.Entry
			}
		}
		msg := fmt.Sprintf("retro %s #%d: %s\n\nRetro: %s #%d\nRetro-Digest: %s\nApproved-By: %s\n",
			task, row.N, strings.Join(strings.Fields(row.Lesson), " "), task, row.N, row.Digest, entry)
		id, err := p.Repo.Commit(msg)
		if err != nil {
			return fmt.Errorf("retro apply: #%d: %w", row.N, err)
		}
		applied++
		fmt.Fprintf(out, "#%d applied: %s %s\n", row.N, id, row.File)
	}
	_, err = fmt.Fprintf(out, "%d applied on %s; now write the record (docs/memory/retros/<date>-%s.md) from retro show, commit it, then deliver\n", applied, branch, task)
	return err
}

// retroBaseMoved says why row's file is not the one proposed against: gone,
// changed, or a new skill's file now there. "" when it is the same.
func retroBaseMoved(p retroPlusDeps, row bus.RetroRow) string {
	f, err := p.Git(row.File)
	switch {
	case err != nil:
		return fmt.Sprintf("%s unread on the base (%v)", row.File, err)
	case row.Blob == bus.RetroBlobAbsent && f.Exists:
		return row.File + " exists on the base now"
	case row.Blob != bus.RetroBlobAbsent && !f.Exists:
		return row.File + " is gone from the base"
	case row.Blob != bus.RetroBlobAbsent && f.Blob != row.Blob:
		return row.File + " changed on the base since propose"
	}
	return ""
}

func retroConflict(out io.Writer, task string, n int, why string) {
	fmt.Fprintf(out, "#%d conflict: %s; not applied, tell master: agentbus report docs --to master \"retro %s #%d: conflict, %s\"\n", n, why, task, n, why)
}
