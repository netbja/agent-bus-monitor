package cli

import (
	"strings"
	"testing"

	"github.com/netbja/agent-bus-monitor/bus"
)

// One broker on a command line, and one that REDIS_URL does not hide; a
// refusal never prints a URL, which may hold a password.
func TestCheckBroker(t *testing.T) {
	const url = "redis://pat:hunter2@h:1"
	for _, c := range []struct {
		name, host, url, env string
		says                 []string // none: taken
	}{
		{"nothing given", "", "", "", nil},
		{"nothing given, REDIS_URL set", "", "", url, nil},
		{"a host", "h", "", "", nil},
		{"a URL", "", url, "", nil},
		{"a URL wins over REDIS_URL", "", url, "redis://other:1", nil},
		{"TLS", "", "rediss://h:1/2", "", nil},
		{"a socket", "", "unix:///run/r.sock", "", nil},
		{"both", "h", url, "", []string{"--host", "--url"}},
		{"a host that REDIS_URL hides", "h", "", url, []string{"--host", "REDIS_URL"}},
		{"a URL as a host", url, "", "", []string{"--host", "--url"}},
		{"no scheme", "", "nonsense-hunter2", "", []string{"--url"}},
		{"another scheme", "", "http://pat:hunter2@h:1", "", []string{"--url"}},
		{"a bad port", "", "redis://pat:hunter2@h:port", "", []string{"--url"}},
		{"a bad database", "", url + "/notadb", "", []string{"--url"}},
		{"a socket with one slash", "", "unix:/run/hunter2.sock", "", []string{"--url"}},
		{"a URL with one slash", "", "redis:/", "", []string{"--url"}},
		{"a URL with no slash", "", "redis:hunter2", "", []string{"--url"}},
		{"a login as a host", "pat:hunter2@h", "", "", []string{"--host", "--url"}},
		{"a one-slash URL as a host", "unix:/hunter2", "", "", []string{"--host", "--url"}},
		{"a bad escape", "", "redis://pat:hunter2%zz@h:1", "", []string{"--url"}},
	} {
		err := CheckBroker(c.host, c.url, func(k string) string {
			if k == "REDIS_URL" {
				return c.env
			}
			return ""
		})
		if (err != nil) != (c.says != nil) {
			t.Errorf("%s: %v", c.name, err)
			continue
		}
		for _, s := range c.says {
			if !strings.Contains(err.Error(), s) {
				t.Errorf("%s: %q does not say %s", c.name, err, s)
			}
		}
		if err != nil && strings.Contains(err.Error(), "hunter2") {
			t.Errorf("%s: the password is printed: %v", c.name, err)
		}
	}
}

// Every URL that CheckBroker takes is the broker bus.Connect reaches, whatever
// REDIS_URL names: a URL taken and then not seen as one would run the command
// on the environment's broker (security).
func TestATakenURLIsTheBroker(t *testing.T) {
	env := func(k string) string {
		if k == "REDIS_URL" {
			return "redis://environment:1/9"
		}
		return ""
	}
	taken := 0
	for url, addr := range map[string]string{
		"redis://h:1": "h:1", "redis://pat:pw@h:1/3": "h:1", "redis://h": "h:6379", "rediss://h:1": "h:1",
		"unix:///run/r.sock": "/run/r.sock", "unix://pat:pw@/run/r.sock": "/run/r.sock", "REDIS://h:1": "h:1",
		"unix:/run/r.sock": "/run/r.sock", "redis:/": "localhost:6379", "redis:": "localhost:6379", "redis:///2": "localhost:6379",
		"redis:/2?client_name=a://b": "localhost:6379",
	} {
		if CheckBroker("", url, env) != nil {
			continue
		}
		taken++
		if o, err := bus.ConnectOptions(env, url); err != nil || o.Addr != addr {
			t.Errorf("%s is taken, and reaches %+v (%v), want %s", url, o, err, addr)
		}
	}
	if taken < 7 {
		t.Errorf("%d URLs taken, want the seven usual ones at least", taken)
	}
}

// One value for each global option, and no refusal that shows a URL, whichever
// option it was given to.
func TestSetGlobal(t *testing.T) {
	const url = "redis://:hunter2@h:1"
	for _, c := range []struct {
		name  string
		given []string
		says  []string // nil: taken
	}{
		{"--project", []string{"demo", "demo"}, nil},
		{"--host", []string{"h"}, nil},
		{"--url", []string{url, url}, nil},
		{"--project", []string{""}, []string{"--project"}},
		{"--host", []string{"-l"}, []string{"--host"}},
		{"--project", []string{"demo", "other"}, []string{"--project", "demo", "other"}},
		{"--host", []string{"h1", "h2"}, []string{"--host", "h1", "h2"}},
		{"--url", []string{url, "redis://b:1"}, []string{"--url"}},
		{"--host", []string{url, "b"}, []string{"--host"}},
		{"--host", []string{"b", url}, []string{"--host"}},
		{"--project", []string{url}, []string{"--project"}},
		{"--project", []string{"pat:hunter2@h"}, []string{"--project"}},
	} {
		var field string
		var err error
		for _, v := range c.given {
			if err = SetGlobal(&field, c.name, v); err != nil {
				break
			}
		}
		if (err != nil) != (c.says != nil) {
			t.Errorf("%s %q: %v", c.name, c.given, err)
			continue
		}
		for _, s := range c.says {
			if !strings.Contains(err.Error(), s) {
				t.Errorf("%s %q: %q does not say %s", c.name, c.given, err, s)
			}
		}
		if err != nil && strings.Contains(err.Error(), "hunter2") {
			t.Errorf("%s %q: the password is printed: %v", c.name, c.given, err)
		}
	}
}
