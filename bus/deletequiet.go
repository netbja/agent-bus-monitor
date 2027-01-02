package bus

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"time"

	"github.com/netbja/agent-bus-monitor/broker"
)

// The Projects page's delete (spec 2026-11-08-projects-admin-page-design.md
// §5.3): the delete is guarded by the last check, so no dispatcher,
// conductor or service can start between them; a second scan then says what
// came back, since a writer that checks nothing cannot be fenced.

// ServiceFreshFor: a service record younger than this, in a live state, is a
// running service, on whatever host (a service writes one every 5 s).
const ServiceFreshFor = 30 * time.Second

// DeleteRefusal is why the delete refused: What is "dispatch" or
// "conductor" (a lease held), or a service kind whose fresh record names Host.
type DeleteRefusal struct {
	What, Host string
}

func (e *DeleteRefusal) Error() string {
	switch {
	case e.What == "dispatch" || e.What == "conductor":
		return "a " + e.What + " holds its lease"
	case e.Host != "":
		return "its " + e.What + " service runs on " + e.Host
	}
	return "its " + e.What + " service runs"
}

// RescanError: Deleted keys were deleted, then the scan for keys that
// came back failed, or File, the deletion of a native project's file. Never
// "nothing deleted" (foureyes).
type RescanError struct {
	Deleted int64
	File    bool
	Err     error
}

func (e *RescanError) Error() string {
	return fmt.Sprintf("deleted %d keys, then could not %s: %v", e.Deleted, e.Next(), e.Err)
}

// Next is what could not be done after the keys were deleted.
func (e *RescanError) Next() string {
	if e.File {
		return "delete its file (delete it again)"
	}
	return "scan again"
}

func (e *RescanError) Unwrap() error { return e.Err }

// OldCopyGone: the deletion of a native project was refused or failed with Err, once
// what Redis had of it from before it moved was deleted.
type OldCopyGone struct{ Err error }

func (e *OldCopyGone) Error() string {
	return fmt.Sprintf("%v; what Redis had of it from before it moved is gone", e.Err)
}

func (e *OldCopyGone) Unwrap() error { return e.Err }

// ErrOutcomeUnknown: the delete's call failed in a way that does not
// say whether it ran (a connection lost after the call was sent).
var ErrOutcomeUnknown = errors.New("the delete's outcome is unknown")

// quiet is an error, the DeleteRefusal, while a lease is held or a service runs; else
// it gives what more reads, at that instant, after the services' records.
func (b *Bus) quiet(ctx context.Context, more ...broker.Read) ([]broker.Found, error) {
	got, err := b.k.Get(ctx, append([]broker.Read{broker.Value(dispatchKey), broker.Value(conductorKey), broker.All(servicesKey)}, more...)...)
	if err != nil {
		return nil, err
	}
	for i, lease := range []broker.Key{dispatchKey, conductorKey} {
		if got.Found[i].Exists {
			return nil, &DeleteRefusal{What: string(lease)}
		}
	}
	since := got.Time.Add(-ServiceFreshFor)
	services := got.Found[2].Fields
	for _, kind := range slices.Sorted(maps.Keys(services)) {
		if host, runs := runningSince(services[kind], since); runs && kind != ServicesInstalledField {
			return nil, &DeleteRefusal{What: kind, Host: host}
		}
	}
	return got.Found[2:], nil
}

// runningSince is whether raw, a service's record, says that it runs and was written
// after since, and on which host.
func runningSince(raw string, since time.Time) (host string, runs bool) {
	rec := decoded(raw)
	at, err := strconv.ParseFloat(fmt.Sprint(rec["at"]), 64)
	if err != nil || at <= float64(since.UnixMilli()) {
		return "", false
	}
	switch rec["state"] {
	case "stopped", "failed", "gave-up":
		return "", false
	}
	host, _ = rec["host"].(string)
	return host, true
}

// Test seams: what runs between the scan and the check, and after the delete.
var beforeQuietScript, afterQuietScript func()

// beforeRecords and beforeFile run before those of a native project are deleted.
var beforeRecords, beforeFile func()

// ProjectQuiet is nil when no dispatcher or conductor lease is held and no
// service published a live record within ServiceFreshFor, by Redis TIME, on
// any host; else the DeleteRefusal. What Redis still has of a native project must be
// quiet too: a service that nobody stopped may be there.
func ProjectQuiet(ctx context.Context, c *Conn, project string) error {
	b, err := Open(c, project)
	if err != nil {
		return err
	}
	return b.quietOnBoth(ctx)
}

func (b *Bus) quietOnBoth(ctx context.Context) error {
	if _, err := b.quiet(ctx); err != nil || b.OldCopy() == nil {
		return err
	}
	if err := b.hides(ctx); err != nil {
		return err
	}
	_, err := b.OldCopy().quiet(ctx)
	return ofOldCopy(err)
}

// DeleteProjectIfQuiet deletes every {project}:* key in one change that is
// refused (a *DeleteRefusal, nothing deleted) while the project is live; then
// scans again and returns the keys written meanwhile (left), so a delete is
// never reported clean when something of the project still runs. A native project
// takes with it what Redis still has of it, first, under the same check: without Redis,
// or while something runs there, nothing is deleted.
// Its file goes last, if nothing was written meanwhile.
func DeleteProjectIfQuiet(ctx context.Context, c *Conn, project string) (int64, []string, error) {
	b, err := Open(c, project)
	if err != nil {
		return 0, nil, err
	}
	if !b.native {
		return b.deleteIfQuiet(ctx)
	}
	n, left, err := b.deleteBothIfQuiet(ctx)
	if errors.Is(err, broker.ErrNoProject) { // another deletion has just finished
		return n, nil, nil
	}
	return n, left, err
}

// deleteBothIfQuiet is DeleteProjectIfQuiet on a native project.
func (b *Bus) deleteBothIfQuiet(ctx context.Context) (int64, []string, error) {
	if _, err := b.quiet(ctx); err != nil {
		return 0, nil, err
	}
	if err := b.hides(ctx); err != nil {
		return 0, nil, err
	}
	dropped, err := b.dropOldIfQuiet(ctx)
	if err != nil {
		return 0, nil, err
	}
	if beforeRecords != nil {
		beforeRecords()
	}
	n, _, err := b.deleteIfQuiet(ctx)
	if err != nil {
		if rescan := (*RescanError)(nil); dropped && !errors.As(err, &rescan) {
			err = &OldCopyGone{Err: err}
		}
		return n, nil, err
	}
	if beforeFile != nil {
		beforeFile()
	}
	a := b.conn.native.admin()
	defer a.Close()
	var left []string
	err = broker.Retry(ctx, func() error {
		gone := a.DeleteEmpty(ctx, b.project)
		if errors.Is(gone, broker.ErrConflict) {
			if _, left, err = b.cameBack(ctx, n); err != nil || len(left) > 0 {
				return err
			}
		}
		return gone // again when what was written has expired since
	})
	if rescan := (*RescanError)(nil); err != nil && !errors.As(err, &rescan) {
		err = &RescanError{Deleted: n, File: true, Err: err}
	}
	return n, left, err
}

func (b *Bus) deleteIfQuiet(ctx context.Context) (n int64, left []string, err error) {
	err = broker.Retry(ctx, func() error {
		list, err := b.k.List(ctx, "")
		if err != nil {
			return err
		}
		if beforeQuietScript != nil {
			beforeQuietScript()
		}
		found, err := b.quiet(ctx, broker.Value(projectIDRecord), broker.Value(projectCopyRecord))
		if err != nil {
			return err
		}
		c := broker.Change{Guards: []broker.Guard{broker.Absent(dispatchKey), broker.Absent(conductorKey), broker.Unchanged(servicesKey, found[0].Rev)}}
		n = 0
		drop := func(k broker.Key, there bool) {
			c.Writes = append(c.Writes, broker.Drop(k))
			if there {
				n++
			}
		}
		// These whatever the scan saw: an id written after it would pass to the next
		// project of this name (project-lifecycle §2.6).
		drop(servicesKey, len(found[0].Fields) > 0)
		drop(projectIDRecord, found[1].Exists)
		drop(projectCopyRecord, found[2].Exists)
		for _, rec := range list {
			switch rec.Key {
			case dispatchKey, conductorKey, servicesKey, projectIDRecord, projectCopyRecord: // absent, or dropped
			default:
				drop(rec.Key, true)
			}
		}
		_, err = b.k.Apply(ctx, c)
		return deleted(err)
	})
	if err != nil {
		return 0, nil, err
	}
	if afterQuietScript != nil {
		afterQuietScript()
	}
	return b.cameBack(ctx, n)
}

// cameBack are the keys there after n were deleted.
func (b *Bus) cameBack(ctx context.Context, n int64) (_ int64, left []string, err error) {
	again, err := b.k.List(ctx, "")
	if err != nil {
		return n, nil, &RescanError{Deleted: n, Err: err}
	}
	for _, rec := range again {
		left = append(left, StreamKey(b.project, string(rec.Key)))
	}
	return n, left, nil
}

// deleted is err, a delete's, as ErrOutcomeUnknown unless it says that nothing was
// written.
func deleted(err error) error {
	for _, said := range []error{nil, broker.ErrConflict, broker.ErrDenied, broker.ErrInvalid, broker.ErrNoProject} {
		if errors.Is(err, said) {
			return err
		}
	}
	return fmt.Errorf("%w: %v", ErrOutcomeUnknown, err)
}
