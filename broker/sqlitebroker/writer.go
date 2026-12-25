package sqlitebroker

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/netbja/agent-bus-monitor/broker"
	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
)

// Store is one project's file, open. Its writes all go through one goroutine,
// its reads through connections of their own.
type Store struct {
	path, project string
	work          chan *request
	quit          chan struct{} // closed by Close
	stopped       chan struct{} // closed when the writer has ended
	once          sync.Once
	closeErr      error // the writer's, once stopped
	readers       chan *conn
	release       func() // lets the file be opened again

	mu      sync.Mutex
	parked  map[broker.Key][]*request      // takes waiting for an entry, oldest first
	watches map[broker.Key][]chan struct{} // reads waiting for one

	commit   func(*conn) error // a test's way to a commit that fails
	onCommit func()
}

// OnCommit has f called after each commit that changed something, by the writer:
// f must not wait. It is set before the first request.
func (b *Store) OnCommit(f func()) { b.onCommit = f }

var _ broker.Broker = (*Store)(nil)

const (
	maxBatch   = 256
	readConns  = 2
	sweepEvery = time.Minute
)

// Open opens project's file at path, which Create made. A file has one Store at
// a time: each keeps the project's counter and its parked waits in memory, so a
// second would give a Rev twice and leave the first one's waits asleep.
//
// A file most of which is free is made smaller first (compact).
func Open(path, project string) (_ *Store, err error) {
	if err := compact(path, project); err != nil {
		return nil, asBroker(fmt.Errorf("%s: %w", path, err))
	}
	release, err := claim(path)
	if err != nil {
		return nil, asBroker(fmt.Errorf("%s: %w", path, err))
	}
	defer func() {
		if err != nil {
			release()
		}
	}()
	if err := ours(path); err != nil {
		return nil, asBroker(fmt.Errorf("%s: %w", path, err))
	}
	b := &Store{path: path, project: project, release: release,
		work: make(chan *request, maxBatch), quit: make(chan struct{}), stopped: make(chan struct{}), readers: make(chan *conn, readConns),
		parked: map[broker.Key][]*request{}, watches: map[broker.Key][]chan struct{}{},
		commit: func(c *conn) error { _, err := c.exec("COMMIT"); return err }}
	w, err := b.dialAll()
	if err != nil {
		return nil, err
	}
	go b.write(w)
	return b, nil
}

// dialAll opens the writing connection and those that read. When it fails none
// is open, and b.readers holds a nil in the place of each.
func (b *Store) dialAll() (*txn, error) {
	w, err := b.openWriter()
	readers := make([]*conn, readConns)
	for i := 0; i < readConns && err == nil; i++ {
		if readers[i], err = dial(b.path, true); err == nil {
			err = readers[i].check(b.project)
		}
		if err != nil {
			err = errors.Join(asBroker(err), w.close())
		}
	}
	for _, r := range readers {
		if err != nil && r != nil {
			_ = r.close()
			r = nil
		}
		b.readers <- r
	}
	if err != nil {
		return nil, err
	}
	return w, nil
}

// reopen closes every connection, those that read too, and opens the file again:
// SQLite recovers from its log only when nobody has the file. With a reader left,
// what a failed flush had written stays unseen, and comes back later.
func (b *Store) reopen(t *txn) (*txn, error) {
	if t != nil {
		_ = t.close()
	}
	_ = b.closeReaders(readConns)
	return b.dialAll()
}

// Close ends the writer once it has answered what it had begun, then closes the
// file. Every other call, a wait included, is answered that the broker is closed.
func (b *Store) Close() error {
	b.once.Do(func() { close(b.quit) })
	<-b.stopped
	return b.closeErr
}

func (b *Store) closeReaders(n int) (err error) {
	for range n {
		if r := <-b.readers; r != nil {
			err = errors.Join(err, r.close())
		}
	}
	return err
}

// ErrClosed answers a call the Store was closed before: nothing of it was done.
var ErrClosed error = &broker.Error{Kind: broker.ErrFailed, Text: "broker: the project is closed"}

// txn is the writer's transaction, as one request sees it.
type txn struct {
	*conn
	now     int64               // the broker's time for this request, ms
	rev     int64               // the project's counter
	touched map[broker.Key]bool // the journals this batch added to
}

func (t *txn) nextRev() int64 { t.rev++; return t.rev }

// openWriter opens the writing connection and reads the counter back.
func (b *Store) openWriter() (*txn, error) {
	failed := func(err error) error { return asBroker(fmt.Errorf("%s: %w", b.path, err)) }
	c, err := dial(b.path, false)
	if err != nil {
		return nil, failed(err)
	}
	t := &txn{conn: c}
	if err = c.check(b.project); err == nil {
		t.rev, err = c.counter()
	}
	if err != nil {
		return nil, failed(errors.Join(err, c.close()))
	}
	return t, nil
}

// request is one change asked of the writer. run does it, and says whether there
// was nothing to give yet; the request then waits on journal, if it wants to.
type request struct {
	run     func(t *txn, waited bool) (nothing bool, err error)
	journal broker.Key // "" never waits

	mu       sync.Mutex
	begun    bool // the writer has it: its caller waits for the answer
	left     bool // its caller has gone: the writer skips it
	leaving  bool // its caller wants to go, and waits for the writer to let it
	answered chan error
}

// begin is the writer's hold on r, false when its caller has gone.
func (r *request) begin() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.begun = !r.left
	return r.begun
}

// leave is the caller's end, false when the writer has r: it answers soon, with
// nothing if there is still nothing to give.
func (r *request) leave() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.left, r.leaving = !r.begun, r.begun
	return r.left
}

// park keeps r for the next entry of its journal, or lets a caller go who asked
// to meanwhile.
func (b *Store) park(r *request, known bool) {
	if !known {
		b.mu.Lock()
		b.parked[r.journal] = append(b.parked[r.journal], r)
		b.mu.Unlock()
	}
	r.mu.Lock()
	r.begun = false
	leaving := r.leaving
	r.left = leaving
	r.mu.Unlock()
	if leaving {
		b.answer(r, nil)
	}
}

// answer ends r.
func (b *Store) answer(r *request, err error) {
	if r.journal != "" {
		b.unpark(r)
	}
	r.answered <- err
}

// do has the writer run r. A caller who leaves, or whose wait ends, before the
// writer took r is sure that nothing was done.
func (b *Store) do(ctx context.Context, r *request, wait time.Duration) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	r.answered = make(chan error, 1)
	select {
	case <-b.quit:
		return ErrClosed
	default:
	}
	select {
	case b.work <- r:
	case <-b.quit:
		return ErrClosed
	case <-ctx.Done():
		return ctx.Err()
	}
	var over <-chan time.Time
	if wait > 0 {
		timer := time.NewTimer(wait)
		defer timer.Stop()
		over = timer.C
	}
	select {
	case err := <-r.answered:
		return err
	case <-over:
		if r.leave() {
			b.unpark(r)
			return nil
		}
	case <-ctx.Done():
		if r.leave() {
			b.unpark(r)
			return ctx.Err()
		}
	case <-b.stopped:
	}
	return b.answerTo(r)
}

// answerTo waits for the answer of a request the writer has, or for the writer's
// end. An answer given before that end is the one that counts: the change is done.
func (b *Store) answerTo(r *request) error {
	select {
	case err := <-r.answered:
		return err
	case <-b.stopped:
	}
	select {
	case err := <-r.answered:
		return err
	default:
		return ErrClosed
	}
}

func (b *Store) unpark(r *request) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if left := slices.DeleteFunc(b.parked[r.journal], func(o *request) bool { return o == r }); len(left) > 0 {
		b.parked[r.journal] = left
	} else {
		delete(b.parked, r.journal)
	}
}

// write is the one goroutine that writes. It takes the request that comes, with
// whatever else is there already, never waiting for more, and commits them
// together: one flush of the disk. Nobody is answered before it.
func (b *Store) write(t *txn) {
	defer func() {
		if t != nil {
			b.closeErr = t.close()
		}
		b.closeErr = errors.Join(b.closeErr, b.closeReaders(readConns))
		b.release()
		close(b.stopped)
	}()
	var swept time.Time
	whole := false // whether the readers must be opened again with the writer
	open := func() (err error) {
		if whole {
			t, err = b.reopen(t)
			return err
		}
		if t != nil {
			_ = t.close()
		}
		t, err = b.openWriter()
		return err
	}
	batch := make([]*request, 0, maxBatch)
	for {
		select {
		case <-b.quit:
			return
		case r := <-b.work:
			batch = append(batch[:0], r)
		}
	fill:
		for len(batch) < maxBatch {
			select {
			case r := <-b.work:
				batch = append(batch, r)
			default:
				break fill
			}
		}
		if t == nil { // the last commit failed, and so did opening the file again
			if err := open(); err != nil {
				for _, r := range begun(batch) {
					b.answer(r, err)
				}
				continue
			}
		}
		if cause, answer := b.runBatch(t, batch, &swept); cause != nil {
			touched := t.touched
			// A full disk undid the batch: nothing is left to recover, and the
			// readers stay, as they may find no room to be opened again.
			whole = !full(cause)
			_ = open() // a failure is told to the next caller
			answer()
			b.wake(touched) // an entry whose commit is unknown may be there
			if b.onCommit != nil {
				b.onCommit()
			}
		}
	}
}

// full is whether err is SQLite finding no room on the disk. The change is then
// undone for certain, at the commit too: its last record was not written.
func full(err error) bool {
	var e *sqlite.Error
	return errors.As(err, &e) && e.Code()&0xff == sqlite3.SQLITE_FULL
}

// runBatch runs a batch in one transaction. When it fails, with cause, the file
// must be opened again, and only then answer called, which tells the batch: a
// caller whose change is unknown reads at once to find out.
func (b *Store) runBatch(t *txn, batch []*request, swept *time.Time) (cause error, answer func()) {
	t.touched = map[broker.Key]bool{}
	var ran []*request
	var answers []error
	rev := t.rev
	var before, after int64 // rows changed on this connection since it was opened
	// fail tells every request of the batch the same thing.
	fail := func(cause, told error, rest []*request) (error, func()) {
		return cause, func() {
			for _, r := range append(ran, rest...) {
				b.answer(r, told)
			}
		}
	}
	if _, err := t.exec("BEGIN IMMEDIATE"); err != nil {
		return fail(err, asBroker(err), begun(batch))
	}
	if _, err := t.one("SELECT total_changes()", nil, &before); err != nil {
		return fail(err, asBroker(err), begun(batch))
	}
	if now := time.Now(); now.Sub(*swept) >= sweepEvery || now.Before(*swept) {
		if err := t.sweep(now.UnixMilli()); err != nil {
			_, _ = t.exec("ROLLBACK")
			return fail(err, asBroker(err), begun(batch))
		}
		*swept = now
	}
	// one runs r under a savepoint, so that its failure undoes it alone. broken
	// is SQLite's failure or the disk's, which may have undone the whole.
	one := func(r *request, waited bool) (nothing bool, broken error) {
		if _, err := t.exec("SAVEPOINT request"); err != nil {
			return false, err
		}
		t.now = time.Now().UnixMilli()
		given := t.rev
		nothing, err := r.run(t, waited)
		if err == nil && t.rev > maxCounter { // the file would not open again
			err = &broker.Error{Kind: broker.ErrFailed, Text: "broker: the project has counted all the changes it can"}
		}
		if err != nil {
			var own *broker.Error
			var conflict *broker.Conflict
			if !errors.As(err, &own) && !errors.As(err, &conflict) {
				return false, err
			}
			if _, err := t.exec("ROLLBACK TO request"); err != nil {
				return false, err
			}
			t.rev = given // kept, they could pass maxCounter
		}
		if _, err := t.exec("RELEASE request"); err != nil {
			return false, err
		}
		if err != nil || !nothing || r.journal == "" {
			ran, answers = append(ran, r), append(answers, err)
			return false, nil
		}
		return true, nil
	}
	broke := func(err error, rest []*request) (error, func()) {
		_, _ = t.exec("ROLLBACK") // SQLite may have done it already
		return fail(err, asBroker(err), rest)
	}
	for i, r := range batch {
		if !r.begin() {
			continue
		}
		nothing, err := one(r, false)
		if err != nil {
			return broke(err, begun(batch[i:]))
		}
		if nothing {
			b.park(r, false)
		}
	}
	// Who waits on a journal that has just grown is served in this transaction:
	// the entry and its pending mark reach the disk in one flush.
	for k := range t.touched {
		b.mu.Lock()
		waiting := slices.Clone(b.parked[k])
		b.mu.Unlock()
		for _, r := range waiting {
			if !r.begin() {
				continue
			}
			nothing, err := one(r, true)
			if err != nil {
				return broke(err, []*request{r})
			}
			if nothing {
				b.park(r, true)
			}
		}
	}
	if t.rev != rev {
		if _, err := t.exec("UPDATE meta SET value=? WHERE name='rev'", t.rev); err != nil {
			return broke(err, nil)
		}
	}
	if _, err := t.one("SELECT total_changes()", nil, &after); err != nil {
		return broke(err, nil)
	}
	if err := b.commit(t.conn); err != nil {
		_, _ = t.exec("ROLLBACK")
		if full(err) {
			return fail(err, asBroker(err), nil)
		}
		return fail(err, &broker.Error{Kind: broker.ErrUnknown, Text: broker.ErrUnknown.Error() + ": " + err.Error()}, nil)
	}
	for i, r := range ran {
		b.answer(r, answers[i])
	}
	b.wake(t.touched)
	if after != before && b.onCommit != nil {
		b.onCommit()
	}
	return nil, nil
}

// begun are those of rs whose caller is still there.
func begun(rs []*request) []*request {
	return slices.DeleteFunc(slices.Clone(rs), func(r *request) bool { return !r.begin() })
}

// wake tells the reads that wait on these journals to look again.
func (b *Store) wake(journals map[broker.Key]bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for k := range journals {
		for _, w := range b.watches[k] {
			select {
			case w <- struct{}{}:
			default:
			}
		}
	}
}
