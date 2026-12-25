package main

import (
	"fmt"
	"io"
	"strings"
)

// namedForUp puts the project of -p where up reads it, before up's own words
// (project-admin §7.3): up <p> [<path>] and -p <p> up [<path>] are the same.
// After -p the next word is the folder; the project's name may stand there
// again, alone when no folder here has that name, or before a folder.
func namedForUp(project string, args []string, isDir func(string) bool) ([]string, error) {
	if project == "" {
		return args, nil
	}
	word := func(i int) bool { return i < len(args) && !strings.HasPrefix(args[i], "-") }
	if word(0) && args[0] == project && (word(1) || !isDir(args[0])) {
		args = args[1:]
	}
	if word(0) && !isDir(args[0]) {
		return nil, fmt.Errorf("%q is not a folder: with -p %s, the word after up is the project's folder", args[0], project)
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
