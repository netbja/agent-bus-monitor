package config

import (
	"regexp"
	"strings"
)

// The attach prefix's key names (herdr exit spec 4.6): f1-f12, ctrl+<letter>,
// ctrl+\ and ctrl+]. One rule for the setting attach.prefix, the client
// profiles' [keys] tables and agentbus attach --prefix.
var attachKeyRE = regexp.MustCompile(`^(f([1-9]|1[0-2])|ctrl\+([a-z]|\\|\]))$`)

// attachKeyReserved are the ctrl keys a terminal or every client needs:
// interrupt, EOF, backspace, tab, LF, CR, flow control and suspend.
var attachKeyReserved = map[string]bool{"ctrl+c": true, "ctrl+d": true, "ctrl+h": true, "ctrl+i": true,
	"ctrl+j": true, "ctrl+m": true, "ctrl+q": true, "ctrl+s": true, "ctrl+z": true}

// CanonicalKey is a key name's one form: trimmed and lowercase. Key names are
// case-insensitive ("F12" is f12, the person's settings-key-capture (1)): every
// reader, writer and comparison takes this form, and it is the one stored.
func CanonicalKey(k string) string { return strings.ToLower(strings.TrimSpace(k)) }

// AttachKeyName: k names a key the attach prefix can be (its syntax only),
// in any case.
func AttachKeyName(k string) bool { return attachKeyRE.MatchString(CanonicalKey(k)) }

// AttachPrefixAllowed: k is a key name and not a reserved one, in any case.
func AttachPrefixAllowed(k string) bool {
	return AttachKeyName(k) && !attachKeyReserved[CanonicalKey(k)]
}

// AttachKeyLabel is a key name as the person reads it on screen: F12, Ctrl-].
func AttachKeyLabel(k string) string {
	if rest, ok := strings.CutPrefix(k, "ctrl+"); ok {
		return "Ctrl-" + strings.ToUpper(rest)
	}
	return strings.ToUpper(k)
}
