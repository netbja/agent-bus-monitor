package backup

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/netbja/agent-bus-monitor/bus"
)

// named is a project whose part of the restore succeeded, by its id.
type named struct {
	id    string // "" when nothing says it: --files-only, a dry run, no key restored
	has   bool   // the backup's keys restored hold its id
	drawn bool   // the id is new: the backup is from before projects had one
	aside keeper // keeps a file about to be replaced, nil when nothing may need it
}

// histories restores the projects' histories (project-lifecycle §2.5): an
// archive under its project's id goes to history/<id>/, never to history/;
// one of before the ids may be two projects', and what the streams restored
// with it prove is copied.
type histories struct {
	o        RestoreOptions
	loc      Locations
	broker   Broker
	projects map[string]named
	out      io.Writer

	said     map[string]bool
	unpacked map[string]string // by project, the directory its older archive is in
	failed   map[string]error  // by project, why it could not be unpacked
	refused  int
}

// historyMember splits state/<project>/history/<id>/<name>; id is "" for a
// file of history/ itself, the archive of a backup of before the ids.
func historyMember(path string) (project, id, name string, ok bool) {
	parts := strings.SplitN(path, "/", 5)
	if len(parts) < 4 || parts[0] != "state" || !bus.ValidName(parts[1]) || parts[2] != "history" {
		return "", "", "", false
	}
	if len(parts) == 4 {
		return parts[1], "", parts[3], true
	}
	return parts[1], parts[3], parts[4], true
}

// aside is who keeps a file of project that is about to be replaced; one of
// the host's settings may be needed by an earlier copy of any project.
func (h *histories) aside(project string, host bool) []keeper {
	var out []keeper
	for p, n := range h.projects {
		if n.aside != nil && (host || p == project) {
			out = append(out, n.aside)
		}
	}
	return out
}

func (h *histories) dir(project string) string {
	return filepath.Join(h.loc.StateDir(project), "history")
}

// say prints a line about a project's history once, whatever its files.
func (h *histories) say(project, line string) {
	if k := project + line; !h.said[k] {
		h.said[k] = true
		fmt.Fprintf(h.out, "%s: %s\n", project, line)
	}
}

const apartInBackup = "a history set apart in the backup stays there: nothing says it is this project's"

// member restores one file of project's archive id, or keeps it for finish.
func (h *histories) member(project, id, name string, mem Member, body io.Reader) {
	p := h.projects[project]
	if id == "" {
		h.older(project, name, p, mem, body)
		return
	}
	if !bus.ValidProjectID(id) {
		fmt.Fprintf(h.out, "file %s: skip (not a project's archive)\n", mem.Path)
		return
	}
	// With the keys restored the project's id is known; a dry run knows only
	// whether they hold one.
	if !h.o.FilesOnly && (!p.has || p.id != "" && p.id != id) {
		h.say(project, apartInBackup)
		return
	}
	dest := filepath.Join(h.dir(project), id, filepath.FromSlash(name))
	// The archive here goes on after the backup: --force replaces none of it.
	o := h.o
	o.Force = false
	action, err := restoreFile(dest, mem, body, func() error { return Verified(body) }, o, nil)
	if strings.HasPrefix(action, "keep") {
		action = "keep (the archive here goes on after the backup)"
	}
	if err != nil {
		fmt.Fprintf(h.out, "file %s -> %s: refused (%v)\n", mem.Path, dest, err)
		h.refused++
		return
	}
	fmt.Fprintf(h.out, "file %s -> %s: %s\n", mem.Path, dest, action)
}

// older unpacks one file of an archive of before the ids beside the project's.
func (h *histories) older(project, name string, p named, mem Member, body io.Reader) {
	switch {
	case h.o.FilesOnly:
		h.say(project, "its history is left out: the backup is from before projects had an id, and only a restore of the keys and the files together can tell what of it is this project's")
		return
	case p.has:
		h.say(project, apartInBackup)
		return
	case !p.drawn:
		h.say(project, "its history is left out: no key of the project is restored to say what of it is its own")
		return
	case h.o.DryRun:
		h.say(project, "history: what the keys restored prove of it would be copied to "+h.dir(project)+"/<a new id>")
		return
	case h.failed[project] != nil:
		return
	}
	dir := h.unpacked[project]
	if dir == "" {
		dir = filepath.Join(h.dir(project), ".restore")
		if err := os.RemoveAll(dir); err != nil { // one a crash left
			h.failed[project] = err
			return
		}
		h.unpacked[project] = dir
	}
	if _, err := restoreFile(filepath.Join(dir, name), mem, body, func() error { return Verified(body) }, h.o, nil); err != nil {
		h.failed[project] = err
	}
}

// finish copies what each archive unpacked proves to be its project's, until
// ctx is cancelled.
func (h *histories) finish(ctx context.Context, scope []string) {
	for _, project := range scope {
		if ctx.Err() != nil {
			return
		}
		dir, err := h.unpacked[project], h.failed[project]
		if dir == "" && err == nil {
			continue
		}
		id := h.projects[project].id
		if err == nil {
			got, ierr := h.broker.Import(ctx, project, h.dir(project), dir, id)
			if err = ierr; err == nil {
				line := fmt.Sprintf("history: %s copied to %s", entries(got.Copied), filepath.Join(h.dir(project), id))
				if got.Left > 0 {
					line += fmt.Sprintf("; not proved to be this project's, %s stay in the backup alone", entries(got.Left))
				}
				h.say(project, line)
			}
		}
		if err != nil {
			h.say(project, fmt.Sprintf("its history was not restored (%v)", err))
			h.refused++
		}
	}
}

func entries(n int) string {
	if n == 1 {
		return "1 entry"
	}
	return fmt.Sprintf("%d entries", n)
}

// clean removes what was unpacked, copied or not.
func (h *histories) clean() {
	for project, dir := range h.unpacked {
		if err := os.RemoveAll(dir); err != nil {
			fmt.Fprintf(h.out, "%s: %s holds a copy of its history and could not be removed: %v\n", project, dir, err)
		}
	}
}
