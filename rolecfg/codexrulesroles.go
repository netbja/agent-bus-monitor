package rolecfg

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"slices"
	"strings"
)

// CodexRulesRoles are the roles the project's existing Codex rules file
// allows, read from the file itself, whatever build wrote it
// (concierge-rules-s1). The file is replaced only when a rules role
// launches, so after an upgrade it may still name a role the manifest no
// longer counts (concierge, before concierge-rules-exclude): the CLI binds
// those names too. No file, or no CODEX_HOME and no HOME (Codex has no rules
// folder then either): none. A file that cannot be read, or whose patterns
// are not the ones CodexRulesText writes: an error, never none.
func CodexRulesRoles(getenv func(string) string, project string) ([]string, error) {
	path, err := CodexRulesPath(getenv, project)
	if err != nil {
		return nil, nil
	}
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var roles []string
	patterns := 0
	for _, line := range strings.Split(string(b), "\n") {
		v, ok := strings.CutPrefix(strings.TrimSpace(line), "pattern = ")
		if !ok {
			continue
		}
		patterns++
		var words []any
		if err := json.Unmarshal([]byte(strings.TrimSuffix(v, ",")), &words); err != nil {
			return nil, fmt.Errorf("%s: a pattern that is not a list: %s", path, v)
		}
		if len(words) < 4 || words[0] != "agentbus" || words[1] != "--project" || words[2] != project {
			return nil, fmt.Errorf("%s: a pattern not of agentbus --project %s: %s", path, project, v)
		}
		last, isName := words[len(words)-1].(string)
		if !isName {
			continue // the reads rule ends with its verbs' list: it names no role
		}
		if !namePattern.MatchString(last) {
			return nil, fmt.Errorf("%s: a pattern whose role is no name: %s", path, v)
		}
		if !slices.Contains(roles, last) {
			roles = append(roles, last)
		}
	}
	if patterns == 0 {
		return nil, fmt.Errorf("%s: no rule agentbus writes", path)
	}
	return roles, nil
}
