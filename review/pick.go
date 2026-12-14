// Package review chooses who reviews a change (spec
// docs/superpowers/specs/2026-12-08-review-diversity-design.md §2): the
// first available code reviewer of another model family than the author's.
// It decides from facts its caller read and writes nothing; master still
// sends the challenge.
package review

import (
	"errors"
	"fmt"
	"strings"
)

// Candidate is a code reviewer role as its caller read it.
type Candidate struct {
	Role string
	// Family is the provider family of the role's current profile: a running
	// agent's snapshot, else its recorded or default profile; "" when it
	// could not be read (FamilyErr says why).
	Family    string
	FamilyErr string
	// Running: bus.Presence judges it running (a live terminal, or the
	// holder not read: HolderUnread, said in the line).
	Running      bool
	HolderUnread bool
	// Down is a registered reviewer's presence when not running, with why:
	// "lost (no live terminal; owns x)", "stopped", "parked"; "" for one
	// never registered.
	Down    string
	AutoPop bool   // auto_pop = "any": an obligation may start it
	Held    string // bus.HeldReason for its provider and name: "quota", "login" or ""
}

// Pick is the reviewer to challenge and why, on one line.
type Pick struct {
	Role string
	Line string
	// SameModel: no reviewer of another family was available, so the pick
	// is of the author's family (or of an unknown one). Not a refusal.
	SameModel bool
}

// unavailable is why c cannot review now, "" when it can.
func unavailable(c Candidate) string {
	switch {
	case c.Held == "quota":
		return "quota-held"
	case c.Held == "login":
		return "its login expired"
	case c.Held != "":
		return "held (" + c.Held + ")"
	case !c.Running && !c.AutoPop && c.Down != "":
		return c.Down + ", auto_pop off"
	case !c.Running && !c.AutoPop:
		return "not running, auto_pop off"
	}
	return ""
}

func state(c Candidate) string {
	switch {
	case c.Running && c.HolderUnread:
		return "running (the holder was not read: its declared state)"
	case c.Running:
		return "running"
	}
	return "startable by auto-pop"
}

// Choose is §2's order over cands (the manifest's order of the code
// reviewers): the first available one of another family than authorFamily,
// else the first available one, marked SameModel with why each other one is
// not. An unknown author family picks nobody, since no family can be judged
// another; none available is an error naming why each is not.
func Choose(author, authorFamily string, cands []Candidate) (Pick, error) {
	if authorFamily == "" {
		return Pick{}, fmt.Errorf("%s's family is unknown (no provider on its snapshot): no reviewer of another family can be judged", author)
	}
	if len(cands) == 0 {
		return Pick{}, errors.New(`no code reviewer role (reviews = "code") in roles.toml`)
	}
	var whys []string
	for _, c := range cands {
		if c.Role == author {
			whys = append(whys, c.Role+": the author")
			continue
		}
		why := unavailable(c)
		switch {
		case c.Family == "":
			whys = append(whys, c.Role+": family unknown ("+c.FamilyErr+")")
		case c.Family == authorFamily:
			whys = append(whys, c.Role+": same family ("+c.Family+")")
		case why != "":
			whys = append(whys, c.Role+": "+why)
		default:
			return Pick{Role: c.Role, Line: fmt.Sprintf("%s: %s, another family than %s's %s; %s", c.Role, c.Family, author, authorFamily, state(c))}, nil
		}
	}
	for _, c := range cands {
		if c.Role != author && unavailable(c) == "" {
			return Pick{Role: c.Role, SameModel: true,
				Line: fmt.Sprintf("%s: %s; same-model review: no reviewer of another family is available (%s)", c.Role, state(c), strings.Join(whys, "; "))}, nil
		}
	}
	var all []string
	for _, c := range cands {
		switch why := unavailable(c); {
		case c.Role == author:
			all = append(all, c.Role+": the author")
		case why != "":
			all = append(all, c.Role+": "+why)
		}
	}
	return Pick{}, fmt.Errorf("no code reviewer is available (%s)", strings.Join(all, "; "))
}
