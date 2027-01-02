package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"slices"
	"strings"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/internal/agentcaller"
	"github.com/netbja/agent-bus-monitor/internal/life"
	"github.com/netbja/agent-bus-monitor/rolecfg"
)

const createUsage = "usage: agentbus -p <p> create [<path>] [--dry-run] [--json]"

// createDeps is what agentbus create touches: start's own values, and the life
// of the name.
type createDeps struct {
	startDeps
	BrokerGiven bool                        // --url or --host was given: refused
	Holder      func(command string) string // why not, when a holder is above this process
	Lock        func(project string) (func(), error)
	// Claim makes this machine the project's and gives the name its id, or
	// refuses; dry only says whether it would. before and after are the id that
	// the broker has, "" for none.
	Claim func(ctx context.Context, project string, dry bool) (before, after string, err error)
}

func realCreateDeps(stdout, stderr io.Writer) createDeps {
	return createDeps{startDeps: realStartDeps(stdout, stderr), Holder: underHolder(os.Getenv),
		Lock: func(project string) (func(), error) { return upLock(upCacheDir(os.Getenv))(project, false) },
		Claim: func(ctx context.Context, project string, dry bool) (before, after string, err error) {
			c, err := bus.ConnectContext(ctx, "")
			if err != nil {
				return "", "", fmt.Errorf("the broker does not answer: %w; nothing done", err)
			}
			defer c.Close()
			b, err := bus.Open(c, project)
			if err != nil {
				return "", "", fmt.Errorf("the broker does not answer: %w; nothing done", err)
			}
			if !b.Unmade() { // one that is has no id, and its broker may not run yet
				if before, err = b.ProjectID(ctx); err != nil {
					return "", "", fmt.Errorf("the broker cannot say whether %s has an id: %w; nothing done", project, err)
				}
			}
			if b, _, err = toCreate(ctx, c, b, os.Getenv, dry, nativeAnswers); err != nil {
				return before, "", err
			}
			if dry {
				return before, before, lifeWould(ctx, b)
			}
			if err := lifeGoOn(ctx, b, true); err != nil {
				return before, "", err
			}
			if after, err = b.ProjectID(ctx); err != nil {
				return before, "", fmt.Errorf("the id of %s cannot be read back: %w; run it again", project, err)
			}
			return before, after, nil
		}}
}

// createResult is create --json: the plan, or what was done.
type createResult struct {
	V        int    `json:"v"`
	Op       string `json:"op"`
	Project  string `json:"project"`
	ID       string `json:"project_id"` // "" when the name has none
	Folder   string `json:"folder"`
	Template string `json:"template"`
	Outcome  string `json:"outcome"` // planned, created, unchanged
}

// runCreate is agentbus create (project-admin §7.3): the project's template as
// start --save writes it, and its id claimed; nothing started. The project
// comes from the command line alone. A template that is there is never
// rewritten.
func runCreate(ctx context.Context, project string, args []string, d createDeps) int {
	fail := func(format string, a ...any) int {
		fmt.Fprintf(d.Err, "agentbus create: "+format+"\n", a...)
		return 1
	}
	// Before any read: the caller names the broker that says who it is, and an
	// empty one knows nobody.
	const act, command = "the creation of a project", "agentbus create"
	if why := agentcaller.Refuse(ctx, d.Env, nil, act, command); why != "" {
		return fail("%s", why)
	}
	if d.BrokerGiven { // up uses the environment's: a claim elsewhere makes two lives
		fmt.Fprintln(d.Err, "agentbus create takes no --url and no --host: up uses the environment's broker; set REDIS_URL or REDIS_HOST instead")
		return 2
	}
	if why := d.Holder(command); why != "" {
		return fail("%s", why)
	}
	args, dry := extractBool(args, "--dry-run")
	args, asJSON := extractBool(args, "--json")
	if len(args) > 1 || len(args) == 1 && strings.HasPrefix(args[0], "-") {
		fmt.Fprintln(d.Err, createUsage)
		return 2
	}
	if project == "" { // never the environment's (§7.2)
		fmt.Fprintf(d.Err, "agentbus create: name the project with -p: AGENT_BUS_PROJECT is not read here\n%s\n", createUsage)
		return 2
	}
	if why := agentcaller.Refuse(ctx, d.Env, d.Ancestor, act, command); why != "" {
		return fail("%s", why)
	}
	path := "."
	if len(args) == 1 {
		path = args[0]
	}
	m, err := d.Manifest()
	if err != nil {
		return fail("role manifest: %v", err)
	}
	p, err := deduceFolder(path, true, d.Env, m)
	if err != nil {
		return fail("%v", err)
	}
	if err := p.setProject(project, "-p", d.Env, m); err != nil {
		return fail("%v", err)
	}
	if !p.Existing {
		// projlist lists no template that it cannot read: never write over one.
		if _, err := os.Lstat(p.Template); !errors.Is(err, fs.ErrNotExist) {
			return fail("%s is there and cannot be read as a template: mend it, or move it aside; nothing done", p.Template)
		}
		switch {
		case p.NameAsk != "":
			return fail("%s: give yours with agentbus identity set <name>", p.NameAsk)
		case p.TeamAsk != "":
			return fail("%s: choose the team with agentbus start", p.TeamAsk)
		}
		if err := checkClientsHere(d.startDeps, m, p.Team); err != nil {
			return fail("%v", err)
		}
		if _, _, err := d.templateSources(); err != nil { // before the claim, and for a dry run
			return fail("%v; nothing done", err)
		}
		for _, n := range p.Notes {
			fmt.Fprintln(d.Err, n)
		}
	}

	r := createResult{V: 1, Op: "create", Project: project, Folder: p.Folder, Template: p.Template, Outcome: "planned"}
	if !dry {
		unlock, err := d.Lock(project)
		if err != nil {
			return fail("%v; nothing done", err)
		}
		defer unlock()
	}
	before, after, err := d.Claim(ctx, project, dry)
	if err != nil {
		return fail("%v", err)
	}
	r.ID = after
	if !dry {
		if !p.Existing {
			if err := newTemplate(d.startDeps, m, p, rolecfg.StartTable{}, true); err != nil {
				return fail("the id is claimed, and the template is not written: %v; run it again to finish", err)
			}
		}
		if r.Outcome = "created"; p.Existing && before == after {
			r.Outcome = "unchanged"
		}
	}
	if asJSON {
		out, _ := json.MarshalIndent(r, "", "  ")
		fmt.Fprintln(d.Out, string(out))
		return 0
	}
	template := "written to " + p.Template
	if p.Existing {
		template = "kept as it is, " + p.Template
	}
	id := after
	switch {
	case id == "" && dry:
		id = "claimed, unless its keys on the broker are an older build's: then its dispatcher claims it"
	case id == "":
		id = "none yet: its dispatcher claims it at its next start"
	}
	head := map[string]string{"planned": "--dry-run: nothing written; create would do this", "created": "created; nothing started",
		"unchanged": "it exists already: nothing changed"}[r.Outcome]
	fmt.Fprintf(d.Out, "%s: %s\n  folder    %s\n  template  %s\n  id        %s\n", project, head, p.Folder, template, id)
	if !dry {
		fmt.Fprintf(d.Out, "start it with agentbus -p %s up\n", project)
	}
	return 0
}

// lifeWould is lifeGoOn for a command that would take the machine, and only
// asks: its refusals, nothing written.
func lifeWould(ctx context.Context, b *bus.Bus) error {
	h, err := life.On(b.Project(), os.Getenv)
	if err != nil {
		return err
	}
	s, err := h.Look(ctx, b)
	if err != nil {
		return fmt.Errorf("%w; nothing done", err)
	}
	if err := keptName(s); err != nil {
		return err
	}
	return s.Would(ctx, lifeRunning(b.Project()))
}

// keptName refuses a new project under the name of one of agent-bus's folders.
func keptName(s life.Seen) error {
	if s.State == life.Free && s.ID == "" && !s.Keys && slices.Contains(life.KeptNames, s.P) {
		return fmt.Errorf("%s is the name of a folder that agent-bus keeps beside the projects': take another one; nothing done", s.P)
	}
	return nil
}
