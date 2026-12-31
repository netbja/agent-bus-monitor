package bus

import (
	"context"
	"errors"
	"fmt"

	"github.com/netbja/agent-bus-monitor/broker"
)

// A life and its copy (project-admin §1, §2.3). {p}:project-id names the life;
// {p}:project-copy, as random, names one putting of it on a broker, by its
// creation or by a restore: two brokers that hold one life show two copies.
// Together they say whose files a machine keeps (internal/life). Neither is
// ever replaced; both go with the project's keys.

// ProjectCopyKey is {p}:project-copy.
func ProjectCopyKey(project string) string { return project + ":project-copy" }

const (
	projectIDRecord   broker.Key = "project-id"
	projectCopyRecord broker.Key = "project-copy"
)

// Life is what the broker says of the name: "" for what it does not hold.
type Life struct{ ID, Copy string }

// Life reads the id and the copy at one instant. One that cannot be read, or
// has another form, is an error, never "".
func (b *Bus) Life(ctx context.Context) (Life, error) {
	got, err := b.k.Get(ctx, broker.Value(projectIDRecord), broker.Value(projectCopyRecord))
	if errors.Is(err, broker.ErrDenied) {
		got, err = b.lifeByParts(ctx)
	}
	if err != nil {
		return Life{}, err
	}
	for i, k := range []broker.Key{projectIDRecord, projectCopyRecord} {
		if f := got.Found[i]; f.Exists && !projectIDForm.MatchString(f.Value) {
			return Life{}, fmt.Errorf("%w (%s:%s)", ErrMalformedProjectID, b.project, k)
		}
	}
	return Life{ID: got.Found[0].Value, Copy: got.Found[1].Value}, nil
}

// lifeByParts is Life's read for a user the broker lets read one record at a
// time (an observer): the same id before and after the copy is one instant,
// since neither is ever replaced.
func (b *Bus) lifeByParts(ctx context.Context) (broker.Snapshot, error) {
	id := func() (broker.Snapshot, error) { return b.k.Get(ctx, broker.Value(projectIDRecord)) }
	before, err := id()
	if err != nil {
		return before, err
	}
	copied, err := b.k.Get(ctx, broker.Value(projectCopyRecord))
	if err != nil {
		return copied, err
	}
	after, err := id()
	if err != nil {
		return after, err
	}
	if before.Found[0].Exists != after.Found[0].Exists || before.Found[0].Value != after.Found[0].Value {
		return after, fmt.Errorf("%w: the id of %s changed while it was read", broker.ErrContended, b.project)
	}
	after.Found = append(after.Found, copied.Found[0])
	return after, nil
}

// ClaimLife gives the name its id when the person creates it (§2.1): proposed
// when it has none, else the one it has, which is what the caller must use.
// The dispatcher's claim, for an older project, is ClaimProjectID.
func (b *Bus) ClaimLife(ctx context.Context, proposed string) (string, error) {
	if !projectIDForm.MatchString(proposed) {
		return "", errors.New("invalid project id")
	}
	id := ""
	err := broker.Retry(ctx, func() error {
		l, err := b.Life(ctx)
		if id = l.ID; err != nil || id != "" {
			return err
		}
		named := broker.Set(projectIDRecord, broker.T(proposed), 0)
		_, err = b.k.Apply(ctx, broker.Change{Guards: []broker.Guard{broker.Absent(projectIDRecord)}, Writes: []broker.Write{named}})
		if b.create != nil && errors.Is(err, broker.ErrNoProject) {
			if err = b.create(ctx, named); err != nil { // another made it meanwhile, or the answer was lost
				if l, lerr := b.Life(ctx); lerr == nil && l.ID != "" {
					id = l.ID
					return nil
				}
			}
		}
		if err == nil {
			id = proposed
		}
		return err
	})
	if err != nil {
		return "", err
	}
	return id, nil
}

// DrawCopy gives the life id its copy: proposed when it has none, else the one
// it has, which is what the caller must use. id is the one just read, "" for a
// project that has none yet; ErrOtherProject when it is no longer the
// broker's. A service names its dispatch lease, and gets ErrNotHolder without
// it; the person's commands pass "".
func (b *Bus) DrawCopy(ctx context.Context, lease, id, proposed string) (string, error) {
	if !projectIDForm.MatchString(proposed) {
		return "", errors.New("invalid project copy")
	}
	guards := []broker.Guard{broker.Absent(projectCopyRecord), broker.Absent(projectIDRecord)}
	if id != "" {
		guards[1] = broker.ValueIs(projectIDRecord, id)
	}
	if lease != "" {
		guards = append(guards, broker.ValueIs(dispatchKey, lease))
	}
	c := ""
	err := broker.Retry(ctx, func() error {
		l, err := b.Life(ctx)
		switch {
		case err != nil:
			return err
		case l.ID != id:
			return ErrOtherProject
		case l.Copy != "":
			c = l.Copy
			return nil
		}
		_, err = b.k.Apply(ctx, broker.Change{Guards: guards, Writes: []broker.Write{broker.Set(projectCopyRecord, broker.T(proposed), 0)}})
		var lost *broker.Conflict
		if errors.As(err, &lost) && lost.Guard == 2 {
			return ErrNotHolder
		}
		if err == nil {
			c = proposed
		}
		return err
	})
	if err != nil {
		return "", err
	}
	return c, nil
}
