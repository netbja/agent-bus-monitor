// Package frames is the length-prefixed wire the holder's socket and a
// node's SSH link share: a 4-byte big-endian length, then a type byte and the
// payload, which the length counts.
package frames

import (
	"encoding/binary"
	"errors"
	"io"
)

// Max bounds a frame (its type byte and payload): 1 MiB.
const Max = 1 << 20

// MaxPayload is a frame's largest payload: Max less the type byte.
const MaxPayload = Max - 1

var (
	// ErrTooLarge: a frame past Max, refused from its header alone.
	ErrTooLarge = errors.New("frame too large")
	// ErrNoType: a frame of length zero.
	ErrNoType = errors.New("a frame without a type")
)

// Write writes one frame of type typ, in one write. The payload's length is
// compared with the constant bound before any arithmetic, so the sizes below
// are at most Max+4 and cannot overflow (CodeQL on #471).
func Write(w io.Writer, typ byte, payload []byte) error {
	n := len(payload)
	if n > MaxPayload {
		return ErrTooLarge
	}
	var hdr [5]byte // no size arithmetic in the allocation: append sizes it (CodeQL)
	binary.BigEndian.PutUint32(hdr[:4], uint32(n)+1)
	hdr[4] = typ
	_, err := w.Write(append(hdr[:], payload...))
	return err
}

// Read reads one frame: io.EOF at a clean end, an error for a frame of no
// type, too large, or cut short. The caller judges the type.
func Read(r io.Reader) (byte, []byte, error) {
	var hdr [4]byte
	if _, err := io.ReadFull(r, hdr[:]); err != nil {
		return 0, nil, err // io.EOF only before a header's first byte
	}
	n := binary.BigEndian.Uint32(hdr[:])
	switch {
	case n == 0:
		return 0, nil, ErrNoType
	case n > Max:
		return 0, nil, ErrTooLarge
	}
	buf := make([]byte, n)
	if _, err := io.ReadFull(r, buf); err != nil {
		if err == io.EOF {
			err = io.ErrUnexpectedEOF
		}
		return 0, nil, err
	}
	return buf[0], buf[1:], nil
}
