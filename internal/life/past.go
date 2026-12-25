package life

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/service"
)

// waiting names, for `past close`, a mark that has neither an id nor a copy.
const waiting = "waiting"

// Past is one line of `agentbus past`.
type Past struct {
	ID     string // or the folder's name, for files of no known life
	Kind   string // past, unknown or legacy
	Closed time.Time
	Size   int64
	Dir    string
	Note   string
}

// Name is what `past close` calls it, or the whole name of its folder.
func (p Past) Name() string {
	if bus.ValidProjectID(p.ID) {
		return short(p.ID)
	}
	return p.ID
}

// Names are the names with files here, in any state.
func Names(getenv func(string) string) ([]string, error) {
	paths, err := service.PathsFrom(getenv)
	if err != nil {
		return nil, err
	}
	es, err := os.ReadDir(filepath.Join(paths.StateHome, "agentbus"))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []string
	for _, e := range es {
		if e.IsDir() && bus.ValidName(e.Name()) && !slices.Contains(KeptNames, e.Name()) {
			out = append(out, e.Name())
		}
	}
	return out, nil
}

// NewerThanLife: a run file or a mission's folder here was written after the
// last entry archived of life id. Without an archive nothing can be compared,
// and it is said.
func (h Here) NewerThanLife(id string) (bool, error) {
	var last time.Time
	if id != "" {
		es, err := os.ReadDir(h.dir("history", id))
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return false, err
		}
		for _, e := range es {
			if fi, err := e.Info(); err == nil && fi.ModTime().After(last) {
				last = fi.ModTime()
			}
		}
	}
	from, err := h.byName()
	if err != nil {
		return false, err
	}
	for f := range from {
		if strings.HasPrefix(f, h.dir()+string(filepath.Separator)) && !strings.HasPrefix(filepath.Base(f), "marks-") {
			if fi, err := os.Lstat(f); err == nil && fi.ModTime().After(last) {
				return true, nil
			}
		}
	}
	return false, nil
}

// Pasts are the lives of the name that have files here, but for now, the one
// that the broker names.
func (h Here) Pasts(now bus.Life) ([]Past, error) {
	var out []Past
	ds, err := h.pasts()
	if err != nil {
		return nil, err
	}
	for _, d := range ds {
		p := Past{ID: filepath.Base(d), Kind: "past", Dir: d}
		c, err := h.readClose(d)
		switch {
		case err != nil:
			p.Note = "life.json cannot be read"
		case c != nil && c.Ended == nil:
			p.Note = "delete not finished"
		case c != nil:
			p.Closed = *c.Ended
		}
		for _, k := range []string{Unknown, "legacy"} {
			if strings.HasPrefix(p.ID, k+"-") {
				p.Kind = k
			}
		}
		if p.Size, err = size(d); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	ids, err := h.lives()
	if err != nil {
		return nil, err
	}
	m, err := h.Mark()
	if err != nil {
		return nil, err
	}
	if m != nil && !m.Pending && !slices.Contains(ids, m.ID) {
		ids = append(ids, m.ID)
	}
	for _, id := range ids {
		if id != "" && id == now.ID || id == "" && now.Copy != "" && m.Copy.Copy == now.Copy {
			continue
		}
		p := Past{ID: id, Kind: Unknown, Dir: h.dir("history", id)}
		if m != nil && !m.Pending && m.ID == id {
			p.Dir, p.Note = h.dir(), "this machine serves it"
			if m.Broker != "" {
				p.Note += " from " + m.Broker
			}
		}
		if id == "" {
			if p.ID = m.Copy.Copy; p.ID == "" {
				p.ID = waiting
			}
		}
		if p.Size, err = size(p.Dir); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, nil
}

// Size is what the project's own folder here holds, its past lives included. Of
// a folder that is every project's (KeptNames), only its archives and past/.
func (h Here) Size() (int64, error) {
	if !h.shared() {
		return size(h.dir())
	}
	archives, err := size(h.dir("history"))
	if err != nil {
		return 0, err
	}
	past, err := size(h.dir("past"))
	return archives + past, err
}

func size(dir string) (n int64, err error) {
	err = filepath.WalkDir(dir, func(_ string, e fs.DirEntry, err error) error {
		if err != nil || !e.Type().IsRegular() {
			return ignoreGone(err)
		}
		fi, err := e.Info()
		if err != nil {
			return ignoreGone(err)
		}
		n += fi.Size()
		return nil
	})
	return n, err
}

func ignoreGone(err error) error {
	if err != nil && errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}

// Found is a life here that the person named.
type Found struct {
	Copy          // its id "" for a mark that waits; its copy and broker when it is the mark's
	Marked bool   // the files bound by the name are its own
	M      *Mark  // this machine's mark, nil for none
	Begun  *Close // a close of it that had begun
}

// Find is the one life here that arg names, by its id, the first eight
// characters of it at least, or what Other calls it.
func (h Here) Find(arg string) (Found, error) {
	none := fmt.Errorf("%q names no life of %s that is here and open: agentbus -p %s past lists them", arg, h.P, h.P)
	m, err := h.Mark()
	if err != nil {
		return Found{}, err
	}
	marked := m != nil && !m.Pending
	if marked && m.waits() {
		if m.bare() && arg == waiting || m.Copy.Copy != "" && len(arg) >= 8 && strings.HasPrefix(m.Copy.Copy, arg) {
			return h.found(Found{Copy: m.Copy, Marked: true, M: m})
		}
	}
	if len(arg) < 8 {
		return Found{}, none
	}
	ids, err := h.lives()
	if err != nil {
		return Found{}, err
	}
	if marked && !m.waits() && !slices.Contains(ids, m.ID) {
		ids = append(ids, m.ID)
	}
	ids = slices.DeleteFunc(ids, func(id string) bool { return !strings.HasPrefix(id, arg) })
	if len(ids) != 1 {
		return Found{}, none
	}
	if marked && m.ID == ids[0] {
		return h.found(Found{Copy: m.Copy, Marked: true, M: m})
	}
	return h.found(Found{Copy: Copy{ID: ids[0]}, M: m})
}

func (h Here) found(f Found) (Found, error) {
	var err error
	f.Begun, err = h.unfinished(f.Copy)
	return f, err
}

// Close closes the life found, once the person said that it is over.
func (h Here) Close(ctx context.Context, f Found) (*Close, error) {
	var earlier []Copy
	if f.Marked {
		earlier = f.M.Earlier
	}
	c, err := h.Begin(ctx, f.Copy, earlier, "")
	if err != nil {
		return nil, err
	}
	return c, c.End(ctx, false)
}
