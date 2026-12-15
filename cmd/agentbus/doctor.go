package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"runtime"
	"strings"
	"unicode/utf8"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/cgroot"
	"github.com/netbja/agent-bus-monitor/internal/textfmt"
	"github.com/netbja/agent-bus-monitor/modelcheck"
)

// `agentbus roles doctor [--json]` (v0.15.1 §7, §11.6–7): for every registered
// agent, the model roles.toml configures for the profile it runs, the model
// it was launched with, and the model its transcript shows it uses. It reads
// Redis, the manifest, /proc and transcripts; it never calls a model.

// The rows are modelcheck.DoctorRows; this prints and publishes them.
func runDoctor(ctx context.Context, b *bus.Bus, d modelcheck.DoctorDeps, args []string, out, errw io.Writer) int {
	args, asJSON := extractBool(args, "--json")
	args, publish := extractBool(args, "--publish")
	args, agent := extractFlag(args, "--agent")
	if len(args) != 0 {
		fmt.Fprintln(errw, "usage: agentbus --project <p> roles doctor [--agent <name>] [--json] [--publish]")
		return 2
	}
	rows, err := modelcheck.DoctorRows(ctx, b, d)
	if err != nil {
		fmt.Fprintf(errw, "roles doctor: %v\n", err)
		return 1
	}
	if publish { // for busmon, which reads Redis only (the sentinel's daily run)
		verdicts := map[string]bus.ModelVerdict{}
		for _, r := range rows {
			verdicts[r.Agent] = bus.ModelVerdict{PID: r.PID, Configured: r.Configured, Launched: r.Launched, Used: r.Used,
				Verdict: r.Verdict, Why: r.Why}
		}
		if err := b.PutModelVerdicts(ctx, verdicts); err != nil {
			fmt.Fprintf(errw, "roles doctor: publishing: %v\n", err)
			return 1
		}
	}
	if agent != "" { // model-detection §3.8: what one agent runs (master's USED);
		// after --publish, which always publishes every agent's verdict
		var mine []modelcheck.DoctorRow
		for _, r := range rows {
			if r.Agent == agent {
				mine = append(mine, r)
			}
		}
		if len(mine) == 0 {
			fmt.Fprintf(errw, "roles doctor: %s is not a registered agent with a role in roles.toml\n", agent)
			return 1
		}
		rows = mine
	}
	code := 0
	for _, r := range rows {
		if modelcheck.DoctorFails(r.Verdict) {
			code = 3
		}
	}
	if asJSON {
		if writeJSON(out, errw, rows) != 0 {
			return 1
		}
		return code
	}
	for _, l := range doctorTable(rows) {
		fmt.Fprintln(out, l)
	}
	if len(rows) == 0 {
		fmt.Fprintln(out, "no registered agent has a role in roles.toml")
	}
	var ci codeIntelSummary
	if m, err := d.Manifest(); err == nil { // code-intel §8: per role (the --agent one alone), then each pinned binary
		getenv := d.Env
		if getenv == nil {
			getenv = os.Getenv
		}
		var lines []string
		lines, ci = doctorCodeIntelLines(m, getenv, b.Project(), runtime.GOOS+"/"+runtime.GOARCH, agent)
		for _, l := range lines {
			fmt.Fprintln(out, l)
		}
	}
	fmt.Fprintln(out, doctorHostLine(ctx)) // one line per host (resource-limits §12.7)
	fmt.Fprintln(out, doctorConclusion(rows, ci))
	return code
}

// doctorTable is the agents' table, each column as wide as its widest cell
// (roles-doctor-readable: a long agent or profile name never pushes a row's
// columns out), then its notes under it, each named by its agent: why a
// verdict is not ok, an agy risk, a popping role's rules. No row, no line.
func doctorTable(rows []modelcheck.DoctorRow) []string {
	if len(rows) == 0 {
		return nil
	}
	cells := [][]string{{"AGENT", "REQ", "PROFILE", "CONFIGURED", "LAUNCHED", "USED", "VERDICT"}}
	for _, r := range rows {
		req := "-"
		if r.Required {
			req = "yes"
		}
		cells = append(cells, []string{r.Agent, req, dash(r.Profile), dash(r.Configured), dash(r.Launched), dash(r.Used), r.Verdict})
	}
	w := make([]int, len(cells[0]))
	for _, c := range cells {
		for i, v := range c {
			w[i] = max(w[i], utf8.RuneCountInString(v))
		}
	}
	var out []string
	for _, c := range cells {
		var b strings.Builder
		for i, v := range c {
			b.WriteString(v)
			if i < len(c)-1 {
				b.WriteString(strings.Repeat(" ", w[i]-utf8.RuneCountInString(v)+2))
			}
		}
		out = append(out, b.String())
	}
	var notes []string
	note := func(agent, text string) {
		notes = append(notes, "  "+agent+strings.Repeat(" ", w[0]-utf8.RuneCountInString(agent)+2)+text)
	}
	for _, r := range rows {
		if r.Why != "" && r.Verdict != "ok" {
			note(r.Agent, r.Verdict+": "+r.Why)
		}
		if r.Risk != "" {
			note(r.Agent, "risk: "+r.Risk)
		}
		if p := r.Pops; p != nil {
			note(r.Agent, "pops: "+popsLine(p))
		}
	}
	if len(notes) > 0 {
		out = append(append(out, "notes:"), notes...)
	}
	return out
}

// doctorConclusion is the text's last line (roles-doctor-readable): the
// agents whose verdict fails (a problem: drift, unknown model, gone,
// newer) or is not ok without failing (to check), code-intel's errors, then
// what is optional and off.
func doctorConclusion(rows []modelcheck.DoctorRow, ci codeIntelSummary) string {
	var problems, check []string
	for _, r := range rows {
		switch {
		case modelcheck.DoctorFails(r.Verdict):
			problems = append(problems, r.Agent+": "+r.Verdict)
		case r.Verdict != "ok":
			check = append(check, r.Agent+": "+r.Verdict)
		}
	}
	n := len(problems)
	if ci.Errors > 0 {
		problems = append(problems, "code-intel: "+textfmt.Count(ci.Errors, "error"))
		n += ci.Errors
	}
	var parts []string
	switch {
	case len(rows) == 0 && n == 0:
		parts = append(parts, "no agent to judge")
	case n == 0 && len(check) == 0:
		parts = append(parts, "all "+textfmt.Count(len(rows), "agent")+" ok")
	}
	if n > 0 {
		parts = append(parts, textfmt.Count(n, "problem")+" ("+strings.Join(problems, ", ")+")")
	}
	if len(check) > 0 {
		parts = append(parts, fmt.Sprintf("%d to check (%s)", len(check), strings.Join(check, ", ")))
	}
	switch {
	case ci.Off:
		parts = append(parts, "optional and off: code-intel (code_intel.enabled)")
	case ci.Optional > 0:
		parts = append(parts, "optional and off: code-intel for "+textfmt.Count(ci.Optional, "role"))
	}
	return "conclusion: " + strings.Join(parts, "; ")
}

// doctorHostLine is the host's cgroup mode and linger (resource-limits §12.7,
// step 4a): what the systemd user manager offers a holder. A seam for tests.
var doctorHostLine = func(ctx context.Context) string {
	return cgroot.DoctorLine(cgroot.Default().Host(), cgroot.Linger(ctx))
}

// popsLine is a popping role's spawn rules in words.
func popsLine(p *modelcheck.DoctorPops) string {
	var parts []string
	if len(p.Allow) > 0 {
		parts = append(parts, "allow "+strings.Join(p.Allow, ", "))
	}
	if len(p.Ask) > 0 {
		parts = append(parts, "ask "+strings.Join(p.Ask, ", ")+" (the person approves)")
	}
	if len(parts) == 0 {
		parts = append(parts, "none") // it pops, but roles.toml has no other role to pop
	}
	return strings.Join(parts, "; ") + "; any other role is not covered"
}
