package holder

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"os"
)

// JournalSocket is journald's native socket (systemd.journal-fields(7)); a
// user unit's entries sent there are its own, by the sender's cgroup.
const JournalSocket = "/run/systemd/journal/socket"

// journalSend writes one entry to socket in journald's native protocol, no
// library (resource-limits §12.6): each field KEY, a line break, its length
// as 64-bit little endian, the value and a line break, so a value may hold
// a line break of its own.
func journalSend(socket string, fields [][2]string) error {
	var b bytes.Buffer
	for _, f := range fields {
		b.WriteString(f[0])
		b.WriteByte('\n')
		_ = binary.Write(&b, binary.LittleEndian, uint64(len(f[1])))
		b.WriteString(f[1])
		b.WriteByte('\n')
	}
	c, err := net.DialUnix("unixgram", nil, &net.UnixAddr{Name: socket, Net: "unixgram"})
	if err != nil {
		return err
	}
	defer c.Close()
	_, err = c.Write(b.Bytes())
	return err
}

// errOut is the holder's stderr (a test's buffer, else os.Stderr).
func (s *Server) errOut() io.Writer {
	if s.stderr != nil {
		return s.stderr
	}
	return os.Stderr
}

// termLog says a line about terminal id of role (§12.6's journal fields):
// to w when one is given (a test's Log), else to journald with AGENT=<role>
// and PROJECT=<p> so `journalctl --user AGENT=coder` finds it, else, the
// socket absent or none set, to stderr. Never both: a unit's stderr is the
// journal too.
func (s *Server) termLog(w io.Writer, id, role, format string, a ...any) {
	line := "holder: terminal " + id + ": " + fmt.Sprintf(format, a...)
	if w != nil {
		fmt.Fprintln(w, line)
		return
	}
	if s.cfg.Journal != "" && journalSend(s.cfg.Journal, [][2]string{
		{"MESSAGE", line}, {"PRIORITY", "6"}, {"SYSLOG_IDENTIFIER", "agentbus-holder"},
		{"AGENT", role}, {"PROJECT", s.cfg.Project},
	}) == nil {
		return
	}
	fmt.Fprintln(s.errOut(), line)
}
