package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// attach.prefix (herdr exit spec 4.6): f1-f12 or ctrl+<letter>, ctrl+\,
// ctrl+]; never a key a terminal or every client needs. Default f12.
func TestAttachPrefix(t *testing.T) {
	k, ok := Lookup("attach.prefix")
	if !ok || k.Default != "f12" || k.Env != "AGENT_BUS_ATTACH_PREFIX" || k.Group() == "" {
		t.Fatalf("%+v %v", k, ok)
	}
	for _, good := range []string{"f12", "f1", "f10", "ctrl+g", `ctrl+\`, "ctrl+]"} {
		if v, why := k.file(good); why != "" || v != good {
			t.Errorf("file %q: %v %q", good, v, why)
		}
		if _, r := k.env(good); r != envUse {
			t.Errorf("env %q refused", good)
		}
	}
	for _, bad := range []string{"f13", "f0", "ctrl+c", "ctrl+z", "ctrl+q", "ctrl+s", "alt+x", "CTRL+C", "Ctrl+Z", ""} {
		if _, why := k.file(bad); why == "" {
			t.Errorf("file %q taken", bad)
		}
		if bad != "" {
			if _, r := k.env(bad); r == envUse {
				t.Errorf("env %q taken", bad)
			}
		}
	}
}

// A key name is case-insensitive (the person, settings-key-capture (1)):
// "F12" is f12 on read, write and compare; its lowercase form is the one
// stored. A reserved key is refused whatever its case.
func TestAttachPrefixIsCaseInsensitive(t *testing.T) {
	for in, want := range map[string]string{"F12": "f12", "f1": "f1", " F3 ": "f3", "Ctrl+G": "ctrl+g", "CTRL+]": "ctrl+]", `Ctrl+\`: `ctrl+\`} {
		if got := CanonicalKey(in); got != want {
			t.Errorf("CanonicalKey(%q) = %q, want %q", in, got, want)
		}
		if !AttachPrefixAllowed(in) {
			t.Errorf("%q refused", in)
		}
	}
	k, _ := Lookup("attach.prefix")
	if v, why := k.file("F12"); why != "" || v != "f12" {
		t.Fatalf("file F12: %v %q", v, why)
	}
	if v, r := k.env("Ctrl+G"); r != envUse || v != "ctrl+g" {
		t.Fatalf("env Ctrl+G: %v %v", v, r)
	}
	// Written lowercase, whoever writes it.
	p := filepath.Join(t.TempDir(), "config.toml")
	if err := Set(p, "attach.prefix", "F11"); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(p)
	if !strings.Contains(string(b), `prefix = "f11"`) || strings.Contains(string(b), "F11") {
		t.Fatalf("written %q", b)
	}
	r := Resolver{Getenv: env(nil), Files: []*File{Load(p, "config.toml")}}
	if got := r.Get("attach.prefix"); got.Invalid || got.Value != "f11" {
		t.Fatalf("read back %+v", got)
	}
	// A file written by hand in capitals reads as its lowercase form.
	if err := os.WriteFile(p, []byte("[attach]\nprefix = \"F9\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	r = Resolver{Getenv: env(nil), Files: []*File{Load(p, "config.toml")}}
	if got := r.Get("attach.prefix"); got.Invalid || got.Value != "f9" {
		t.Fatalf("a hand-written F9: %+v", got)
	}
}
