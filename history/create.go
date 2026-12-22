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

	"github.com/netbja/agent-bus-monitor/health"
)

// Live is what the broker holds of one archived stream: its live ids, oldest
// first, how many entries it removed since the stream was made, and the last
// id it gave ("" for a stream that does not exist).
type Live struct {
	IDs     []string
	Removed int64
	Last    string
}

// Broker is what Create asks of the project's broker.
type Broker interface {
	// After is Source's: a page of one stream, for the caller's lease and the
	// project's id.
	After(ctx context.Context, stream, after string, count int64) ([]Entry, error)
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
	dir, has, err := dirOf(root, id)
	if err != nil || has {
		return dir, false, err
	}
	if made, _, err = build(ctx, root, root, dir, id, b, false); !made {
		return "", false, err
	}
	return dir, true, err
}

// Imported is what Import made of a backup's archive, in entries.
type Imported struct {
	Copied int
	Left   int // not proved to be the project's: they stay in the backup
}

// Import gives project id, just restored on its broker, its archive under
// root from the one a backup of before project ids holds, unpacked in from:
// what those streams prove, by Create's checks (project-lifecycle §2.5). The
// backup read the broker first, so its archive can hold entries added since:
// they are left out. An error, one when the project has an archive already,
// leaves nothing of it.
func Import(ctx context.Context, root, from, id string, b Broker) (Imported, error) {
	dir, has, err := dirOf(root, id)
	if err != nil {
		return Imported{}, err
	}
	if has {
		return Imported{}, errors.New("the project has an archive already")
	}
	made, got, err := build(ctx, root, from, dir, id, b, true)
	if !made {
		return Imported{}, err
	}
	return got, err
}

// dirOf is where id's archive is under root, and whether it is there.
func dirOf(root, id string) (dir string, has bool, err error) {
	if !projectIDForm.MatchString(id) {
		return "", false, errors.New("history: malformed project id")
	}
	dir = filepath.Join(root, id)
	if _, err := os.Stat(dir); err == nil {
		return dir, true, nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", false, err
	}
	return dir, false, nil
}

// build makes dir under root from what of from the broker proves is the
// project's; made says that it is there.
func build(ctx context.Context, root, from, dir, id string, b Broker, imported bool) (made bool, got Imported, err error) {
	if err := os.MkdirAll(root, 0o700); err != nil {
		return false, got, err
	}
	// The older builds' writer locks root: nothing is appended there between
	// the broker's answer and the copy.
	unlock, err := lockDir(root)
	if err != nil {
		return false, got, err
	}
	defer unlock()
	tmp := filepath.Join(root, "."+id+".tmp")
	if err := remakeDir(tmp); err != nil { // one a crash left
		return false, got, err
	}
	defer func() {
		if !made {
			os.RemoveAll(tmp)
		}
	}()
	// The entries before the ids: one added between the two is in no older
	// archive, so every live entry a line can be of has been read. Entries do
	// not change: one trimmed between still judges its line.
	held, err := heldEntries(ctx, b)
	if err != nil {
		return false, got, err
	}
	live, err := b.Live(ctx)
	if err != nil {
		return false, got, err
	}
	c := newCopier(live, held)
	if imported {
		c.endsAt(live)
	}
	if err := c.copy(ctx, from, tmp); err != nil {
		return false, got, err
	}
	got = Imported{Copied: c.copied, Left: c.left}
	if c.refused {
		got = Imported{Left: len(c.seen)}
		if err := remakeDir(tmp); err != nil {
			return false, got, err
		}
	}
	apart := got.Left
	if imported {
		apart = 0 // the cursor counts what is set apart in root (Note)
	}
	if err := writeCursor(tmp, map[string]string{projectIDField: id, boundField: c.bound, leftField: strconv.Itoa(apart)}); err != nil {
		return false, got, err
	}
	if err := syncDir(tmp); err != nil {
		return false, got, err
	}
	if err := b.Still(ctx); err != nil {
		return false, got, err
	}
	if err := os.Rename(tmp, dir); err != nil {
		return false, got, err
	}
	return true, got, syncDir(root)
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

// heldEntries is what every archived stream says, by stream and id, read a page
// at a time: a stream's bodies are megabytes.
func heldEntries(ctx context.Context, b Broker) (map[string]map[string]map[string]string, error) {
	const page = 500
	out := map[string]map[string]map[string]string{}
	for _, s := range Streams {
		out[s] = map[string]map[string]string{}
		for after := ""; ; {
			es, err := b.After(ctx, s, after, page)
			if err != nil {
				return nil, err
			}
			for _, e := range es {
				out[s][e.ID], after = e.F, e.ID
			}
			if len(es) < page {
				break
			}
		}
	}
	return out, nil
}

// says reports that an archived line's fields are those of the entry held:
// each as it is, or redacted whole, by today's rules or an older build's. JSON
// holds no invalid UTF-8: the writer made each such byte U+FFFD.
func says(line, held map[string]string) bool {
	if len(line) != len(held) {
		return false
	}
	for k, v := range held {
		got, ok := line[k]
		if !ok || got != health.Redacted && got != string([]rune(v)) {
			return false
		}
	}
	return true
}

// copier judges the older archive's lines against what the broker holds.
//
// Two lives of one name on a broker never overlap: a delete removes every
// stream, and an entry's id is the broker's clock. So an archived entry not
// older than the oldest live entry of any stream, the bound, is this life's;
// an older one is not proved to be. The name proves nothing. Two brokers'
// clocks do overlap, and can give one id to two entries.
type copier struct {
	bound   string // "" when no stream holds an entry: nothing is copied
	live    map[string]map[string]bool
	held    map[string]map[string]map[string]string // by stream and id, what the entries say
	oldest  map[string]string
	removed map[string]int64

	// Import's alone: by stream, the last id given, and the newest of them.
	last   map[string]string
	newest string

	seen    map[string]bool  // the archived entries, each once whatever its lines
	gone    map[string]int64 // by stream, those between the bound and its oldest live entry
	copied  int
	left    int  // entries older than the bound, of no archived stream, or added after the streams ended
	refused bool // the archive is not one broker's: none of it is copied
}

func newCopier(live map[string]Live, held map[string]map[string]map[string]string) *copier {
	c := &copier{held: held, live: map[string]map[string]bool{}, oldest: map[string]string{}, removed: map[string]int64{},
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

// endsAt says that the streams stop at one moment, and the archive may not: a
// backup's keys, read before its files. An entry added since has an id of
// that moment or later, whatever its stream.
func (c *copier) endsAt(live map[string]Live) {
	c.last = map[string]string{}
	for s, l := range live {
		c.last[s] = l.Last
		if l.Last != "" && (c.newest == "" || idLess(c.newest, l.Last)) {
			c.newest = l.Last
		}
	}
}

// since reports an entry added after the streams ended. One of the same
// millisecond may be: two streams number it apart.
func (c *copier) since(id string) bool {
	at, _, _ := parseID(id)
	end, _, ok := parseID(c.newest)
	return ok && at >= end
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
	live := c.live[e.Stream][e.ID]
	// Judged by what was read of its id, even when a trim took it since, or
	// moved the bound past it; a live id with nothing read was added since, and
	// no older archive has it.
	if held, ok := c.held[e.Stream][e.ID]; ok && !says(e.F, held) || !ok && live {
		c.refused = true // another broker's entry of the same id
	}
	if c.bound == "" || idLess(e.ID, c.bound) || !slices.Contains(Streams, e.Stream) {
		if first {
			c.left++
		}
		return nil
	}
	if live {
		if first {
			c.copied++
		}
		return raw
	}
	if c.last != nil && idLess(c.last[e.Stream], e.ID) {
		if !c.since(e.ID) {
			c.refused = true // the stream had not given it, and later ids were given
		} else if first {
			c.left++
		}
		return nil
	}
	if first {
		c.copied++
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
	if c.last != nil && idLess(c.newest, to) {
		return nil // it ends after the streams do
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
