package main

import (
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/config"
)

// toCreate is where the person's creation of b's project is done: on the native broker
// for a name that no broker has (native-broker §9), else on b. It stays on Redis with
// broker.new_projects on redis, with broker.acl on, whose rules the native broker does
// not have, and when Redis is another machine's; with broker.redis off, never. running
// makes the native broker answer; dry does without it, and writes nothing.
func toCreate(ctx context.Context, c *bus.Conn, b *bus.Bus, getenv func(string) string, dry bool, running func() error) (nb *bus.Bus, native bool, err error) {
	if b.Unmade() && dry {
		return b, true, nil // without Redis, no file is no project
	}
	if b.Unmade() {
		if err := running(); err != nil {
			return nil, true, fmt.Errorf("a new project is made on the native broker, which does not run: %w; nothing done", err)
		}
		return b, true, lifeWould(ctx, b)
	}
	if b.Native() {
		return b, true, nil
	}
	if set := config.Machine(getenv); !c.OwnRedis() || set.String("broker.new_projects") == "redis" || set.String("broker.acl") == "on" {
		return b, false, nil
	}
	switch absent, err := b.Absent(ctx); {
	case err != nil:
		return nil, false, fmt.Errorf("whether %s is a new project: %w; nothing done", b.Project(), err)
	case !absent:
		return b, false, nil
	}
	// What refuses is asked first: a broker is not started for nothing.
	if err := lifeWould(ctx, b); err != nil || dry {
		return b, true, err
	}
	if err := running(); err != nil {
		return nil, true, fmt.Errorf("a new project is made on the native broker, which does not run: %w; nothing done", err)
	}
	nb, err = bus.OpenNew(c, b.Project())
	return nb, true, err
}

// startNative starts the native broker's service, unless one answers.
func startNative(out io.Writer) func() error {
	return func() error {
		d := realBrokerDeps()
		bm, err := d.manager()
		if err != nil {
			return err
		}
		started, err := d.start(bm)
		if started {
			fmt.Fprintf(out, "broker: started as a %s service (one per host, for the projects on the native broker)\n", d.Manager.Name())
		}
		return err
	}
}

// nativeAnswers is startNative for a command that starts nothing.
func nativeAnswers() error {
	if _, err := realBrokerDeps().ping(); err != nil {
		return errors.New(err.Error() + ": agentbus broker start, once for all the projects")
	}
	return nil
}
