package cli

import (
	"errors"
	"strings"

	"github.com/netbja/agent-bus-monitor/bus"
)

// CheckBroker is the one rule of both binaries on --host and --url (""
// when not given): the line names one broker, REDIS_URL does not hide it, and
// a URL is one that a broker can have. No error prints a URL, nor the reason
// its parser gives, which quotes it: it may hold a password.
func CheckBroker(host, url string, getenv func(string) string) error {
	switch {
	case host != "" && url != "":
		return errors.New("refused: give --host or --url, not both: the URL names the host")
	case strings.Contains(host, "://"):
		return errors.New("refused: --host takes a host name; give a URL with --url")
	case host != "" && getenv("REDIS_URL") != "":
		return errors.New("refused: REDIS_URL is set and names the broker, so --host would be ignored; unset REDIS_URL, or give the broker with --url")
	case url != "":
		if _, err := bus.ConnectOptions(func(string) string { return url }, ""); err != nil { // as REDIS_URL is read
			return errors.New("refused: --url is not a Redis URL: want redis://[user:password@]host:port[/db], rediss://… or unix:///path.sock (not shown: it may hold a password)")
		}
	}
	return nil
}
