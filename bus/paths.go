package bus

import (
	"encoding/json"
	"fmt"
	"path"
	"strings"
	"unicode"
)

// A request's declared paths (claude-bp §5): mission allowed_paths patterns
// (path.Match per segment, a final "/**" for anything below), compared at
// request accept by their literal prefixes only.

// Bounds of request send --paths.
const (
	PathsMax    = 32  // patterns per request
	PathRuneMax = 200 // runes per pattern
)

// PathPrefix is pattern's literal prefix: the pattern up to its first
// wildcard ("cmd/busmon/**" gives "cmd/busmon/", "**/*.md" the empty
// prefix, which overlaps everything). Two requests may overlap when one's
// prefix is a prefix of the other's: mission.Overlap's prefix half, which
// is never looser than its tree half (a file both patterns match has both
// prefixes as its own prefixes, so one is a prefix of the other).
func PathPrefix(pattern string) string {
	if i := strings.IndexAny(pattern, "*?["); i >= 0 {
		return pattern[:i]
	}
	return pattern
}

// ValidPath reports why pattern is not a declarable path, nil when it is:
// relative, slash-separated, no "." or ".." segment, no space, control
// character or comma (--paths splits on commas), a pattern path.Match
// accepts, at most PathRuneMax runes.
func ValidPath(pattern string) error {
	switch {
	case pattern == "":
		return fmt.Errorf("an empty path")
	case len([]rune(pattern)) > PathRuneMax:
		return fmt.Errorf("path %.40q…: over %d characters", pattern, PathRuneMax)
	case strings.HasPrefix(pattern, "/"):
		return fmt.Errorf("path %q: relative to the repository, not absolute", pattern)
	case strings.ContainsFunc(pattern, func(r rune) bool { return r == ',' || r == '\\' || unicode.IsSpace(r) || unicode.IsControl(r) }):
		return fmt.Errorf("path %q: a comma, backslash, space or control character", pattern)
	}
	for _, seg := range strings.Split(pattern, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return fmt.Errorf("path %q: an empty, . or .. segment", pattern)
		}
		if _, err := path.Match(seg, ""); err != nil {
			return fmt.Errorf("path %q: %v", pattern, err)
		}
	}
	return nil
}

// pathsArgs are the publish script's paths and prefixes arguments, JSON
// arrays, "" "" for none; or why paths is refused.
func pathsArgs(paths []string) (string, string, error) {
	if len(paths) == 0 {
		return "", "", nil
	}
	if len(paths) > PathsMax {
		return "", "", fmt.Errorf("%d paths: at most %d", len(paths), PathsMax)
	}
	prefixes := make([]string, len(paths))
	for i, p := range paths {
		if err := ValidPath(p); err != nil {
			return "", "", err
		}
		prefixes[i] = PathPrefix(p)
	}
	ps, err := json.Marshal(paths)
	if err != nil {
		return "", "", err
	}
	px, err := json.Marshal(prefixes)
	if err != nil {
		return "", "", err
	}
	return string(ps), string(px), nil
}
