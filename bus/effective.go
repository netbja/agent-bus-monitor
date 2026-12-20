package bus

// EffectiveState is the state a reader acts on: the stored one, except a
// working that a fresh observation has seen ready (the host says idle or
// done, the terminal not busy: unknown proves nothing) for staleAfter or
// more, when that working is a turn flip's (Auto) or a declaration of a
// client with turn hooks (TurnHookClient). Either way a turn ended without
// its end hook (Esc, an API error whose StopFailure was lost, a killed
// client): a hook client's turn end flips a declared working to idle too, so
// it cannot sit declared working with its client ready otherwise
// (nsw-api-error). A client with no turn hooks keeps its declared working
// (no-silent-wait §6 D3). That reads idle, since the first ready
// observation, bounded below by the state's time. A declared blocked,
// waiting or done is never read otherwise, and nothing is rewritten.
// staleAfter 0 turns it off.
func EffectiveState(snap AgentSnapshot, obs *Observation, nowMs, staleAfter int64) (state string, since int64) {
	ready := obs != nil && !obs.Busy && (obs.State == "idle" || obs.State == "done") // proved ready, never unknown (reviewer-codex)
	ended := snap.Auto == AutoTurn || TurnHookClient(snap.Client)
	if staleAfter <= 0 || !ended || snap.State != "working" || !ready ||
		!obs.Fresh(nowMs) || obs.Since <= 0 || nowMs-obs.Since < staleAfter {
		return snap.State, snap.TS
	}
	return "idle", max(snap.TS, obs.Since)
}

// TurnHookClient: the launcher gives this client turn hooks whose turn end
// flips a declared working to idle (rolecfg: Claude Code's --settings hooks,
// Grok's .grok/hooks file), by its AGENT_BUS_CLIENT name.
func TurnHookClient(client string) bool { return client == "claude-code" || client == "grok" }
