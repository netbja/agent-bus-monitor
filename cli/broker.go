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
	case bus.IsBrokerURL(host) || strings.ContainsAny(host, "/@"): // a failed connection prints its host
		return errors.New("refused: --host takes a host name; give a URL with --url")
	case host != "" && getenv("REDIS_URL") != "":
		return errors.New("refused: REDIS_URL is set and names the broker, so --host would be ignored; unset REDIS_URL, or give the broker with --url")
	case url != "":
		// Read as bus.Connect will; one it would not see as a URL would leave
		// the command on the environment's broker.
		if _, err := bus.ConnectOptions(func(string) string { return "" }, url); err != nil || !bus.IsBrokerURL(url) {
			return errors.New("refused: --url is not a Redis URL: want redis://[user:password@]host:port[/db], rediss://… or unix:///path.sock (not shown: it may hold a password)")
		}
	}
	return nil
}

// SetGlobal records in *field one value given for a global option, name its
// long form (--project, --host, --url): the one rule of both binaries. An empty
// value, or a word that starts with "-", is none: a script's empty variable
// must not fall back to the environment's project or broker. Given twice, it
// must be the same. A URL given to the wrong option is not printed either.
func SetGlobal(field *string, name, value string) error {
	switch {
	case value == "" || strings.HasPrefix(value, "-"):
		return fmt.Errorf("refused: %s has no value", name)
	case name == "--project" && Shown(value) != value: // no name has one, and the refusal of a name prints it
		return errors.New("refused: --project takes a project's name; give a URL with --url")
	case *field == "" || *field == value:
		*field = value
		return nil
	case name == "--url":
		return errors.New("refused: two different --url on one line (not shown: they may hold a password)")
	}
	return fmt.Errorf("refused: %s %s and %s %s on one line: give one", name, Shown(*field), name, Shown(value))
}

// Shown is what a refusal prints of a word of the command line it does not
// know: up to its first ":", "=" or "@", since it may be a URL out of place or
// a mistyped --url, with a password.
func Shown(word string) string {
	if i := strings.IndexAny(word, ":=@"); i >= 0 {
		return word[:i] + "…"
	}
	return word
}
