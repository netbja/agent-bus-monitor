package service

import (
	"os"
	"path/filepath"

	"github.com/netbja/agent-bus-monitor/buildinfo"
)

// InstalledBin is the agentbus installed on this machine, the one that the units
// run: the file every install replaces, whatever build it holds now. A build of
// setup's names it; another is the file it was started as, which a unit names in
// full. It is no link's target: an install may replace the link.
func InstalledBin() string { return installedBin(buildinfo.Bin, os.Args[0], os.Executable) }

func installedBin(stamped, arg0 string, exe func() (string, error)) string {
	if stamped != "" {
		return filepath.Join(filepath.Dir(stamped), "agentbus")
	}
	if filepath.IsAbs(arg0) {
		return arg0
	}
	p, _ := exe()
	return p
}
