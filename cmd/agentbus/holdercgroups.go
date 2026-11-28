package main

import (
	"fmt"
	"io"
	"os"
	"runtime"
	"strings"

	"github.com/netbja/agent-bus-monitor/cgroot"
	"github.com/netbja/agent-bus-monitor/config"
	"github.com/netbja/agent-bus-monitor/holder"
)

// holderCgroupDeps are what holderCgroups reads from the host (fakes in tests).
type holderCgroupDeps struct {
	goos   string
	getenv func(string) string
	pid    int
	ownDir func() (string, error) // the holder unit's cgroup
	ram    func() (int64, error)  // the host's RAM, for a percentage
	stderr io.Writer
}

func liveHolderCgroupDeps(getenv func(string) string) holderCgroupDeps {
	return holderCgroupDeps{goos: runtime.GOOS, getenv: getenv, pid: os.Getpid(), ownDir: cgroot.Default().OwnDir, ram: cgroot.MemTotal, stderr: os.Stderr}
}

// newHolderCgroups is mainHolder's (a test's holder process turns it off: no
// test writes the host's cgroups).
var newHolderCgroups = func(getenv func(string) string) (*holder.Cgroups, string) {
	return holderCgroups(liveHolderCgroupDeps(getenv))
}

// holderCgroups is a delegated holder's own tree (resource-limits §12.6,
// step 4d-1): on Linux, in a unit written with Delegate=yes, which says so
// in cgroot.DelegatedEnv (step 4d-2). Anywhere else nil and why: the holder
// runs as before. A unit systemd manages is never written, whatever its
// files allow. The limits are read from config.toml: holder/self's at
// setup, cap B at each launch.
func holderCgroups(d holderCgroupDeps) (*holder.Cgroups, string) {
	if d.goos != "linux" {
		return nil, "not Linux"
	}
	if d.getenv(cgroot.DelegatedEnv) != "1" {
		return nil, "the holder unit is not delegated (no " + cgroot.DelegatedEnv + "=1)"
	}
	bytesOf := func(name string) (string, string) {
		v := config.Machine(d.getenv).String(name)
		ram, err := d.ram()
		if err != nil {
			ram = 0
		}
		b, err := config.LimitBytes(v, ram)
		if err != nil {
			return "", name + " " + v + ": " + err.Error()
		}
		return b, ""
	}
	return &holder.Cgroups{
		Setup: func() (holder.CgroupTree, error) {
			dir, err := d.ownDir()
			if err != nil {
				return nil, err
			}
			self, why := bytesOf("limits.holder_self_max")
			if why != "" && d.stderr != nil {
				fmt.Fprintf(d.stderr, "holder: holder/self uncapped: %s\n", why)
			}
			t, err := cgroot.SetupHolder(dir, d.pid, self)
			if err != nil {
				return nil, err // never a nil *HolderTree in the interface
			}
			return t, nil
		},
		Limits: func() (string, string, string) {
			mem, w1 := bytesOf("limits.agent_memory_max")
			swap, w2 := bytesOf("limits.agent_swap_max")
			var why []string
			for _, w := range []string{w1, w2} {
				if w != "" {
					why = append(why, w)
				}
			}
			return mem, swap, strings.Join(why, "; ")
		},
	}, ""
}
