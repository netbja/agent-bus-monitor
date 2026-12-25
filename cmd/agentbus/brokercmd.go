package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"

	"github.com/netbja/agent-bus-monitor/broker/server"
	"github.com/netbja/agent-bus-monitor/buildinfo"
	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/service"
)

// runBroker is `agentbus broker run`: the native broker in this terminal, until a
// signal (native-broker §3.1). No project and no Redis; nothing starts it yet.
func runBroker(args []string, getenv func(string) string, stderr io.Writer) int {
	if len(args) != 1 || args[0] != "run" {
		fmt.Fprintln(stderr, "usage: agentbus broker run")
		return 2
	}
	// SQLite makes its files with what the umask leaves.
	syscall.Umask(0o077)
	paths, err := service.PathsFrom(getenv)
	if err != nil {
		fmt.Fprintf(stderr, "broker: %v\n", err)
		return 1
	}
	start := procStartFn()
	if start == nil {
		start = func(int) (uint64, error) { return 0, errors.New("this system does not tell when a process started") }
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	dir := server.Dir(paths.DataHome)
	s, err := server.Listen(server.Config{Dir: dir, Build: buildinfo.Version, ValidProject: bus.ValidName, ProcStart: start,
		Log: func(format string, a ...any) { fmt.Fprintf(stderr, "broker: "+format+"\n", a...) }})
	if err != nil {
		fmt.Fprintf(stderr, "broker: %v\n", err)
		return 1
	}
	fmt.Fprintf(stderr, "broker: build %s, pid %d, socket %s\n", buildinfo.Version, os.Getpid(), server.Socket(dir))
	if err := s.Serve(ctx); err != nil {
		fmt.Fprintf(stderr, "broker: %v\n", err)
		return 1
	}
	fmt.Fprintln(stderr, "broker: stopped")
	return 0
}
