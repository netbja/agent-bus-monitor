package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// The --json format busmon reads is the one agentbus writes (the person's
// note on retro acl-sync-2): cmd/agentbus's TestACLJSONGolden writes these
// files from the real command; here busmon reads the same files. Every field
// must be one busmon knows (a field added on one side fails here), and each
// answer must drive the watcher as it means.

const aclGoldenDigest = "0123456789abcdef"

func aclGolden(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "agentbus", "testdata", name+".golden.json"))
	if err != nil {
		t.Fatal(err)
	}
	s := strings.ReplaceAll(string(b), "<digest>", aclGoldenDigest)
	var r aclReport
	dec := json.NewDecoder(bytes.NewReader([]byte(s)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&r); err != nil {
		t.Fatalf("%s: busmon does not read agentbus's format: %v", name, err)
	}
	return s
}

func TestACLContractCheck(t *testing.T) {
	f := &aclFake{answers: map[string][]aclAnswer{
		"check": {{out: aclGolden(t, "acl-check")}, {out: aclGolden(t, "acl-sync-changed")}},
		"adds":  {{out: aclGolden(t, "acl-sync-adds")}},
	}}
	v := aclWatchOf(f, "").Round(context.Background(), time.Now())
	if calls := f.verbs(); !slices.Equal(calls, []string{"acl check --json", "acl sync --adds --json", "acl check --json"}) {
		t.Fatalf("calls %q", calls)
	}
	if !slices.Equal(v.Added, []string{"rev:demo:-", "rev:demo:reviewer-codex"}) || v.AddErr != "" {
		t.Fatalf("added %q %q", v.Added, v.AddErr)
	}
	// The re-check (the drift after the additions): the person's lines.
	if !v.Known || v.Rep.Digest != aclGoldenDigest || len(v.personLines()) != 3 {
		t.Fatalf("%+v", v)
	}
	want := []string{"+ agent", "- rev:old:reviewer-codex", "~ master (<detail>)"}
	if got := aclText(v.Rep); !slices.Equal(got, want) {
		t.Errorf("%q", got)
	}
}

func TestACLContractBlocked(t *testing.T) {
	f := &aclFake{answers: map[string][]aclAnswer{"check": {{out: aclGolden(t, "acl-check-blocked")}}}}
	v := aclWatchOf(f, "").Round(context.Background(), time.Now())
	if !v.Known || len(v.personLines()) != 0 || len(v.Rep.Blocked) != 1 || v.Rep.Lines[0].Blocked == "" {
		t.Fatalf("%+v", v)
	}
	if h := aclHealthOf(v); h.command != "enter: the lines" || !slices.Contains(h.lines, "blocked: the default user is on: ./setup.sh acl on turns it off") {
		t.Errorf("%+v", h)
	}
}

func TestACLContractSync(t *testing.T) {
	ctx := context.Background()
	f := &aclFake{answers: map[string][]aclAnswer{"all": {{out: aclGolden(t, "acl-sync-changed"), code: aclExitChanged}}}}
	o := aclWatchOf(f, "").SyncAll(ctx, "ffffffffffffffff", "charlie")
	if o.Err != "" || o.Changed == nil || o.Changed.Digest != aclGoldenDigest || len(o.Changed.Lines) != 3 {
		t.Fatalf("changed: %+v", o)
	}
	f = &aclFake{answers: map[string][]aclAnswer{"all": {{out: aclGolden(t, "acl-sync-all")}}}}
	o = aclWatchOf(f, "").SyncAll(ctx, aclGoldenDigest, "charlie")
	if o.Err != "" || o.Changed != nil || len(o.Applied) != 3 || o.Applied[0].Kind != "-" || o.Applied[0].User != "rev:old:reviewer-codex" {
		t.Fatalf("applied: %+v", o)
	}
}
