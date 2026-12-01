package bus

import (
	"errors"
	"syscall"
)

// A sandbox-refused bus call (codex-sandbox-network part 2, spec
// docs/superpowers/specs/2026-11-30-codex-sandbox-network-design.md §4): a
// client's sandbox that denies the broker makes the dial fail with EPERM
// (probed with codex sandbox, read-only) or EACCES. The refused process
// cannot report it to the bus, so the CLI prints BusRefusedMarker and the
// dispatcher reads it on the agent's screen.

// BusRefusedMarker is the line the CLI prints when its broker dial is
// refused by a sandbox: fixed, and short enough never to wrap in a pane.
const BusRefusedMarker = "agentbus: bus-refused: a sandbox denied the broker connection"

// SandboxRefused reports whether err is a dial a sandbox refused (EPERM or
// EACCES), not a broker that is down or absent.
func SandboxRefused(err error) bool {
	return errors.Is(err, syscall.EPERM) || errors.Is(err, syscall.EACCES)
}
