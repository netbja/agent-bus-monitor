package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/netbja/agent-bus-monitor/bus"
)

// The sorts of unplanned work by the CLI (plan-lifecycle §A3, Q4; step 2b):
// plan attach, plan ignore and plan next add, each with its undo. Master's
// needs --reason; the person's names them with --as, from a shell no agent
// runs. busmon's a, n, x and z call bus.SortUnplanned with the person's name.

// sortCaller is who sorts: master (AGENT_BUS_AGENT=master), or the person
// (no agent environment, no registered agent among the ancestors), named by
// --as. Another agent never reaches here (planWrites).
func sortCaller(ctx context.Context, getenv func(string) string, as string) (by string, person bool, err error) {
	if getenv("AGENT_BUS_AGENT") == "master" {
		if as != "" {
			return "", false, errors.New("--as is the person's: master's sort gives --reason")
		}
		return "master", false, nil
	}
	if as == "" {
		return "", false, errors.New("the person's sort names them: --as <person>")
	}
	if !bus.ValidName(as) {
		return "", false, fmt.Errorf("--as %q is not a valid name", as)
	}
	d := requestCallerDeps{Getenv: getenv, AgentCaller: requestDeps.AgentCaller}
	if err := refuseAgentForPriority(ctx, d, "a sort as the person", "on the item in busmon's Plan tab"); err != nil {
		return "", false, err
	}
	return as, true, nil
}

// planSort runs one sort: the verb's arguments are read by the caller.
func planSort(ctx context.Context, b *bus.Bus, getenv func(string) string, s bus.Sort, as string) (bool, error) {
	by, person, err := sortCaller(ctx, getenv, as)
	if err != nil {
		return false, err
	}
	s.By, s.Person = by, person
	return b.SortUnplanned(ctx, s)
}

// sortFlags takes --reason, --as and --undo from args.
func sortFlags(args []string) (rest []string, reason, as string, undo bool) {
	args, reason = extractFlag(args, "--reason")
	args, as = extractFlag(args, "--as")
	args, undo = extractBool(args, "--undo")
	return args, reason, as, undo
}

// planAttachCmd: plan attach <task> <item> [--reason <r>] [--as <person>] [--undo].
func planAttachCmd(ctx context.Context, b *bus.Bus, getenv func(string) string, args []string, out io.Writer) (bool, error) {
	args, reason, as, undo := sortFlags(args)
	if len(args) != 2 {
		return false, nil
	}
	s := bus.Sort{Action: bus.SortAttach, Task: args[0], Item: args[1], Reason: reason}
	if undo {
		s.Action = bus.SortUnattach
	}
	changed, err := planSort(ctx, b, getenv, s, as)
	switch {
	case err != nil:
		return true, err
	case undo:
		fmt.Fprintf(out, "%s: %s detached\n", s.Task, s.Item)
	case !changed:
		fmt.Fprintf(out, "%s: %s already attached\n", s.Task, s.Item)
	default:
		fmt.Fprintf(out, "%s: %s attached\n", s.Task, s.Item)
	}
	return true, nil
}

// planIgnoreCmd: plan ignore <pr>|pr:<n>|req:<task> [--reason <r>] [--as <person>] [--undo].
func planIgnoreCmd(ctx context.Context, b *bus.Bus, getenv func(string) string, args []string, out io.Writer) (bool, error) {
	args, reason, as, undo := sortFlags(args)
	if len(args) != 1 {
		return false, nil
	}
	item, shown := args[0], args[0]
	if n, err := strconv.Atoi(strings.TrimPrefix(item, "#")); err == nil {
		if n <= 0 {
			return false, nil
		}
		item, shown = "pr:"+strconv.Itoa(n), "#"+strconv.Itoa(n)
	} else if !strings.HasPrefix(item, "pr:") && !strings.HasPrefix(item, "req:") {
		return false, nil
	}
	s := bus.Sort{Action: bus.SortIgnore, Item: item, Reason: reason}
	if undo {
		s.Action = bus.SortUnignore
	}
	changed, err := planSort(ctx, b, getenv, s, as)
	switch {
	case err != nil:
		return true, err
	case undo:
		fmt.Fprintf(out, "%s no longer ignored: plan work again\n", shown)
	case !changed:
		fmt.Fprintf(out, "%s already ignored\n", shown)
	default:
		fmt.Fprintf(out, "%s ignored: not plan work\n", shown)
	}
	return true, nil
}

// planNextCmd: plan next [show] [--json] | plan next add <item> [--reason
// <r>] [--as <person>] | plan next drop <item> [--reason <r>] [--as <person>]
// | plan next draft <path>. The next plan's items feed only the release
// draft (§A4), never the active plan.
func planNextCmd(ctx context.Context, b *bus.Bus, repo string, getenv func(string) string, args []string, out io.Writer) (bool, error) {
	if len(args) == 2 && args[0] == "draft" {
		return true, planNextDraft(ctx, b, repo, getenv("AGENT_BUS_AGENT"), args[1], out)
	}
	if len(args) == 0 || args[0] == "show" || args[0] == "--json" {
		if len(args) > 0 && args[0] == "show" {
			args = args[1:]
		}
		args, asJSON := extractBool(args, "--json")
		if len(args) != 0 {
			return false, nil
		}
		return true, planNextShow(ctx, b, asJSON, out)
	}
	verb := args[0]
	args, reason, as, undo := sortFlags(args[1:])
	if undo || len(args) != 1 || (verb != "add" && verb != "drop") {
		return false, nil
	}
	s := bus.Sort{Action: bus.SortNext, Item: args[0], Reason: reason}
	if verb == "drop" {
		s.Action = bus.SortUnnext
	}
	changed, err := planSort(ctx, b, getenv, s, as)
	switch {
	case err != nil:
		return true, err
	case verb == "drop":
		fmt.Fprintf(out, "%s dropped from the next plan\n", s.Item)
	case !changed:
		fmt.Fprintf(out, "%s already in the next plan\n", s.Item)
	default:
		fmt.Fprintf(out, "%s added to the next plan (the release draft reads it)\n", s.Item)
	}
	return true, nil
}

func planNextShow(ctx context.Context, b *bus.Bus, asJSON bool, out io.Writer) error {
	items, err := b.PlanNext(ctx)
	if err != nil {
		return err
	}
	if asJSON {
		if items == nil {
			items = []bus.PlanNextItem{}
		}
		return json.NewEncoder(out).Encode(items)
	}
	if len(items) == 0 {
		_, err = fmt.Fprintln(out, "the next plan holds no item")
		return err
	}
	for _, it := range items {
		line := it.Item
		if it.Title != "" {
			line += "  " + it.Title
		}
		who := it.By
		if it.Person {
			who += " (the person)"
		}
		line += "  added by " + who
		if it.Reason != "" {
			line += ": " + it.Reason
		}
		if _, err := fmt.Fprintln(out, line); err != nil {
			return err
		}
	}
	return nil
}
