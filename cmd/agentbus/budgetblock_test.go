package main

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// budgetBlock is context-economy §10's "Budget rules" block, the same text
// in every role template that runs commands.
const budgetBlock = "**Budget.** What you read stays in your context and is read again at every step. " +
	"Read a file by the lines you need, a symbol through the code index when there is one. " +
	"Never paste a list, a log or a diff into a message: put it in a report or a file and name it. " +
	"A revision says what changed, and names the earlier message by its id. " +
	"Read a long body with `agentbus show <id>` only when your task needs it."

// budgetExempt are the templates without the block: local is a read-only
// model that runs no command, so it can neither report nor run agentbus show.
var budgetExempt = map[string]bool{"local.md": true}

var spaces = regexp.MustCompile(`\s+`)

// context-economy §10 (step 7): every role template carries the Budget block
// once, word for word, before its boot steps, as TestSkillGoTestLinesAreCapped
// holds the capped test lines.
func TestRoleTemplatesCarryTheBudgetBlock(t *testing.T) {
	roles, err := filepath.Glob(filepath.Join("..", "..", "roles", "*.md"))
	if err != nil || len(roles) < 20 {
		t.Fatalf("roles: %d files, %v", len(roles), err)
	}
	carried := 0
	for _, p := range roles {
		b, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		text := spaces.ReplaceAllString(string(b), " ")
		n, name := strings.Count(text, budgetBlock), filepath.Base(p)
		if budgetExempt[name] {
			if strings.Contains(text, "**Budget.**") {
				t.Errorf("%s is exempt but carries a Budget block", name)
			}
			continue
		}
		if n != 1 {
			t.Errorf("%s: the Budget block %d times, want once, word for word (context-economy §10)", name, n)
			continue
		}
		boot := regexp.MustCompile(`(?m)^On boot`).FindStringIndex(string(b))
		if boot == nil || strings.Index(text, budgetBlock) > len(spaces.ReplaceAllString(string(b)[:boot[0]], " ")) {
			t.Errorf("%s: the Budget block is not before its boot steps", name)
		}
		carried++
	}
	if carried != len(roles)-len(budgetExempt) {
		t.Fatalf("%d of %d templates carry the block", carried, len(roles))
	}
}
