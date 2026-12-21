package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/netbja/agent-bus-monitor/guardrail"
	"github.com/netbja/agent-bus-monitor/rolecfg"
)

// agentbus doctor permissions (claude-bp §7): what each Claude agent may do
// without asking. It lists the allows of each worktree's
// .claude/settings.local.json (the rules a person saved from a prompt) and of
// each role's launch tool_rules, and flags an allow that covers a dangerous
// command (rolecfg.DangerousCommands, the table Codex's saved rules are
// judged by) or allows any command, an allow that writes a guardrail path, and
// a gated Claude role launched without auto mode. It proposes the sandbox
// option per profile, never sets it. It reads those settings files and
// nothing beside them (never a .env), and writes nothing: --prune prints the
// jq line the person may run.

const doctorPermUsage = "usage: agentbus doctor [--dir <checkout>] permissions [--prune]"

// permRole is one role as launched: its client, profile, permission mode,
// check gate, sandbox option and launch allows.
type permRole struct {
	Name, Client, Profile, Permission string
	Gated, Sandbox                    bool
	Delivers                          bool // delivers = true: its own agentbus deliver allow is not flagged
	Allow                             []string
}

// permDeps is what the verb reads. Each nil-safe failure is said, never
// clean.
type permDeps struct {
	Worktrees  func(context.Context) ([]string, error)
	ReadFile   func(path string) ([]byte, error)
	Guardrails func(context.Context) ([]string, error)
	Roles      func() ([]permRole, error)
	// Files are the repository's files at origin/<base>: a path tracked as a
	// file is not a directory, so no guarded file is under it
	// (rolecfg.ClaudeAllowGuardrail); unread, every path may be one.
	Files func(context.Context) ([]string, error)
}

func runDoctorPermissions(ctx context.Context, d permDeps, args []string, stdout, stderr io.Writer) int {
	prune := false
	for _, a := range args {
		if a != "--prune" {
			fmt.Fprintln(stderr, doctorPermUsage)
			return 2
		}
		prune = true
	}
	wts, err := d.Worktrees(ctx)
	if err != nil {
		fmt.Fprintf(stderr, "agentbus doctor permissions: the worktrees could not be listed: %v\n", err)
		return 1
	}
	roles, err := d.Roles()
	if err != nil {
		fmt.Fprintf(stderr, "agentbus doctor permissions: the roles could not be read: %v\n", err)
		return 1
	}
	flags, unknown := 0, 0
	globs, err := d.Guardrails(ctx)
	if err != nil {
		globs = append([]string{}, guardrail.Floor...)
		fmt.Fprintf(stdout, "? guardrail list unreadable (%v): the floor only\n", err)
		unknown++
	}
	files, err := d.Files(ctx)
	if err != nil {
		fmt.Fprintf(stdout, "? the repository's files at the base unreadable (%v): every path may be a directory\n", err)
		unknown++
	}
	judge := func(rule string, except []string) string {
		if why := rolecfg.ClaudeAllowDangerExcept(rule, except); why != "" {
			return why
		}
		if g := rolecfg.ClaudeAllowGuardrail(rule, globs, files); g != "" {
			return "a guardrail path (" + g + ")"
		}
		return ""
	}
	var jq []string
	for _, wt := range wts {
		path := filepath.Join(wt, ".claude", "settings.local.json")
		data, err := d.ReadFile(path)
		if errors.Is(err, fs.ErrNotExist) {
			continue // no saved rule in this worktree
		}
		if err != nil {
			fmt.Fprintf(stdout, "? %s: unreadable (%v)\n", path, err)
			unknown++
			continue
		}
		var s struct {
			Permissions struct {
				Allow []string `json:"allow"`
			} `json:"permissions"`
		}
		if err := json.Unmarshal(data, &s); err != nil {
			fmt.Fprintf(stdout, "? %s: not readable as JSON (%v)\n", path, err)
			unknown++
			continue
		}
		for _, rule := range s.Permissions.Allow {
			if why := judge(rule, nil); why != "" { // a saved rule: flagged whoever saved it
				fmt.Fprintf(stdout, "✗ %s: allow %q: %s\n", path, rule, why)
				flags++
				jq = append(jq, jqPrune(path, rule))
			}
		}
	}
	proposed := map[string]bool{}
	var proposals []string
	for _, r := range roles {
		var except []string
		if r.Delivers { // decision 2026-11-02: the roles that deliver, 4-eyes proof bound to the head
			except = []string{"agentbus", "deliver"}
		}
		for _, rule := range r.Allow {
			if why := judge(rule, except); why != "" {
				fmt.Fprintf(stdout, "✗ role %s (launch tool_rules): allow %q: %s\n", r.Name, rule, why)
				flags++
			}
		}
		if r.Client != "claude-code" {
			continue
		}
		if r.Gated && r.Permission != "auto" {
			fmt.Fprintf(stdout, "✗ role %s: gated, launched with permission %q, not auto\n", r.Name, r.Permission)
			flags++
		}
		if !r.Sandbox && !proposed[r.Profile] {
			proposed[r.Profile] = true
			proposals = append(proposals, r.Profile)
		}
	}
	if len(proposals) > 0 { // one line for the project (claude-bp §7), never set
		fmt.Fprintf(stdout, "proposal: sandbox = true in the Claude profiles %s (roles.toml [profiles.<p>.options]): Bash runs in Claude Code's sandbox, never outside it\n", strings.Join(proposals, ", "))
	}
	if prune {
		for _, l := range jq {
			fmt.Fprintln(stdout, l)
		}
	}
	switch {
	case flags == 0 && unknown == 0:
		fmt.Fprintln(stdout, "no dangerous allow, no allow on a guardrail path, every gated Claude role in auto mode")
		return 0
	case flags > 0 && !prune:
		fmt.Fprintf(stdout, "%d flag(s), %d unknown: with --prune, the line that removes each saved allow\n", flags, unknown)
	default:
		fmt.Fprintf(stdout, "%d flag(s), %d unknown\n", flags, unknown)
	}
	return 1
}

// jqPrune is the line that removes rule from path's allows, for the person
// to run: jq writes a copy, then the copy replaces the file.
func jqPrune(path, rule string) string {
	enc, _ := json.Marshal(rule)
	q := shellQuote
	return "jq " + q(".permissions.allow -= ["+string(enc)+"]") + " " + q(path) + " > " + q(path+".new") + " && mv " + q(path+".new") + " " + q(path)
}

// realPermDeps reads the checkout dir's worktrees, the guardrail list at
// origin/<base> and the manifest's roles.
func realPermDeps(dir, base string) permDeps {
	return permDeps{
		Worktrees: func(ctx context.Context) ([]string, error) {
			out, err := gateGit(ctx, dir, "worktree", "list", "--porcelain")
			if err != nil {
				return nil, err
			}
			var wts []string
			for _, l := range strings.Split(string(out), "\n") {
				if p, ok := strings.CutPrefix(l, "worktree "); ok {
					wts = append(wts, p)
				}
			}
			if len(wts) == 0 {
				return nil, fmt.Errorf("git worktree list named none in %s", dir)
			}
			return wts, nil
		},
		ReadFile: os.ReadFile,
		Files: func(ctx context.Context) ([]string, error) {
			out, err := gateGit(ctx, dir, "ls-tree", "-r", "--name-only", "origin/"+base)
			if err != nil {
				return nil, err
			}
			var files []string // one per line: a name may hold a space
			for _, f := range strings.Split(string(out), "\n") {
				if f != "" {
					files = append(files, f)
				}
			}
			return files, nil
		},
		Guardrails: func(ctx context.Context) ([]string, error) {
			return guardrail.Read(func(args ...string) (string, error) {
				out, err := gateGit(ctx, dir, args...)
				return string(out), err
			}, "origin/"+base)
		},
		Roles: func() ([]permRole, error) {
			path, err := manifestPath(os.Environ())
			if err != nil {
				return nil, err
			}
			m, err := rolecfg.Load(path)
			if err != nil {
				return nil, err
			}
			var roles []permRole
			for _, name := range m.RoleNames() {
				p, err := m.Resolve(name)
				if err != nil {
					return nil, fmt.Errorf("role %s: %w", name, err)
				}
				rules, err := m.LaunchRules(name)
				if err != nil {
					return nil, fmt.Errorf("role %s: %w", name, err)
				}
				roles = append(roles, permRole{Name: name, Client: p.Client, Profile: p.Profile, Permission: p.Options["permission"],
					Gated: m.CheckGate(name), Sandbox: p.Options["sandbox"] == "true", Delivers: m.Delivers(name), Allow: rules.Allow})
			}
			return roles, nil
		},
	}
}
