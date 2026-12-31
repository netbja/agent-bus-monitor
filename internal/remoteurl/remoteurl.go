// Package remoteurl reads a git remote's address: the one parser of forge and
// of the push lock (rolecfg), which forge itself imports.
package remoteurl

import (
	"net/url"
	"strings"
)

// Parse reads host, owner (may hold a group path) and repository from
// [user@]host:o/r(.git) (git's scp-like form: no "://", and no "/" before the
// first colon), https://[user@]host/o/r(.git) or ssh://[user@]host[:port]/o/r(.git);
// user info and the port are dropped. local: a path or a file:// URL.
func Parse(raw string) (host, owner, repo string, local bool) {
	raw = strings.TrimSpace(raw)
	var path string
	if strings.Contains(raw, "://") {
		u, err := url.Parse(raw)
		if err != nil {
			return "", "", "", false
		}
		if u.Scheme == "file" {
			return "", "", "", true
		}
		host, path = strings.ToLower(u.Hostname()), u.Path
	} else if i := strings.Index(raw, ":"); i > 0 && !strings.Contains(raw[:i], "/") {
		h := raw[:i]
		if at := strings.LastIndex(h, "@"); at >= 0 {
			h = h[at+1:]
		}
		host, path = strings.ToLower(h), raw[i+1:]
	} else {
		return "", "", "", true // no host part: a path on this machine
	}
	path = strings.TrimSuffix(strings.Trim(path, "/"), ".git")
	i := strings.LastIndex(path, "/")
	if i <= 0 {
		return host, "", "", false
	}
	return host, path[:i], path[i+1:], false
}
