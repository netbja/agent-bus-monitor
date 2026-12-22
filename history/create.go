package history

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
)

// Live is what the broker holds of one archived stream: its live ids, oldest
// first, and how many entries it removed since the stream was made.
type Live struct {
	IDs     []string
	Removed int64
}

// Broker is what Create asks of the project's broker.
type Broker interface {
	// Live is every archived stream (Streams), read at one instant with the
	// caller's lease and the project's id.
	Live(ctx context.Context) (map[string]Live, error)
	// Still is nil while the caller holds the lease of that same project.
	Still(ctx context.Context) error
}

// Create gives project id its archive under root, <root>/<id>/, unless it
// has one: its directory, and whether this call made it. What the builds
// before archived under the project's name, <root>/*.jsonl, is copied into
// it when the broker proves it is this project's (project-lifecycle §2.3),
// and is never changed. The directory appears by one rename, complete: an
// error leaves nothing behind, and the next call starts again.
func Create(ctx context.Context, root, id string, b Broker) (dir string, made bool, err error) {
	if !projectIDForm.MatchString(id) {
		return "", false, errors.New("history: malformed project id")
	}
	dir = filepath.Join(root, id)
	if _, err := os.Stat(dir); err == nil {
		return dir, false, nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", false, err
	}
	if err := os.MkdirAll(root, 0o700); err != nil {
		return "", false, err
	}
	// The older builds' writer locks root: nothing is appended there between
	// the broker's answer and the copy.
	unlock, err := lockDir(root)
	if err != nil {
		return "", false, err
	}
	defer unlock()
	tmp := filepath.Join(root, "."+id+".tmp")
	if err := remakeDir(tmp); err != nil { // one a crash left
		return "", false, err
	}
	defer func() {
		if !made {
			os.RemoveAll(tmp)
		}
	}()
	live, err := b.Live(ctx)
	if err != nil {
		return "", false, err
	}
	c := newCopier(live)
	if err := c.copy(ctx, root, tmp); err != nil {
		return "", false, err
	}
	left := c.left
	if c.refused {
		left = len(c.seen)
		if err := remakeDir(tmp); err != nil {
			return "", false, err
		}
	}
	if err := writeCursor(tmp, map[string]string{projectIDField: id, boundField: c.bound, leftField: strconv.Itoa(left)}); err != nil {
		return "", false, err
	}
	if err := syncDir(tmp); err != nil {
		return "", false, err
	}
	if err := b.Still(ctx); err != nil {
		return "", false, err
	}
	if err := os.Rename(tmp, dir); err != nil {
		return "", false, err
	}
	made = true
	return dir, true, syncDir(root)
}

func remakeDir(dir string) error {
	if err := os.RemoveAll(dir); err != nil {
		return err
	}
	return os.Mkdir(dir, 0o700)
}

func syncDir(dir string) error {
	f, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer f.Close()
	return f.Sync()
}

// copier judges the older archive's lines against what the broker holds.
//
// Two lives of one name on a broker never overlap: a delete removes every
// stream, and an entry's id is the broker's clock. So an archived entry not
// older than the oldest live entry of any stream, the bound, is this life's;
// an older one is not proved to be. The name proves nothing.
type copier struct {
	bound   string // "" when no stream holds an entry: nothing is copied
	live    map[string]map[string]bool
	oldest  map[string]string
	removed map[string]int64

	seen    map[string]bool  // the archived entries, each once whatever its lines
	gone    map[string]int64 // by stream, those between the bound and its oldest live entry
	left    int              // entries older than the bound, or of no archived stream
	refused bool             // the archive is not one broker's: none of it is copied
}

func newCopier(live map[string]Live) *copier {
	c := &copier{live: map[string]map[string]bool{}, oldest: map[string]string{}, removed: map[string]int64{},
		seen: map[string]bool{}, gone: map[string]int64{}}
	for s, l := range live {
		c.live[s], c.removed[s] = map[string]bool{}, l.Removed
		for _, id := range l.IDs {
			c.live[s][id] = true
			if o := c.oldest[s]; o == "" || idLess(id, o) {
				c.oldest[s] = id
			}
		}
		if o := c.oldest[s]; o != "" && (c.bound == "" || idLess(o, c.bound)) {
			c.bound = o
		}
	}
	return c
}

// copy writes in to what of from is copied, each file under its name.
func (c *copier) copy(ctx context.Context, from, to string) error {
	days, err := dayFiles(from)
	if err != nil {
		return err
	}
	names := []string{gapsFile}
	for _, d := range days {
		names = append(names, d.name)
	}
	for _, n := range names {
		if err := c.file(ctx, filepath.Join(from, n), filepath.Join(to, n)); err != nil && !(n == gapsFile && errors.Is(err, os.ErrNotExist)) {
			return err
		}
	}
	return nil
}

// file copies the lines kept of from; to is not made when none is.
func (c *copier) file(ctx context.Context, from, to string) (err error) {
	in, err := os.Open(from)
	if err != nil {
		return err
	}
	defer in.Close()
	var out *os.File
	var w *bufio.Writer
	defer func() {
		if out == nil {
			return
		}
		err = errors.Join(err, w.Flush(), out.Sync(), out.Close())
	}()
	sc := bufio.NewScanner(in)
	sc.Buffer(make([]byte, 64*1024), maxLine)
	sc.Split(wholeLines)
	for n := 0; sc.Scan(); n++ {
		if n%1000 == 0 && ctx.Err() != nil {
			return fmt.Errorf("copying %s: %w", from, ctx.Err())
		}
		line := c.line(sc.Bytes())
		if line == nil {
			continue
		}
		if out == nil {
			if out, err = os.OpenFile(to, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600); err != nil {
				return err
			}
			w = bufio.NewWriter(out)
		}
		if _, err := w.Write(line); err != nil {
			return err
		}
	}
	if err := sc.Err(); err != nil {
		return fmt.Errorf("reading %s: %w", from, err)
	}
	return nil
}

// wholeLines gives each line with its newline; a last line without one was
// torn by a crash and is skipped.
func wholeLines(data []byte, atEOF bool) (int, []byte, error) {
	if i := bytes.IndexByte(data, '\n'); i >= 0 {
		return i + 1, data[:i+1], nil
	}
	if atEOF {
		return len(data), nil, nil
	}
	return 0, nil, nil
}

// line is what of raw is copied, nil for nothing. A line no reader shows is
// not copied.
func (c *copier) line(raw []byte) []byte {
	var e Entry
	if json.Unmarshal(raw, &e) != nil || !validID(e.ID) {
		return nil
	}
	if e.Stream == GapStream {
		return c.gap(raw, e)
	}
	first := !c.seen[key(e)]
	c.seen[key(e)] = true
	if c.bound == "" || idLess(e.ID, c.bound) || !slices.Contains(Streams, e.Stream) {
		if first {
			c.left++
		}
		return nil
	}
	if c.live[e.Stream][e.ID] {
		return raw
	}
	if o := c.oldest[e.Stream]; o != "" && !idLess(e.ID, o) {
		c.refused = true // among the live entries, and not one of them
	} else if first {
		c.gone[e.Stream]++
		if c.gone[e.Stream] > c.removed[e.Stream] {
			c.refused = true // more than this broker ever removed
		}
	}
	return raw
}

// gap is a gap line as copied: one that ends before the bound is not, and
// one that starts before it starts at the bound, since at the join of two
// lives its start is the first life's last entry, which the pages show as a
// date. An unknown start shows none.
func (c *copier) gap(raw []byte, e Entry) []byte {
	from, to := e.F["from"], e.F["to"]
	if c.bound == "" || idLess(e.ID, c.bound) || !validID(to) || idLess(to, c.bound) {
		return nil
	}
	if from == "unknown" || validID(from) && !idLess(from, c.bound) {
		return raw
	}
	if to == c.bound {
		return nil // nothing is left of its stretch
	}
	e.F["from"] = c.bound
	b, err := json.Marshal(e)
	if err != nil {
		return nil
	}
	return append(b, '\n')
}
