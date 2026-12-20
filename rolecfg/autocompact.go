package rolecfg

import (
	"fmt"
	"strconv"
	"strings"
)

// Claude Code's auto-compact window (claude-autocompact). Since Claude Code
// v2.1.334 a session on a model with a native 1M context compacts near 400K
// tokens by default (its tuned "auto" window), no longer near 1M. A Claude Code
// profile may pin the window with options.autocompact:
//
//   - absent: agent-bus sets nothing; the window comes from the person's own
//     Claude Code settings, /autocompact, or an inherited environment;
//   - "auto": the launch removes an inherited CLAUDE_CODE_AUTO_COMPACT_WINDOW,
//     so Claude Code's tuned window (or a saved /autocompact) applies;
//   - a size, 100000 tokens or more, written as digits or with a k or m
//     suffix ("400k", "1m"): the launch sets CLAUDE_CODE_AUTO_COMPACT_WINDOW to
//     it in tokens, digits only (suffixes need Claude Code v2.1.304 or later).
//
// The variable outranks every other source Claude Code reads for the window
// (settings, managed settings, --autocompact, /autocompact), so the profile
// decides. A client that does not read it never sees it: the option is
// accepted only in a claude-code profile, like permission and fallback.

// autoCompactEnv is Claude Code's variable for the auto-compact window.
const autoCompactEnv = "CLAUDE_CODE_AUTO_COMPACT_WINDOW"

// autoCompactAuto is the option value that leaves the window to Claude Code.
const autoCompactAuto = "auto"

// minAutoCompact is the smallest window Claude Code accepts.
const minAutoCompact = 100_000

// maxAutoCompact bounds a size against a typo (an extra digit or two); no
// Claude model has a context near it.
const maxAutoCompact = 100_000_000

// parseAutoCompact reads options.autocompact: "auto" gives (0, true, nil), a
// size gives its tokens.
func parseAutoCompact(v string) (tokens int, auto bool, err error) {
	s := strings.ToLower(strings.TrimSpace(v))
	if s == autoCompactAuto {
		return 0, true, nil
	}
	mult := 1
	switch {
	case strings.HasSuffix(s, "k"):
		mult, s = 1_000, strings.TrimSuffix(s, "k")
	case strings.HasSuffix(s, "m"):
		mult, s = 1_000_000, strings.TrimSuffix(s, "m")
	}
	bad := fmt.Errorf("Claude autocompact must be %q or a size of at least 100000 tokens (digits, or with a k or m suffix: 400k, 1m), got %q", autoCompactAuto, v)
	if s == "" || strings.Trim(s, "0123456789") != "" || len(s) > 9 {
		return 0, false, bad
	}
	n, convErr := strconv.Atoi(s)
	if convErr != nil {
		return 0, false, bad
	}
	n *= mult
	if n < minAutoCompact || n > maxAutoCompact {
		return 0, false, bad
	}
	return n, false, nil
}

// applyAutoCompact sets or clears the launch's window from a Claude Code
// profile's option; nothing when the option is absent.
func applyAutoCompact(e *envMap, p Profile) {
	v, ok := p.Options["autocompact"]
	if !ok || p.Client != "claude-code" {
		return
	}
	n, auto, err := parseAutoCompact(v)
	if err != nil { // refused when the manifest loaded; never reached
		return
	}
	if auto {
		e.del(autoCompactEnv)
		return
	}
	e.set(autoCompactEnv, strconv.Itoa(n))
}
