package history

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

// Every project's archive is <root>/<project id>/ (project-lifecycle §2.1):
// the broker names the project, and an archive is reached through that name
// alone. Everything else under the root is set apart: what the builds before
// kept there by the project's name, or another project's archive.

// projectIDForm is a project's id, checked before it is a path.
var projectIDForm = regexp.MustCompile(`^[0-9a-f]{32}$`)

// ErrNotReady: the project has no id yet, or this host no archive under it:
// its dispatcher makes both at its first pass.
var ErrNotReady = errors.New("this project's archive is not ready yet: agentbus health history says why")

// Archive is one project's archive, opened through its id (Open). The zero
// value reads nothing, with no error.
type Archive struct{ root, dir string }

// Open is the archive under root of the project projectID names on its
// broker (bus.Bus.ProjectID), asked at each call: a project deleted and made
// again under its name is another one. No root on this host is the zero
// Archive. Any other failure to name it is an error, with the zero Archive.
func Open(ctx context.Context, root string, projectID func(context.Context) (string, error)) (Archive, error) {
	if root == "" {
		return Archive{}, nil
	}
	switch st, err := os.Stat(root); {
	case errors.Is(err, os.ErrNotExist):
		return Archive{}, nil
	case err != nil:
		return Archive{}, err
	case !st.IsDir():
		return Archive{}, fmt.Errorf("%s is not a directory", root)
	}
	if projectID == nil {
		return Archive{}, errors.New("no broker says which archive is this project's")
	}
	id, err := projectID(ctx)
	switch {
	case err != nil:
		return Archive{}, fmt.Errorf("the broker cannot say which archive is this project's: %w", err)
	case id == "":
		return Archive{}, ErrNotReady
	case !projectIDForm.MatchString(id):
		return Archive{}, errors.New("the project's id is malformed")
	}
	dir := filepath.Join(root, id)
	if _, err := os.Stat(dir); errors.Is(err, os.ErrNotExist) {
		return Archive{}, ErrNotReady
	} else if err != nil {
		return Archive{}, err
	}
	return Archive{root: root, dir: dir}, nil
}

// None says there is no archive to read.
func (a Archive) None() bool { return a.dir == "" }

// ID is the project's id, "" with no archive.
func (a Archive) ID() string {
	if a.dir == "" {
		return ""
	}
	return filepath.Base(a.dir)
}

// File is one file of an archive: its path in it, with slashes, and on disk.
type File struct{ Name, Path string }

// Files are the archive's regular files (day files, gaps.jsonl, cursor.json),
// its lock and other dot files left out. A folder of it that cannot be read is
// an error: a backup never silently lacks part of a history.
func (a Archive) Files() ([]File, error) {
	if a.dir == "" {
		return nil, nil
	}
	var out []File
	err := filepath.WalkDir(a.dir, func(path string, d fs.DirEntry, err error) error {
		switch {
		case err != nil || path == a.dir:
			return err
		case strings.HasPrefix(d.Name(), "."):
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		case !d.Type().IsRegular():
			return nil
		}
		rel, err := filepath.Rel(a.dir, path)
		out = append(out, File{Name: filepath.ToSlash(rel), Path: path})
		return err
	})
	return out, err
}

// Note says how many entries of the older archive kept under this name were
// left behind, "" when none was: never a text, an id or a date of theirs.
func (a Archive) Note() string {
	if a.dir == "" {
		return ""
	}
	c, err := readCursor(a.dir)
	if err != nil {
		return ""
	}
	n, err := strconv.Atoi(c[leftField])
	if err != nil || n <= 0 {
		return ""
	}
	return fmt.Sprintf("%d older entries kept under this name are not proved to be this project's: set apart in %s", n, a.root)
}

// The fields of cursor.json that are no stream's position.
const (
	projectIDField = "project_id"
	boundField     = "bound"       // Create: the oldest entry it could copy
	leftField      = "left_behind" // Create: how many entries it left
)

// readCursor reads dir's cursor.json.
func readCursor(dir string) (map[string]string, error) {
	b, err := os.ReadFile(filepath.Join(dir, cursorFile))
	if err != nil {
		return nil, err
	}
	c := map[string]string{}
	if err := json.Unmarshal(b, &c); err != nil {
		return nil, fmt.Errorf("%s: %w", cursorFile, err)
	}
	return c, nil
}
