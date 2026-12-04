package codeintel

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// code-intel §10, step 3: the repository's pins, the versioned directory
// called by full path, and an install that keeps only what matches.

func TestPinsLoad(t *testing.T) {
	p, err := LoadPins()
	if err != nil {
		t.Fatal(err)
	}
	if !ValidPinsVersion(p.Version) || p.Toolchain == "" || !strings.HasPrefix(p.Toolchain, "go1.") {
		t.Errorf("pins %+v", p)
	}
	hex64 := regexp.MustCompile(`^[0-9a-f]{64}$`)
	gopls := p.Find("gopls")
	if gopls == nil || gopls.Method != "go" || gopls.Module != "golang.org/x/tools/gopls" || gopls.Tag != "v0.24.0" {
		t.Fatalf("gopls %+v", gopls)
	}
	for _, plat := range []string{"linux/amd64", "linux/arm64", "darwin/amd64", "darwin/arm64"} {
		if !hex64.MatchString(gopls.SHA256[plat]) {
			t.Errorf("gopls %s: %q", plat, gopls.SHA256[plat])
		}
	}
	// Every server the relay runs is pinned (the person, Q2).
	for _, s := range DefaultServers {
		if p.Find(filepath.Base(s.Argv[0])) == nil {
			t.Errorf("server %s has no pin", s.Name)
		}
	}
}

func TestPinsParseRefusals(t *testing.T) {
	good := "version = \"1\"\ntoolchain = \"go1.27.4\"\n[[binary]]\nname = \"gopls\"\nmethod = \"go\"\nmodule = \"golang.org/x/tools/gopls\"\ntag = \"v0.24.0\"\n[binary.sha256]\n\"linux/amd64\" = \"" + strings.Repeat("a", 64) + "\"\n"
	if _, err := ParsePins([]byte(good)); err != nil {
		t.Fatalf("good: %v", err)
	}
	for name, bad := range map[string]string{
		"version a path": strings.Replace(good, `version = "1"`, `version = "../x"`, 1),
		"no toolchain":   strings.Replace(good, `toolchain = "go1.27.4"`, "", 1),
		"name a path":    strings.Replace(good, `name = "gopls"`, `name = "../gopls"`, 1),
		"unknown method": strings.Replace(good, `method = "go"`, `method = "curl"`, 1),
		"short sha":      strings.Replace(good, strings.Repeat("a", 64), "abc", 1),
		"tag not a tag":  strings.Replace(good, `tag = "v0.24.0"`, `tag = "latest"`, 1),
		"module a flag":  strings.Replace(good, `module = "golang.org/x/tools/gopls"`, `module = "-x"`, 1),
		"unknown key":    good + "url = \"http://x\"\n",
		"no binary":      "version = \"1\"\ntoolchain = \"go1.27.4\"\n",
		"a name twice":   good + "[[binary]]" + strings.SplitN(good, "[[binary]]", 2)[1],
	} {
		if _, err := ParsePins([]byte(bad)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestPinsBinDir(t *testing.T) {
	env := func(kv ...string) func(string) string {
		m := map[string]string{}
		for i := 0; i+1 < len(kv); i += 2 {
			m[kv[i]] = kv[i+1]
		}
		return func(k string) string { return m[k] }
	}
	p := Pins{Version: "3"}
	for name, c := range map[string]struct {
		getenv func(string) string
		want   string
	}{
		"data home":          {env("XDG_DATA_HOME", "/d", "HOME", "/h"), "/d/agentbus/code-intel/3/bin"},
		"home":               {env("HOME", "/h"), "/h/.local/share/agentbus/code-intel/3/bin"},
		"relative data home": {env("XDG_DATA_HOME", "d", "HOME", "/h"), "/h/.local/share/agentbus/code-intel/3/bin"},
		"no home":            {env("HOME", ""), ""},
		"relative home":      {env("HOME", "h"), ""},
	} {
		if got := p.BinDir(c.getenv); got != c.want {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
}

// The relay's servers run from the pins directory by full path, never a
// same-named binary on PATH (§10; step 3's test).
func TestPinsServersRunByFullPath(t *testing.T) {
	dir := t.TempDir()
	onPath := t.TempDir()
	os.WriteFile(filepath.Join(onPath, "gopls"), []byte("#!/bin/sh\necho path\n"), 0o755)
	t.Setenv("PATH", onPath+string(os.PathListSeparator)+os.Getenv("PATH"))
	pins, _ := LoadPins()
	got := ServersAt(DefaultServers, dir, pins, "linux/amd64")
	if len(got) != len(DefaultServers) || got[0].Argv[0] != filepath.Join(dir, "gopls") || !got[0].Pinned || got[0].SHA256 != pins.Find("gopls").SHA256["linux/amd64"] {
		t.Fatalf("servers %+v", got)
	}
	// A platform with no pin: still pinned, no checksum (refused at start).
	if got := ServersAt(DefaultServers, dir, pins, "plan9/386"); !got[0].Pinned || got[0].SHA256 != "" {
		t.Errorf("unpinned platform %+v", got)
	}
	if DefaultServers[0].Argv[0] != "gopls" {
		t.Error("ServersAt changed the table it was given")
	}
	// An empty directory (no home): no server at all, never a bare name.
	if got := ServersAt(DefaultServers, "", pins, "linux/amd64"); len(got) != 0 {
		t.Errorf("no dir: %+v", got)
	}
}

func sum(b []byte) string { s := sha256.Sum256(b); return hex.EncodeToString(s[:]) }

// installWorld: a pins file pinning gopls to content's checksum on
// linux/amd64, a stubbed go that writes content into GOBIN.
func installWorld(t *testing.T, content []byte, wantSum string) (*Install, *[][]string, *[][]string) {
	t.Helper()
	var argvs, envs [][]string
	pins := Pins{Version: "1", Toolchain: "go1.27.4", Binaries: []Pin{{Name: "gopls", Method: "go", Module: "golang.org/x/tools/gopls", Tag: "v0.24.0",
		SHA256: map[string]string{"linux/amd64": wantSum}}}}
	home := t.TempDir()
	in := &Install{Pins: pins, Environ: []string{"PATH=/usr/bin", "GOSUMDB=off", "GONOSUMDB=*", "GOPRIVATE=*", "GOINSECURE=*", "GONOSUMCHECK=1", "GOFLAGS=-mod=mod", "GOTOOLCHAIN=local", "GOENV=/tmp/x", "GOWORK=/tmp/w"}, Dir: pins.BinDir(func(k string) string { return map[string]string{"HOME": home}[k] }), Platform: "linux/amd64",
		Go: func(_ context.Context, argv, env []string) ([]byte, error) {
			argvs, envs = append(argvs, argv), append(envs, env)
			for _, e := range env {
				if dir, ok := strings.CutPrefix(e, "GOBIN="); ok {
					return nil, os.WriteFile(filepath.Join(dir, "gopls"), content, 0o755)
				}
			}
			return nil, errors.New("no GOBIN")
		}}
	return in, &argvs, &envs
}

func TestInstallPinned(t *testing.T) {
	in, argvs, envs := installWorld(t, []byte("gopls-bytes"), sum([]byte("gopls-bytes")))
	if err := in.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(in.Dir, "gopls"))
	if err != nil || string(got) != "gopls-bytes" {
		t.Fatalf("installed %q %v", got, err)
	}
	if st, _ := os.Stat(filepath.Join(in.Dir, "gopls")); st.Mode().Perm() != 0o755 {
		t.Errorf("mode %v", st.Mode())
	}
	if want := []string{"go", "install", "-ldflags=-buildid=", "golang.org/x/tools/gopls@v0.24.0"}; !slices.Equal((*argvs)[0], want) {
		t.Errorf("argv %q", (*argvs)[0])
	}
	env := (*envs)[0]
	for _, want := range []string{"GOTOOLCHAIN=go1.27.4", "CGO_ENABLED=0", "GOEXPERIMENT=", "GOFLAGS=-trimpath -buildvcs=false", "GOOS=linux", "GOARCH=amd64",
		"GOENV=off", "GOWORK=off", "PATH=/usr/bin"} {
		if !slices.Contains(env, want) {
			t.Errorf("env lacks %q: %q", want, env)
		}
	}
	// The checksum database stays on (§10): nothing of the caller's turns it off.
	for _, e := range env {
		for _, bad := range []string{"GOSUMDB=", "GONOSUMDB=", "GOPRIVATE=", "GOINSECURE=", "GONOSUMCHECK=", "GOFLAGS=-mod", "GOTOOLCHAIN=local", "GOENV=/", "GOWORK=/"} {
			if strings.HasPrefix(e, bad) {
				t.Errorf("env keeps %q", e)
			}
		}
	}
	// No stage left beside the directory.
	entries, _ := os.ReadDir(filepath.Dir(in.Dir))
	if len(entries) != 1 {
		t.Errorf("left beside bin: %v", entries)
	}
	// Its exec bit lost: install builds it again (reviewer-codex r1).
	os.Chmod(filepath.Join(in.Dir, "gopls"), 0o644)
	if err := in.Run(context.Background()); err != nil || len(*argvs) != 2 {
		t.Fatalf("a non-executable pin: %v, go ran %d", err, len(*argvs))
	}
	if st, _ := os.Stat(filepath.Join(in.Dir, "gopls")); st.Mode().Perm() != 0o755 {
		t.Errorf("mode after the repair %v", st.Mode())
	}
	// Run again: verified as installed, go not run.
	n := len(*argvs)
	if err := in.Run(context.Background()); err != nil || len(*argvs) != n {
		t.Errorf("again: %v, go ran %d more", err, len(*argvs)-n)
	}
	st := in.Check()
	if len(st) != 1 || st[0].State != PinOK {
		t.Errorf("check %+v", st)
	}
}

// A checksum mismatch installs nothing (step 3's test); an existing good
// binary is not replaced by a bad build.
func TestInstallChecksumMismatchInstallsNothing(t *testing.T) {
	in, _, _ := installWorld(t, []byte("tampered"), sum([]byte("gopls-bytes")))
	err := in.Run(context.Background())
	if err == nil || !strings.Contains(err.Error(), "checksum") {
		t.Fatalf("err %v", err)
	}
	if _, err := os.Lstat(filepath.Join(in.Dir, "gopls")); err == nil {
		t.Error("a mismatched binary installed")
	}
	entries, _ := os.ReadDir(filepath.Dir(in.Dir))
	for _, e := range entries {
		if e.Name() != "bin" {
			t.Errorf("a stage left: %s", e.Name())
		}
	}
	if st := in.Check(); st[0].State != PinMissing {
		t.Errorf("check %+v", st)
	}
}

func TestInstallUnpinnedPlatformRefused(t *testing.T) {
	in, argvs, _ := installWorld(t, []byte("x"), sum([]byte("x")))
	in.Platform = "plan9/386"
	if err := in.Run(context.Background()); err == nil || !strings.Contains(err.Error(), "plan9/386") || len(*argvs) != 0 {
		t.Errorf("err %v, go ran %d", err, len(*argvs))
	}
}

// Check (doctor's view): missing, wrong (a file or a link in its place),
// ok.
func TestPinsCheck(t *testing.T) {
	in, _, _ := installWorld(t, nil, sum([]byte("good")))
	if st := in.Check(); st[0].State != PinMissing {
		t.Errorf("missing: %+v", st)
	}
	os.MkdirAll(in.Dir, 0o755)
	p := filepath.Join(in.Dir, "gopls")
	os.WriteFile(p, []byte("other"), 0o755)
	if st := in.Check(); st[0].State != PinWrong {
		t.Errorf("wrong: %+v", st)
	}
	os.Remove(p)
	elsewhere := filepath.Join(t.TempDir(), "gopls")
	os.WriteFile(elsewhere, []byte("good"), 0o755)
	os.Symlink(elsewhere, p)
	if st := in.Check(); st[0].State != PinWrong {
		t.Errorf("a link: %+v", st)
	}
	os.Remove(p)
	os.WriteFile(p, []byte("good"), 0o644) // the pin's bytes, not executable (reviewer-codex r1)
	if st := in.Check(); st[0].State != PinWrong || !strings.Contains(st[0].Why, "not executable") {
		t.Errorf("not executable: %+v", st)
	}
	os.Remove(p)
	os.WriteFile(p, []byte("good"), 0o755)
	if st := in.Check(); st[0].State != PinOK || st[0].Path != p {
		t.Errorf("ok: %+v", st)
	}
	in.Platform = "plan9/386"
	if st := in.Check(); st[0].State != PinWrong || !strings.Contains(st[0].Why, "plan9/386") {
		t.Errorf("unpinned platform: %+v", st)
	}
}

// Changed is update's notice: an older pins version installed, this one
// not; nothing when code-intel was never installed.
func TestPinsChanged(t *testing.T) {
	home := t.TempDir()
	getenv := func(k string) string { return map[string]string{"HOME": home}[k] }
	p := Pins{Version: "2", Toolchain: "go1.27.4", Binaries: []Pin{{Name: "gopls", Method: "go", Module: "m", Tag: "v1.0.0", SHA256: map[string]string{"linux/amd64": sum([]byte("g"))}}}}
	if Changed(p, getenv, "linux/amd64") {
		t.Error("never installed: changed")
	}
	// A failed install of this version leaves its directory, nothing older: no notice.
	os.MkdirAll(filepath.Dir(p.BinDir(getenv)), 0o755)
	if Changed(p, getenv, "linux/amd64") {
		t.Error("only this version's directory: changed")
	}
	old := Pins{Version: "1"}
	os.MkdirAll(old.BinDir(getenv), 0o755)
	if !Changed(p, getenv, "linux/amd64") {
		t.Error("an older version installed: not changed")
	}
	os.MkdirAll(p.BinDir(getenv), 0o755)
	os.WriteFile(filepath.Join(p.BinDir(getenv), "gopls"), []byte("g"), 0o755)
	if Changed(p, getenv, "linux/amd64") {
		t.Error("this version installed: changed")
	}
}

// A pinned server is checked against its pin before it starts (security
// F1): missing, not executable, another checksum or no pin for this
// platform is refused with the install command, and nothing starts.
func TestPinsServerCheckedAtStart(t *testing.T) {
	fake, err := os.ReadFile(os.Args[0])
	if err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]struct {
		set  func(dir string) string // returns the pin
		want string
	}{
		"missing":        {func(string) string { return sum(fake) }, "is not installed: the person runs agentbus code-intel install"},
		"another binary": {func(dir string) string { os.WriteFile(filepath.Join(dir, "fake"), []byte("other"), 0o755); return sum(fake) }, "is not the pinned binary"},
		"not executable": {func(dir string) string { os.WriteFile(filepath.Join(dir, "fake"), fake, 0o644); return sum(fake) }, "is not the pinned binary"},
		"no pin here":    {func(dir string) string { os.WriteFile(filepath.Join(dir, "fake"), fake, 0o755); return "" }, "no pin for"},
	} {
		t.Run(name, func(t *testing.T) {
			p, calls := fakePool(t)
			dir := t.TempDir()
			pin := c.set(dir)
			pins := Pins{Version: "1", Binaries: []Pin{{Name: "fake", SHA256: map[string]string{}}}}
			if pin != "" {
				pins.Binaries[0].SHA256["linux/amd64"] = pin
			}
			p.Servers = ServersAt([]Server{{Name: "fake", Protocol: ProtocolLSP, Markers: []string{"go.mod"}, Argv: []string{"fake"}}}, dir, pins, "linux/amd64")
			w := goTree(t)
			res := p.Call(context.Background(), w, "symbols", q(w, "Foo"))
			if !res.IsError || !strings.Contains(res.Content[0].Text, c.want) {
				t.Errorf("%+v", res)
			}
			if len(p.Running()) != 0 || len(callsOf(t, calls)) != 0 {
				t.Error("a backend started")
			}
		})
	}
}

// code-intel §10, step 3b: the install ask binds Digest, so each field of
// what would be installed changes it.
func TestInstallDigest(t *testing.T) {
	base := func() *Install {
		return &Install{Dir: "/d", Platform: "linux/amd64", Pins: Pins{Version: "1", Toolchain: "go1.27.4", Binaries: []Pin{{
			Name: "gopls", Method: "go", Module: "golang.org/x/tools/gopls", Tag: "v0.24.0", SHA256: map[string]string{"linux/amd64": "aa"}}}}}
	}
	d := base().Digest()
	if d != base().Digest() || len(d) != 64 {
		t.Fatalf("digest %q not deterministic or not a SHA-256", d)
	}
	for name, mod := range map[string]func(*Install){
		"version":   func(in *Install) { in.Pins.Version = "2" },
		"toolchain": func(in *Install) { in.Pins.Toolchain = "go1.27.5" },
		"platform":  func(in *Install) { in.Platform = "darwin/arm64"; in.Pins.Binaries[0].SHA256["darwin/arm64"] = "aa" },
		"dir":       func(in *Install) { in.Dir = "/e" },
		"name":      func(in *Install) { in.Pins.Binaries[0].Name = "gopls2" },
		"method":    func(in *Install) { in.Pins.Binaries[0].Method = "npm" },
		"module":    func(in *Install) { in.Pins.Binaries[0].Module = "example.com/gopls" },
		"tag":       func(in *Install) { in.Pins.Binaries[0].Tag = "v0.24.1" },
		"checksum":  func(in *Install) { in.Pins.Binaries[0].SHA256["linux/amd64"] = "bb" },
		"a binary":  func(in *Install) { in.Pins.Binaries = append(in.Pins.Binaries, Pin{Name: "x"}) },
		"a shifted field": func(in *Install) {
			in.Pins.Version, in.Pins.Toolchain = "1g", "o1.27.4"
		},
	} {
		in := base()
		mod(in)
		if in.Digest() == d {
			t.Errorf("%s: the same digest", name)
		}
	}
}
