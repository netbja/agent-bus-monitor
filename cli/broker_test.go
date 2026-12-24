package cli

import (
	"strings"
	"testing"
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
