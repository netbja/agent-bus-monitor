package onboard

import (
	"strings"
)

// RenderCheck is scripts/check.sh as BUILD.md says it (claude-bp §1.3), in
// the onboarding skill's contract: `check.sh [all|<task>]`, exit 0 when
// every part passes, 1 on a failed check, 2 on a usage error. all (the
// default) runs the "How to verify" block's commands in order and stops at
// the first that fails, naming it; dod-<k> runs that item's check; a check
// the person runs (person: …) and an unknown part are usage errors. nil when
// the sheet has no Verify block: there is no default check.
func RenderCheck(b Build) []byte {
	if len(b.Verify) == 0 {
		return nil
	}
	var w strings.Builder
	w.WriteString(`#!/usr/bin/env bash
# scripts/check.sh [all|<task>]: written by agentbus doctor setup from BUILD.md's "How to verify"
# block. Edit BUILD.md, not this file, then run agentbus doctor setup --write again.
# Exit 0 when every part passes, 1 on a failed check, 2 on a usage error.
set -euo pipefail
cd "$(git rev-parse --show-toplevel)"

step() {
  echo "check.sh: $1"
  if ! bash -c "$1"; then
    echo "check.sh: FAILED at: $1"
    exit 1
  fi
}

case "${1:-all}" in
  all)
`)
	for _, c := range b.Verify {
		w.WriteString("    step " + shellQuote(c) + "\n")
	}
	w.WriteString("    ;;\n")
	for _, d := range b.DoD {
		w.WriteString("  " + d.ID + ")\n")
		if strings.HasPrefix(strings.TrimSpace(d.Check), "person:") {
			w.WriteString("    echo " + shellQuote("check.sh: "+d.ID+" is the person's check: "+d.Check) + " >&2\n    exit 2\n    ;;\n")
			continue
		}
		w.WriteString("    step " + shellQuote(d.Check) + "\n    ;;\n")
	}
	w.WriteString(`  *)
    echo "check.sh: unknown part $1" >&2
    exit 2
    ;;
esac
echo "check.sh: all checks passed"
`)
	return []byte(w.String())
}

// shellQuote is s in single quotes, each ' written '\”.
func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// manifestsByTool are the dependency manifests a Verify command's tool reads
// (claude-bp §2.1): a change to one can weaken what check.sh runs without
// touching it, so doctor setup lists them in .agentbus/guardrails.
var manifestsByTool = map[string][]string{
	"go":     {"go.mod", "go.sum"},
	"npm":    {"package.json", "package-lock.json", "npm-shrinkwrap.json"},
	"npx":    {"package.json", "package-lock.json", "npm-shrinkwrap.json"},
	"pnpm":   {"package.json", "pnpm-lock.yaml"},
	"yarn":   {"package.json", "yarn.lock"},
	"bun":    {"package.json", "bun.lockb", "bun.lock"},
	"cargo":  {"Cargo.toml", "Cargo.lock"},
	"pytest": {"pyproject.toml", "setup.cfg", "pytest.ini", "tox.ini"},
	"python": {"pyproject.toml", "setup.cfg", "requirements*.txt"},
	"uv":     {"pyproject.toml", "uv.lock"},
	"poetry": {"pyproject.toml", "poetry.lock"},
	"tox":    {"tox.ini", "pyproject.toml"},
	"make":   {"Makefile", "*.mk"},
	"mvn":    {"pom.xml"},
	"gradle": {"build.gradle", "build.gradle.kts", "settings.gradle", "settings.gradle.kts"},
	"bundle": {"Gemfile", "Gemfile.lock"},
	"rake":   {"Rakefile", "Gemfile", "Gemfile.lock"},
	"dotnet": {"*.csproj", "*.sln", "Directory.Build.props"},
	"mix":    {"mix.exs", "mix.lock"},
}

// Manifests are the manifests of each tool verify's commands run, from the
// fixed table above, in order, each once: a command's tool is its first word
// after any VAR=value assignments, its directory dropped.
func Manifests(verify []string) []string {
	var out []string
	seen := map[string]bool{}
	for _, c := range verify {
		for _, w := range strings.Fields(c) {
			if strings.Contains(w, "=") && !strings.HasPrefix(w, "=") {
				continue
			}
			tool := w[strings.LastIndex(w, "/")+1:]
			for _, m := range manifestsByTool[tool] {
				if !seen[m] {
					seen[m] = true
					out = append(out, m)
				}
			}
			break
		}
	}
	return out
}
