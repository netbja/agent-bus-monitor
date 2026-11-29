package main

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// verdictLineRE is an agentbus verdict command line: the word verdict, then
// a flag (prose that names the command has none).
var verdictLineRE = regexp.MustCompile(`\bverdict\s+(-[a-zA-Z]|--[a-z])`)

// approvesWithoutHead: a verdict line that may approve and names no head.
func approvesWithoutHead(line string) bool {
	return verdictLineRE.MatchString(line) && strings.Contains(line, "approve") && !strings.Contains(line, "--head")
}

// Every agentbus verdict line the agents are given that may approve names
// its head (plan-lifecycle §A2): the skills, the roles, and Go string
// literals (the conductor's challenge text, the help examples). A mission
// subject is excepted only in the CLI, never in a line.
func TestVerdictLinesNameTheHead(t *testing.T) {
	root := filepath.Join("..", "..")
	var bad []string
	for _, dir := range []string{"skills", "roles"} {
		err := filepath.WalkDir(filepath.Join(root, dir), func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(path, ".md") {
				return err
			}
			b, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			for i, l := range strings.Split(string(b), "\n") {
				if approvesWithoutHead(l) {
					bad = append(bad, path+":"+strconv.Itoa(i+1)+": "+strings.TrimSpace(l))
				}
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			switch d.Name() {
			case ".git", ".worktrees", ".claude", "testdata", "node_modules", "vendor":
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		f, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
		if err != nil {
			return err
		}
		ast.Inspect(f, func(n ast.Node) bool {
			if bl, ok := n.(*ast.BasicLit); ok && bl.Kind == token.STRING {
				if s, _ := strconv.Unquote(bl.Value); approvesWithoutHead(s) {
					bad = append(bad, path+": "+s)
				}
			}
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, b := range bad {
		t.Errorf("a verdict line that approves with no --head: %s", b)
	}
}

// The guard's own reading: a command line with a flag counts, prose does not.
func TestApprovesWithoutHead(t *testing.T) {
	for line, want := range map[string]bool{
		"agentbus verdict --subject s --ref r coder approve \"ok\"":            true,
		"agentbus -p demo verdict -P 12 coder approve \"x\"":                   true,
		"agentbus verdict --subject s --head abc --ref r coder approve \"ok\"": false,
		"agentbus verdict --subject s --ref r coder reject \"no\"":             false,
		"resolves it with `verdict … approve|reject`":                          false,
		"agentbus verdicts --subject s approve":                                false,
	} {
		if got := approvesWithoutHead(line); got != want {
			t.Errorf("%q: %v, want %v", line, got, want)
		}
	}
}
