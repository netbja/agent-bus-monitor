package onboard

import (
	"strings"
)

// ReviewInput is what REVIEW.md is rendered from (claude-bp-guardrails-plan
// §3.1): the project, its risky paths (the base's guardrail list), the
// vendored paths BUILD.md names, and for an existing project the drafts doctor
// setup read: the README's headings and the titles of the last merged
// changes on the base.
type ReviewInput struct {
	Project  string
	Risky    []string
	Vendored []string
	Areas    []string // the README's headings: a draft
	Recent   []string // the last merged changes' titles: a draft
}

// Lockfiles are the dependency lockfiles a reviewer skips.
var Lockfiles = []string{"go.sum", "package-lock.json", "yarn.lock", "pnpm-lock.yaml", "Cargo.lock", "poetry.lock", "uv.lock", "Gemfile.lock", "composer.lock"}

// Vendored are the vendored directories a BUILD.md section names, in the
// order of vendorDirs: a reviewer skips them.
func Vendored(b Build) []string {
	var text strings.Builder
	for _, s := range b.Sections {
		text.WriteString(s + "\n")
	}
	var out []string
	for _, d := range []string{"vendor/", "third_party/", "node_modules/"} {
		if strings.Contains(text.String(), d) {
			out = append(out, d+"**")
		}
	}
	return out
}

// Drafts names the parts of in that doctor drafted and the person should
// read before merging: the areas and the recent changes.
func (in ReviewInput) Drafts() []string {
	var out []string
	if len(in.Areas) > 0 {
		out = append(out, "Areas (from the README's headings)")
	}
	if len(in.Recent) > 0 {
		out = append(out, "Recent changes (from the base's last merged changes)")
	}
	return out
}

// RenderReview is REVIEW.md: how a reviewer judges a change of the project.
// Reviewers read it at the base, never at the head under review, and a
// change of REVIEW.md is judged by the base's rules (it is a guardrail path).
func RenderReview(in ReviewInput) []byte {
	var w strings.Builder
	line := func(s string) { w.WriteString(s + "\n") }
	list := func(items []string, code bool) {
		for _, it := range items {
			if code {
				it = "`" + it + "`"
			}
			line("- " + it)
		}
	}
	line("# REVIEW.md: how changes to " + in.Project + " are reviewed")
	line("")
	line("Written by `agentbus doctor setup`. Reviewers read this file at the base branch, never at the head")
	line("under review: a change that edits it is judged by the base's rules. It is a guardrail path, so a")
	line("change to it needs the person's typed word `guardrail` to merge.")
	line("")
	line("## What a review looks for")
	line("")
	line("- Data loss: a write that drops, overwrites or corrupts what was there.")
	line("- Security: a secret exposed, a check bypassed, an input trusted that should not be.")
	line("- User-visible breakage: a command, page or output that stops working or changes unannounced.")
	line("")
	line("## Risky paths")
	line("")
	line("A change to one of these needs two approvals, one of them foureyes (`agentbus review class`):")
	line("")
	list(in.Risky, true)
	line("")
	line("## Skip")
	line("")
	line("- Lockfiles: " + strings.Join(func() []string {
		q := make([]string, len(Lockfiles))
		for i, l := range Lockfiles {
			q[i] = "`" + l + "`"
		}
		return q
	}(), ", ") + ".")
	line("- Generated code: a file whose header says it is generated (`Code generated ... DO NOT EDIT.`).")
	if len(in.Vendored) > 0 {
		line("- Vendored code:")
		for _, v := range in.Vendored {
			line("  - `" + v + "`")
		}
	}
	line("")
	line("## Rules for every finding")
	line("")
	line("- Every finding cites `file:line`.")
	line("- Say when a bug is a pattern, and name its other sites.")
	line("- At most 5 nits.")
	line("- A removed or skipped test is a failure, unless the spec says so.")
	if len(in.Areas) > 0 {
		line("")
		line("## Areas (draft: from the README's headings)")
		line("")
		list(in.Areas, false)
	}
	if len(in.Recent) > 0 {
		line("")
		line("## Recent changes (draft: the base's last merged changes)")
		line("")
		list(in.Recent, false)
	}
	line("")
	line("## Lessons")
	line("")
	line("Each accepted retro lesson adds one line here, through a guardrail change.")
	return []byte(w.String())
}
