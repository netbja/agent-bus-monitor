//go:build !darwin

package hostsize

import "github.com/netbja/agent-bus-monitor/cgroot"

func memTotal() (int64, error) { return cgroot.MemTotal() }
