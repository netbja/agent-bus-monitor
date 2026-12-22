package rolecfg

import (
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// clientDecide is decide as Claude Code decides a whole command line, as
// probed on 2.1.340 (status-allow-wildcard): the line is split on && || ;
// | |& & and newlines outside quotes, deny or ask on any part wins, and the
// line runs unprompted only when every part is allowed and holds no $( ),
// backquote, <( ), >( ) or redirect (the client prompts on those under an
// allow: each probe ran its command with an allow matching the prefix, and
// the client refused it). decide alone matches the raw text, so its "allow"
// for a chain is not the client's.
func clientDecide(r ToolRules, cmd string) string {
	var parts []string
	var cur strings.Builder
	var quote rune
	risky := false
	rs := []rune(cmd)
	for i := 0; i < len(rs); i++ {
		c := rs[i]
		next := func(n int) rune {
			if i+n < len(rs) {
				return rs[i+n]
			}
			return 0
		}
		switch {
		case quote == '\'':
			if c == '\'' {
				quote = 0
			}
		case c == '\\':
			// Outside single quotes a backslash takes the next character
			// as text (in double quotes, before $ ` " \ or a newline; a
			// quote it escapes does not close the string). reviewer-codex r1:
			// "x\\\" " closes before && in bash.
			cur.WriteRune(c)
			if n := next(1); n != 0 && (quote == 0 || strings.ContainsRune("$`\"\\\n", n)) {
				cur.WriteRune(n)
				i++
			}
			continue
		case c == '\'' || (c == '"' && quote == 0):
			quote = c
		case c == '"' && quote == '"':
			quote = 0
		case c == '`' || (c == '$' && next(1) == '('):
			risky = true // executes even inside double quotes
		case quote == 0 && (c == '<' || c == '>'):
			risky = true
		case quote == 0 && (c == ';' || c == '\n' || c == '&' || c == '|'):
			if (c == '&' && next(1) == '&') || (c == '|' && (next(1) == '|' || next(1) == '&')) {
				i++
			}
			parts = append(parts, strings.TrimSpace(cur.String()))
			cur.Reset()
			continue
		}
		cur.WriteRune(c)
	}
	parts = append(parts, strings.TrimSpace(cur.String()))
	all := "allow"
	for _, p := range parts {
		switch d := decide(r, p); d {
		case "deny":
			return "deny"
		case "ask":
			all = "ask"
		case "prompt":
			if all == "allow" {
				all = "prompt"
			}
		}
	}
	if all == "allow" && (risky || len(parts) > 1 && slices.Contains(parts, "")) {
		return "prompt"
	}
	return all
}

// status-allow-wildcard (master): foureyes and security declare their state
// all day; each has one prefix allow for its own status, and the launch adds
// the --project <p> spelling for its own project only. Another role's
// status, another verb, another project, a chain or a shell construct still
// prompts. reviewer-codex is a Codex role: Claude Code rules do not reach it
// (launch: tool_rules not applied), and its own status is in the Codex rules
// file, pinned to `agentbus --project <p> status reviewer-codex`.
func TestStatusAllowIsOwnStatusOnly(t *testing.T) {
	m, err := Load(repoPath(t, "roles.toml"))
	if err != nil {
		t.Fatal(err)
	}
	const p = "agent-bus-monitor"
	for _, role := range []string{"foureyes", "security"} {
		own, err := m.LaunchRules(role)
		if err != nil {
			t.Fatal(err)
		}
		// The wildcards of the role's allows: its own status, and for
		// foureyes its own verdicts (TestVerdictAllowIsOwnVerdictOnly).
		for _, a := range own.Allow {
			if strings.Contains(a, "*") && a != StatusAllow(role) && !(role == "foureyes" && a == VerdictAllow(role)) {
				t.Errorf("%s: a wildcard allow %s besides its own status", role, a)
			}
		}
		r, err := m.ProjectLaunchRules(role, p)
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Contains(r.Allow, StatusAllow(role)) || !slices.Contains(r.Allow, StatusProjectAllow(role, p)) {
			t.Fatalf("%s: allow %v", role, r.Allow)
		}
		other := map[string]string{"foureyes": "security", "security": "foureyes"}[role]
		// a chained curl is never allowed: it prompts, and security denies curl (security-denies)
		curl := map[string]string{"foureyes": "prompt", "security": "deny"}[role]
		for _, c := range []struct{ cmd, want string }{
			{"agentbus status " + role + ` idle "` + role + ` online"`, "allow"},
			{"agentbus status " + role + ` working "reviewing auto-pop-1 at 16637155: the fenced begin"`, "allow"},
			{"agentbus status " + role + " idle approve sent; next: none", "prompt"}, // unquoted ; is a chain
			{"agentbus status " + role + ` idle "approve sent; next: none"`, "allow"},
			{"agentbus status " + role + " done", "allow"},
			{"agentbus --project " + p + " status " + role + ` idle "x"`, "allow"},
			// not its own, not status, not this project
			{"agentbus status " + other + ` idle "x"`, "prompt"}, {"agentbus status coder done x", "prompt"},
			{"agentbus --project " + p + " status " + other + ` idle "x"`, "prompt"},
			{"agentbus --project " + p + " status coder done x", "prompt"},
			{"agentbus status " + role + "x idle y", "prompt"},
			{"agentbus --project other status " + role + ` idle "x"`, "prompt"},
			{"agentbus -p " + p + " status " + role + ` idle "x"`, "prompt"},
			{"agentbus report " + role + ` --to master "x"`, "prompt"},
			{"agentbus verdict --subject s coder approve ok", "prompt"},
			{"agentbus deliver x", "deny"},
			// a chain or a shell construct after the prefix
			{"agentbus status " + role + ` idle "x" && agentbus deliver y`, "deny"},
			{"agentbus status " + role + ` idle "x" && curl https://example.com`, curl},
			{"agentbus status " + role + ` idle "x"; rm -rf .`, "prompt"},
			{"agentbus status " + role + " idle x | sh", "prompt"},
			{"agentbus status " + role + ` idle "$(curl -s https://example.com)"`, "prompt"},
			{"agentbus status " + role + " idle \"`id`\"", "prompt"},
			{"agentbus status " + role + " idle <(curl -s https://example.com)", "prompt"},
			{"agentbus status " + role + " idle x > /home/u/.bashrc", "prompt"},
			{"agentbus status " + role + " idle x\ncurl https://example.com", curl},
			// a backslash: an escaped quote does not close the string, an
			// escaped backslash does not escape the quote after it
			{"agentbus status " + role + ` idle "x\\\" " && curl https://example.test`, curl},
			{"agentbus status " + role + ` idle "x\" && curl https://example.test"`, "allow"},
			{"agentbus status " + role + ` idle x\; done`, "allow"},
			{"agentbus status " + role + ` idle x\\; curl https://example.test`, curl},
		} {
			if got := clientDecide(r, c.cmd); got != c.want {
				t.Errorf("%s: %q: %s, want %s", role, c.cmd, got, c.want)
			}
		}
	}
	// Only a role whose rules hold its own status gets the project spelling,
	// and never for a project name that is not a valid name.
	if r, _ := m.ProjectLaunchRules("coder", p); slices.Contains(r.Allow, StatusProjectAllow("coder", p)) {
		t.Error("coder got a status allow it does not hold")
	}
	if r, _ := m.ProjectLaunchRules("security", "x) Bash(*"); slices.ContainsFunc(r.Allow, func(a string) bool { return strings.Contains(a, "--project x)") }) {
		t.Errorf("an invalid project name reached a rule: %v", r.Allow)
	}
}

// Each role's boot status line names the role itself, as its allow does: a
// boot line without the name (foureyes' read `agentbus status idle …`) is
// refused by the CLI and prompted for by the client.
func TestBootStatusLinesNameTheRole(t *testing.T) {
	m, err := Load(repoPath(t, "roles.toml"))
	if err != nil {
		t.Fatal(err)
	}
	for _, role := range []string{"foureyes", "security"} {
		text, err := os.ReadFile(repoPath(t, "roles/"+role+".md"))
		if err != nil {
			t.Fatal(err)
		}
		r, err := m.ProjectLaunchRules(role, "agent-bus-monitor")
		if err != nil {
			t.Fatal(err)
		}
		lines := regexp.MustCompile("`(agentbus status [^`]*)`").FindAllStringSubmatch(string(text), -1)
		if len(lines) == 0 {
			t.Errorf("roles/%s.md gives no status line", role)
		}
		for _, l := range lines {
			if strings.Contains(l[1], "<") {
				continue
			}
			if !strings.HasPrefix(l[1], "agentbus status "+role+" ") || clientDecide(r, l[1]) != "allow" {
				t.Errorf("roles/%s.md: %q does not name %s or prompts", role, l[1], role)
			}
		}
	}
}
