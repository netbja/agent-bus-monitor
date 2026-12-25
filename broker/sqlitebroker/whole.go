package sqlitebroker

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"time"

	"golang.org/x/sys/unix"

	"github.com/netbja/agent-bus-monitor/broker"
	"github.com/netbja/agent-bus-monitor/broker/wire"
)

// What is done with a project's file as a whole (spec §5.6, §7).

const (
	compactPast  = 16 << 20            // bytes free in a file, below which it is left as it is
	replacedKept = 14 * 24 * time.Hour // for the file a restore replaced
	largestShown = 5
)

// ReplacedPath is where the file at path goes when a restore takes its place.
func ReplacedPath(path string) string { return path + ".replaced" }

// SaveTo writes a copy of the whole file, as it is at one instant, on w. The
// writer goes on meanwhile.
func (b *Store) SaveTo(ctx context.Context, w io.Writer) error {
	tmp, err := temporary(b.path)
	if err != nil {
		return asBroker(err)
	}
	defer remove(tmp)
	if err := b.borrow(ctx, func(c *conn) error { return c.copyTo(ctx, tmp) }); err != nil {
		return err
	}
	f, err := os.Open(tmp)
	if err != nil {
		return asBroker(err)
	}
	defer f.Close()
	_, err = io.Copy(w, f)
	return asBroker(err)
}

// copyTo writes the file's records, without its free pages, in the empty file at
// path. c may be a reading connection: VACUUM INTO writes nothing in its own file,
// but query_only refuses it.
func (c *conn) copyTo(ctx context.Context, path string) error {
	var readOnly int
	if _, err := c.one("PRAGMA query_only", nil, &readOnly); err != nil {
		return err
	}
	if _, err := c.c.ExecContext(bg, "PRAGMA query_only=0"); err != nil {
		return err
	}
	_, err := c.c.ExecContext(ctx, "VACUUM INTO ?", path)
	if err != nil && ctx.Err() != nil {
		err = ctx.Err()
	}
	_, back := c.c.ExecContext(bg, fmt.Sprintf("PRAGMA query_only=%d", readOnly))
	return errors.Join(err, back)
}

// compact gives back the space of a file more than half of which is free. One
// that cannot be, for want of room, is left as it is. Nobody has it open.
func compact(path, project string) error {
	release, err := claim(path)
	if err != nil {
		return err
	}
	defer release()
	if err := ours(path); err != nil {
		return err
	}
	c, err := dial(path, false)
	if err != nil {
		return err
	}
	tmp := ""
	err = func() error {
		if err := c.check(project); err != nil {
			return err
		}
		var pages, free, size int64
		for q, v := range map[string]*int64{"PRAGMA page_count": &pages, "PRAGMA freelist_count": &free, "PRAGMA page_size": &size} {
			if _, err := c.one(q, nil, v); err != nil {
				return err
			}
		}
		if free*2 <= pages || free*size <= compactPast || room(filepath.Dir(path)) < 2*(pages-free)*size {
			return nil
		}
		if tmp, err = temporary(path); err == nil {
			err = c.copyTo(bg, tmp)
		}
		if err != nil { // it is no reason not to serve the project
			_ = remove(tmp)
			tmp = ""
		}
		return nil
	}()
	if err := errors.Join(err, c.close()); err != nil || tmp == "" {
		return err
	}
	defer remove(tmp)
	if settled(path) != nil || syncFile(tmp) != nil { // the next opening will try
		return nil
	}
	if err := os.Rename(tmp, path); err != nil {
		return err
	}
	return syncDir(filepath.Dir(path))
}

// room is the space left for this account on dir's disk.
func room(dir string) int64 {
	var s unix.Statfs_t
	if unix.Statfs(dir, &s) != nil {
		return 0
	}
	return int64(s.Bavail) * int64(s.Bsize)
}

// settled is nil when all of a closed file is in the file itself. A log beside
// it would be read into whatever takes its name.
func settled(path string) error {
	for _, suffix := range beside[1:] {
		if _, err := os.Lstat(path + suffix); !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("%s is still there", filepath.Base(path+suffix))
		}
	}
	return nil
}

func syncFile(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	return errors.Join(f.Sync(), f.Close())
}

// Verify reads the whole file at path, which nobody has open, and says why it
// cannot be project's.
func Verify(path, project string) error {
	if err := ours(path); err != nil {
		return err
	}
	c, err := dial(path, false)
	if err != nil {
		return err
	}
	err = c.check(project)
	if err == nil {
		var damage string
		if damage, err = c.damage(bg); err == nil && damage != "" {
			err = errors.New("it is damaged: " + damage)
		}
	}
	return errors.Join(err, c.close())
}

// damage is the first thing SQLite finds wrong in the file, "" for nothing.
func (c *conn) damage(ctx context.Context) (string, error) {
	var says string
	if err := c.c.QueryRowContext(ctx, "PRAGMA quick_check(1)").Scan(&says); err != nil || says == "ok" {
		return "", err
	}
	return says, nil
}

// Replace puts the file at with, which Verify accepted, in the place of
// project's at path, which nobody has open and may be missing. The one that was
// there is kept at ReplacedPath, over an older one, and comes back if the new one
// does not open there.
func Replace(path, with, project string) error {
	if err := syncFile(with); err != nil {
		return err
	}
	if err := settled(with); err != nil {
		return err
	}
	kept := ReplacedPath(path)
	if _, err := os.Lstat(path); err == nil {
		if err := remove(kept); err != nil {
			return err
		}
		if err := move(path, kept); err != nil {
			return errors.Join(err, PutBack(path))
		}
		now := time.Now() // since when it is kept
		if err := os.Chtimes(kept, now, now); err != nil {
			return errors.Join(err, PutBack(path))
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	err := settled(path)
	if err == nil {
		err = os.Rename(with, path)
	}
	if err != nil {
		return errors.Join(err, PutBack(path))
	}
	if err := syncDir(filepath.Dir(path)); err != nil {
		return err
	}
	b, err := Open(path, project)
	if err != nil {
		return errors.Join(err, remove(path), PutBack(path))
	}
	return b.Close()
}

// PutBack is the end of a Replace that was cut short: with no file at path, the
// one kept takes its name again.
func PutBack(path string) error {
	if _, err := os.Lstat(path); !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if _, err := os.Lstat(ReplacedPath(path)); errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	// The log first: with its file at path already, a cut here would lose it.
	for _, suffix := range []string{"-wal", "-journal", "-shm", ""} {
		if err := rename(ReplacedPath(path)+suffix, path+suffix); err != nil {
			return err
		}
	}
	return syncDir(filepath.Dir(path))
}

// move renames the file at from and what is beside it: a file that does not open
// is kept with its log.
func move(from, to string) error {
	for _, suffix := range beside {
		if err := rename(from+suffix, to+suffix); err != nil {
			return err
		}
	}
	return syncDir(filepath.Dir(to))
}

// rename is os.Rename, a missing file being none to rename.
func rename(from, to string) error {
	if err := os.Rename(from, to); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// Discard deletes the project's file at path, which nobody has open, and the
// one a restore replaced.
func Discard(path string) error {
	// The copy first: with it alone, PutBack would bring the project back.
	if err := errors.Join(remove(ReplacedPath(path)), remove(path)); err != nil {
		return err
	}
	return syncDir(filepath.Dir(path))
}

// Forget deletes the file a restore replaced, once it was kept long enough.
func Forget(path string) error {
	f, err := os.Lstat(ReplacedPath(path))
	if err != nil || time.Since(f.ModTime()) < replacedKept {
		if errors.Is(err, fs.ErrNotExist) {
			err = nil
		}
		return err
	}
	return remove(ReplacedPath(path))
}

// Size is what the file at path takes on the disk with its log, and what the one
// a restore replaced does.
func Size(path string) (bytes, kept int64) {
	of := func(path string) (n int64) {
		for _, suffix := range beside {
			if f, err := os.Lstat(path + suffix); err == nil {
				n += f.Size()
			}
		}
		return n
	}
	return of(path), of(ReplacedPath(path))
}

// Inspect reads the whole file: what is wrong in it, and its largest records.
func (b *Store) Inspect(ctx context.Context) (out wire.Inspected, err error) {
	out.Bytes, out.Kept = Size(b.path)
	err = b.view(ctx, func(c *conn, _ time.Time) (err error) {
		if out.Damage, err = c.damage(ctx); err != nil {
			return err
		}
		sizes := map[int64]int64{}
		for _, q := range []string{
			"SELECT id, length(CAST(value AS BLOB)) FROM record WHERE value IS NOT NULL",
			"SELECT record, sum(length(CAST(name AS BLOB))+length(CAST(value AS BLOB))) FROM field GROUP BY record",
			"SELECT record, sum(length(CAST(fields AS BLOB))) FROM entry GROUP BY record",
		} {
			if err := c.each(q, nil, func(scan func(...any) error) error {
				var id, n int64
				err := scan(&id, &n)
				sizes[id] += n
				return err
			}); err != nil {
				return err
			}
		}
		return c.each("SELECT id, key FROM record", nil, func(scan func(...any) error) error {
			var id int64
			var key broker.Key
			err := scan(&id, &key)
			out.Largest = append(out.Largest, wire.Sized{Key: key, Bytes: sizes[id]})
			return err
		})
	})
	slices.SortFunc(out.Largest, func(a, b wire.Sized) int { return cmp.Or(cmp.Compare(b.Bytes, a.Bytes), cmp.Compare(a.Key, b.Key)) })
	out.Largest = out.Largest[:min(len(out.Largest), largestShown)]
	return out, err
}
