package main

import (
	"fmt"
	"io"
	"os"

	"github.com/netbja/agent-bus-monitor/codeintel"
)

// runCodeIntel is agentbus code-intel (code-intel spec); this step has its
// watchdog only: code-intel watch --parent <pid>:<start> [--cgroup <dir>]
// -- <backend argv>, which the relay starts per backend (§5). No project, no
// broker. It returns the backend's exit code, 2 for a usage error, 1 when
// the backend could not be started (the relay gone included).
func runCodeIntel(args []string, stderr io.Writer) int {
	if len(args) == 0 || args[0] != "watch" {
		fmt.Fprintln(stderr, "usage: agentbus code-intel watch --parent <pid>:<start> [--cgroup <dir>] -- <backend argv...>")
		return 2
	}
	o := codeintel.WatchOpts{Env: os.Environ(), Stdin: os.Stdin, Stdout: os.Stdout, Stderr: os.Stderr}
	rest := args[1:]
	var parent string
	for len(rest) > 0 && rest[0] != "--" {
		if len(rest) < 2 {
			return codeIntelUsage(stderr, "a flag without its value: "+rest[0])
		}
		switch rest[0] {
		case "--parent":
			parent = rest[1]
		case "--cgroup":
			o.Cgroup = rest[1]
		default:
			return codeIntelUsage(stderr, "unknown flag "+rest[0])
		}
		rest = rest[2:]
	}
	if len(rest) < 2 {
		return codeIntelUsage(stderr, "no backend command after --")
	}
	var err error
	if o.Parent, o.ParentStart, err = codeintel.ParseParent(parent); err != nil {
		return codeIntelUsage(stderr, err.Error())
	}
	o.Argv = rest[1:]
	code, err := codeintel.Watch(o)
	if err != nil {
		fmt.Fprintln(stderr, "agentbus code-intel watch:", err)
		return 1
	}
	return code
}

func codeIntelUsage(stderr io.Writer, why string) int {
	fmt.Fprintln(stderr, "agentbus code-intel watch: "+why+"\nusage: agentbus code-intel watch --parent <pid>:<start> [--cgroup <dir>] -- <backend argv...>")
	return 2
}
