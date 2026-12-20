package main

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// hexColour is a colour written as #RRGGBB.
var hexColour = regexp.MustCompile(`#[0-9A-Fa-f]{6}\b`)

// hexColourLiterals lists, for each non-test Go file of dir but theme.go, the
// string literals that hold a #RRGGBB colour.
func hexColourLiterals(t *testing.T, dir string) []string {
	t.Helper()
	paths, err := filepath.Glob(filepath.Join(dir, "*.go"))
	if err != nil {
		t.Fatal(err)
	}
	var hits []string
	for _, p := range paths {
		base := filepath.Base(p)
		if base == "theme.go" || strings.HasSuffix(base, "_test.go") {
			continue
		}
		fs := token.NewFileSet()
		f, err := parser.ParseFile(fs, p, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(f, func(n ast.Node) bool {
			lit, ok := n.(*ast.BasicLit)
			if !ok || lit.Kind != token.STRING {
				return true
			}
			if s, err := strconv.Unquote(lit.Value); err == nil && hexColour.MatchString(s) {
				hits = append(hits, fs.Position(lit.Pos()).String()+" "+lit.Value)
			}
			return true
		})
	}
	return hits
}

// board-v3-plan §2.3 (Q2 A): the theme is the only place a colour is
// written. A renderer names a role; a #RRGGBB literal in any other busmon
// file fails.
func TestColoursAreWrittenInTheThemeOnly(t *testing.T) {
	if hits := hexColourLiterals(t, "."); len(hits) > 0 {
		t.Errorf("a colour written outside theme.go (name a role instead):\n%s", strings.Join(hits, "\n"))
	}
}

// The rule finds a planted colour, and leaves theme.go and the tests alone.
func TestTheHexRuleFindsAPlantedColour(t *testing.T) {
	dir := t.TempDir()
	write := func(name, src string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("theme.go", "package main\nvar a = \"#61AFEF\"\n")
	write("x_test.go", "package main\nvar b = \"#61AFEF\"\n")
	write("clean.go", "package main\n// #E06C75 in a comment, #1202 a PR\nvar c = \"#1202\"\n")
	if hits := hexColourLiterals(t, dir); len(hits) != 0 {
		t.Fatalf("theme.go, a test, a comment and a short number are allowed: %v", hits)
	}
	write("planted.go", "package main\nvar d = \"#e5c07b\"\n")
	hits := hexColourLiterals(t, dir)
	if len(hits) != 1 || !strings.Contains(hits[0], "planted.go") {
		t.Fatalf("the planted colour: %v", hits)
	}
}
