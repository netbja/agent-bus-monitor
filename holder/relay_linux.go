package holder

import (
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/netbja/agent-bus-monitor/agentstate"
)

// relayArgsMax bounds the cmdline read for the code-intel relay: its argv is
// a path and eight short words, far below; a longer one is not the relay.
// Read whole up to it, never cut (security F1 on code-intel-2).
const relayArgsMax = 4096

// selfExe is the holder's own executable, resolved: the agentbus a relay
// must run (the launcher declares the same one). "" when unknown: no
// process is then the relay.
var selfExe = func() string {
	p, err := os.Executable()
	if err != nil {
		return ""
	}
	r, err := filepath.EvalSymlinks(p)
	if err != nil {
		return ""
	}
	return r
}

// relayHelperOf names the clients that declare the code-intel relay
// (agentstate.RelayHelperOf) when the process's executable exe, as
// /proc/<pid>/exe reads it, is self and its whole cmdline is exactly the
// relay's; nil otherwise, and nil for anything unread or unknown (fail
// closed: the process counts). A binary replaced since it started reads
// "<path> (deleted)": not self.
func relayHelperOf(exe, self string, cmdline []byte) []string {
	if self == "" || exe != self || len(cmdline) == 0 || len(cmdline) > relayArgsMax {
		return nil
	}
	argv := strings.Split(strings.TrimSuffix(string(cmdline), "\x00"), "\x00")
	return agentstate.RelayHelperOf(argv)
}

// procRelayHelperOf reads pid's executable and cmdline for relayHelperOf.
func procRelayHelperOf(pid int, self string) []string {
	if self == "" {
		return nil
	}
	dir := "/proc/" + strconv.Itoa(pid)
	exe, err := os.Readlink(dir + "/exe")
	if err != nil {
		return nil
	}
	f, err := os.Open(dir + "/cmdline")
	if err != nil {
		return nil
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, relayArgsMax+1))
	if err != nil {
		return nil
	}
	return relayHelperOf(exe, self, b)
}

// helperOf is pid's clients: by helper_branch_args on its argv
// (agentstate.HelperOf), and as the proven code-intel relay.
func helperOf(pid int, self string) []string {
	out := agentstate.HelperOf(procArgs(pid))
	for _, c := range procRelayHelperOf(pid, self) {
		if !slices.Contains(out, c) {
			out = append(out, c)
		}
	}
	slices.Sort(out)
	return out
}
