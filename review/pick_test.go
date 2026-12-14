package review

import (
	"strings"
	"testing"
)

// review-diversity §2: the first available code reviewer of another family
// than the author's, in the manifest's order; else the first available of
// the same family, with the same-model line naming why each other one is
// not; never a refusal for being same-family. Available: running, or
// startable by auto-pop, and not held.
func TestChoose(t *testing.T) {
	foureyes := Candidate{Role: "foureyes", Family: "anthropic", Running: true}
	codex := Candidate{Role: "reviewer-codex", Family: "openai", AutoPop: true}
	for _, c := range []struct {
		name         string
		author, fam  string
		cands        []Candidate
		role         string
		same         bool
		line, absent []string
	}{
		{name: "a Claude author gets reviewer-codex, foureyes first in order but same family",
			author: "coder", fam: "anthropic", cands: []Candidate{foureyes, codex}, role: "reviewer-codex",
			line: []string{"reviewer-codex: openai, another family than coder's anthropic", "startable by auto-pop"}},
		{name: "a Codex author gets foureyes",
			author: "coder", fam: "openai", cands: []Candidate{foureyes, codex}, role: "foureyes",
			line: []string{"foureyes: anthropic, another family than coder's openai", "running"}},
		{name: "reviewer-codex quota-held: foureyes, same model",
			author: "coder", fam: "anthropic", cands: []Candidate{foureyes, {Role: "reviewer-codex", Family: "openai", AutoPop: true, Held: "quota"}},
			role: "foureyes", same: true,
			line: []string{"same-model review: no reviewer of another family is available", "reviewer-codex: quota-held"}},
		{name: "reviewer-codex login-held",
			author: "coder", fam: "anthropic", cands: []Candidate{foureyes, {Role: "reviewer-codex", Family: "openai", Running: true, Held: "login"}},
			role: "foureyes", same: true, line: []string{"reviewer-codex: its login expired"}},
		{name: "a registered reviewer lost, auto_pop off: its presence in the why, the next one picked",
			author: "coder", fam: "openai", cands: []Candidate{{Role: "foureyes", Family: "anthropic", Down: "lost (no live terminal; required: self-repair relaunches it)"}, {Role: "kimi-rev", Family: "moonshot", Running: true}},
			role: "kimi-rev", line: []string{"kimi-rev: moonshot, another family than coder's openai; running"}},
		{name: "lost, auto_pop off, only one: none, its presence said",
			author: "coder", fam: "anthropic", cands: []Candidate{foureyes, {Role: "reviewer-codex", Family: "openai", Down: "stopped"}},
			role: "foureyes", same: true, line: []string{"reviewer-codex: stopped, auto_pop off"}},
		{name: "the holder not read: running on its declared state, said",
			author: "coder", fam: "anthropic", cands: []Candidate{{Role: "reviewer-codex", Family: "openai", Running: true, HolderUnread: true}},
			role: "reviewer-codex", line: []string{"running (the holder was not read: its declared state)"}},
		{name: "not running and auto_pop off is not available",
			author: "coder", fam: "anthropic", cands: []Candidate{foureyes, {Role: "reviewer-codex", Family: "openai"}},
			role: "foureyes", same: true, line: []string{"reviewer-codex: not running, auto_pop off"}},
		{name: "foureyes swapped to codex-review: a Claude author can get foureyes",
			author: "coder", fam: "anthropic", cands: []Candidate{{Role: "foureyes", Family: "openai", Running: true}, codex}, role: "foureyes",
			line: []string{"foureyes: openai, another family"}},
		{name: "the author is never its own reviewer",
			author: "reviewer-codex", fam: "anthropic", cands: []Candidate{foureyes, codex}, role: "foureyes", same: true,
			line: []string{"reviewer-codex: the author"}},
		{name: "an unknown family is never another family, still a same-model choice",
			author: "coder", fam: "anthropic", cands: []Candidate{{Role: "x", FamilyErr: "no profile", Running: true}}, role: "x", same: true,
			line: []string{"x: family unknown (no profile)"}},
		{name: "the first of another family in order wins",
			author: "coder", fam: "anthropic", cands: []Candidate{foureyes, {Role: "kimi-rev", Family: "moonshot", Running: true}, codex}, role: "kimi-rev",
			absent: []string{"same-model"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			p, err := Choose(c.author, c.fam, c.cands)
			if err != nil {
				t.Fatal(err)
			}
			if p.Role != c.role || p.SameModel != c.same {
				t.Fatalf("pick %+v, want %s same-model %v", p, c.role, c.same)
			}
			for _, w := range c.line {
				if !strings.Contains(p.Line, w) {
					t.Errorf("line %q lacks %q", p.Line, w)
				}
			}
			for _, w := range c.absent {
				if strings.Contains(p.Line, w) {
					t.Errorf("line %q holds %q", p.Line, w)
				}
			}
		})
	}
}

// Fail closed: an unknown author family picks nobody (no "another family"
// can be judged), and no available candidate is an error naming each one.
func TestChooseRefuses(t *testing.T) {
	cands := []Candidate{{Role: "foureyes", Family: "anthropic", Running: true}}
	if _, err := Choose("coder", "", cands); err == nil || !strings.Contains(err.Error(), "coder's family is unknown") {
		t.Errorf("unknown author family: %v", err)
	}
	none := []Candidate{{Role: "foureyes", Family: "anthropic", Held: "quota", Running: true}, {Role: "reviewer-codex", Family: "openai"}}
	_, err := Choose("coder", "anthropic", none)
	if err == nil || !strings.Contains(err.Error(), "no code reviewer is available") ||
		!strings.Contains(err.Error(), "foureyes: quota-held") || !strings.Contains(err.Error(), "reviewer-codex: not running, auto_pop off") {
		t.Errorf("none available: %v", err)
	}
	// the author is never picked, not even as the last same-model choice
	self := []Candidate{{Role: "foureyes", Family: "anthropic", Running: true, Held: "quota"}, {Role: "reviewer-codex", Family: "openai", Running: true}}
	if p, err := Choose("reviewer-codex", "openai", self); err == nil || !strings.Contains(err.Error(), "reviewer-codex: the author") {
		t.Errorf("the author as its own reviewer: %+v %v", p, err)
	}
	if _, err := Choose("coder", "anthropic", nil); err == nil || !strings.Contains(err.Error(), "no code reviewer role") {
		t.Errorf("no candidates: %v", err)
	}
}
