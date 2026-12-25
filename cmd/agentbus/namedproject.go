package main

import (
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/netbja/agent-bus-monitor/cli"
)

// upTakesValue says whether word is an option of up that takes a value, from
// up's help table, bootstrap's options included.
func upTakesValue(word string) bool {
	return slices.ContainsFunc(commands, func(c cli.Command) bool {
		return c.Name == "up" && slices.ContainsFunc(c.Flags, func(f cli.Flag) bool { return f.Arg != "" && "--"+f.Long == word })
	})
}

// namedForUp puts the project of -p where up reads it, before up's own words
// (project-admin §7.3): up <p> [<path>] and -p <p> up [<path>] are the same.
// After -p the one word is the folder, wherever the options stand; the
// project's name may stand there again, alone when no folder here has that
// name, or before a folder. Any other word is refused here, before up claims
// the name. The folder goes on as a path: bootstrap reads new, recall and
// broker as verbs.
func namedForUp(project string, args []string, isDir func(string) bool) ([]string, error) {
	if project == "" {
		return args, nil
	}
	var at []int // where the words are
	for i := 0; i < len(args); i++ {
		switch {
		case upTakesValue(args[i]):
			i++
		case !strings.HasPrefix(args[i], "-"):
			at = append(at, i)
		}
	}
	args = slices.Clone(args)
	if len(at) > 0 && args[at[0]] == project && (len(at) > 1 || !isDir(project)) {
		args = slices.Delete(args, at[0], at[0]+1)
		at = at[1:]
		for i := range at {
			at[i]--
		}
	}
	for _, i := range at {
		if !isDir(args[i]) {
			return nil, fmt.Errorf("%q is not a folder: with -p %s, the word after up is the project's folder", args[i], project)
		}
	}
	if len(at) > 1 {
		return nil, fmt.Errorf("two folders, %s and %s: name one", args[at[0]], args[at[1]])
	}
	if len(at) == 1 && !strings.Contains(args[at[0]], "/") {
		args[at[0]] = "./" + args[at[0]]
	}
	return append([]string{project}, args...), nil
}

// namedForDown is down's: its one word is the project, which -p may name
// instead, and both must be the same.
func namedForDown(project string, args []string) ([]string, error) {
	switch {
	case project == "" || len(args) > 1:
		return args, nil
	case len(args) == 1 && args[0] != project:
		return nil, fmt.Errorf("two projects, %s and %s: name one", project, args[0])
	}
	return []string{project}, nil
}

// runRestart is agentbus -p <p> restart: service restart, of every service the
// project has here. The holder and its terminals are left alone, and the
// project is never the environment's (§7.2).
func runRestart(project string, args []string, d func() serviceCmdDeps, stdout, stderr io.Writer) int {
	if len(args) > 0 || project == "" {
		fmt.Fprintln(stderr, "usage: agentbus -p <p> restart (one service alone: agentbus -p <p> service restart <kind>)")
		return 2
	}
	return runServiceCmd(project, []string{"restart"}, d(), stdout, stderr)
}
