//go:build ignore

// The scenario's program (README.md): go run docs/audits/bus-ease/run.go plan
package main

import (
	"os"

	busease "github.com/netbja/agent-bus-monitor/docs/audits/bus-ease"
)

func main() { os.Exit(busease.Main(os.Args, os.Stdout, os.Stderr)) }
