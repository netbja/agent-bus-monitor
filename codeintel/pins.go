package codeintel

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/BurntSushi/toml"

	"github.com/netbja/agent-bus-monitor/config"
)

// The binaries the relay runs, pinned by the repository (code-intel §10):
// codeintel/pins.toml, built into this binary, holds each one's version,
// source and SHA-256 per platform. agentbus code-intel install builds them
// into a directory of their own, named by the pins' version, and keeps a
// binary only when its checksum is the pin; the relay runs them from there
// by full path, never through PATH.

//go:embed pins.toml
var pinsFile []byte

// Pins is codeintel/pins.toml.
type Pins struct {
	Version   string // the directory's name: a version bump installs beside the old one
	Toolchain string // the Go toolchain the go method builds with (GOTOOLCHAIN)
	Binaries  []Pin
}

// Pin is one binary: how it is built and its checksum per GOOS/GOARCH.
type Pin struct {
	Name   string
	Method string // "go": go install <Module>@<Tag>
	Module string
	Tag    string
	SHA256 map[string]string
}

// Find is the pin of the binary named name, nil when none.
func (p Pins) Find(name string) *Pin {
	for i := range p.Binaries {
		if p.Binaries[i].Name == name {
			return &p.Binaries[i]
		}
	}
	return nil
}

var (
	pinsVersionRE = regexp.MustCompile(`^[0-9][0-9a-z.-]{0,31}$`)
	pinNameRE     = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,63}$`)
	pinModuleRE   = regexp.MustCompile(`^[a-z0-9.-]+\.[a-z]{2,}(/[A-Za-z0-9._~-]+)+$`)
	pinTagRE      = regexp.MustCompile(`^v[0-9]+\.[0-9]+\.[0-9]+$`)
	toolchainRE   = regexp.MustCompile(`^go1\.[0-9]+\.[0-9]+$`)
	platformRE    = regexp.MustCompile(`^[a-z0-9]+/[a-z0-9]+$`)
	sha256RE      = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

// ValidPinsVersion: a version is a directory name, never a path.
func ValidPinsVersion(v string) bool { return pinsVersionRE.MatchString(v) }

// LoadPins is the pins built into this binary.
func LoadPins() (Pins, error) { return ParsePins(pinsFile) }

// ParsePins reads and checks a pins file: every value has its form (a
// version is a directory name, a name a file name, a module a module
// path, a tag a semantic version, a checksum 64 hex digits), each name
// once, an unknown key or method refused.
func ParsePins(data []byte) (Pins, error) {
	var raw struct {
		Version   string `toml:"version"`
		Toolchain string `toml:"toolchain"`
		Binary    []struct {
			Name   string            `toml:"name"`
			Method string            `toml:"method"`
			Module string            `toml:"module"`
			Tag    string            `toml:"tag"`
			SHA256 map[string]string `toml:"sha256"`
		} `toml:"binary"`
	}
	md, err := toml.Decode(string(data), &raw)
	if err != nil {
		return Pins{}, fmt.Errorf("pins: %w", err)
	}
	if u := md.Undecoded(); len(u) > 0 {
		return Pins{}, fmt.Errorf("pins: unknown key %s", u[0])
	}
	if !ValidPinsVersion(raw.Version) {
		return Pins{}, fmt.Errorf("pins: version %q is not a directory name", raw.Version)
	}
	if !toolchainRE.MatchString(raw.Toolchain) {
		return Pins{}, fmt.Errorf("pins: toolchain %q is not go1.N.M", raw.Toolchain)
	}
	if len(raw.Binary) == 0 {
		return Pins{}, errors.New("pins: no binary")
	}
	p := Pins{Version: raw.Version, Toolchain: raw.Toolchain}
	for _, b := range raw.Binary {
		switch {
		case !pinNameRE.MatchString(b.Name):
			return Pins{}, fmt.Errorf("pins: name %q is not a file name", b.Name)
		case p.Find(b.Name) != nil:
			return Pins{}, fmt.Errorf("pins: %s twice", b.Name)
		case b.Method != "go":
			return Pins{}, fmt.Errorf("pins: %s: method %q (go only, so far)", b.Name, b.Method)
		case !pinModuleRE.MatchString(b.Module):
			return Pins{}, fmt.Errorf("pins: %s: module %q", b.Name, b.Module)
		case !pinTagRE.MatchString(b.Tag):
			return Pins{}, fmt.Errorf("pins: %s: tag %q is not vX.Y.Z", b.Name, b.Tag)
		case len(b.SHA256) == 0:
			return Pins{}, fmt.Errorf("pins: %s: no checksum", b.Name)
		}
		for plat, s := range b.SHA256 {
			if !platformRE.MatchString(plat) || !sha256RE.MatchString(s) {
				return Pins{}, fmt.Errorf("pins: %s: %q = %q is not os/arch = a SHA-256", b.Name, plat, s)
			}
		}
		p.Binaries = append(p.Binaries, Pin{Name: b.Name, Method: b.Method, Module: b.Module, Tag: b.Tag, SHA256: b.SHA256})
	}
	return p, nil
}

// root is $XDG_DATA_HOME/agentbus/code-intel (else ~/.local/share/...),
// "" without an absolute home.
func pinsRoot(getenv func(string) string) string {
	d := config.DataHome(getenv)
	if !filepath.IsAbs(d) {
		return ""
	}
	return filepath.Join(d, "agentbus", "code-intel")
}

// BinDir is this pins version's directory: <data home>/agentbus/code-intel/
// <version>/bin; "" without an absolute home.
func (p Pins) BinDir(getenv func(string) string) string {
	r := pinsRoot(getenv)
	if r == "" || !ValidPinsVersion(p.Version) {
		return ""
	}
	return filepath.Join(r, p.Version, "bin")
}

// ServersAt is servers with each argv's command a full path in dir: the
// relay never finds a backend through PATH (§10). Each is pinned, with
// pins' checksum of it on platform ("" when none: it never starts). An
// empty dir (no home) is no server at all.
func ServersAt(servers []Server, dir string, pins Pins, platform string) []Server {
	if dir == "" {
		return nil
	}
	out := make([]Server, len(servers))
	for i, s := range servers {
		name := filepath.Base(s.Argv[0])
		s.Argv = append([]string{filepath.Join(dir, name)}, s.Argv[1:]...)
		s.Pinned, s.SHA256 = true, ""
		if p := pins.Find(name); p != nil {
			s.SHA256 = p.SHA256[platform]
		}
		out[i] = s
	}
	return out
}

// PinState is a pinned binary as found.
type PinState string

const (
	PinOK      PinState = "ok"
	PinMissing PinState = "missing"
	PinWrong   PinState = "wrong"
)

// PinStatus is one binary in doctor's view.
type PinStatus struct {
	Name, Tag, Path string
	State           PinState
	Why             string
}

// checkFile: path is a regular file (no link) whose SHA-256 is want.
func checkFile(path, want string) (PinState, string) {
	st, err := os.Lstat(path)
	switch {
	case errors.Is(err, os.ErrNotExist):
		return PinMissing, "not installed"
	case err != nil:
		return PinWrong, err.Error()
	case !st.Mode().IsRegular():
		return PinWrong, "not a regular file (a link?)"
	case st.Mode().Perm()&0o100 == 0: // the relay could not run it (reviewer-codex r1)
		return PinWrong, "not executable"
	}
	f, err := os.Open(path)
	if err != nil {
		return PinWrong, err.Error()
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return PinWrong, err.Error()
	}
	if got := hex.EncodeToString(h.Sum(nil)); got != want {
		return PinWrong, "checksum " + got[:12] + "…, the pin is " + want[:12] + "…"
	}
	return PinOK, ""
}

// Install is agentbus code-intel install's work, once the person said yes:
// each pinned binary built into a stage beside Dir, checked, and only then
// moved in. Go runs the go command (argv, env); a test stubs it.
type Install struct {
	Pins     Pins
	Dir      string // Pins.BinDir
	Platform string // GOOS/GOARCH
	Environ  []string
	Go       func(ctx context.Context, argv, env []string) ([]byte, error)
}

// Check is each pinned binary in Dir, for doctor.
func (in *Install) Check() []PinStatus {
	var out []PinStatus
	for _, b := range in.Pins.Binaries {
		s := PinStatus{Name: b.Name, Tag: b.Tag}
		want, ok := b.SHA256[in.Platform]
		switch {
		case in.Dir == "":
			s.State, s.Why = PinWrong, "no home for the pins directory"
		case !ok:
			s.State, s.Why = PinWrong, "no pin for "+in.Platform
		default:
			s.Path = filepath.Join(in.Dir, b.Name)
			s.State, s.Why = checkFile(s.Path, want)
		}
		out = append(out, s)
	}
	return out
}

// goEnv is the go method's environment: the caller's, without any Go
// setting that changes the build or turns the checksum database off
// (GOSUMDB, GONOSUMDB, GOPRIVATE, GOINSECURE...; GOENV=off ignores go env
// -w's file, GOWORK=off any workspace), then the pinned toolchain and the
// reproducible build's.
func (in *Install) goEnv(stage string) []string {
	goos, goarch, _ := strings.Cut(in.Platform, "/")
	var env []string
	for _, e := range in.Environ {
		k, _, _ := strings.Cut(e, "=")
		if !slices.Contains(goEnvDropped, k) {
			env = append(env, e)
		}
	}
	return append(env, "GOENV=off", "GOWORK=off", "GOBIN="+stage, "GOTOOLCHAIN="+in.Pins.Toolchain, "CGO_ENABLED=0", "GOEXPERIMENT=",
		"GOFLAGS=-trimpath -buildvcs=false", "GOOS="+goos, "GOARCH="+goarch)
}

// goEnvDropped are the caller's settings the go method never inherits.
var goEnvDropped = []string{"GOBIN", "GOTOOLCHAIN", "CGO_ENABLED", "GOEXPERIMENT", "GOFLAGS", "GOOS", "GOARCH", "GOENV", "GOWORK",
	"GOSUMDB", "GONOSUMDB", "GONOSUMCHECK", "GOPRIVATE", "GOINSECURE", "GONOPROXY", "GO111MODULE", "GOAMD64", "GOARM64", "GODEBUG"}

// Run installs every pinned binary not already in Dir with its checksum.
// Each is built into a stage directory beside Dir and checked there; a
// mismatch, an unpinned platform or a failed build installs nothing (the
// binaries already verified stay). The stage is always removed.
func (in *Install) Run(ctx context.Context) error {
	if in.Dir == "" {
		return errors.New("no home for the pins directory")
	}
	var todo []Pin
	for _, b := range in.Pins.Binaries {
		want, ok := b.SHA256[in.Platform]
		if !ok {
			return fmt.Errorf("%s has no pin for %s: nothing installed", b.Name, in.Platform)
		}
		if st, _ := checkFile(filepath.Join(in.Dir, b.Name), want); st != PinOK {
			todo = append(todo, b)
		}
	}
	if len(todo) == 0 {
		return nil
	}
	parent := filepath.Dir(in.Dir)
	if err := os.MkdirAll(parent, 0o755); err != nil {
		return err
	}
	var rnd [6]byte
	rand.Read(rnd[:])
	stage := filepath.Join(parent, ".stage-"+hex.EncodeToString(rnd[:]))
	if err := os.Mkdir(stage, 0o700); err != nil {
		return err
	}
	defer os.RemoveAll(stage)
	for _, b := range todo {
		out, err := in.Go(ctx, []string{"go", "install", "-ldflags=-buildid=", b.Module + "@" + b.Tag}, in.goEnv(stage))
		if err != nil {
			return fmt.Errorf("go install %s@%s: %v%s: nothing installed", b.Module, b.Tag, err, tail(out))
		}
		if st, why := checkFile(filepath.Join(stage, b.Name), b.SHA256[in.Platform]); st != PinOK {
			return fmt.Errorf("%s %s: %s (checksum mismatch or not built): nothing installed", b.Name, b.Tag, why)
		}
	}
	if err := os.MkdirAll(in.Dir, 0o755); err != nil {
		return err
	}
	for _, b := range todo {
		if err := os.Chmod(filepath.Join(stage, b.Name), 0o755); err != nil {
			return err
		}
		if err := os.Rename(filepath.Join(stage, b.Name), filepath.Join(in.Dir, b.Name)); err != nil {
			return err
		}
	}
	return nil
}

// tail is the last line of a command's output, for an error.
func tail(out []byte) string {
	lines := bytes.Split(bytes.TrimSpace(out), []byte("\n"))
	if len(lines) == 0 || len(lines[0]) == 0 {
		return ""
	}
	return " (" + string(lines[len(lines)-1]) + ")"
}

// Changed is update's notice (§10): code-intel was installed for an older
// pins version, and this one is not fully installed.
func Changed(p Pins, getenv func(string) string, platform string) bool {
	root := pinsRoot(getenv)
	if root == "" {
		return false
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		return false
	}
	older := slices.ContainsFunc(entries, func(e os.DirEntry) bool { return e.IsDir() && e.Name() != p.Version && ValidPinsVersion(e.Name()) })
	if !older {
		return false
	}
	in := &Install{Pins: p, Dir: p.BinDir(getenv), Platform: platform}
	return slices.ContainsFunc(in.Check(), func(s PinStatus) bool { return s.State != PinOK })
}

// Digest is a SHA-256 of what Run would install: the pins' version and
// toolchain, the platform, the directory, and each binary's name, method,
// module, tag and this platform's checksum. The install ask's question id
// binds it (code-intel §10, step 3b): a yes covers exactly this install.
func (in *Install) Digest() string {
	h := sha256.New()
	field := func(s string) { h.Write([]byte(s)); h.Write([]byte{0}) }
	field(in.Pins.Version)
	field(in.Pins.Toolchain)
	field(in.Platform)
	field(in.Dir)
	for _, b := range in.Pins.Binaries {
		field(b.Name)
		field(b.Method)
		field(b.Module)
		field(b.Tag)
		field(b.SHA256[in.Platform])
	}
	return hex.EncodeToString(h.Sum(nil))
}
