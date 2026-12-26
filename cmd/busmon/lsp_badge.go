package main

import (
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/codeintel"
)

// The header's lsp badge (dev-review §E2): "lsp go", one word per language
// (codeintel.Languages), in the colour of the worst thing the project's
// relays say of it; the pointer on it, or a click, says which server does
// what. It judges a record by codeIntelLook, as the agent's page does.

// lspFacts is what the badge needs beside the agents' records: read by the
// poll, a new value each time.
type lspFacts struct {
	on bool // code_intel.enabled for the project
	// known holds each role of code_intel.roles: true once {p}:helpers was
	// read while it was one.
	known map[string]bool
	// This machine's pins and their files (localLspServersOf).
	version string            // the pins' version, the servers' folder
	tags    map[string]string // server → its pinned version
	missing map[string]string // server → why its file does not count as installed
}

// shown: code-intel is on and every role's relay is known; a role put in
// while the broker does not answer may hold an error nobody has read.
func (f lspFacts) shown() bool {
	for _, read := range f.known {
		if !read {
			return false
		}
	}
	return f.on && len(f.known) > 0
}

const lspNotInstalled = "not installed"

// localLspServersOf reads which pinned servers are installed on this machine:
// a file at the pins' path. busmon does not hash it, the relay does.
func localLspServersOf(getenv func(string) string) func() lspFacts {
	return func() lspFacts {
		f := lspFacts{tags: map[string]string{}, missing: map[string]string{}}
		pins, err := codeintel.LoadPins()
		if err != nil {
			for s := range codeintel.Languages {
				f.missing[s] = err.Error()
			}
			return f
		}
		f.version = pins.Version
		dir := pins.BinDir(getenv)
		for s := range codeintel.Languages {
			if p := pins.Find(s); p != nil {
				f.tags[s] = p.Tag
			}
			if dir == "" {
				f.missing[s] = "no home folder"
				continue
			}
			st, err := os.Lstat(filepath.Join(dir, s))
			switch {
			case errors.Is(err, fs.ErrNotExist):
				f.missing[s] = lspNotInstalled
			case err != nil:
				f.missing[s] = err.Error()
			case !st.Mode().IsRegular():
				f.missing[s] = "not a regular file"
			}
		}
		return f
	}
}

// lspLive are the agents with a live relay record, by name: one that did not
// end well (state off), whatever else it says.
func lspLive(agents map[string]*agentState) []string {
	var out []string
	for _, n := range slices.Sorted(maps.Keys(agents)) {
		if h := agents[n].helper; h != nil && h.State != bus.HelperOff {
			out = append(out, n)
		}
	}
	return out
}

// lspPhase is a backend's phase; an older relay's record says none and reads
// ready.
func lspPhase(b bus.HelperBackend) string {
	if b.Phase == "" {
		return bus.HelperPhaseReady
	}
	return b.Phase
}

// lspBadgeLine is the badge, nil when it is hidden: code-intel off, or the
// records not read yet for every role. plain (no colour) adds each language's state word.
// The first of these that holds: a record in error (it names no server, so
// it is every language's), a server that starts or indexes, one that is
// ready, one installed that the next call starts; no language left is "off".
func lspBadgeLine(f lspFacts, agents map[string]*agentState, now time.Time, plain bool) Line {
	if !f.shown() {
		return nil
	}
	live, bad := lspLive(agents), false
	busy, ready := map[string]bool{}, map[string]bool{}
	for _, n := range live {
		h := agents[n].helper
		if _, _, role := codeIntelLook(h, now); role == RoleAttention {
			bad = true
		}
		for _, b := range h.Backends {
			if lspPhase(b) == bus.HelperPhaseReady {
				ready[b.Server] = true
			} else {
				busy[b.Server] = true
			}
		}
	}
	l := Line{{Text: "lsp", Role: RoleMuted}}
	for _, s := range slices.Sorted(maps.Keys(codeintel.Languages)) {
		word, role := "", RoleMuted
		switch {
		case bad:
			word, role = "err", RoleError
		case busy[s]:
			word, role = "idx", RoleAttention
		case ready[s]:
			word, role = "ok", RoleOK
		case len(live) > 0 && f.missing[s] == "":
			word = "idle"
		default:
			continue
		}
		text := codeintel.Languages[s]
		if plain {
			text += ":" + word
		}
		l = append(l, Seg{Text: " ", Role: RoleMuted}, Seg{Text: text, Role: role})
	}
	if len(l) == 1 {
		l = append(l, Seg{Text: " off", Role: RoleMuted})
	}
	return l
}

// lspLabel is the badge's label, nil when the badge is hidden: each record's
// error, then a line per backend; with neither, why nothing runs. A record
// is an agent's text: helperShow on each field, codeIntelBackendLines lines.
// The backends of a record that cannot be believed (unreadable, stale) are
// left out: its own line says so. The worktree is last, so a narrow screen
// cuts it and not the state.
func lspLabel(f lspFacts, agents map[string]*agentState, now time.Time) []string {
	if !f.shown() {
		return nil
	}
	sep := " " + GlyphNone + " "
	server := func(s string) string {
		t := helperShow(s, helperServerCells)
		if tag := f.tags[s]; tag != "" {
			t += " " + tag
		}
		if f.version != "" {
			t += " (pins " + f.version + ")"
		}
		return t
	}
	var out, servers []string
	live := lspLive(agents)
	for _, n := range live {
		h := agents[n].helper
		if _, page, role := codeIntelLook(h, now); role == RoleAttention {
			out = append(out, Preview(n)+" "+page)
		}
		if age := now.Sub(time.UnixMilli(h.At)); h.Valid() != nil || age > helperStale || age < -helperSkew {
			continue
		}
		for _, b := range h.Backends {
			servers = append(servers, server(b.Server)+sep+lspPhase(b)+sep+Preview(n)+sep+helperShow(b.Worktree, helperWorktreeCells))
		}
	}
	out = append(out, servers...)
	if n := len(out) - codeIntelBackendLines; n > 0 {
		out = append(out[:codeIntelBackendLines], "and "+strconv.Itoa(n)+" more")
	}
	if len(out) > 0 {
		return out
	}
	if len(live) == 0 {
		out = append(out, "no code-intel relay runs in this project")
	}
	for _, s := range slices.Sorted(maps.Keys(codeintel.Languages)) {
		switch why := f.missing[s]; {
		case why == lspNotInstalled:
			out = append(out, server(s)+sep+why+": agentbus code-intel install")
		case why != "":
			out = append(out, server(s)+sep+"its file cannot be read: "+helperShow(why, bus.HelperErrorMax))
		case len(live) > 0:
			out = append(out, server(s)+sep+"not running: it starts at the next call")
		}
	}
	return out
}
