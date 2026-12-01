package bus

// The concierge (spec docs/superpowers/specs/2026-11-27-concierge-design.md
// §5): one per host, the role concierge in the host project concierge, with
// its own broker user (ACLConcierge). The person's words to it go to the
// person stream, which busmon alone writes (§5.3), with the set of rejected
// proposals and the hash of pinned entries (§5.4).

const (
	ConciergeProject = "concierge" // the host project
	ConciergeAgent   = "concierge" // its role, and the identity that logs in as ACLConcierge
)

// PersonKey is the person stream, {p}:person: every line the person types
// in the concierge's window, written by busmon alone (aclPersonOnly).
func PersonKey(project string) string { return project + ":person" }

// RejectedKey is the set of the person stream's ids whose remember proposal
// the person rejected (§5.4): busmon alone.
func RejectedKey(project string) string { return project + ":rejected" }

// PersonPinnedKey is the hash of person-stream entries kept past the
// stream's trim while a proposal or a fact points to them (§5.3): busmon
// alone.
func PersonPinnedKey(project string) string { return project + ":person:pinned" }
