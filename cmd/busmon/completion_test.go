package main

import (
	"strings"
	"testing"
)

func TestHelpExplainsComposeTab(t *testing.T) {
	help := plainOf(helpText())
	if !strings.Contains(help, "a text that is only @prefix is its filter") || !strings.Contains(help, "never another agent") {
		t.Fatal("help does not explain Ctrl+A and Tab in the compose window")
	}
}

// The line still needs the "@" to complete a recipient (there plain text
// is a message); the agent selector's filter takes a bare prefix
// (chatPickRows, chat_pick_test.go).
func TestLineCompletesOnlyAnAtPrefix(t *testing.T) {
	names := []string{"master", "coder"}
	if got := strings.Join(recipientCompletions("@", names), "|"); got != "@all |@coder |@master " {
		t.Fatalf("@ = %q", got)
	}
	if got := strings.Join(recipientCompletions("@co", names), "|"); got != "@coder " {
		t.Fatalf("@co = %q", got)
	}
	if recipientCompletions("ma", names) != nil {
		t.Fatal("the line completes a bare word")
	}
}
