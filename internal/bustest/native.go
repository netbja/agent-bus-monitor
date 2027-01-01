package bustest

import (
	"context"
	"os"
	"testing"

	"github.com/netbja/agent-bus-monitor/broker"
	"github.com/netbja/agent-bus-monitor/broker/client"
	"github.com/netbja/agent-bus-monitor/broker/server"
	"github.com/netbja/agent-bus-monitor/broker/wire"
	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/service"
)

// NativeHome makes this process's home a new one, with a native broker that runs
// there and has project, first in it.
func NativeHome(t *testing.T, project string, first ...broker.Write) service.Paths {
	t.Helper()
	return PersonHome(t, func(int) (uint64, error) { return 1, nil }, nil, project, first...)
}

// PersonHome is NativeHome whose broker asks person who writes the person's records,
// and procStart (dispatch.ProcStart, which this package cannot import) when a process started.
func PersonHome(t *testing.T, procStart func(pid int) (uint64, error), person *server.Person, project string, first ...broker.Write) service.Paths {
	t.Helper()
	home, err := os.MkdirTemp("", "ab") // short, for the socket
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(home) })
	for _, k := range []string{"XDG_DATA_HOME", "XDG_STATE_HOME", "XDG_CONFIG_HOME", "XDG_CACHE_HOME"} {
		t.Setenv(k, "")
	}
	t.Setenv("HOME", home)
	paths, err := service.PathsFrom(os.Getenv)
	if err != nil {
		t.Fatal(err)
	}
	s, err := server.Listen(server.Config{Dir: paths.BrokerDir(), Build: "test", ValidProject: bus.ValidName,
		ProcStart: procStart, Person: person, Log: t.Logf})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- s.Serve(ctx) }()
	t.Cleanup(func() {
		cancel()
		if err := <-done; err != nil {
			t.Error(err)
		}
	})
	a := client.OpenAdmin(wire.Socket(paths.BrokerDir()), "test")
	defer a.Close()
	if err := a.Create(ctx, project, first...); err != nil {
		t.Fatal(err)
	}
	return paths
}
