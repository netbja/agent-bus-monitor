package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/BurntSushi/toml"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/onboard"
	"github.com/netbja/agent-bus-monitor/plan"
)

// Onboarding step e (spec 2026-11-27 §10.4): the architect's skill
// agent-bus-onboard holds the flow with its exact commands and templates.
// Its templates are what agentbus reads, so each is held to the reader that
// reads it: BUILD.md to onboard.ParseBuild, state.json to
// onboard.ParseState, the round file to bus.ValidateAskDef, the plan to
// plan.Parse. Every agentbus verb it names is one agentbus has; the
// architect's skills list in roles.toml names it.

const onboardSkill = "../../skills/agent-bus-onboard/SKILL.md"

func readOnboardSkill(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile(onboardSkill)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// fenced is the body of every ``` block of s whose info string is lang.
func fenced(s, lang string) []string {
	var out []string
	for _, part := range strings.Split(s, "```"+lang+"\n")[1:] {
		if i := strings.Index(part, "```"); i >= 0 {
			out = append(out, part[:i])
		}
	}
	return out
}

// fill replaces the skill's <placeholders> with values the readers accept.
func fill(s string) string {
	for _, r := range [][2]string{
		{"<project>", "notes"}, {"<base>", "dev"}, {"<ask id>", "1795900000000-0"}, {"<reply id>", "1795900100000-0"},
		{"hmac-sha256:<64 hex>", "hmac-sha256:" + strings.Repeat("ab", 32)}, {"<sha>", "3f9c2ab"},
		{"<item>", "notes persist across a restart"}, {"<check>", "scripts/e2e.sh notes"},
		{"<a concrete reading>", "keep notes on a phone"}, {"<another>", "share notes"},
		{"<BUILD.md's goal, one line>", "keep notes on a phone"}, {"<one sentence: what v0 lets its users do>", "keep notes on a phone"},
	} {
		s = strings.ReplaceAll(s, r[0], r[1])
	}
	return s
}

func TestOnboardSkillFrontmatter(t *testing.T) {
	s := readOnboardSkill(t)
	if !strings.HasPrefix(s, "---\nname: agent-bus-onboard\ndescription: ") {
		t.Fatalf("frontmatter: %q", s[:min(len(s), 80)])
	}
}

func TestOnboardSkillTemplatesParse(t *testing.T) {
	s := readOnboardSkill(t)
	// BUILD.md: the fixed headings, a checkable DoD item.
	var build string
	for _, b := range fenced(s, "markdown") {
		if strings.HasPrefix(b, "# <project>: build sheet (v0)") {
			build = b
		}
	}
	if build == "" {
		t.Fatal("no BUILD.md template")
	}
	if _, err := onboard.ParseBuild([]byte(fill(build))); err != nil {
		t.Fatalf("BUILD.md template: %v\n%s", err, fill(build))
	}
	// state.json, the round file and the plan: by their first field.
	var found []string
	for _, b := range fenced(s, "json") {
		body := fill(b)
		switch {
		case strings.Contains(body, `"version": 1`):
			found = append(found, "state")
			if _, err := onboard.ParseState([]byte(body)); err != nil {
				t.Errorf("state.json template: %v\n%s", err, body)
			}
		case strings.Contains(body, `"questions"`):
			found = append(found, "round")
			var d bus.AskDef
			dec := json.NewDecoder(strings.NewReader(body))
			dec.DisallowUnknownFields()
			if err := dec.Decode(&d); err != nil {
				t.Errorf("round template: %v", err)
			} else if err := bus.ValidateAskDef(d); err != nil {
				t.Errorf("round template: %v", err)
			}
			if d.From != "architect" || d.Task != onboardTask {
				t.Errorf("round template from %q task %q", d.From, d.Task)
			}
		case strings.Contains(body, `"tasks"`):
			found = append(found, "plan")
			f, err := plan.Parse([]byte(body))
			if err != nil {
				t.Errorf("plan template: %v", err)
			} else if f.Checks != "required" {
				t.Errorf("plan template: checks %q", f.Checks)
			}
		}
	}
	if !slices.Equal(found, []string{"round", "plan", "state"}) {
		t.Fatalf("templates found %v", found)
	}
	// scripts/check.sh is rendered from BUILD.md (claude-bp §1.3: its
	// contract is RenderCheck's, held by onboard's goldens), never a skeleton
	// the architect writes by hand.
	for _, b := range fenced(s, "sh") {
		if strings.HasPrefix(b, "#!") {
			t.Errorf("a hand-written check.sh skeleton is back:\n%s", b)
		}
	}
	for _, w := range []string{"agentbus doctor setup --write", "`scripts/check.sh [all|<task>]`", "one fenced `sh` block"} {
		if !strings.Contains(s, w) {
			t.Errorf("the skill does not say %q", w)
		}
	}
}

// Every agentbus verb the skill names is a command of agentbus's (the
// table help and the dispatch both read), and every init verb one init
// has or one the spec builds next (§14: keep and mac in d3, grade in f).
func TestOnboardSkillNamesRealCommands(t *testing.T) {
	s := readOnboardSkill(t)
	verb := regexp.MustCompile(`agentbus(?: --project <project>)? ([a-z][a-z-]*)(?: ([a-z][a-z-]*))?`)
	known := map[string]bool{}
	for _, c := range commands {
		known[c.Name] = true
	}
	initVerbs := []string{"status", "wrap-up", "keep", "mac", "grade"}
	code := strings.Join(fenced(s, "bash"), "\n") // the commands: in shell blocks and `inline code`, not prose
	for _, span := range regexp.MustCompile("`([^`\n]+)`").FindAllStringSubmatch(s, -1) {
		code += "\n" + span[1]
	}
	for _, m := range verb.FindAllStringSubmatch(code, -1) {
		if !known[m[1]] {
			t.Errorf("%q: agentbus has no command %s", m[0], m[1])
		}
		if m[1] == "init" && m[2] != "" && !slices.Contains(initVerbs, m[2]) {
			t.Errorf("%q: init has no verb %s", m[0], m[2])
		}
	}
}

// The grade's challenge names a reviewer picked by the rule, never a fixed
// one, and the wrap-up's count comes from the grade's items, never a fixed
// number (reviewer-codex on onboarding-e1).
func TestOnboardSkillGradeIsNotHardCoded(t *testing.T) {
	s := readOnboardSkill(t)
	if !strings.Contains(s, "challenge <reviewer> --subject grade:<project>-<plan>") ||
		regexp.MustCompile(`challenge (foureyes|reviewer-codex) --subject grade:`).MatchString(s) {
		t.Error("the grade challenge does not name the picked <reviewer>")
	}
	if !strings.Contains(s, "v0 passed (<passed>/<items>, grade <verdict id>)") || regexp.MustCompile(`passed \(\d+/\d+`).MatchString(s) {
		t.Error("the wrap-up's count is not read from grade.items")
	}
}

// The architect's skills list in roles.toml names agent-bus-onboard (§10.4).
func TestArchitectHasTheOnboardSkill(t *testing.T) {
	var m struct {
		Roles map[string]struct {
			Skills []string `toml:"skills"`
		} `toml:"roles"`
	}
	if _, err := toml.DecodeFile(filepath.Join("..", "..", "roles.toml"), &m); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(m.Roles["architect"].Skills, "agent-bus-onboard") {
		t.Fatalf("architect skills %v", m.Roles["architect"].Skills)
	}
}
