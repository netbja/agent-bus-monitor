package main

import (
	"context"
	"os"
	"path/filepath"

	"github.com/netbja/agent-bus-monitor/backup"
	"github.com/netbja/agent-bus-monitor/broker"
	"github.com/netbja/agent-bus-monitor/broker/client"
	"github.com/netbja/agent-bus-monitor/broker/sqlitebroker"
	"github.com/netbja/agent-bus-monitor/broker/wire"
	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/holder"
	"github.com/netbja/agent-bus-monitor/internal/livebroker"
	"github.com/netbja/agent-bus-monitor/service"
)

// nativeRestore is backup.Native on this host. It lives for one command, whose
// end closes its connections.
type nativeRestore struct {
	paths service.Paths
	live  func(ctx context.Context, b *bus.Bus, project string) (string, error)
}

var _ backup.Native = nativeRestore{}

func (n nativeRestore) socket() string { return wire.Socket(n.paths.BrokerDir()) }

func (n nativeRestore) admin() *client.Admin { return client.OpenAdmin(n.socket(), holder.BuildID()) }

func (n nativeRestore) open(p string) (*bus.Bus, error) {
	return bus.OpenNative(damagedIsGone{client.Open(n.socket(), p, holder.BuildID()), n.admin(), p}, p, n.socket())
}

// damagedIsGone reads a project whose file is damaged as one that is not there: a
// restore is what replaces it, and nobody can say what it held.
type damagedIsGone struct {
	broker.Broker
	admin   *client.Admin
	project string
}

func (d damagedIsGone) or(ctx context.Context, err error) error {
	if err != nil {
		if got, ierr := d.admin.Inspect(ctx, d.project); ierr == nil && got.Damage != "" {
			return broker.ErrNoProject
		}
	}
	return err
}

func (d damagedIsGone) Get(ctx context.Context, reads ...broker.Read) (broker.Snapshot, error) {
	s, err := d.Broker.Get(ctx, reads...)
	return s, d.or(ctx, err)
}

func (d damagedIsGone) List(ctx context.Context, prefix string) ([]broker.Record, error) {
	rs, err := d.Broker.List(ctx, prefix)
	return rs, d.or(ctx, err)
}

func (n nativeRestore) Projects() ([]string, error) { return n.paths.BrokerProjects() }

func (n nativeRestore) Dir() (string, error) {
	if err := livebroker.Refuse(n.paths.BrokerDir()); err != nil { // its parent is this host's too
		return "", err
	}
	parent := filepath.Dir(n.paths.BrokerDir())
	if err := os.MkdirAll(parent, 0o700); err != nil {
		return "", err
	}
	backup.SweepKilled(parent, ".restore-*")
	return os.MkdirTemp(parent, ".restore-") // 0700
}

func (n nativeRestore) Prepare(ctx context.Context, path, p string, withRuntime bool) (bus.RestoredCopy, error) {
	k, err := sqlitebroker.Open(path, p)
	if err != nil {
		return bus.RestoredCopy{}, err
	}
	c, err := bus.PrepareRestored(ctx, k, p, withRuntime)
	if cerr := k.Close(); err == nil {
		err = cerr
	}
	return c, err
}

func (n nativeRestore) Keys(ctx context.Context, p string) ([]string, string, error) {
	a := n.admin()
	defer a.Close()
	if got, err := a.Inspect(ctx, p); err != nil || got.Damage != "" {
		return nil, got.Damage, err
	}
	b, err := n.open(p)
	if err != nil {
		return nil, "", err
	}
	keys, err := b.Keys(ctx)
	return keys, "", err
}

func (n nativeRestore) Restore(ctx context.Context, p, path string, replace bool) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	return n.admin().Restore(ctx, p, f, replace)
}

func (n nativeRestore) Done(ctx context.Context, p, restore string) (bool, error) {
	b, err := n.open(p)
	if err != nil {
		return false, err
	}
	return b.RestoredBy(ctx, restore)
}

func (n nativeRestore) Live(ctx context.Context, p string) (string, error) {
	b, err := n.open(p)
	if err != nil {
		return "", err
	}
	return n.live(ctx, b, p)
}

func (n nativeRestore) Life(ctx context.Context, p, id string, dry bool) (backup.LifeStep, error) {
	return restoreLife(n.open, n.paths)(ctx, p, id, dry)
}
