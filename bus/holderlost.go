package bus

import (
	"strconv"
	"strings"
)

// The holder-lost notices' marks in {p}:quota (cleaning-up-agents §6.2):
// one directive to master per episode of a holder build lost, and one
// notice to the person when master was in it. Each agent the directive
// named gets its own mark, for the incarnation named (its ident_ts):
// popStranded skips only that agent as it is now, so a later loss of the
// build, or a later agent stranded on it, is told (foureyes, reviewer-codex
// on 4c-2).

// HolderLostMark is master's notice of build key's loss.
func HolderLostMark(key string) string { return "holderlost:" + key }

// HolderLostAgentMark is agent's part in a told loss of build key, in its
// incarnation identTS.
func HolderLostAgentMark(key, agent string, identTS int64) string {
	return "holderlost:" + key + ":" + agent + ":" + strconv.FormatInt(identTS, 10)
}

// HolderLostMarkParts reads a holderlost mark: the build key, and for an
// agent's mark the agent and its incarnation; ok false for any other field.
func HolderLostMarkParts(field string) (key, agent string, identTS int64, ok bool) {
	rest, found := strings.CutPrefix(field, "holderlost:")
	if !found {
		return "", "", 0, false
	}
	parts := strings.Split(rest, ":")
	switch len(parts) {
	case 1:
		return parts[0], "", 0, parts[0] != ""
	case 3:
		ts, err := strconv.ParseInt(parts[2], 10, 64)
		return parts[0], parts[1], ts, err == nil && parts[0] != "" && parts[1] != ""
	}
	return "", "", 0, false
}

// HolderLostPersonMark is the person's notice that master was lost with
// build key.
func HolderLostPersonMark(key string) string { return "holderlost-person:" + key }
