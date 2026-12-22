package holder

import (
	"debug/buildinfo"
	"io"
	"os"
	"slices"
	"strconv"
	"strings"

	"github.com/netbja/agent-bus-monitor/agentstate"
)

// relayArgsMax bounds the cmdline read for the code-intel relay: its argv is
// a path and eight short words, far below; a longer one is not the relay.
// Read whole up to it, never cut (security F1 on code-intel-2).
const relayArgsMax = 4096

// agentbusMain is the main package Go built into every agentbus.
const agentbusMain = "github.com/netbja/agent-bus-monitor/cmd/agentbus"

// relayHelperOf names the clients that declare the code-intel relay
// (agentstate.RelayHelperOf) when the process's whole cmdline is exactly the
// relay's and program, asked only then, says its executable is agentbus; nil
// otherwise, and nil for anything unread or unknown (fail closed: the
// process counts).
//
// Which copy of agentbus it is does not matter, and cannot: the holder runs
// from its own versioned directory, the relay from the path the launcher
// declared, and an update replaces that file under a running relay. A path
// equal to the holder's never matched in production (code-intel-bg-skip).
func relayHelperOf(program func() string, cmdline []byte) []string {
	if len(cmdline) == 0 || len(cmdline) > relayArgsMax {
		return nil
	}
	argv := strings.Split(strings.TrimSuffix(string(cmdline), "\x00"), "\x00")
	clients := agentstate.RelayHelperOf(argv)
	if len(clients) == 0 || program() != agentbusMain {
		return nil
	}
	return clients
}

// programOf is the main package of pid's executable, from the build
// information Go writes in it; "" for another program, or one not read.
// /proc/<pid>/exe opens the file it runs, replaced on disk or not.
func programOf(pid int) string {
	bi, err := buildinfo.ReadFile("/proc/" + strconv.Itoa(pid) + "/exe")
	if err != nil {
		return ""
	}
	return bi.Path
}

// procRelayHelperOf reads pid's cmdline and program for relayHelperOf.
func procRelayHelperOf(pid int) []string {
	f, err := os.Open("/proc/" + strconv.Itoa(pid) + "/cmdline")
	if err != nil {
		return nil
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, relayArgsMax+1))
	if err != nil {
		return nil
	}
	return relayHelperOf(func() string { return programOf(pid) }, b)
}

// helperOf is pid's clients: by helper_branch_args on its argv
// (agentstate.HelperOf), and as the proven code-intel relay.
func helperOf(pid int) []string {
	out := agentstate.HelperOf(procArgs(pid))
	for _, c := range procRelayHelperOf(pid) {
		if !slices.Contains(out, c) {
			out = append(out, c)
		}
	}
	slices.Sort(out)
	return out
}
