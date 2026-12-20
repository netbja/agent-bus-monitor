package review

import (
	"errors"

	"github.com/netbja/agent-bus-monitor/config"
)

// Depth values of the review.depth setting (claude-bp-guardrails-plan
// §3.2): paths, the approvals by class; off, two everywhere as before.
const (
	DepthPaths = "paths"
	DepthOff   = "off"
)

// ProjectDepth is review.depth for project from config.toml: its
// [project.<project>.review] table, then the machine's, then the default
// (config.ProjectValue). No env variable is read. A file that cannot be read
// or parsed is an error, and each caller then takes the stricter rule.
func ProjectDepth(getenv func(string) string, project string) (string, error) {
	f := config.Load(config.Path(getenv), "config.toml")
	for _, w := range f.Warnings {
		if w.Key == "" {
			return "", errors.New("config.toml: " + w.Msg)
		}
	}
	return config.ProjectValue(f, nil, project, "review.depth").Value.(string), nil
}

// ClassAt is the class a gate applies under depth: class itself under
// paths, None (two approvals, as before) under off, and Risky, the strictest,
// when the depth could not be read (err).
func ClassAt(class Class, depth string, err error) Class {
	switch {
	case err != nil:
		return Risky
	case depth == DepthOff:
		return None
	}
	return class
}
