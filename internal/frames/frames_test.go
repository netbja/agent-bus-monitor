package frames

import (
	"bytes"
	"errors"
	"io"
	"testing"
)

func TestFrames(t *testing.T) {
	var b bytes.Buffer
	big := bytes.Repeat([]byte("x"), MaxPayload)
	for i, p := range [][]byte{[]byte("one"), nil, big} {
		if err := Write(&b, byte(i+1), p); err != nil {
			t.Fatal(err)
		}
	}
	for i, p := range [][]byte{[]byte("one"), nil, big} {
		typ, got, err := Read(&b)
		if err != nil || typ != byte(i+1) || !bytes.Equal(got, p) {
			t.Fatalf("frame %d: type %d, %d bytes, %v", i, typ, len(got), err)
		}
	}
	if _, _, err := Read(&b); err != io.EOF {
		t.Errorf("a clean end: %v", err)
	}
	if err := Write(io.Discard, 1, append(big, 'x')); !errors.Is(err, ErrTooLarge) {
		t.Errorf("a payload too large: %v", err)
	}
	for _, c := range []struct {
		in   []byte
		want error
	}{
		{[]byte{0, 0, 0, 0}, ErrNoType},
		{[]byte{0, 16, 0, 1, 1}, ErrTooLarge},
		{[]byte{0, 0, 0, 3, 1}, io.ErrUnexpectedEOF},
		{[]byte{0, 0, 0, 3}, io.ErrUnexpectedEOF},
		{[]byte{0, 0}, io.ErrUnexpectedEOF},
	} {
		if _, _, err := Read(bytes.NewReader(c.in)); !errors.Is(err, c.want) {
			t.Errorf("%v: %v, want %v", c.in, err, c.want)
		}
	}
}
