package bus

import (
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const redisImportsFile = "testdata/redis-imports.txt"

// The files that still know Redis (broker-interface spec §8). The list only
// shrinks: a new file goes through b.k, the broker interface, and a file that
// no longer imports go-redis is taken off. Test files are not counted, nor is
// what leavesRedis names: that reads the Redis a project leaves, so it
// imports go-redis for as long as it exists, and no program of agentbus links it.
func TestRedisImportsOnlyShrink(t *testing.T) {
	raw, err := os.ReadFile(redisImportsFile)
	if err != nil {
		t.Fatal(err)
	}
	allowed := strings.Fields(string(raw))
	if !slices.IsSorted(allowed) {
		t.Errorf("%s is not sorted", redisImportsFile)
	}
	var found []string
	err = filepath.WalkDir("..", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && p != ".." && (strings.HasPrefix(d.Name(), ".") || d.Name() == "testdata" || leavesRedis(p)) {
			return filepath.SkipDir
		}
		if d.IsDir() || !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
			return nil
		}
		f, err := parser.ParseFile(token.NewFileSet(), p, nil, parser.ImportsOnly)
		if err != nil {
			return err
		}
		for _, imp := range f.Imports {
			if strings.HasPrefix(imp.Path.Value, `"github.com/redis/`) {
				rel, _ := filepath.Rel("..", p)
				found = append(found, filepath.ToSlash(rel))
				break
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range found {
		if !slices.Contains(allowed, f) {
			t.Errorf("%s imports go-redis: go through the broker interface (b.k) instead", f)
		}
	}
	for _, f := range allowed {
		if !slices.Contains(found, f) {
			t.Errorf("%s no longer imports go-redis: take it off %s", f, redisImportsFile)
		}
	}
}

// leavesRedis: dir reads a Redis that is being left, and is no part of agentbus's
// programs (TestNoProgramKnowsBothBrokers).
func leavesRedis(dir string) bool {
	return slices.Contains([]string{"../scripts/redis-to-sqlite", "../internal/bothbrokers"}, filepath.ToSlash(dir))
}

// What moves a project is a script of its own: agentbus has no code for it.
func TestNoProgramKnowsBothBrokers(t *testing.T) {
	out, err := exec.Command("go", "list", "-deps", "../cmd/...").Output()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(out), "agent-bus-monitor/broker/client") {
		t.Fatal("the list has not what the programs import")
	}
	if strings.Contains(string(out), "internal/bothbrokers") {
		t.Error("a program imports internal/bothbrokers")
	}
}
