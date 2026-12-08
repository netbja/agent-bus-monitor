package holder

import (
	"regexp"
	"strconv"
	"strings"
)

// brokerTitle is the process title Redis and Valkey set (set-proc-title):
// the program, then the unix socket or the address it listens on, an
// optional mode in brackets. Nothing else matches.
var brokerTitle = regexp.MustCompile(`^(?:/[^\s]*/)?(?:redis|valkey)-server (?:unixsocket:(/[^\s]{1,256})|((?:\*|[0-9A-Za-z.-]{1,253}|\[[0-9a-fA-F:]{2,45}\]):[0-9]{1,5}))(?: \[[a-z]{1,16}\])?$`)

// isBroker: comm is a Redis or Valkey server's.
func isBroker(comm string) bool { return comm == "redis-server" || comm == "valkey-server" }

// brokerListen is the address a redis-server or valkey-server in an agent's
// tree listens on, from its process title (holder-drain-ux: the drain names
// an agent's test broker); "" for any other process or any other title. A
// title holds no NUL: an argv Redis did not rewrite has one between its
// words and is never read, so no argv leaves the holder.
func brokerListen(comm string, cmdline []byte) string {
	if !isBroker(comm) {
		return ""
	}
	s := strings.TrimRight(string(cmdline), "\x00")
	if strings.ContainsRune(s, 0) {
		return ""
	}
	m := brokerTitle.FindStringSubmatch(s)
	if m == nil {
		return ""
	}
	if m[1] != "" {
		return m[1]
	}
	if port, err := strconv.Atoi(m[2][strings.LastIndexByte(m[2], ':')+1:]); err != nil || port > 65535 {
		return ""
	}
	return m[2]
}
