//go:build !linux

package servermode

import (
	"os/exec"
	"testing"
)

func namespaces(*exec.Cmd) {}

func mounts(t *testing.T) { t.Skip("Linux only") }

func hidePIDs(t *testing.T) { t.Skip("Linux only") }
