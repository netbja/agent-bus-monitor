package holder

import (
	"fmt"
	"io"
	"os"
	"syscall"

	"github.com/netbja/agent-bus-monitor/cgroot"
)

// Cgroups is a delegated holder's own cgroup tree (resource-limits §12.6,
// step 4d-1; spec docs/superpowers/specs/2026-11-25-agent-resource-limits-design.md):
// each terminal in holder/agents/<project>.<role>.<term> with cap B, born
// there by CLONE_INTO_CGROUP; no systemd-run. Set up once at Listen; a
// holder whose setup fails runs as before (its scopes, else uncapped).
type Cgroups struct {
	// Setup makes the tree and moves the holder into holder/self.
	Setup func() (CgroupTree, error)
	// Limits is cap B for a launch, as memory.max and memory.swap.max take
	// it (bytes; "" sets none), read at each launch; why, when a limit set
	// could not be worked out (it is then not set, and said).
	Limits func() (mem, swap, why string)
	// Kill ends what is left in a terminal's cgroup at its end (nil:
	// cgroot.KillAll): off the pty's group, as a scope's stop does (§12.5).
	Kill func(dir string) error
	// Log takes the holder's lines about cgroups (nil: stderr).
	Log io.Writer
}

// CgroupTree is the tree the holder asks (cgroot.HolderTree).
type CgroupTree interface {
	Agent(name, mem, swap string) (cgroot.AgentCgroup, error)
	SharedLeaf() (cgroot.AgentCgroup, error) // the uncapped leaf a pane takes when its own cgroup cannot be made
	Remove(dir string) error
}

func (s *Server) cgroupLog(format string, a ...any) {
	var w io.Writer = os.Stderr
	if s.cfg.Cgroups != nil && s.cfg.Cgroups.Log != nil {
		w = s.cfg.Cgroups.Log
	}
	fmt.Fprintf(w, "holder: "+format+"\n", a...)
}

// setupCgroups is Listen's: the tree, or why not (said once).
func (s *Server) setupCgroups() {
	c := s.cfg.Cgroups
	if c == nil || c.Setup == nil {
		return
	}
	tree, err := c.Setup()
	if err != nil {
		s.cgroupLog("not a delegated holder (%v): each terminal starts as before", err)
		return
	}
	s.tree = tree
}

// endCgroup kills what is left in a terminal's cgroup, then removes it (a
// terminal's end: in its own goroutine, waited for by Shutdown).
func (s *Server) endCgroup(id, dir string) {
	kill := cgroot.KillAll
	if k := s.cfg.Cgroups.Kill; k != nil {
		kill = func(d string) (cgroot.KillMethod, error) { return cgroot.KillCgroup, k(d) }
	}
	if _, err := kill(dir); err != nil {
		s.cgroupLog("terminal %s: what is left in %s: %v", id, dir, err)
	}
	if err := s.tree.Remove(dir); err != nil {
		s.cgroupLog("terminal %s: %v", id, err)
	}
}

// closeFD closes the cgroup's fd once the pane is cloned into it.
func closeFD(fd int) {
	if fd >= 0 {
		_ = syscall.Close(fd)
	}
}
