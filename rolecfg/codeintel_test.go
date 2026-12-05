package rolecfg

import (
	"os"

	"github.com/netbja/agent-bus-monitor/agentstate"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// codeIntelConfig writes the person's config.toml in the fixture's HOME.
func (f *launchFixture) codeIntelConfig(body string) {
	f.t.Helper()
	dir := filepath.Join(f.root, ".config", "agentbus")
	must(f.t, os.MkdirAll(dir, 0o755))
	must(f.t, os.WriteFile(filepath.Join(dir, "config.toml"), []byte(body), 0o600))
}

const (
	claudeCodeIntel = `--mcp-config '{"mcpServers":{"code-intel":{"command":"/opt/bus/agentbus","args":["code-intel","mcp","--project","demo","--agent","coder","--role","coder"]}}}'`
	codexCodeIntel  = `-c 'mcp_servers.code-intel.command="/opt/bus/agentbus"' -c 'mcp_servers.code-intel.args=["code-intel","mcp","--project","demo","--agent","coder","--role","coder"]'`
)

// code-intel §8 (step 2): with code_intel.enabled for the project and the
// role in code_intel.roles, a Claude Code launch declares the relay by
// --mcp-config (not strict: the person's own servers stay) and a Codex launch
// by -c mcp_servers.code-intel; the dry run shows it. Off, a role not
// listed, another project turned off, and the other clients declare none.
func TestMcpConfigCodeIntelDeclaredByTheLauncher(t *testing.T) {
	f := newLaunchFixture(t)
	f.env = append(f.env, "AGENTBUS_BIN=/opt/bus/agentbus")
	dry := func(client string) string {
		t.Helper()
		out, _, err := f.launch(f.config(client, "", "", ""), "coder", "AGENT_LAUNCH_DRYRUN=1")
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	declared := func(out string) bool {
		return strings.Contains(out, "code-intel") || strings.Contains(out, "mcp-config") || strings.Contains(out, "mcp_servers")
	}
	// No config.toml: off, the default.
	for _, c := range []string{"claude-code", "codex"} {
		if out := dry(c); declared(out) {
			t.Errorf("%s with no setting: %q", c, out)
		}
	}
	f.codeIntelConfig("[code_intel]\nenabled = true\n")
	if out := dry("claude-code"); !strings.Contains(out, claudeCodeIntel) || strings.Contains(out, "--strict-mcp-config") {
		t.Errorf("claude:\n%s\nwant %s", out, claudeCodeIntel)
	}
	// Its tools are allowed, no prompt on each call; off, not.
	if out := dry("claude-code"); !strings.Contains(out, `"allow": ["mcp__code-intel"]`) {
		t.Errorf("claude's settings do not allow the relay's tools: %s", out)
	}
	if out := dry("codex"); !strings.Contains(out, codexCodeIntel) {
		t.Errorf("codex:\n%s\nwant %s", out, codexCodeIntel)
	}
	for _, c := range []string{"kimi-cli", "grok"} {
		if out := dry(c); declared(out) {
			t.Errorf("%s declares it: %q", c, out)
		}
	}
	for name, body := range map[string]string{
		"a role not listed":      "[code_intel]\nenabled = true\nroles = [\"foureyes\"]\n",
		"the project turned off": "[code_intel]\nenabled = true\n\n[project.demo.code_intel]\nenabled = false\n",
		"off":                    "[code_intel]\nenabled = false\n",
		"an invalid value":       "[code_intel]\nenabled = \"yes\"\n",
	} {
		f.codeIntelConfig(body)
		for _, c := range []string{"claude-code", "codex"} {
			if out := dry(c); declared(out) {
				t.Errorf("%s, %s: %q", name, c, out)
			}
		}
	}
	// On for this project alone, its roles listed there.
	f.codeIntelConfig("[project.demo.code_intel]\nenabled = true\nroles = [\"coder\"]\n")
	if out := dry("claude-code"); !strings.Contains(out, claudeCodeIntel) {
		t.Errorf("on for demo: %q", out)
	}
}

// The relay is called by full path: with no absolute agentbus, none is
// declared, and the launch says why; the agent starts, with grep.
func TestMcpConfigNeedsTheFullPath(t *testing.T) {
	f := newLaunchFixture(t)
	f.codeIntelConfig("[code_intel]\nenabled = true\n")
	f.env = append(f.env, "AGENTBUS_BIN=agentbus")
	out, errw, err := f.launch(f.config("claude-code", "", "", ""), "coder", "AGENT_LAUNCH_DRYRUN=1")
	if err != nil || strings.Contains(out, "mcp-config") || !strings.Contains(errw, "code-intel: not declared") {
		t.Fatalf("out %q err %q %v", out, errw, err)
	}
	// A client code-intel does not reach says nothing about it.
	if _, errw, err := f.launch(f.config("kimi-cli", "", "", ""), "coder", "AGENT_LAUNCH_DRYRUN=1"); err != nil || strings.Contains(errw, "code-intel") {
		t.Fatalf("kimi: %q %v", errw, err)
	}
}

// A real launch carries the same flags, and preflight checks claude's
// --mcp-config only when it is passed.
func TestPreflightCodeIntelMcpConfig(t *testing.T) {
	f := newLaunchFixture(t)
	f.env = append(f.env, "AGENTBUS_BIN=/opt/bus/agentbus")
	m := f.config("claude-code", "", "", "")
	if _, _, err := f.launch(m, "coder"); err != nil { // off: the fixture's help has no --mcp-config
		t.Fatalf("off: %v", err)
	}
	f.codeIntelConfig("[code_intel]\nenabled = true\n")
	if _, _, err := f.launch(m, "coder"); err == nil || !strings.Contains(err.Error(), "lacks required launch flags") {
		t.Fatalf("a claude without --mcp-config: %v", err)
	}
	f.fake("claude", "#!/bin/sh\n[ \"$1\" = --help ] && echo '"+fakeHelp+" --mcp-config'\nexit 0\n")
	if _, _, err := f.launch(m, "coder"); err != nil {
		t.Fatal(err)
	}
	got := strings.Join(f.execed, "\x00")
	// --mcp-config is variadic in claude: an option follows its one value.
	want := strings.Join([]string{"--mcp-config", `{"mcpServers":{"code-intel":{"command":"/opt/bus/agentbus","args":["code-intel","mcp","--project","demo","--agent","coder","--role","coder"]}}}`, "--name"}, "\x00")
	if !strings.Contains(got, want) {
		t.Fatalf("exec argv %q", f.execed)
	}
	// Codex: the same command through -c.
	if _, _, err := f.launch(f.config("codex", "", "", ""), "coder"); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(f.execed, "\x00"); !strings.Contains(got, "-c\x00mcp_servers.code-intel.command=\"/opt/bus/agentbus\"\x00-c\x00mcp_servers.code-intel.args=[") {
		t.Fatalf("codex exec argv %q", f.execed)
	}
}

// ExtraHelpers (code-intel §8): the relay a launch declares, and so its
// backends below it, is never an agent's background work. Claude Code
// counts every direct non-shell child a helper (direct_helpers); Codex's
// profile declares the relay (code_intel_relay), whose exact argv this is,
// its executable proven by the holder (holder.relayHelperOf). No argv
// pattern stands for it: another agentbus process, or any process naming
// itself agentbus, is not hidden.
func TestExtraHelpersKnowTheRelay(t *testing.T) {
	f := newLaunchFixture(t)
	f.codeIntelConfig("[code_intel]\nenabled = true\n")
	for _, bin := range []string{"/opt/bus/agentbus", "/home/u/.local/bin/agentbus"} {
		relay, note := codeIntelRelay(newEnv(append(append([]string{}, f.env...), "AGENTBUS_BIN="+bin)), "codex", "agent-bus-monitor", "reviewer-codex")
		if relay == nil || note != "" {
			t.Fatalf("no relay: %q", note)
		}
		if got := agentstate.RelayHelperOf(relay); !slices.Equal(got, []string{"codex"}) {
			t.Errorf("codex does not declare %q: %v", relay, got)
		}
		if got := agentstate.HelperOf(strings.Join(relay, " ")); got != nil {
			t.Errorf("an argv alone passes: %v", got)
		}
	}
	if !agentstate.Profiles()["claude"].Background.DirectHelpers {
		t.Error("claude's profile no longer counts its direct children helpers")
	}
	for _, argv := range [][]string{{"/opt/bus/agentbus", "subscribe", "coder"}, {"/opt/bus/agentbus", "run", "--cap", "--", "go", "test", "./..."}} {
		if got := agentstate.RelayHelperOf(argv); got != nil {
			t.Errorf("%q hidden: %v", argv, got)
		}
	}
}

// CodeIntelRoles is the one reading of who runs the relay, shared by the
// launcher (CodeIntelActive) and busmon's cell (foureyes on code-intel-4b):
// none while code_intel.enabled is off for the project (its default), else
// code_intel.roles split on commas, the project's value first, untrimmed.
func TestCodeIntelRoles(t *testing.T) {
	dir := t.TempDir()
	getenv := func(k string) string {
		if k == "XDG_CONFIG_HOME" {
			return dir
		}
		return ""
	}
	write := func(body string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Join(dir, "agentbus"), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "agentbus", "config.toml"), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if got := CodeIntelRoles(getenv, "demo"); len(got) != 0 {
		t.Fatalf("no config: %v, want none (enabled is off by default)", got)
	}
	write("[code_intel]\nroles = [\"coder\"]\n")
	if got := CodeIntelRoles(getenv, "demo"); len(got) != 0 {
		t.Fatalf("roles but not enabled: %v", got)
	}
	write("[code_intel]\nenabled = true\n")
	if got := strings.Join(CodeIntelRoles(getenv, "demo"), ","); got != "coder,coder2,foureyes,reviewer-codex" {
		t.Fatalf("enabled, the default roles: %q", got)
	}
	write("[code_intel]\nenabled = true\nroles = [\"foureyes\"]\n\n[project.demo.code_intel]\nroles = [\"coder\", \"qa\"]\n\n[project.off.code_intel]\nenabled = false\n")
	if got := strings.Join(CodeIntelRoles(getenv, "demo"), ","); got != "coder,qa" {
		t.Fatalf("the project's roles: %q", got)
	}
	if got := strings.Join(CodeIntelRoles(getenv, "other"), ","); got != "foureyes" {
		t.Fatalf("another project: %q", got)
	}
	if got := CodeIntelRoles(getenv, "off"); len(got) != 0 {
		t.Fatalf("a project turned off: %v", got)
	}
	// The launcher reads the same: listed is active, not listed is not.
	if on, _ := CodeIntelActive(getenv, "claude-code", "demo", "qa"); !on {
		t.Error("qa listed for demo, not active")
	}
	if on, why := CodeIntelActive(getenv, "claude-code", "demo", "foureyes"); on || why != "not in code_intel.roles" {
		t.Errorf("foureyes not listed for demo: %v %q", on, why)
	}
	if on, why := CodeIntelActive(getenv, "claude-code", "off", "foureyes"); on || !strings.Contains(why, "code_intel.enabled is off") {
		t.Errorf("off: %v %q", on, why)
	}
}
