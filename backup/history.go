package backup

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/netbja/agent-bus-monitor/history"
)

const historyWhy = "nothing says yet which project of this name wrote it: the dispatcher gives the project its id and its own archive at its first pass; agentbus health history says why when it cannot"

// HistoryFiles are what a run takes of the history under stateDir for the
// project of that id: history/<id>/ alone (project-lifecycle §2.5). The rest
// may be another project's of the same name. With no id, or no archive under
// it yet, what is there is left out, and said. An archive that cannot be read
// is an error (reviewer-codex): a backup never silently lacks part of it.
func HistoryFiles(ctx context.Context, project, stateDir, id string) ([]Source, []LeftOut, error) {
	fail := func(err error) ([]Source, []LeftOut, error) {
		return nil, nil, fmt.Errorf("%s's history: %w", project, err)
	}
	root, member := history.Dir(stateDir), "state/"+project+"/history"
	a, err := history.Open(ctx, root, func(context.Context) (string, error) { return id, nil })
	if errors.Is(err, history.ErrNotReady) {
		entries, err := os.ReadDir(root)
		if err != nil {
			return fail(err)
		}
		for _, e := range entries {
			if !strings.HasPrefix(e.Name(), ".") {
				return nil, []LeftOut{{Path: member, Why: historyWhy}}, nil
			}
		}
		return nil, nil, nil
	}
	if err != nil {
		return fail(err)
	}
	files, err := a.Files()
	if err != nil {
		return fail(err)
	}
	var out []Source
	for _, f := range files {
		out = append(out, Source{Member: member + "/" + a.ID() + "/" + f.Name, Path: f.Path})
	}
	return out, nil, nil
}
