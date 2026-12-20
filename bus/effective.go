package bus

// EffectiveState is the state a reader acts on: the stored one, except a
// working that a fresh observation has seen ready (the host says idle or
// done, the terminal not busy: unknown proves nothing) for staleAfter or
// more, when that working is a turn flip's (Auto) or a declaration of an
// agent whose turn hooks are proved to run (TurnHooksProved). Either way a
// turn ended without its end hook (Esc, an API error whose StopFailure was
// lost, a killed client): that turn end flips a declared working to idle
// too, so such an agent cannot sit declared working with its client ready
// otherwise (nsw-api-error). Any other agent keeps its declared working
// (no-silent-wait §6 D3). That reads idle, since the first ready
// observation, bounded below by the state's time. A declared blocked,
// waiting or done is never read otherwise, and nothing is rewritten.
// staleAfter 0 turns it off.
func EffectiveState(snap AgentSnapshot, obs *Observation, nowMs, staleAfter int64) (state string, since int64) {
	ready := obs != nil && !obs.Busy && (obs.State == "idle" || obs.State == "done") // proved ready, never unknown (reviewer-codex)
	ended := snap.Auto == AutoTurn || TurnHooksProved(snap)
	if staleAfter <= 0 || !ended || snap.State != "working" || !ready ||
		!obs.Fresh(nowMs) || obs.Since <= 0 || nowMs-obs.Since < staleAfter {
		return snap.State, snap.TS
	}
	return "idle", max(snap.TS, obs.Since)
}

// TurnHooksProved: the agent's verified process runs the turn hooks whose
// end flips a declared working to idle. A Claude Code launch passes them in
// the same --settings as its SessionStart hook, whose proof of this
// process's session sets IdentSessionAt (ProveSession, reset with a new
// process): that hook ran, so they run. Grok's hooks live in a file a launch
// may not write or the client may not trust (reviewer-codex, nsw-api-error
// r1), and no proof says they ran: not proved.
func TurnHooksProved(snap AgentSnapshot) bool {
	return snap.Client == "claude-code" && snap.IdentSessionAt > 0
}
