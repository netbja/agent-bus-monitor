package cli

import (
	"errors"
	"fmt"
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

// SetGlobal records in *field one value given for a global option, name its
// long form (--project, --host, --url): the one rule of both binaries. An empty
// value, or a word that starts with "-", is none: a script's empty variable
// must not fall back to the environment's project or broker. Given twice, it
// must be the same.
func SetGlobal(field *string, name, value string) error {
	switch {
	case value == "" || strings.HasPrefix(value, "-"):
		return fmt.Errorf("refused: %s has no value", name)
	case *field == "" || *field == value:
		*field = value
		return nil
	case name == "--url":
		return errors.New("refused: two different --url on one line (not shown: they may hold a password)")
	}
	return fmt.Errorf("refused: %s %s and %s %s on one line: give one", name, *field, name, value)
}
