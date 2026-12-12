package main

import "strings"

// nowFirstLine is s's first non-blank line, trimmed.
func nowFirstLine(s string) string {
	for _, line := range strings.Split(s, "\n") {
		if t := strings.TrimSpace(line); t != "" {
			return t
		}
	}
	return ""
}
