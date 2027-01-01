package noderun

import (
	"io"
	"os"
	"strings"
)

// guard is w for bytes that come from another machine: a terminal gets them
// without the control sequences that would move its cursor, set its title or
// make it answer; a file or a pipe gets them as they are, as from a command
// run here.
func guard(w io.Writer) io.Writer {
	f, ok := w.(*os.File)
	if !ok {
		return w
	}
	if st, err := f.Stat(); err != nil || st.Mode()&os.ModeCharDevice == 0 {
		return w
	}
	return &filter{w: f}
}

// visible is s with its control characters shown, on one line.
func visible(s string) string {
	var b strings.Builder
	f := &filter{w: &b}
	_, _ = f.Write([]byte(strings.Join(strings.Fields(s), " ")))
	f.flush()
	return b.String()
}

// filter lets text, tab, line ends, backspace and colours (ESC [ digits m)
// through, and shows any other control character as cat -v does. C1 controls
// in UTF-8 (C2 80 to C2 9F) count as such.
type filter struct {
	w    io.Writer
	held []byte // an unfinished colour or C2
}

func (f *filter) Write(p []byte) (int, error) {
	out := make([]byte, 0, len(p)+16)
	for _, c := range p {
		out = f.step(out, c)
	}
	if _, err := f.w.Write(out); err != nil {
		return 0, err
	}
	return len(p), nil
}

func (f *filter) step(out []byte, c byte) []byte {
	if len(f.held) > 0 {
		switch first := f.held[0]; {
		case first == 0xC2:
			f.held = nil
			if c >= 0x80 && c < 0xA0 {
				return append(out, "M-^"+string(rune(c-0x80+'@'))...)
			}
			out = append(out, 0xC2)
			if c >= 0xA0 && c < 0xC0 {
				return append(out, c)
			}
		case len(f.held) == 1 && c == '[', len(f.held) > 1 && len(f.held) < 32 && (c >= '0' && c <= '9' || c == ';'):
			f.held = append(f.held, c)
			return out
		case len(f.held) > 1 && c == 'm':
			out = append(append(out, f.held...), c)
			f.held = nil
			return out
		default:
			out = append(append(out, "^["...), f.held[1:]...)
			f.held = nil
		}
	}
	switch {
	case c == 0x1b || c == 0xC2:
		f.held = []byte{c}
	case c == '\n' || c == '\t' || c == '\r' || c == '\b' || c >= 0x20 && c != 0x7f:
		out = append(out, c)
	case c == 0x7f:
		out = append(out, "^?"...)
	default:
		out = append(out, '^', c+'@')
	}
	return out
}

func (f *filter) flush() {
	if len(f.held) > 0 && f.held[0] == 0x1b {
		_, _ = f.w.Write(append([]byte("^["), f.held[1:]...))
	}
	f.held = nil
}
