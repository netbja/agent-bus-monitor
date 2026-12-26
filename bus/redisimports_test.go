package bus

import (
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const redisImportsFile = "testdata/redis-imports.txt"

// The files that still know Redis (broker-interface spec §8). The list only
// shrinks: a new file goes through b.k, the broker interface, and a file that
// no longer imports go-redis is taken off. Test files are not counted, nor is
// scripts/redis-to-sqlite: that module reads the Redis a project leaves, so it
// imports go-redis for as long as it exists, and nothing of agentbus imports it.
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
		if d.IsDir() && p != ".." && (strings.HasPrefix(d.Name(), ".") || d.Name() == "testdata" || filepath.ToSlash(p) == "../scripts/redis-to-sqlite") {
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
