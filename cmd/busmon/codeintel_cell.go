package main

import (
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/config"
)

// code-intel's cell (code-intel §8, step 4): from the agent's {p}:helpers
// record, the Agents row's flag and the agent page's lines. ✓ while the
// relay serves (✓ soft memory bound where no cgroup holds the backends), ✗
// and why when it serves nothing or its last backend did not start: no
// relay, cap reached, last start failed, identity not verified, soft bound
// not allowed, or stale (a live record unwritten for helperStale).

// helperStale is the age past which a live relay's record reads stale; the
// relay writes it again every 4 minutes (cmd/agentbus helperBeat).
const helperStale = 10 * time.Minute

// The record is an agent's text: {p}:helpers is written by the relay on
// the agent's side, and with the broker ACL off by any client. Each field
// is stripped of controls (Preview) and cut to its bound here, whatever the
// writer validated: the error to bus.HelperErrorMax cells, a worktree to
// 160, a branch to 80, a server to 32; a head is shown only when it is a
// commit id; a time in the future is no fresher than now.
const (
	helperWorktreeCells = 160
	helperBranchCells   = 80
	helperServerCells   = 32
)

var helperHexRE = regexp.MustCompile(`^[0-9a-f]{8,64}$`)

// localCodeIntelRolesOf reads code_intel.roles for project from this
// machine's config.toml, as the launcher does (rolecfg.CodeIntelActive): a
// role out of it declares no relay, so busmon shows no cell for it, whatever
// record an earlier relay left (foureyes' nit 2 on code-intel-4). Read at
// each call: a role removed shows no cell from the next slow poll.
func localCodeIntelRolesOf(project string, getenv func(string) string) func() map[string]bool {
	return func() map[string]bool {
		f := config.Load(config.Path(getenv), "config.toml")
		roles, _ := config.ProjectValue(f, nil, project, "code_intel.roles").Value.(string)
		out := map[string]bool{}
		for _, r := range strings.Split(roles, ",") {
			if r = strings.TrimSpace(r); r != "" {
				out[r] = true
			}
		}
		return out
	}
}

// helperShow is untrusted text, bounded: controls gone, at most cells wide.
func helperShow(s string, cells int) string { return Truncate(Preview(s), cells) }

// helperSkew is how far in the future a record's time may be before it
// reads stale: a forged at never keeps a dead relay green.
const helperSkew = time.Minute

// codeIntelReasons are §8's reasons, as the page says them.
var codeIntelReasons = map[string]string{
	bus.HelperReasonCap:      "cap reached",
	bus.HelperReasonStart:    "last start failed",
	bus.HelperReasonIdentity: "identity not verified",
	bus.HelperReasonSoft:     "soft bound not allowed",
}

// codeIntelLook is the row's flag word (code-intel ✓ or ✗: the flags column
// holds about 19 cells, so the reason and the soft bound are the page's),
// the page's line and their role; "" with no record (code-intel off for
// this agent, or no relay ever ran).
func codeIntelLook(h *bus.HelperRecord, now time.Time) (row, page string, role Role) {
	if h == nil {
		return "", "", RoleText
	}
	bad := func(why string) (string, string, Role) {
		return "code-intel " + GlyphCross, GlyphCross + " " + why, RoleAttention
	}
	if err := h.Valid(); err != nil { // a hostile writer, or a newer relay: never read as healthy (reviewer-codex r1)
		return bad("unreadable record: " + helperShow(err.Error(), bus.HelperErrorMax))
	}
	age := now.Sub(time.UnixMilli(h.At))
	errText := helperShow(h.Error, bus.HelperErrorMax)
	switch {
	case h.State == bus.HelperOff:
		return bad("no relay (it ended " + humanAge(max(0, age)) + " ago)")
	case age > helperStale:
		return bad("stale: no word from the relay for " + humanAge(age))
	case age < -helperSkew:
		return bad("stale: the record's time is " + humanAge(-age) + " in the future")
	case h.State == bus.HelperRefused && h.Reason == "": // a relay from before step 4: refused is the identity
		return bad(codeIntelReasons[bus.HelperReasonIdentity] + ": " + errText)
	}
	if why, ok := codeIntelReasons[h.Reason]; ok {
		return bad(why + ": " + errText)
	}
	if h.Memory == bus.HelperMemorySoft {
		return "code-intel " + GlyphDone, GlyphDone + " soft memory bound", RoleMuted
	}
	return "code-intel " + GlyphDone, GlyphDone + " serving", RoleMuted
}

// codeIntelBackendLines bounds the page's backend lines (security on
// code-intel-4): the relay's pool cap bounds an honest record, a hostile
// one is cut here, then "and N more".
const codeIntelBackendLines = 16

// codeIntelBackends are the page's backend lines: worktree, branch
// (detached when none), head's first 8, server, age; at most
// codeIntelBackendLines, then how many more.
func codeIntelBackends(h *bus.HelperRecord, now time.Time) []string {
	if h == nil {
		return nil
	}
	var out []string
	for i, b := range h.Backends {
		if i == codeIntelBackendLines {
			out = append(out, "and "+strconv.Itoa(len(h.Backends)-i)+" more")
			break
		}
		branch := helperShow(b.Branch, helperBranchCells)
		if branch == "" {
			branch = "detached"
		}
		head := "?"
		if helperHexRE.MatchString(b.Head) {
			head = b.Head[:8]
		}
		sep := " " + GlyphNone + " "
		out = append(out, helperShow(b.Worktree, helperWorktreeCells)+sep+branch+sep+head+sep+helperShow(b.Server, helperServerCells)+sep+humanAge(max(0, now.Sub(time.UnixMilli(b.Started)))))
	}
	return out
}
