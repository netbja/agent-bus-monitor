package rolecfg

import (
	"bytes"
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"

	"github.com/netbja/agent-bus-monitor/config"
)

// codeIntelRelay is the code-intel relay a launch declares (code-intel §8):
// agentbus code-intel mcp by full path, --agent and --role the role (an
// agent is launched under its role's name, §7). None for a client other
// than Claude Code and Codex, with code_intel.enabled off for the project,
// or for a role not in its code_intel.roles: the person's config.toml
// alone, a value its rule refuses read as the default (off). With no
// absolute agentbus path, none either, and note says why: the agent starts
// with grep.
func codeIntelRelay(e *envMap, client, project, role string) (argv []string, note string) {
	if on, _ := CodeIntelActive(func(k string) string { v, _ := e.get(k); return v }, client, project, role); !on {
		return nil, ""
	}
	bin := hookBin(e)
	if !filepath.IsAbs(bin) {
		return nil, "code-intel: not declared: agentbus's full path is unknown (" + bin + "); " + role + " starts without it (grep)"
	}
	return []string{bin, "code-intel", "mcp", "--project", project, "--agent", role, "--role", role}, ""
}

// CodeIntelActive is whether a launch of role on client in project
// declares the relay (§8), and why not: a client other than Claude Code and
// Codex, code_intel.enabled off for the project, or a role not in its
// code_intel.roles (the person's config.toml alone, a value its rule
// refuses read as the default). The launcher and roles doctor share it.
func CodeIntelActive(getenv func(string) string, client, project, role string) (bool, string) {
	if client != "claude-code" && client != "codex" {
		return false, "client " + client + " not supported (Claude Code and Codex only)"
	}
	roles, enabled := codeIntelRoles(getenv, project)
	if !enabled {
		return false, "code_intel.enabled is off for " + project
	}
	if !slices.Contains(roles, role) {
		return false, "not in code_intel.roles"
	}
	return true, ""
}

// CodeIntelRoles is who runs the relay in project: none while
// code_intel.enabled is off for it, else its code_intel.roles (the person's
// config.toml alone, the project's value first), split on commas. The
// launcher (CodeIntelActive) and busmon's code-intel cell read it alike, so
// the two cannot drift (foureyes on code-intel-4b).
func CodeIntelRoles(getenv func(string) string, project string) []string {
	roles, _ := codeIntelRoles(getenv, project)
	return roles
}

func codeIntelRoles(getenv func(string) string, project string) (roles []string, enabled bool) {
	f := config.Load(config.Path(getenv), "config.toml")
	if on, _ := config.ProjectValue(f, nil, project, "code_intel.enabled").Value.(bool); !on {
		return nil, false
	}
	list, _ := config.ProjectValue(f, nil, project, "code_intel.roles").Value.(string)
	return strings.Split(list, ","), true
}

// codeIntelServer is the relay's name in the client's MCP servers.
const codeIntelServer = "code-intel"

// codeIntelAllow is Claude Code's rule for every tool of the relay.
const codeIntelAllow = "mcp__" + codeIntelServer

// mcpConfigJSON is Claude Code's --mcp-config value for the relay: one
// server, additive to the person's own (never --strict-mcp-config).
func mcpConfigJSON(relay []string) (string, error) {
	type server struct {
		Command string   `json:"command"`
		Args    []string `json:"args"`
	}
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(map[string]map[string]server{"mcpServers": {codeIntelServer: {Command: relay[0], Args: relay[1:]}}}); err != nil {
		return "", err
	}
	return strings.TrimSuffix(b.String(), "\n"), nil
}

// codexMCPArgs are Codex's -c overrides for the relay, this launch only.
func codexMCPArgs(relay []string) []string {
	args := make([]string, len(relay)-1)
	for i, a := range relay[1:] {
		args[i] = tomlString(a)
	}
	key := "mcp_servers." + codeIntelServer
	return []string{"-c", key + ".command=" + tomlString(relay[0]), "-c", key + ".args=[" + strings.Join(args, ",") + "]"}
}
