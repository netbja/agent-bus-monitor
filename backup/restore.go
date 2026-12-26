package backup

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/history"
	"github.com/netbja/agent-bus-monitor/internal/textfmt"
)

// RestoreOptions are restore's flags (spec "Restore").
type RestoreOptions struct {
	Projects    []string // none = every project the archive covers (the host's settings too)
	RedisOnly   bool
	FilesOnly   bool
	WithRuntime bool // runtime and unknown keys too
	DryRun      bool
	Force       bool   // replace the keys present and differing files
	Identity    string // the person's age identity file: secrets.age is opened only with it
}

// Broker is what restore needs of the broker.
type Broker interface {
	// Server is the broker's product (redis, valkey) and its INFO
	// redis_version.
	Server(ctx context.Context) (product, version string, err error)
	Keys(ctx context.Context, project string) ([]string, error)
	// Restore is bus.RestoreProject: the keys written and the project's id,
	// propose when the keys hold none.
	Restore(ctx context.Context, project string, keys []bus.DumpedKey, del []string, propose string) (n int, id string, err error)
	// Import copies to root/<id>/ what the streams of project, just restored
	// under id, prove to be its own of the archive unpacked in from
	// (history.Import).
	Import(ctx context.Context, project, root, from, id string) (history.Imported, error)
}

// RestoreDeps are restore's reads and acts on this host.
type RestoreDeps struct {
	Broker Broker
	// Live says why a project is live ("" = not): a lease held, its services
	// active, its holder up, a registered agent's pid alive. An
	// error is not proof of death: the project is refused.
	Live func(ctx context.Context, project string) (string, error)
	// Lock takes the project's up lock (no up or start beside the restore).
	Lock func(project string) (unlock func(), err error)
	// Confirm asks the person before --force deletes keys; says is what else
	// it ends on this host, "" for nothing.
	Confirm func(project string, keys int, says string) bool
	// Life looks at whose files this host keeps under project's name, before
	// id is restored on it: the life the backup holds, or the one it is given,
	// "" when it gets none here (project-admin §2.3). An error refuses the
	// project before anything is written.
	Life func(ctx context.Context, project, id string, dry bool) (LifeStep, error)
	Loc  Locations
	Age  string // the age binary, for --identity
	// Native is this host's native broker.
	Native Native
}

// Native is what restore needs of the native broker, whose projects are a file
// each.
type Native interface {
	Projects() ([]string, error)
	// Dir makes a private directory on the broker's disk, for the copies.
	Dir() (string, error)
	// Prepare takes out of the copy at path what a restore does not bring back
	// (bus.PrepareRestored).
	Prepare(ctx context.Context, path, project string, withRuntime bool) (bus.RestoredCopy, error)
	// Keys are the project's; damage is why nobody can read them, "" for nothing.
	Keys(ctx context.Context, project string) (keys []string, damage string, err error)
	// Restore gives the copy at path to the broker. replace allows it on a project
	// that is there.
	Restore(ctx context.Context, project, path string, replace bool) error
	// Done is whether restore, a RestoredCopy's, is the last the project had.
	Done(ctx context.Context, project, restore string) (bool, error)
	// Live and Life are RestoreDeps' for a project that is there, or will be.
	Live(ctx context.Context, project string) (string, error)
	Life(ctx context.Context, project, id string, dry bool) (LifeStep, error)
}

// LifeStep is what one project's restore does with the files kept under its
// name here: the life it replaces ends, the one it brings is marked.
type LifeStep interface {
	Says() string                    // what the person must know before a yes
	Begin(ctx context.Context) error // before the broker changes
	Undo() error                     // the broker refused
	// Taken is once the keys are restored. aside, when not nil, keeps a file
	// that is about to be replaced and returns where.
	Taken(ctx context.Context) (aside func(path string) (string, error), err error)
}

// Report is what a restore did.
type Report struct {
	Restored []string // projects whose part succeeded
	Refused  int      // projects or members refused
	// Forced is what --force did to each project whose keys it was asked to
	// replace (audit step 2b: its force line), in the order met; never in a
	// dry run.
	Forced []Forced
}

// Forced is one project's --force replacement: the keys present, and
// whether they were replaced (ok), kept on the person's no (refused), or
// the replacement failed (failed); bus.Audit's outcomes.
type Forced struct {
	Project string
	Keys    int
	Outcome string
	Native  bool // on the native broker
}

// Restore restores an archive (spec "Restore: never over a live project
// without --force"): first every member verified against the manifest
// (Verify), the broker's version checked, each project's lock taken; then,
// per project, the live checks and the Redis part in one script
// (RestoreProject); then the files of the projects whose Redis part
// succeeded, and the host's settings when no project is named. A refused
// project writes nothing. The error is for what stops everything (an archive
// refused, an older broker, ctx cancelled); a project refused is counted in
// the report.
func Restore(ctx context.Context, archive string, o RestoreOptions, d RestoreDeps, out io.Writer) (Report, error) {
	var rep Report
	file, err := os.Open(archive)
	if err != nil {
		return rep, err
	}
	defer file.Close()
	f := untilDone{file, ctx} // a long member is cut inside
	m, err := Verify(f)
	if err != nil {
		return rep, fmt.Errorf("archive refused, nothing written: %w", err)
	}
	scope := m.Projects
	if len(o.Projects) > 0 {
		for _, p := range o.Projects {
			if !slices.Contains(m.Projects, p) {
				return rep, fmt.Errorf("the archive does not cover %s (it covers %s)", p, strings.Join(m.Projects, ", "))
			}
		}
		scope = o.Projects
	}
	inNative, onDisk := map[string]bool{}, map[string]string{} // the native projects of the archive, and where each one's copy is
	for _, mem := range m.Members {
		if p, ok := nativeProject(mem.Path); ok {
			inNative[p] = true
		}
	}
	if !o.FilesOnly && slices.ContainsFunc(scope, func(p string) bool { return !inNative[p] }) {
		product, v, err := d.Broker.Server(ctx)
		if err != nil {
			return rep, fmt.Errorf("the broker: %w", err)
		}
		if from := m.ServerOf(); product != from { // broker-hardening step 3: RDB formats differ between the two
			return rep, fmt.Errorf("the archive was written from a %s broker and this one runs %s: a DUMP payload is not portable between them (their RDB formats differ); restore it on a %s broker", from, product, from)
		}
		if older(v, m.RedisVersion) {
			return rep, fmt.Errorf("the broker runs Redis %s, older than the archive's %s: a DUMP payload is refused by an older broker; upgrade the broker first", v, m.RedisVersion)
		}
	}
	// Pass 2: the Redis lines and the templates (for where roles go).
	redisLines := map[string][]redisLine{}
	olderHistory := map[string]bool{} // projects whose archive the backup keeps under the name alone
	templates := map[string][]byte{}
	copies := "" // where the native projects' copies are
	defer func() {
		if copies != "" {
			os.RemoveAll(copies)
		}
	}()
	if err := walkArchive(ctx, f, m, func(mem Member, body io.Reader) error {
		if p, id, _, ok := historyMember(mem.Path); ok && id == "" {
			olderHistory[p] = true
		}
		if p, ok := nativeProject(mem.Path); ok && slices.Contains(scope, p) && !o.FilesOnly {
			if copies == "" {
				var err error
				if copies, err = d.Native.Dir(); err != nil {
					return err
				}
			}
			onDisk[p] = filepath.Join(copies, p+".db")
			_, err := restoreFile(onDisk[p], mem, body, func() error { return Verified(body) }, RestoreOptions{}, nil)
			return err
		}
		switch p, ok := redisMember(mem.Path); {
		case ok && slices.Contains(scope, p):
			lines, err := readRedis(body)
			if err != nil {
				return fmt.Errorf("%s: %w", mem.Path, err)
			}
			redisLines[p] = lines
		case strings.HasPrefix(mem.Path, "config/projects/") && strings.HasSuffix(mem.Path, ".toml"):
			b, err := io.ReadAll(io.LimitReader(body, 1<<20))
			if err != nil {
				return err
			}
			templates[strings.TrimSuffix(strings.TrimPrefix(mem.Path, "config/projects/"), ".toml")] = b
		}
		return nil
	}); err != nil {
		return rep, err
	}

	ok := map[string]bool{}
	hist := &histories{o: o, loc: d.Loc, broker: d.Broker, out: out, projects: map[string]named{},
		said: map[string]bool{}, unpacked: map[string]string{}, failed: map[string]error{}}
	refuse := func(p, why string) {
		fmt.Fprintf(out, "%s: refused (%s)\n", p, why)
		rep.Refused++
	}
	for _, p := range scope {
		if err := ctx.Err(); err != nil {
			return rep, err
		}
		unlock, err := d.Lock(p)
		if err != nil {
			refuse(p, "its up lock is held: "+err.Error())
			continue
		}
		defer unlock()
		here, err := d.Native.Projects() // under the lock: another restore may have just made it
		if err != nil {
			refuse(p, "cannot tell which broker it is on: "+err.Error())
			continue
		}
		native := slices.Contains(here, p)
		live := d.Live
		if native {
			live = d.Native.Live
		}
		why, err := live(ctx, p)
		switch {
		case err != nil:
			refuse(p, "cannot tell whether it is live: "+err.Error())
			continue
		case why != "":
			refuse(p, "live: "+why)
			continue
		}
		if o.FilesOnly {
			ok[p] = true
			continue
		}
		switch {
		case inNative[p]:
			hist.projects[p], ok[p] = restoreNative(ctx, p, onDisk[p], native, o, d, out, refuse, &rep)
			continue
		case native:
			refuse(p, "it is on this host's native broker, and the archive is of a Redis one: an archive's keys are converted by the script of docs/superpowers/specs/2026-12-23-native-broker-design.md §9")
			continue
		}
		hist.projects[p], ok[p] = restoreRedis(ctx, p, redisLines[p], olderHistory[p] && !o.RedisOnly, o, d, out, refuse, &rep)
	}

	// Pass 3: the files of the projects restored, the host's when unscoped.
	if !o.RedisOnly {
		defer hist.clean()
		if err := walkArchive(ctx, f, m, func(mem Member, body io.Reader) error {
			if p, id, name, is := historyMember(mem.Path); is {
				if ok[p] {
					hist.member(p, id, name, mem, body)
				}
				return nil
			}
			dest, project, host, why := destination(mem.Path, d.Loc, templates)
			switch {
			case strings.HasPrefix(mem.Path, "redis/") || strings.HasPrefix(mem.Path, "native/") || mem.Path == CoverageName:
				return nil
			case mem.Path == SecretsName:
				rep.Refused += restoreSecrets(ctx, mem, body, o, d, ok, hist.aside, out)
				return nil
			case why != "":
				fmt.Fprintf(out, "file %s: skip (%s)\n", mem.Path, why)
				return nil
			case host && len(o.Projects) > 0:
				fmt.Fprintf(out, "file %s: skip (host setting: restored only without --project)\n", mem.Path)
				return nil
			case !host && !ok[project]:
				return nil // its project was refused: said above
			}
			action, err := restoreFile(dest, mem, body, func() error { return Verified(body) }, o, hist.aside(project, host))
			if err != nil {
				fmt.Fprintf(out, "file %s -> %s: refused (%v)\n", mem.Path, dest, err)
				rep.Refused++
				return nil
			}
			fmt.Fprintf(out, "file %s -> %s: %s\n", mem.Path, dest, action)
			return nil
		}); err != nil {
			return rep, err
		}
		hist.finish(ctx, scope)
		rep.Refused += hist.refused
	}
	if err := ctx.Err(); err != nil {
		return rep, err
	}
	for _, p := range scope {
		if ok[p] {
			rep.Restored = append(rep.Restored, p)
		}
	}
	for _, l := range m.LeftOut {
		fmt.Fprintf(out, "not in the archive: %s (%s)\n", l.Path, l.Why)
	}
	if len(rep.Restored) > 0 && !o.DryRun {
		fmt.Fprintf(out, "next: agentbus up <project> for each project restored (%s); its services and agents write their runtime state again.\n",
			strings.Join(rep.Restored, ", "))
		for _, p := range rep.Restored {
			fmt.Fprintf(out, "  agentbus up %s\n", p)
		}
		if !o.FilesOnly {
			fmt.Fprintln(out, "the health records are the archive's: an old fail reads until the next health pass rewrites it.")
		}
	}
	return rep, nil
}

// untilDone is a file read until ctx is cancelled.
type untilDone struct {
	f   *os.File
	ctx context.Context
}

func (f untilDone) Read(b []byte) (int, error) {
	if err := f.ctx.Err(); err != nil {
		return 0, err
	}
	return f.f.Read(b)
}

func (f untilDone) Seek(offset int64, whence int) (int64, error) { return f.f.Seek(offset, whence) }

// walkArchive rewinds the archive and walks it against m, until ctx is
// cancelled: fn is given no member after.
func walkArchive(ctx context.Context, f io.ReadSeeker, m Manifest, fn func(Member, io.Reader) error) error {
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return err
	}
	err := Walk(f, m, func(mem Member, body io.Reader) error {
		if err := ctx.Err(); err != nil {
			return err // the decoder holds members already read
		}
		return fn(mem, body)
	})
	if err != nil && ctx.Err() != nil {
		return ctx.Err() // not a damaged archive
	}
	return err
}

// restoreRedis restores one project's keys; false when it was refused. With
// draw, a project whose keys hold no id gets a new one.
func restoreRedis(ctx context.Context, p string, lines []redisLine, draw bool, o RestoreOptions, d RestoreDeps, out io.Writer, refuse func(p, why string), rep *Report) (named, bool) {
	var keys []bus.DumpedKey
	var is named
	id := ""
	for _, l := range lines {
		// A restore draws its own copy (project-admin §2.3).
		if l.Key == bus.ProjectCopyKey(p) {
			continue
		}
		if l.Class != bus.KeyRecord.String() && !o.WithRuntime {
			fmt.Fprintf(out, "redis %s: skip (%s)\n", l.Key, l.Class)
			continue
		}
		keys = append(keys, bus.DumpedKey{Key: l.Key, Type: l.Type, Dump: l.Dump})
		if l.Key == bus.ProjectIDKey(p) {
			is.has = true
			if id = dumpedID(l.Dump); id == "" && d.Life != nil {
				refuse(p, "the backup's project id cannot be read")
				return is, false
			}
		}
	}
	is.drawn = draw && !is.has && len(keys) > 0
	var propose string
	if is.drawn {
		propose = bus.NewProjectID()
		id = propose
	}
	present, err := d.Broker.Keys(ctx, p)
	if err != nil {
		refuse(p, "cannot read its keys: "+err.Error())
		return is, false
	}
	if len(present) > 0 && !o.Force {
		refuse(p, textfmt.Count(len(present), "key")+" present; --force replaces them")
		return is, false
	}
	var step LifeStep
	says := ""
	if d.Life != nil && len(keys)+len(present) > 0 {
		if step, err = d.Life(ctx, p, id, o.DryRun); err != nil {
			refuse(p, err.Error())
			return is, false
		}
		if says = step.Says(); says != "" {
			fmt.Fprintf(out, "%s: %s\n", p, says)
		}
	}
	var del []string
	if len(present) > 0 {
		if !o.DryRun && !d.Confirm(p, len(present), says) {
			rep.Forced = append(rep.Forced, Forced{Project: p, Keys: len(present), Outcome: bus.AuditRefused})
			refuse(p, "not confirmed")
			return is, false
		}
		del = present
	}
	for _, k := range keys {
		fmt.Fprintf(out, "redis %s: write\n", k.Key)
	}
	if o.DryRun {
		if len(del) > 0 {
			fmt.Fprintf(out, "%s: --force would delete %s first\n", p, textfmt.Count(len(del), "key"))
		}
		return is, true
	}
	if step != nil {
		if err := step.Begin(ctx); err != nil {
			refuse(p, errors.Join(err, step.Undo()).Error())
			return is, false
		}
	}
	n, id, err := d.Broker.Restore(ctx, p, keys, del, propose)
	if len(del) > 0 {
		outcome := bus.AuditOK
		if err != nil {
			outcome = bus.AuditFailed
		}
		rep.Forced = append(rep.Forced, Forced{Project: p, Keys: len(del), Outcome: outcome})
	}
	if err != nil {
		if step != nil {
			err = errors.Join(err, step.Undo())
		}
		refuse(p, err.Error())
		return is, false
	}
	is.id = id
	if step != nil {
		if is.aside, err = step.Taken(ctx); err != nil {
			refuse(p, "its keys are restored, its files are not, and this host's are not settled: "+err.Error()+"; agentbus up "+p+" settles them, then restore --files-only brings the files")
			return is, false
		}
	}
	fmt.Fprintf(out, "%s: %s restored\n", p, textfmt.Count(n, "key"))
	// What appeared between the preflight and the script, neither restored
	// nor in the archive.
	if after, err := d.Broker.Keys(ctx, p); err == nil {
		restored := map[string]bool{bus.ProjectIDKey(p): is.drawn, bus.RestoredKey(p): true, bus.ProjectCopyKey(p): step != nil}
		for _, l := range lines {
			restored[l.Key] = true
		}
		for _, k := range after {
			if !restored[k] {
				fmt.Fprintf(out, "%s: warning: %s is neither restored nor in the archive (written meanwhile)\n", p, k)
			}
		}
	}
	return is, true
}

// keeper copies a file that is about to be replaced, and returns where.
type keeper = func(path string) (string, error)

// dumpedID is the project id that a DUMP payload holds, "" when it cannot be
// told: a string of 32 bytes, its length on one, before the payload's footer
// (the RDB version, 2 bytes, and a checksum, 8). Another encoding is refused by
// the caller, never guessed.
func dumpedID(dump []byte) string {
	if len(dump) != 2+32+10 || dump[0] != 0 || dump[1] != 32 {
		return ""
	}
	if id := string(dump[2:34]); bus.ValidProjectID(id) {
		return id
	}
	return ""
}

func redisMember(path string) (string, bool) {
	rest, ok := strings.CutPrefix(path, "redis/")
	if !ok || !strings.HasSuffix(rest, ".jsonl") {
		return "", false
	}
	p := strings.TrimSuffix(rest, ".jsonl")
	return p, bus.ValidName(p)
}

func readRedis(body io.Reader) ([]redisLine, error) {
	var out []redisLine
	sc := bufio.NewScanner(body)
	sc.Buffer(make([]byte, 1<<20), 512<<20)
	for sc.Scan() {
		if len(sc.Bytes()) == 0 {
			continue
		}
		var l redisLine
		if err := json.Unmarshal(sc.Bytes(), &l); err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, sc.Err()
}

// destination maps a member to where it is restored: its project, or host
// for the person's settings; why says why it is not restored at all.
func destination(path string, loc Locations, templates map[string][]byte) (dest, project string, host bool, why string) {
	parts := strings.Split(path, "/")
	switch {
	case len(parts) == 2 && parts[0] == "config" && slices.Contains(configFiles, parts[1]):
		return filepath.Join(loc.ConfigDir, parts[1]), "", true, ""
	case len(parts) == 3 && parts[0] == "config" && parts[1] == "projects" && strings.HasSuffix(parts[2], ".toml"):
		p := strings.TrimSuffix(parts[2], ".toml")
		if !bus.ValidName(p) {
			return "", "", false, "not a project's template"
		}
		return filepath.Join(loc.ProjectsDir, parts[2]), p, false, ""
	case len(parts) >= 3 && parts[0] == "roles" && bus.ValidName(parts[1]):
		p := parts[1]
		ms := manifestsOf(templates[p])
		if len(ms) == 0 {
			return "", p, false, "the archive's template names no roles.toml"
		}
		// The path comes from the archive: only an absolute .../roles.toml,
		// so a crafted template cannot aim the write elsewhere.
		if !filepath.IsAbs(ms[0]) || filepath.Base(ms[0]) != "roles.toml" || filepath.Clean(ms[0]) != ms[0] {
			return "", p, false, "the template's ROLES_TOML is not an absolute .../roles.toml"
		}
		if len(parts) == 3 && parts[2] == "roles.toml" {
			return ms[0], p, false, ""
		}
		if len(parts) == 4 && parts[2] == "roles" && strings.HasSuffix(parts[3], ".md") {
			return filepath.Join(filepath.Dir(ms[0]), "roles", parts[3]), p, false, ""
		}
	}
	return "", "", false, "not a member restore knows"
}

// restoreFile writes one member to dest (spec "Files"): absent written with
// the manifest's mode (folders 0700); identical skipped; differing kept, or
// with --force replaced through a temporary file renamed over it (over a
// symlink's target, so the link stays a link). The body is checked against
// the manifest before the rename: a member changed since Verify is never
// committed. A file replaced is first given to each of aside, and stays when
// one cannot keep it.
func restoreFile(dest string, mem Member, body io.Reader, verify func() error, o RestoreOptions, aside []keeper) (string, error) {
	target := dest
	action := "write"
	if st, err := os.Lstat(dest); err == nil {
		if st.Mode()&fs.ModeSymlink != 0 {
			if target, err = filepath.EvalSymlinks(dest); err != nil {
				return "", err
			}
		}
		same, err := sameContent(target, mem)
		if err != nil {
			return "", err
		}
		switch {
		case same:
			return "skip (identical)", nil
		case !o.Force:
			return "keep (differs; --force replaces it)", nil
		}
		action = "replace"
	} else if !errors.Is(err, fs.ErrNotExist) {
		return "", err
	}
	if o.DryRun {
		return action, nil
	}
	if action == "replace" {
		for _, keep := range aside {
			to, err := keep(target)
			if err != nil {
				return "", fmt.Errorf("an earlier copy of the project may need the file that is there, and it could not be kept: %w", err)
			}
			if to != "" {
				action += ", the one before kept as " + to
			}
		}
	}
	if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
		return "", err
	}
	tmp, err := os.CreateTemp(filepath.Dir(target), "."+filepath.Base(target)+"-restore-*")
	if err != nil {
		return "", err
	}
	defer os.Remove(tmp.Name())
	if _, err := io.Copy(tmp, body); err != nil {
		tmp.Close()
		return "", err
	}
	if err := verify(); err != nil {
		tmp.Close()
		return "", err
	}
	if err := tmp.Chmod(fs.FileMode(mem.Mode).Perm()); err != nil {
		tmp.Close()
		return "", err
	}
	if err := tmp.Close(); err != nil {
		return "", err
	}
	return action, os.Rename(tmp.Name(), target)
}

func sameContent(path string, mem Member) (bool, error) {
	f, err := os.Open(path)
	if err != nil {
		return false, err
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(h, f)
	if err != nil {
		return false, err
	}
	return n == mem.Size && hex.EncodeToString(h.Sum(nil)) == mem.SHA256, nil
}

// older reports whether version have is older than want in any part
// (major, minor, patch): a DUMP payload carries an RDB version that changes
// within a major. An unreadable version is older: fail closed.
func older(have, want string) bool {
	if want == "" {
		return false
	}
	h, w := versionParts(have), versionParts(want)
	if h == nil || w == nil {
		return true
	}
	for i := range 3 {
		if h[i] != w[i] {
			return h[i] < w[i]
		}
	}
	return false
}

func versionParts(v string) []int {
	parts := strings.Split(v, ".")
	if len(parts) != 3 {
		return nil
	}
	out := make([]int, 3)
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil {
			return nil
		}
		out[i] = n
	}
	return out
}

// restoreSecrets opens secrets.age with the person's identity (never without
// it) and restores each secret like a file, 0600: the password file only for
// an unscoped restore, a project's services env file only when its project
// was restored. The member is checked against the manifest before age reads
// it. It returns how many were refused.
func restoreSecrets(ctx context.Context, mem Member, body io.Reader, o RestoreOptions, d RestoreDeps, ok map[string]bool, aside func(project string, host bool) []keeper, out io.Writer) int {
	if o.Identity == "" {
		fmt.Fprintf(out, "file %s: skip (no --identity: the secrets stay encrypted)\n", SecretsName)
		return 0
	}
	sealed, err := io.ReadAll(io.LimitReader(body, 16<<20))
	if err == nil {
		err = Verified(body)
	}
	if err != nil {
		fmt.Fprintf(out, "file %s: refused (%v)\n", SecretsName, err)
		return 1
	}
	refused := 0
	err = OpenSecrets(ctx, d.Age, o.Identity, bytes.NewReader(sealed), func(name string, data []byte) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		var dest string
		p, isEnv := strings.CutPrefix(name, "services/")
		switch {
		case name == "redis.env" && len(o.Projects) == 0:
			dest = d.Loc.PasswordFile
		case name == notifyName && len(o.Projects) == 0:
			dest = d.Loc.notifyFile()
		case name == "redis.env" || name == notifyName:
			fmt.Fprintf(out, "secret %s: skip (host setting: restored only without --project)\n", name)
			return nil
		case isEnv && strings.HasSuffix(p, ".env") && bus.ValidName(strings.TrimSuffix(p, ".env")) && ok[strings.TrimSuffix(p, ".env")]:
			dest = d.Loc.EnvFile(strings.TrimSuffix(p, ".env"))
		default:
			fmt.Fprintf(out, "secret %s: skip (not a secret of a project restored)\n", name)
			return nil
		}
		if dest == "" {
			fmt.Fprintf(out, "secret %s: skip (no place for it here)\n", name)
			return nil
		}
		h := sha256.Sum256(data)
		m := Member{Path: name, Size: int64(len(data)), SHA256: hex.EncodeToString(h[:]), Mode: 0o600}
		action, err := restoreFile(dest, m, bytes.NewReader(data), func() error { return nil }, o, aside(strings.TrimSuffix(p, ".env"), !isEnv))
		if err != nil {
			fmt.Fprintf(out, "secret %s -> %s: refused (%v)\n", name, dest, err)
			refused++
			return nil
		}
		fmt.Fprintf(out, "secret %s -> %s: %s\n", name, dest, action)
		return nil
	})
	if err != nil {
		fmt.Fprintf(out, "file %s: refused (%v)\n", SecretsName, err)
		refused++
	}
	return refused
}
