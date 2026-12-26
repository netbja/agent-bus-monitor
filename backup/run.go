package backup

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
)

// Source is one file a run archives: its member path and where it is read.
// An absent source is left out silently unless Required.
type Source struct {
	Member   string
	Path     string
	Required bool
}

// Plan is everything one run archives (spec "What an archive holds").
type Plan struct {
	Projects     []string // the run's scope, each covered even with nothing to save
	Host         string
	Now          time.Time
	Version      string // agentbus's
	RedisVersion string
	Server       string // the broker's product (redis, valkey): the manifest's server
	// Dump reads a project's keys at one instant (bus.DumpProject).
	Dump func(ctx context.Context, project string) (bus.ProjectDump, error)
	// Native are the projects on the native broker, by name: SaveNative writes
	// the copy of one, and gives its id.
	Native     []string
	SaveNative func(ctx context.Context, project string, w io.Writer) (id string, err error)
	// StateDir is where each project's history is: the run takes the archive of
	// the id Dump read, whatever Files names. nil: no history.
	StateDir func(project string) string
	Files    []Source
	LeftOut  []LeftOut
	Notes    []string
	Secrets  []byte // SealSecrets' ciphertext, the secrets.age member; nil = none
	// Snapshot takes the broker's RDB after the logical dump (broker-hardening
	// step 5): a staged file's path, removed after the run, or why there is
	// none (left out, the archive logical only). nil: not taken.
	Snapshot func(ctx context.Context) (path, why string)

	beforeRead func(path string) // tests: runs between a file's stat and its read
}

// Result is a complete archive's name and what its run measured.
type Result struct {
	Name, Path  string
	Projects    []string
	Keys        map[string]int           // keys archived per project
	Exec        map[string]time.Duration // how long each project's MULTI held the server
	Native      map[string]int64         // the bytes of each native project's copy
	Left        []LeftOut                // the histories and projects left out, besides the plan's LeftOut
	Unread      []string                 // the native projects left out: nobody could copy them
	Snapshot    int64                    // broker.rdb's size; 0 when left out (SnapshotWhy) or not taken
	SnapshotWhy string
}

// Err is why the run failed though its archive is complete: it lacks a project.
func (r Result) Err() error {
	if len(r.Unread) == 0 {
		return nil
	}
	return fmt.Errorf("%s holds nothing of %s: the native broker could not copy it", r.Name, strings.Join(r.Unread, ", "))
}

const archivePrefix = "agentbus-backup-"

var archiveRE = regexp.MustCompile(`^agentbus-backup-(.+)-([0-9]{8}T[0-9]{6}Z)\.tar\.zst$`)

const stampLayout = "20060102T150405Z"

// ArchiveName is agentbus-backup-<host>-<UTC yyyymmddThhmmssZ>.tar.zst; any
// character of host but a letter, a digit, '.' or '-' reads '-'.
func ArchiveName(host string, at time.Time) string {
	h := strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '.' || r == '-' {
			return r
		}
		return '-'
	}, host)
	if h == "" {
		h = "host"
	}
	return archivePrefix + h + "-" + at.UTC().Format(stampLayout) + ".tar.zst"
}

// parseArchiveName reads a complete archive's name: its host and time. A
// temporary name never matches.
func parseArchiveName(name string) (host string, at time.Time, ok bool) {
	m := archiveRE.FindStringSubmatch(name)
	if m == nil {
		return "", time.Time{}, false
	}
	at, err := time.Parse(stampLayout, m[2])
	if err != nil {
		return "", time.Time{}, false
	}
	return m[1], at, true
}

// redisLine is one key of redis/<project>.jsonl.
type redisLine struct {
	Key   string `json:"key"`
	Type  string `json:"type"`
	Class string `json:"class"`
	Dump  []byte `json:"dump"` // base64 in the file
}

// Run writes one archive of p into dir (created 0700): a temporary file in
// dir, renamed to its final name only once complete, so a crash leaves no
// half archive under that name. Any failure removes the temporary file.
func Run(ctx context.Context, dir string, p Plan) (Result, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return Result{}, err
	}
	SweepKilled(dir, "."+archivePrefix+"*.tmp")
	name := ArchiveName(p.Host, p.Now)
	final := filepath.Join(dir, name)
	if _, err := os.Lstat(final); err == nil {
		return Result{}, fmt.Errorf("%s already exists", final)
	}
	tmp, err := os.CreateTemp(dir, "."+name+"-*.tmp")
	if err != nil {
		return Result{}, err
	}
	done := false
	defer func() {
		if !done {
			tmp.Close()
			os.Remove(tmp.Name())
		}
	}()
	if err := tmp.Chmod(0o600); err != nil {
		return Result{}, err
	}
	res := Result{Name: name, Path: final, Keys: map[string]int{}, Exec: map[string]time.Duration{}, Native: map[string]int64{}}
	// The coverage comes first, so the copies are taken before it: a project
	// nobody can copy is left out of it, and the others have their backup.
	copies := map[string]nativeCopy{}
	defer func() {
		for _, c := range copies {
			c.close()
		}
	}()
	var native []string
	var failed error
	for _, project := range p.Projects {
		if slices.Contains(p.Native, project) {
			c, err := copyNative(ctx, dir, project, p.SaveNative)
			if ctx.Err() != nil {
				c.close()
				return Result{}, ctx.Err()
			}
			if err != nil {
				failed = errors.Join(failed, err)
				res.Unread = append(res.Unread, project)
				res.Left = append(res.Left, LeftOut{Path: nativeMember(project), Why: err.Error()})
				continue
			}
			copies[project], native, res.Native[project] = c, append(native, project), c.size
		}
		res.Projects = append(res.Projects, project)
	}
	if len(res.Projects) == 0 && failed != nil {
		return Result{}, failed
	}
	w, err := NewWriter(tmp, Coverage{CreatedAt: p.Now.UTC(), Host: p.Host, Projects: res.Projects, Secrets: p.Secrets != nil, Native: native, Unread: res.Unread})
	if err != nil {
		return Result{}, err
	}
	var hist []Source
	for _, project := range res.Projects {
		var id string
		var err error
		if c, ok := copies[project]; ok {
			id, err = c.id, w.Add(nativeMember(project), 0o600, c.size, c.file)
		} else {
			id, err = addRedis(ctx, w, project, p.Dump, &res)
		}
		if err != nil {
			return Result{}, err
		}
		if p.StateDir != nil {
			files, left, err := HistoryFiles(ctx, project, p.StateDir(project), id)
			if err != nil {
				return Result{}, err
			}
			hist, res.Left = append(hist, files...), append(res.Left, left...)
		}
	}
	left := append(slices.Clone(p.LeftOut), res.Left...)
	if p.Snapshot != nil { // after the logical dump (step 5)
		path, why := p.Snapshot(ctx)
		if path != "" {
			defer os.Remove(path)
			st, err := os.Stat(path)
			if err == nil {
				err = addFile(w, Source{Member: SnapshotMember, Path: path, Required: true}, nil)
			}
			if err != nil {
				return Result{}, err
			}
			res.Snapshot = st.Size()
		} else {
			res.SnapshotWhy = why
			left = append(left, LeftOut{Path: SnapshotMember, Why: why})
		}
	}
	for _, s := range slices.Concat(p.Files, hist) {
		if err := addFile(w, s, p.beforeRead); err != nil {
			return Result{}, err
		}
	}
	if p.Secrets != nil {
		if err := w.Add(SecretsName, 0o600, int64(len(p.Secrets)), bytes.NewReader(p.Secrets)); err != nil {
			return Result{}, err
		}
	}
	if err := w.Close(Manifest{Version: p.Version, RedisVersion: p.RedisVersion, Server: p.Server, LeftOut: left, Notes: p.Notes}); err != nil {
		return Result{}, err
	}
	if err := tmp.Sync(); err != nil {
		return Result{}, err
	}
	if err := tmp.Close(); err != nil {
		return Result{}, err
	}
	// A link never replaces an existing name (an archive of the same second).
	if err := os.Link(tmp.Name(), final); err != nil {
		return Result{}, fmt.Errorf("archive %s: %w", final, err)
	}
	os.Remove(tmp.Name())
	done = true
	if d, err := os.Open(dir); err == nil {
		d.Sync()
		d.Close()
	}
	return res, nil
}

// addRedis archives a project's keys, and gives its id.
func addRedis(ctx context.Context, w *Writer, project string, dump func(context.Context, string) (bus.ProjectDump, error), res *Result) (string, error) {
	d, err := dump(ctx, project)
	if err != nil {
		return "", fmt.Errorf("redis %s: %w", project, err)
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	for _, k := range d.Keys {
		if err := enc.Encode(redisLine{Key: k.Key, Type: k.Type, Class: k.Class.String(), Dump: k.Dump}); err != nil {
			return "", err
		}
	}
	res.Keys[project], res.Exec[project] = len(d.Keys), d.Exec
	return d.ID, w.Add("redis/"+project+".jsonl", 0o600, int64(buf.Len()), &buf)
}

// nativeCopy is the copy of a native project's file, waiting in the backups'
// folder for its turn in the archive.
type nativeCopy struct {
	file *os.File
	id   string // the project's
	size int64
}

func (c nativeCopy) close() {
	if c.file != nil {
		c.file.Close()
		os.Remove(c.file.Name())
	}
}

func copyNative(ctx context.Context, dir, project string, save func(context.Context, string, io.Writer) (string, error)) (c nativeCopy, err error) {
	tmp, err := os.CreateTemp(dir, "."+archivePrefix+project+"-*.tmp") // 0600
	if err != nil {
		return c, err
	}
	c.file = tmp
	defer func() {
		if err != nil {
			c.close()
			c = nativeCopy{}
			err = fmt.Errorf("the native broker's %s: %w", project, err)
		}
	}()
	if c.id, err = save(ctx, project, tmp); err != nil {
		return c, err
	}
	if c.size, err = tmp.Seek(0, io.SeekCurrent); err != nil {
		return c, err
	}
	_, err = tmp.Seek(0, io.SeekStart)
	return c, err
}

// SweepKilled removes what a run killed over a day ago left in dir under
// pattern: a run that ends removes its own.
func SweepKilled(dir, pattern string) {
	left, _ := filepath.Glob(filepath.Join(dir, pattern))
	for _, path := range left {
		if st, err := os.Lstat(path); err == nil && time.Since(st.ModTime()) > 24*time.Hour {
			os.RemoveAll(path)
		}
	}
}

// addFile archives one regular file at the size it has when opened: a file
// growing meanwhile (a history day file) is cut there, never read past it.
func addFile(w *Writer, s Source, beforeRead func(string)) error {
	f, err := os.Open(s.Path)
	if errors.Is(err, fs.ErrNotExist) && !s.Required {
		return nil
	}
	if err != nil {
		return fmt.Errorf("%s: %w", s.Member, err)
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return fmt.Errorf("%s: %w", s.Member, err)
	}
	if !st.Mode().IsRegular() {
		return fmt.Errorf("%s: %s is not a regular file", s.Member, s.Path)
	}
	if beforeRead != nil {
		beforeRead(s.Path)
	}
	return w.Add(s.Member, st.Mode().Perm(), st.Size(), io.LimitReader(f, st.Size()))
}

// Archive is one complete archive of a host in a backup directory.
type Archive struct {
	Name, Path string
	Host       string
	At         time.Time
	Coverage   Coverage
	Err        error // its coverage could not be read: it covers nothing
}

// List returns host's complete archives in dir (the final-name pattern only),
// newest first, each with its coverage read from its first member.
func List(dir, host string) ([]Archive, error) {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []Archive
	for _, e := range entries {
		h, at, ok := parseArchiveName(e.Name())
		if !ok || !e.Type().IsRegular() || h != ArchiveHost(host) {
			continue
		}
		a := Archive{Name: e.Name(), Path: filepath.Join(dir, e.Name()), Host: h, At: at}
		if f, err := os.Open(a.Path); err != nil {
			a.Err = err
		} else {
			a.Coverage, a.Err = ReadCoverage(f)
			f.Close()
		}
		out = append(out, a)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].At.After(out[j].At) })
	return out, nil
}

// ArchiveHost is host as an archive name spells it.
func ArchiveHost(host string) string {
	h, _, _ := parseArchiveName(ArchiveName(host, time.Unix(0, 0)))
	return h
}

// NewestCovering is, per project, the newest archive of list (newest first)
// whose coverage names it. Freshness is per project: an archive of A says
// nothing about B.
func NewestCovering(list []Archive) map[string]Archive {
	out := map[string]Archive{}
	for _, a := range list {
		if a.Err != nil {
			continue
		}
		for _, p := range a.Coverage.Projects {
			if _, ok := out[p]; !ok {
				out[p] = a
			}
		}
	}
	return out
}

// Retain removes host's oldest archives in dir beyond keep (0 keeps every
// one), never one that is the newest covering some project, and never a file
// not named like an archive. It returns the names removed.
func Retain(dir, host string, keep int) ([]string, error) {
	if keep <= 0 {
		return nil, nil
	}
	list, err := List(dir, host)
	if err != nil {
		return nil, err
	}
	protected := map[string]bool{}
	for _, a := range NewestCovering(list) {
		protected[a.Name] = true
	}
	var removed []string
	for i, a := range list {
		if i < keep || protected[a.Name] {
			continue
		}
		if err := os.Remove(a.Path); err != nil {
			return removed, err
		}
		removed = append(removed, a.Name)
	}
	return removed, nil
}
